// Package integrations runs integration instances: configured connections
// to an external source (Home Assistant, a Proxmox cluster, a REST API) that
// report nodes, links, items and availability into Panopticon.
//
// An integration type is an in-tree Go package that implements Type and
// registers itself with Register, like a database/sql driver. An instance
// is one configured connection of a type. Instances run inside the process,
// each under a supervisor (Manager), and change Panopticon only through the
// Sink, which maps external ids to node ids through bindings.
package integrations

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"
)

// Type is one integration type, registered once per package in init().
type Type interface {
	Manifest() Manifest
	// Schema declares the config fields; the UI renders a form from it.
	Schema() Schema
	// Validate checks a config without network access. The core has
	// already checked it against the schema (required fields, field types).
	Validate(cfg Config) error
	// Test connects, authenticates and counts what it sees. It reaches the
	// network only through env.
	Test(ctx context.Context, cfg Config, env Env) TestResult
	// New builds an instance. It does not connect: Run does.
	New(cfg Config, env Env) (Instance, error)
}

// Modes of a type.
const (
	ModePoll = "poll"
	ModePush = "push"
)

// Capabilities a type can declare in its manifest.
const (
	CapDiscovery    = "discovery"
	CapHistory      = "history"
	CapAvailability = "availability"
)

// Manifest describes a type.
type Manifest struct {
	// ID is the type id ("homeassistant", "proxmox", "rest").
	ID   string `json:"id"`
	Name string `json:"name"`
	// Description is one line for the catalogue.
	Description string `json:"description"`
	// Version of the integration code, shown in the UI.
	Version string `json:"version"`
	Docs    string `json:"docs,omitempty"`
	// Mode is ModePoll or ModePush.
	Mode         string   `json:"mode"`
	Capabilities []string `json:"capabilities,omitempty"`
	// KeyPrefix prefixes every item key the type writes ("ha" gives
	// "ha/sensor.ups_load"), so two sources never write the same key. A
	// later instance of the type adds its id ("ha/hass2/sensor.ups_load"),
	// so two instances never write the same key either (ItemKeyPrefix).
	KeyPrefix string `json:"keyPrefix"`
	// SchemaVersion is the version of the config shape. When it grows, the
	// type implements Upgrader.
	SchemaVersion int `json:"schemaVersion"`
	// Interval is the default poll interval of a poll type.
	Interval time.Duration `json:"-"`
	// AutoAdd is the default of the common auto_add field: objects become
	// nodes without a decision in the inbox.
	AutoAdd bool `json:"-"`
	// Merge is the default of the common merge field: a name or address
	// match binds to the existing node without a decision.
	Merge bool `json:"-"`
	// Icon is a lucide icon name for the UI (for example "house").
	Icon string `json:"icon,omitempty"`
	// NoObjects says the type reports no objects (an MQTT broker): the
	// common fields about objects (auto_add, merge, forget_after) are left
	// out of its schema.
	NoObjects bool `json:"noObjects,omitempty"`
}

// PeerValidator is implemented by a type whose config must be checked
// against the other instances of the type (a unique client id). id is the
// instance being saved ("" for an unsaved test); peers are the other
// instances of the type.
type PeerValidator interface {
	ValidatePeers(id string, cfg Config, peers []Record) error
}

// ChannelRefs is implemented by a type whose config names notification
// channels. The ids are checked against the channels when the instance is
// saved, so an unknown id is refused then and not at the first post. The
// result maps each config key to the ids it holds; the key names the field in
// the refusal.
type ChannelRefs interface {
	ChannelRefs(cfg Config) map[string][]string
}

// Upgrader is implemented by a type whose config shape changed. Upgrade
// takes a config saved at schema version from and returns it at the
// current version. It is applied at load, like the SQL migrations.
type Upgrader interface {
	Upgrade(from int, cfg Config) (Config, error)
}

