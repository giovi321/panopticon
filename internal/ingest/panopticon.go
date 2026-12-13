package ingest

import (
	"bytes"
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

// The server-status agent contract (docs/PLAN.md A3, "server-status
// agent contract"; the agent's half is the "Panopticon integration" page of
// the server-status docs). Opt-in on the agent: an agent without it sends
// none of these topics and is read as before.
//
//	<base>/<node>/panopticon/manifest     retained  what the agent says about itself
//	<base>/<node>/panopticon/event        live      start, shutdown
//	<base>/<node>/panopticon/maintenance  retained  planned-maintenance request
//	<base>/<node>/panopticon/containers   retained  container inventory (docker.Tracker)
//	<base>/<node>/panopticon/storage      retained  disk and pool layout (disklayout.Tracker)
//	<base>/<node>/panopticon/config       retained  effective config, secrets removed
//	<base>/<node>/panopticon/smart/...    result, state and event of the SMART self-tests (smart.go)
//	<base>/<node>/cmd/refresh             to agent  collect and publish now
//
// Every payload carries "v"; unknown fields are ignored and a payload with a
// higher v than ContractVersion is ignored whole.

// ContractVersion is the highest payload version Panopticon understands.
const ContractVersion = 1

// AgentMap applies a manifest to the map: it fills the node's kind, address,
// tags and doc and draws its runs_on link to the parent, never overwriting
// what was edited on the map. topo.Map implements it.
type AgentMap interface {
	ApplyManifest(node string, m state.AgentManifest) error
}

type wireManifest struct {
	V        int      `json:"v"`
	Agent    string   `json:"agent"`
	Version  string   `json:"version"`
	Node     string   `json:"node"`
	Hostname string   `json:"hostname"`
	Kind     string   `json:"kind"`
	Parent   string   `json:"parent"`
	Address  string   `json:"address"`
	Tags     []string `json:"tags"`
	Doc      string   `json:"doc"`
	Interval int      `json:"interval"`
	Boot     string   `json:"boot"`
	Started  string   `json:"started"`
	Commands []string `json:"commands"`
	Features []string `json:"features"`
	At       string   `json:"at"`
	// SmartTests is the agent's scheduled self-test config; kept as sent.
	SmartTests json.RawMessage `json:"smart_tests"`
}

// wireConfig reads the part of the config topic Panopticon needs to store
// it; the rest of the payload is kept as received.
type wireConfig struct {
	V       int    `json:"v"`
	Version string `json:"version"`
}

// MaxConfigPayload is the largest config payload kept: the real one is a few
// KiB, so 256 KiB leaves room without letting a broken publisher fill the
// database.
const MaxConfigPayload = 256 << 10

// ConfigStore keeps the configuration an agent published.
type ConfigStore interface {
	PutAgentConfig(node, version string, payload []byte, at time.Time) error
}

// ConfigSource lists the stored configurations.
type ConfigSource interface {
	AgentConfigs() ([]store.AgentConfigRow, error)
}

// LoadAgentConfigs fills the state with the stored agent configurations, so
// the Agents page has them before the agents publish again.
func LoadAgentConfigs(st *state.State, src ConfigSource) error {
	rows, err := src.AgentConfigs()
	if err != nil {
		return err
	}
	for _, r := range rows {
		st.SetAgentConfig(r.Node, r.Payload, r.ReceivedAt)
	}
	return nil
}

type wireEvent struct {
	V       int    `json:"v"`
	Event   string `json:"event"`
	At      string `json:"at"`
	Version string `json:"version"`
	Boot    string `json:"boot"`
	Started string `json:"started"`
	System  *bool  `json:"system"`
}

type wireMaintenance struct {
	V      int    `json:"v"`
	On     bool   `json:"on"`
	At     string `json:"at"`
	Until  string `json:"until"`
	Reason string `json:"reason"`
}

func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(s))
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

// decodeV decodes a contract payload and reports whether it is usable: a
// JSON object of a version Panopticon knows.
func decodeV(payload []byte, v any, version func() int) bool {
	if err := json.Unmarshal(payload, v); err != nil {
		return false
	}
	n := version()
	return n >= 1 && n <= ContractVersion
}

// maxInterval bounds a declared interval: a day between publishes is
// already far past anything the agent's systemd watchdog allows.
const maxInterval = 24 * 60 * 60

