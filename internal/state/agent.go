package state

import (
	"encoding/json"
	"sort"
	"time"
)

// Agent is what a server-status agent says about itself through the
// opt-in Panopticon contract (docs/PLAN.md A3, "server-status agent
// contract"): its retained manifest, its lifecycle events, its maintenance
// request and the result of the last command sent to it. Held in memory
// only: the manifest and the maintenance request are retained on the broker
// and come back on every subscribe.
type Agent struct {
	Node     string   `json:"node"`
	Version  string   `json:"version,omitempty"`
	Hostname string   `json:"hostname,omitempty"`
	Kind     string   `json:"kind,omitempty"`
	Parent   string   `json:"parent,omitempty"`
	Address  string   `json:"address,omitempty"`
	Tags     []string `json:"tags,omitempty"`
	Doc      string   `json:"doc,omitempty"`
	Commands []string `json:"commands,omitempty"`
	// Features lists the optional agent features the manifest names, such
	// as "containers" (the panopticon/containers topic).
	Features []string `json:"features,omitempty"`
	// SmartTests is the manifest's smart_tests block, as published: the
	// schedule the agent runs its self-tests on. Empty when the agent has
	// none.
	SmartTests json.RawMessage `json:"smartTests,omitempty"`
	// IntervalSeconds is the agent's publish interval; 0 when unknown.
	IntervalSeconds int `json:"intervalSeconds,omitempty"`
	// StaleAfterSeconds is the stale time the node gets: 3 times the
	// interval, at least 60 s, or the global stale_after without a manifest.
	StaleAfterSeconds int       `json:"staleAfterSeconds"`
	Boot              time.Time `json:"boot,omitzero"`
	Started           time.Time `json:"started,omitzero"`
	ManifestAt        time.Time `json:"manifestAt,omitzero"`
	// ShutdownAt is set by a shutdown event and cleared when the agent
	// starts or reports online again. ShutdownSystem is true when the whole
	// host was going down.
	ShutdownAt     time.Time         `json:"shutdownAt,omitzero"`
	ShutdownSystem bool              `json:"shutdownSystem,omitempty"`
	Maintenance    *AgentMaintenance `json:"maintenance,omitempty"`
	LastCommand    *AgentCommand     `json:"lastCommand,omitempty"`
}

// AgentManifest is a decoded manifest.
type AgentManifest struct {
	Version, Hostname, Kind, Parent, Address, Doc string
	Tags, Commands, Features                      []string
	SmartTests                                    json.RawMessage
	Interval                                      time.Duration
	Boot, Started, At                             time.Time
}

// AgentMaintenance is a planned-maintenance request from the host.
type AgentMaintenance struct {
	On     bool      `json:"on"`
	At     time.Time `json:"at"`
	Until  time.Time `json:"until,omitzero"`
	Reason string    `json:"reason,omitempty"`
}

// AgentCommand is the result of the last command the agent answered.
type AgentCommand struct {
	Name    string    `json:"name"`
	OK      bool      `json:"ok"`
	Message string    `json:"message"`
	At      time.Time `json:"at"`
}

// MinAgentStale is the floor of a per-host stale time, so an agent with a
// very short interval does not turn stale on one slow broker round trip.
const MinAgentStale = time.Minute

// DefaultShutdownGrace is how long an offline that follows a shutdown event
// reads unknown instead of down: long enough for a host to reboot, short
// enough that a host that does not come back pages within the hour.
const DefaultShutdownGrace = 10 * time.Minute

// agentLocked returns the node's agent record, creating it. Caller holds mu.
func (s *State) agentLocked(node string) *Agent {
	if s.agents == nil {
		s.agents = map[string]*Agent{}
	}
	a, ok := s.agents[node]
	if !ok {
		a = &Agent{Node: node}
		s.agents[node] = a
	}
	return a
}

// SetShutdownGrace sets how long a planned shutdown keeps an offline node
// out of "down"; 0 switches the planned reading off. Call it before ingest.
func (s *State) SetShutdownGrace(d time.Duration) {
	s.mu.Lock()
	s.shutdownGrace = &d
	s.mu.Unlock()
}

func (s *State) shutdownGraceLocked() time.Duration {
	if s.shutdownGrace == nil {
		return DefaultShutdownGrace
	}
	return *s.shutdownGrace
}

// SetAgentManifest records a node's manifest.
func (s *State) SetAgentManifest(node string, m AgentManifest) {
	s.mu.Lock()
	a := s.agentLocked(node)
	a.Version, a.Hostname, a.Kind, a.Parent, a.Address, a.Doc = m.Version, m.Hostname, m.Kind, m.Parent, m.Address, m.Doc
	a.Tags = append([]string(nil), m.Tags...)
	a.Commands = append([]string(nil), m.Commands...)
	a.Features = append([]string(nil), m.Features...)
	a.SmartTests = append(json.RawMessage(nil), m.SmartTests...)
	a.IntervalSeconds = int(m.Interval / time.Second)
	if !m.Boot.IsZero() {
		a.Boot = m.Boot
	}
	if !m.Started.IsZero() {
		a.Started = m.Started
	}
	a.ManifestAt = m.At
	s.mu.Unlock()
	s.notify()
}

// AgentStarted records a start event: the boot time and the agent's start
// time. A pending shutdown is over.
func (s *State) AgentStarted(node, version string, boot, started time.Time) {
	s.mu.Lock()
	a := s.agentLocked(node)
	if version != "" {
		a.Version = version
	}
	if !boot.IsZero() {
		a.Boot = boot
	}
	if !started.IsZero() {
		a.Started = started
	}
	a.ShutdownAt, a.ShutdownSystem = time.Time{}, false
	s.mu.Unlock()
	s.notify()
}