// Instance is one running connection.
type Instance interface {
	// Run blocks until ctx ends. A poll instance returns after one poll and
	// the supervisor calls it again on the interval; a push instance keeps
	// its connection and returns only on error or when ctx ends.
	Run(ctx context.Context, sink Sink) error
	// Discover lists what the source offers, for the discovery inbox and
	// pickers. It does not write to the state.
	Discover(ctx context.Context) (Inventory, error)
	// Health is the instance's own view: degraded when some objects failed,
	// and for push types whether the connection is up.
	Health() InstanceHealth
	Close(ctx context.Context) error
}

// HistorySource is an optional capability, found by type assertion: the
// values of one item between from and to.
type HistorySource interface {
	History(ctx context.Context, ref ItemRef, from, to time.Time) ([]Point, error)
}

// ItemRef names a Panopticon item.
type ItemRef struct {
	Node string
	Key  string
	// UniqueID is the MQTT discovery unique_id of an agent item, when the
	// ingest has seen one; a hint for sources that index by it.
	UniqueID string
}

// ErrNoHistory is returned by HistorySource.History for an item the source
// does not cover; its text says why.
var ErrNoHistory = errors.New("no history")

// Cataloguer is an optional capability of a Type, found by type assertion:
// everything the source offers, for a picker in the add and edit flow. It
// reaches the network only through env, like Test.
type Cataloguer interface {
	Catalog(ctx context.Context, cfg Config, env Env) (Catalog, error)
}

// Catalog is what a source offers.
type Catalog struct {
	// Nodes are the objects that would become nodes with this config; the
	// core says for each where it would go.
	Nodes []ExtNode
	// Data is the type's own answer for its picker.
	Data any
}

// Point is one historical value.
type Point struct {
	At    time.Time
	Value float64
	// Text holds a non-numeric value; Value is then 0.
	Text string
}

// Env is what an instance may use from the core. An instance never opens a
// network client outside Env.
type Env struct {
	// ID is the instance id.
	ID string
	// Name is the instance's name.
	Name string
	// KeyPrefix is the prefix of every item key the instance writes, with
	// the trailing slash ("ha/" or "ha/hass2/"); see ItemKeyPrefix.
	KeyPrefix string
	Clock     Clock
	Log       *slog.Logger
	// Secrets holds the resolved value of each secret_ref field of this
	// instance, by field key. Never log them.
	Secrets map[string]string
	// HTTP is a client through the guarded dialer, with verified TLS, no
	// proxy, same-host redirects only and a capped response body.
	HTTP *http.Client
	// NewHTTP builds a guarded client with other TLS settings (a CA, a
	// pinned certificate, or verification off).
	NewHTTP func(TLSOptions) *http.Client
	// MQTT returns the shared MQTT connection, or nil while there is none
	// (no broker in the config, or it is not up yet). Callers ask again
	// later rather than failing.
	MQTT func() MQTTBus
	// MQTTBroker is MQTT for the broker with the given integration id; ""
	// is the default broker. The connection it returns resolves the broker
	// at every use, so a watch follows a replaced connection.
	MQTTBroker func(id string) MQTTBus
	// Dial opens a guarded connection, for clients that are not HTTP (a
	// websocket library takes it as its dial function).
	Dial func(ctx context.Context, network, address string) (net.Conn, error)
	// Brokers owns the MQTT broker connections, for the mqtt type; nil when
	// Panopticon runs without it.
	Brokers BrokerHost
	// SeenItems lists the items with the given full key (prefix included)
	// across all nodes, with their last value and time. An instance that
	// keeps no state of its own reads it after a restart.
	SeenItems func(key string) []SeenItem
	// Notify queues a notice to channels for a post that is about node ("" for
	// none); an empty channel list means the paging channels. It returns
	// ErrNoticeHeld when a maintenance window or node hold kept the notice from
	// the paging channels, and an error when it is not wired or a channel does
	// not exist.
	Notify func(node string, channels []string, title, body, ref string) error
}

// ErrNoticeHeld is what Env.Notify returns when the notice was held back from
// the paging channels by a maintenance window or a node hold.
var ErrNoticeHeld = errors.New("held by maintenance")

// SeenItem is one stored item: the node it is on, its value and when the
// source last reported it.
type SeenItem struct {
	Node  string
	Value string
	Seen  time.Time
}

