package integrations

import (
	"encoding/json"
	"time"
)

// Sink is the only way an instance changes Panopticon. It speaks in
// external ids; the core maps them to node ids through bindings, applies
// map fields once (the map wins), prefixes item keys with the instance's
// key prefix (ItemKeyPrefix) and sets the source to
// "integration:<instance id>".
//
// Calls are cheap and safe from any goroutine. Nothing returns an error: a
// declaration the core refuses (a bad kind, a link to an unknown node) is
// counted in the instance's health and logged once.
type Sink interface {
	// Node declares or updates an object that is a node.
	Node(n ExtNode)
	// Link declares a link between two objects, or from an object to a
	// node id.
	Link(l ExtLink)
	// Item records one value of an object.
	Item(v ExtValue)
	// Availability reports an object up or down. It reaches the node only
	// when neither the server-status agent nor a probe has reported the
	// node within its stale time (agent, then probe, then integration);
	// otherwise it is dropped.
	Availability(ext string, up bool)
	// Off reports an object that is switched off on purpose (a stopped
	// guest that does not start on boot). It follows the same precedence
	// as Availability; the node reads "off", which availability rules do
	// not treat as down.
	Off(ext string)
	// Gone says the source no longer lists the object.
	Gone(ext string, at time.Time)
	// Complete says a full snapshot of scope ended: every object of the
	// scope not declared with Node since the previous Complete of the same
	// scope is gone. A poll instance's declarations count from the start of
	// the run, so a partial run that skipped Complete leaves nothing behind. Call it only for a complete snapshot: a partial one
	// (an omitted tail, a member that timed out) must not call it.
	Complete(scope string, at time.Time)
}

// ExtNode is an external object that is a node.
type ExtNode struct {
	// Ext is the object's id at the source, unique per instance and stable
	// across renames where the source allows it.
	Ext  string `json:"ext"`
	Name string `json:"name"`
	// Kind is a node kind ("host", "vm", "device", ...). Unknown kinds are
	// left out.
	Kind string `json:"kind,omitempty"`
	// Parent is the ext id of the object this one runs on: a runs_on link
	// is drawn once.
	Parent string `json:"parent,omitempty"`
	// Via is the ext id of the object this one reaches the network through
	// (its uplink device): a network_via link is drawn once and replaced
	// when the source reports another uplink.
	Via     string   `json:"via,omitempty"`
	Address string   `json:"address,omitempty"`
	Tags    []string `json:"tags,omitempty"`
	Doc     string   `json:"doc,omitempty"`
	// NodeID, when set, is the node id the object should be (a scheme like
	// "<host>.<name>", or an id the source knows). An existing node with
	// this id is bound without a name or address match.
	NodeID string `json:"nodeId,omitempty"`
	// Scope groups objects for Complete; "" is the default scope.
	Scope string `json:"scope,omitempty"`
}

// ExtLink is a link from an object to another object or to a node.
type ExtLink struct {
	From string `json:"from"`
	// To is an ext id; ToNode a node id. One of them is set.
	To     string `json:"to,omitempty"`
	ToNode string `json:"toNode,omitempty"`
	// Type is a link type ("runs_on", "network_via", ...).
	Type string `json:"type"`
}

// ExtValue is one value of an object.
type ExtValue struct {
	// Node is the ext id of the object; NodeID a node id directly (for
	// values that belong to an existing node, such as the instance's own).
	Node   string `json:"node,omitempty"`
	NodeID string `json:"nodeId,omitempty"`
	// Key is the item key without the instance's key prefix
	// ("sensor.ups_load").
	Key  string `json:"key"`
	Name string `json:"name,omitempty"`
	Unit string `json:"unit,omitempty"`
	// Kind is "number", "bool" or "text"; empty guesses from Raw.
	Kind string `json:"kind,omitempty"`
	// Raw is the value as text; Unknown marks a value the source does not
	// know right now (Home Assistant's "unavailable").
	Raw     string `json:"raw"`
	Unknown bool   `json:"unknown,omitempty"`
	// At is when the source measured it; zero means unknown (a snapshot of
	// an old value), so the item does not look fresh.
	At         time.Time       `json:"at,omitzero"`
	Attributes json.RawMessage `json:"attributes,omitempty"`
}