// AgentShutdown records a clean stop announced by the agent.
func (s *State) AgentShutdown(node string, at time.Time, system bool) {
	s.mu.Lock()
	a := s.agentLocked(node)
	a.ShutdownAt, a.ShutdownSystem = at, system
	s.mu.Unlock()
	s.notify()
}

// AgentOnline clears a pending shutdown when the agent reports online.
func (s *State) AgentOnline(node string) {
	s.mu.Lock()
	a, ok := s.agents[node]
	changed := ok && !a.ShutdownAt.IsZero()
	if changed {
		a.ShutdownAt, a.ShutdownSystem = time.Time{}, false
	}
	s.mu.Unlock()
	if changed {
		s.notify()
	}
}

// SetAgentMaintenance records a maintenance request; nil clears it.
func (s *State) SetAgentMaintenance(node string, m *AgentMaintenance) {
	s.mu.Lock()
	a := s.agentLocked(node)
	if m != nil {
		c := *m
		m = &c
	}
	a.Maintenance = m
	s.mu.Unlock()
	s.notify()
}

// SetAgentCommand records the result of a command the agent answered.
func (s *State) SetAgentCommand(node string, c AgentCommand) {
	s.mu.Lock()
	s.agentLocked(node).LastCommand = &c
	s.mu.Unlock()
	s.notify()
}

func (a *Agent) clone() Agent {
	c := *a
	c.Tags = append([]string(nil), a.Tags...)
	c.Commands = append([]string(nil), a.Commands...)
	c.Features = append([]string(nil), a.Features...)
	c.SmartTests = append(json.RawMessage(nil), a.SmartTests...)
	if a.Maintenance != nil {
		m := *a.Maintenance
		c.Maintenance = &m
	}
	if a.LastCommand != nil {
		l := *a.LastCommand
		c.LastCommand = &l
	}
	return c
}

// Agent returns a node's agent record, false when the node has none (its
// agent predates the contract or has the integration off).
func (s *State) Agent(node string) (Agent, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	a, ok := s.agents[node]
	if !ok {
		return Agent{}, false
	}
	c := a.clone()
	c.StaleAfterSeconds = int(s.staleForLocked(node) / time.Second)
	return c, true
}

// LastBoot returns when the node last booted, as its agent reported. It is
// the "node came back" signal for the boot grace (PLAN A5): the engine
// counts the grace from here. False when no agent reported a boot time.
func (s *State) LastBoot(node string) (time.Time, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	a, ok := s.agents[node]
	if !ok || a.Boot.IsZero() {
		return time.Time{}, false
	}
	return a.Boot, true
}

// AgentMaintenanceRequests lists the maintenance requests that are on and
// not yet past their end, by node.
func (s *State) AgentMaintenanceRequests() map[string]AgentMaintenance {
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := s.now()
	out := map[string]AgentMaintenance{}
	for id, a := range s.agents {
		if m := a.Maintenance; m != nil && m.On && (m.Until.IsZero() || m.Until.After(now)) {
			out[id] = *m
		}
	}
	return out
}

// StaleAfterFor is the stale time of a node: from its agent's interval when
// a manifest gave one, otherwise the global stale_after.
func (s *State) StaleAfterFor(node string) time.Duration {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.staleForLocked(node)
}

func (s *State) staleForLocked(node string) time.Duration {
	if a, ok := s.agents[node]; ok && a.IntervalSeconds > 0 {
		d := 3 * time.Duration(a.IntervalSeconds) * time.Second
		if d < MinAgentStale {
			d = MinAgentStale
		}
		return d
	}
	return s.staleAfter
}

// plannedLocked reports whether an offline node is inside the grace of a
// shutdown its agent announced.
func (s *State) plannedLocked(n Node) bool {
	a, ok := s.agents[n.ID]
	if !ok || a.ShutdownAt.IsZero() {
		return false
	}
	return s.now().Sub(a.ShutdownAt) < s.shutdownGraceLocked()
}

// AgentNodes lists the nodes with an agent record, sorted.
func (s *State) AgentNodes() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0, len(s.agents))
	for id := range s.agents {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// MaxAttributesBytes caps an item's attribute object. server-status keeps
// its attributes under 16 KiB for Home Assistant's recorder.
const MaxAttributesBytes = 16 << 10

// SetItemAttributes stores the JSON attribute object published next to an
// item's value, for example the unit names of systemd_failed_list. An empty
// payload clears it; anything but a JSON object within MaxAttributesBytes is
// ignored, and so are attributes of an item that does not exist (the agent
// publishes the value first; the next cycle catches a retained replay that
// came in the other order; EnsureItem creates the item ahead of them).
// Attributes are current detail, held in memory and not stored.
func (s *State) SetItemAttributes(node, key, source string, raw []byte) bool {
	var attrs json.RawMessage
	if len(raw) > 0 {
		var obj map[string]json.RawMessage
		if len(raw) > MaxAttributesBytes || json.Unmarshal(raw, &obj) != nil || obj == nil {
			return false
		}
		attrs = append(json.RawMessage(nil), raw...)
	}
	s.mu.Lock()
	it, ok := s.items[ItemID(node, key)]
	if ok {
		it.Attributes = attrs
		if key == FailedListKey {
			s.noteUnitsLocked(node, attrs)
		}
	}
	s.mu.Unlock()
	if ok {
		s.notify()
	}
	return ok
}