// ItemKeyPrefix is the prefix of the item keys of rec, a record of a type
// with the given manifest key prefix: "<prefix>/" for the first instance of
// the type, "<prefix>/<instance id>/" for a later one (Record.ScopedKeys).
// Instance ids hold no slash, so the two forms never overlap.
func ItemKeyPrefix(prefix string, rec Record) string {
	if rec.ScopedKeys {
		return prefix + "/" + rec.ID + "/"
	}
	return prefix + "/"
}

// Config is an instance's config: the JSON object of its fields. Secret
// fields hold references (env:NAME, file:NAME), never values.
type Config map[string]any

// String returns a string field, or "".
func (c Config) String(key string) string {
	s, _ := c[key].(string)
	return s
}

// Bool returns a bool field, or false.
func (c Config) Bool(key string) bool {
	b, _ := c[key].(bool)
	return b
}

// Int returns an int field, or def when it is missing.
func (c Config) Int(key string, def int) int {
	switch v := c[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case int64:
		return int(v)
	case json.Number:
		n, err := v.Int64()
		if err == nil {
			return int(n)
		}
	}
	return def
}

// Duration returns a duration field ("30s", "5m"), or def.
func (c Config) Duration(key string, def time.Duration) time.Duration {
	s, ok := c[key].(string)
	if !ok || s == "" {
		return def
	}
	d, err := parseDuration(s)
	if err != nil {
		return def
	}
	return d
}

// Strings returns a list field of strings.
func (c Config) Strings(key string) []string {
	switch v := c[key].(type) {
	case []string:
		return append([]string(nil), v...)
	case []any:
		out := make([]string, 0, len(v))
		for _, e := range v {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// clone copies the config one level deep; lists and objects are shared,
// which is safe because nothing mutates them in place.
func (c Config) clone() Config {
	out := make(Config, len(c))
	for k, v := range c {
		out[k] = v
	}
	return out
}

// TestResult is the answer of Type.Test.
type TestResult struct {
	OK bool `json:"ok"`
	// Summary is one sentence: what answered and what it holds ("Home
	// Assistant 2026.12.1 with 1284 entities in 31 domains"), or what failed
	// and the fix.
	Summary string `json:"summary"`
	// Version of the remote, when it says.
	Version string `json:"version,omitempty"`
	// Counts of what the source holds ("entities": 1284).
	Counts map[string]int `json:"counts,omitempty"`
	// DurationMs is filled by the core.
	DurationMs int64 `json:"durationMs"`
}

// InstanceHealth is an instance's own view of its health.
type InstanceHealth struct {
	// Degraded is set when the last run reached the source but some objects
	// failed; Detail says which.
	Degraded bool
	// Connected reports a push instance's connection; poll types leave it.
	Connected bool
	Detail    string
	// LastMessageAt is when the instance last received a message, for
	// types that listen (an MQTT broker); zero when it does not say.
	LastMessageAt time.Time
	// LastError and LastErrorAt are the last connection error of a push
	// instance that reconnects on its own, so its Run does not return.
	LastError   string
	LastErrorAt time.Time
}

// Inventory is what Discover returns.
type Inventory struct {
	Nodes []ExtNode `json:"nodes"`
	Items []ExtItem `json:"items,omitempty"`
}

// ExtItem is an item the source offers, for pickers.
type ExtItem struct {
	// Node is the ext id of the object the item belongs to, "" when it has
	// none.
	Node string `json:"node"`
	Key  string `json:"key"`
	Name string `json:"name"`
	Unit string `json:"unit,omitempty"`
	// Ext is the item's own id at the source, stable across renames where
	// the source allows it ("entity:sensor.ups_load").
	Ext string `json:"ext,omitempty"`
	// Class says what the object is at the source ("sensor", "update").
	Class string `json:"class,omitempty"`
	// State is the current value as the source reports it.
	State string `json:"state,omitempty"`
	// Selected says the instance's config brings the item in.
	Selected bool `json:"selected,omitempty"`
}
