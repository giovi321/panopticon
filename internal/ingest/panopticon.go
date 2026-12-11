package ingest

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

// The server-status-go agent contract (docs/PLAN.md A3, "server-status-go
// agent contract"; the agent's half is the "Panopticon integration" page of
// the server-status-go docs). Opt-in on the agent: an agent without it sends
// none of these topics and is read as before.
//
//	<base>/<node>/panopticon/manifest     retained  what the agent says about itself
//	<base>/<node>/panopticon/event        live      start, shutdown
//	<base>/<node>/panopticon/maintenance  retained  planned-maintenance request
//	<base>/<node>/panopticon/containers   retained  container inventory (docker.Tracker)
//	<base>/<node>/panopticon/storage      retained  disk and pool layout (disklayout.Tracker)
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
			Doc: m.Doc, Tags: m.Tags, Commands: m.Commands, Features: m.Features, Interval: time.Duration(m.Interval) * time.Second,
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
	case "containers":
		// The container inventory (server-status-go #14): preferred over the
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