func (s *ServerStatus) handleAgent(node, topic string, payload []byte, retained bool) {
	if rest, ok := strings.CutPrefix(topic, "smart/"); ok {
		s.handleSmart(node, rest, payload, retained)
		return
	}
	switch topic {
	case "manifest":
		var m wireManifest
		if len(payload) == 0 || !decodeV(payload, &m, func() int { return m.V }) {
			return
		}
		if m.Interval < 0 || m.Interval > maxInterval {
			m.Interval = 0
		}
		am := state.AgentManifest{
			Version: m.Version, Hostname: m.Hostname, Kind: m.Kind, Parent: m.Parent, Address: m.Address,
			Doc: m.Doc, Tags: m.Tags, Commands: m.Commands, Features: m.Features, SmartTests: m.SmartTests, Interval: time.Duration(m.Interval) * time.Second,
			Boot: parseTime(m.Boot), Started: parseTime(m.Started), At: parseTime(m.At),
		}
		s.State.EnsureNode(node, "host", SourceServerStatus)
		s.State.SetAgentManifest(node, am)
		if m.Parent != "" {
			s.State.SetNodeInfo(node, "", m.Parent, SourceServerStatus)
		}
		if s.Map != nil {
			if err := s.Map.ApplyManifest(node, am); err != nil && s.Log != nil {
				s.Log.Warn("agent manifest not applied to the map", "node", node, "err", err)
			}
		}
	case "event":
		// A retained event is a misconfigured publisher replaying the past.
		var e wireEvent
		if retained || !decodeV(payload, &e, func() int { return e.V }) {
			return
		}
		at := parseTime(e.At)
		if at.IsZero() || at.After(s.Now().Add(time.Minute)) {
			at = s.Now()
		}
		switch e.Event {
		case "start":
			s.State.EnsureNode(node, "host", SourceServerStatus)
			s.State.AgentStarted(node, e.Version, parseTime(e.Boot), parseTime(e.Started))
		case "shutdown":
			s.State.EnsureNode(node, "host", SourceServerStatus)
			s.State.AgentShutdown(node, at, e.System != nil && *e.System)
		}
	case "config":
		// The agent's effective config, secrets removed by the agent. Kept
		// as received except for URL credentials; an empty payload clears
		// nothing.
		var c wireConfig
		if len(payload) == 0 || !decodeV(payload, &c, func() int { return c.V }) {
			return
		}
		if len(payload) > MaxConfigPayload {
			if s.Log != nil {
				s.Log.Warn("agent config dropped: too large", "node", node, "bytes", len(payload), "limit", MaxConfigPayload)
			}
			return
		}
		// The agent strips its secrets; a URL that still carries user
		// information or a query is cleaned here before it is stored.
		payload = stripConfigURLs(payload)
		// A retained copy comes back on every reconnect and refresh: an
		// identical payload changes nothing, receivedAt included.
		if old, ok := s.State.AgentConfigOf(node); ok && bytes.Equal(old.Payload, payload) {
			return
		}
		at := s.Now()
		s.State.EnsureNode(node, "host", SourceServerStatus)
		s.State.SetAgentConfig(node, payload, at)
		if s.Configs != nil {
			if err := s.Configs.PutAgentConfig(node, c.Version, payload, at); err != nil && s.Log != nil {
				s.Log.Warn("agent config not stored", "node", node, "err", err)
			}
		}
	case "containers":
		// The container inventory (server-status #14): preferred over the
		// docker_containers attributes for the host while it arrives.
		if s.Docker != nil {
			s.State.EnsureNode(node, "host", SourceServerStatus)
			s.Docker.Topic(node, payload, retained)
		}
	case "storage":
		// The disk and pool layout; the tracker keeps it and derives items.
		s.State.EnsureNode(node, "host", SourceServerStatus)
		if s.Storage != nil {
			s.Storage.Topic(node, payload, retained)
		}
	case "maintenance":
		if len(payload) == 0 {
			s.State.SetAgentMaintenance(node, nil)
			return
		}
		var m wireMaintenance
		if !decodeV(payload, &m, func() int { return m.V }) {
			return
		}
		s.State.EnsureNode(node, "host", SourceServerStatus)
		s.State.SetAgentMaintenance(node, &state.AgentMaintenance{
			On: m.On, At: parseTime(m.At), Until: parseTime(m.Until), Reason: truncate(m.Reason, 200),
		})
	}
}

func (s *ServerStatus) handleResult(node, name string, payload []byte) {
	var r struct {
		OK      bool   `json:"ok"`
		Message string `json:"message"`
	}
	if json.Unmarshal(payload, &r) != nil {
		return
	}
	if _, ok := s.State.Node(node); !ok {
		return
	}
	s.State.SetAgentCommand(node, state.AgentCommand{Name: name, OK: r.OK, Message: truncate(r.Message, 500), At: s.Now()})
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// CommandTopic is where a command for a node's agent is published, with
// payload "1", not retained.
func (s *ServerStatus) CommandTopic(node, name string) string {
	return s.Base + "/" + node + "/cmd/" + name
}

// stripConfigURLs removes user information and the query from every string of
// the payload that is a URL, so a sink address such as
// mqtt://user:pw@broker.example.net:1883?token=x is stored as
// mqtt://broker.example.net:1883. A payload with nothing to strip is returned
// as received.
func stripConfigURLs(payload []byte) []byte {
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return payload
	}
	changed := false
	v = stripURLValues(v, &changed)
	if !changed {
		return payload
	}
	out, err := json.Marshal(v)
	if err != nil {
		return payload
	}
	return out
}

func stripURLValues(v any, changed *bool) any {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			x[k] = stripURLValues(val, changed)
		}
	case []any:
		for i := range x {
			x[i] = stripURLValues(x[i], changed)
		}
	case string:
		if !strings.Contains(x, "://") {
			return x
		}
		u, err := url.Parse(x)
		if err != nil || u.Host == "" || (u.User == nil && u.RawQuery == "" && !u.ForceQuery) {
			return x
		}
		u.User, u.RawQuery, u.ForceQuery = nil, "", false
		*changed = true
		return u.String()
	}
	return v
}
