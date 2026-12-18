// Package state holds the current value of every item and the nodes they
// belong to. It is the runtime source of truth; the store persists it.
package state

import (
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Kind string

const (
	KindNumber Kind = "number"
	KindBool   Kind = "bool"
	KindText   Kind = "text"
)

// Node origins. A reported node was created by a source (MQTT, webhook); a
// manual node was created on the map or by the import. A manual node that a
// source later reports becomes reported.
const (
	OriginReported = "reported"
	OriginManual   = "manual"
)

// SourceProbe is the source of Panopticon's own probes. A probe observing a
// map node does not turn it into a reported node.
const SourceProbe = "probe"

// Node is anything on the map. Sources create nodes as they report them; the
// map adds manual nodes and the map fields (doc, tags, address, position).
type Node struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Kind           string    `json:"kind"`
	Parent         string    `json:"parent,omitempty"`
	Source         string    `json:"source"`
	Availability   string    `json:"availability,omitempty"`
	AvailabilityAt time.Time `json:"availabilityAt,omitzero"`
	LastSeen       time.Time `json:"lastSeen,omitzero"`
	// GoneSince is when a container or stack left its host's complete list.
	// A gone node reads unknown and is forgotten after the forget time.
	GoneSince time.Time `json:"goneSince,omitzero"`

	Origin  string   `json:"origin"`
	Doc     string   `json:"doc,omitempty"`
	Tags    []string `json:"tags,omitempty"`
	Address string   `json:"address,omitempty"`
	X       *float64 `json:"x,omitempty"`
	Y       *float64 `json:"y,omitempty"`
}

// clone copies the node so callers cannot reach the stored slices and pointers.
func (n Node) clone() Node {
	if n.Tags != nil {
		n.Tags = append([]string(nil), n.Tags...)
	}
	if n.X != nil {
		x := *n.X
		n.X = &x
	}
	if n.Y != nil {
		y := *n.Y
		n.Y = &y
	}
	return n
}

// Item is one measured value of a node, for example orion / fs_usage/root.
type Item struct {
	ID     string    `json:"id"`
	Node   string    `json:"node"`
	Key    string    `json:"key"`
	Name   string    `json:"name"`
	Unit   string    `json:"unit,omitempty"`
	Kind   Kind      `json:"kind"`
	Source string    `json:"source"`
	Value  string    `json:"value"`
	Num    *float64  `json:"num,omitempty"`
	Seen   time.Time `json:"seen,omitzero"`

	// Attributes is the JSON object a source publishes next to the value
	// (server-status's attributes topics). In memory only, not stored.
	Attributes json.RawMessage `json:"attributes,omitempty"`
	// Class marks what the value means beyond its number. ClassDeliveryFailure
	// (set by the webhook sender) makes a raise on the item wait out the boot
	// grace of its node and the nodes it depends on.
	Class string `json:"class,omitempty"`
	// Nodes are the nodes an alert names, when it names more than its own
	// node (mixed alerts). Empty for ordinary items.
	Nodes []string `json:"nodes,omitempty"`
}

// ClassDeliveryFailure marks an item that reports a failed delivery (HTTP
// 000, 502, 503 or 504): its raises are held during a boot grace.
const ClassDeliveryFailure = "delivery_failure"

// Observation is one incoming value. A zero At means the time is unknown, as
// for a retained MQTT message: the value is kept but Seen does not move, so a
// dead host's last retained value does not look fresh.
type Observation struct {
	Node   string
	Key    string
	Source string
	Raw    string
	Kind   Kind // optional hint
	At     time.Time
}

type Meta struct {
	Name string
	Unit string
	Kind Kind
}

// Host is the Status screen's row for a node of kind host.
type Host struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	State    string    `json:"state"` // up, down, stale, unknown
	Parent   string    `json:"parent,omitempty"`
	CPU      *float64  `json:"cpu"`
	Mem      *float64  `json:"mem"`
	Disk     *float64  `json:"disk"`
	TempC    *float64  `json:"tempC"`
	Items    int       `json:"items"`
	LastSeen time.Time `json:"lastSeen,omitzero"`
	// Containers sums the host's Docker aggregate items; nil on a host
	// without Docker.
	Containers *ContainerCounts `json:"containers,omitempty"`
}

// ContainerCounts is the Containers column of the fleet table, from the
// docker/* items server-status publishes on the host.
type ContainerCounts struct {
	Total      int `json:"total"`
	Running    int `json:"running"`
	Unhealthy  int `json:"unhealthy"`
	Restarting int `json:"restarting"`
	Updates    int `json:"updates"`
}

type State struct {
	mu         sync.RWMutex
	now        func() time.Time
	staleAfter time.Duration
	nodes      map[string]*Node
	items      map[string]*Item
	dirtyNodes map[string]bool
	dirtyItems map[string]bool
	// goneItems are ids of items removed by ForgetItem, for the store to delete.
	goneItems  []string
	lastIngest time.Time
	// lastBySource is the time of the last value per ingest path (IngestPath).
	lastBySource map[string]time.Time
	subs         map[chan struct{}]struct{}
	// notifyHook, set only by tests (SetNotifyHookForTest), runs in the
	// changing goroutine after each change, so a test sees the state as a
	// subscriber woken by that change would, without coalescing.
	notifyHook func()
	// agents holds what server-status agents report through the opt-in
	// Panopticon contract (agent.go); shutdownGrace nil means the default.
	agents map[string]*Agent
	// agentConfigs holds the configuration each agent published.
	agentConfigs map[string]AgentConfig
	// smartRuns holds each agent's SMART runner view (smart.go).
	smartRuns     map[string]RunView
	shutdownGrace *time.Duration
	// rankSeen is when the agent and the probes last reported per node, for
	// the availability precedence (precedence.go). In memory only.
	rankSeen map[string][RankIntegration]time.Time
	// follows are the source entities bound map nodes read their state
	// from (follow.go), by node.
	follows map[string][]Follow
	// unitsSeen holds, per node, the systemd units the agent has listed as
	// failed at least once since the start (follow.go). The agent reports no
	// healthy unit, so a unit is known to the agent only once it has failed.
	// In memory only.
	unitsSeen map[string]map[string]bool
}

func New(now func() time.Time, staleAfter time.Duration) *State {
	return &State{
		now:        now,
		staleAfter: staleAfter,
		nodes:      map[string]*Node{},
		items:      map[string]*Item{},
		dirtyNodes: map[string]bool{},
		dirtyItems: map[string]bool{},
		subs:       map[chan struct{}]struct{}{},
	}
}

// ItemID joins node and key into the item's id.
func ItemID(node, key string) string { return node + "/" + key }

// ParseValue reads a raw payload. A bool hint accepts ON/OFF and true/false;
// a text hint keeps the string; otherwise numbers are numbers, ON/OFF is a
// bool and anything else is text. Bools carry Num 1 or 0 so rules can compare.
func ParseValue(raw string, hint Kind) (string, *float64, Kind) {
	t := strings.TrimSpace(raw)
	asBool := func() (*float64, bool) {
		switch strings.ToLower(t) {
		case "on", "true":
			v := 1.0
			return &v, true
		case "off", "false":
			v := 0.0
			return &v, true
		}
		return nil, false
	}
	switch hint {
	case KindText:
		return raw, nil, KindText
	case KindBool:
		n, _ := asBool()
		return t, n, KindBool
	}
	if f, err := strconv.ParseFloat(t, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
		return t, &f, KindNumber
	}
	if hint == KindNumber {
		return t, nil, KindNumber
	}
	if n, ok := asBool(); ok {
		return t, n, KindBool
	}
	return raw, nil, KindText
}

// Load fills the state from the store at start. Nothing loaded is dirty.
func (s *State) Load(nodes []Node, items []Item) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range nodes {
		n := nodes[i].clone()
		if n.Origin == "" {
			n.Origin = OriginReported
		}
		s.nodes[n.ID] = &n
	}
	for i := range items {
		it := items[i]
		s.items[it.ID] = &it
	}
}

// node returns the node a source reports, creating it if needed. A manual
// node that a source reports becomes a reported node of that source.
func (s *State) node(id, source string) *Node {
	n, ok := s.nodes[id]
	if !ok {
		n = &Node{ID: id, Name: id, Source: source, Origin: OriginReported}
		s.nodes[id] = n
		s.dirtyNodes[id] = true
	} else if n.Origin == OriginManual && source != SourceProbe {
		n.Origin, n.Source = OriginReported, source
		s.dirtyNodes[id] = true
	}
	return n
}

// Node returns one node.
func (s *State) Node(id string) (Node, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n, ok := s.nodes[id]
	if !ok {
		return Node{}, false
	}
	return n.clone(), true
}

// PutNode creates a node from the map or replaces its map fields (name, kind,
// origin, doc, tags, address, position). What sources report (source,
// availability, last seen, parent) is kept from the stored node.
func (s *State) PutNode(n Node) {
	n = n.clone()
	s.mu.Lock()
	if cur, ok := s.nodes[n.ID]; ok {
		n.Source, n.Parent = cur.Source, cur.Parent
		n.Availability, n.AvailabilityAt, n.LastSeen = cur.Availability, cur.AvailabilityAt, cur.LastSeen
		n.GoneSince = cur.GoneSince
	}
	if n.Origin == "" {
		n.Origin = OriginManual
	}
	s.nodes[n.ID] = &n
	s.dirtyNodes[n.ID] = true
	s.mu.Unlock()
	s.notify()
}

// EnsureNode creates the node if it is new and sets its kind if it has none.
func (s *State) EnsureNode(id, kind, source string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.node(id, source)
	if n.Kind == "" && kind != "" {
		n.Kind = kind
		s.dirtyNodes[id] = true
	}
}

// SetNodeInfo records a display name and a parent reported by a source.
func (s *State) SetNodeInfo(id, name, parent, source string) {
	s.mu.Lock()
	n := s.node(id, source)
	changed := false
	if name != "" && n.Name != name {
		n.Name, changed = name, true
	}
	if parent != "" && n.Parent != parent {
		n.Parent, changed = parent, true
	}
	if changed {
		s.dirtyNodes[id] = true
	}
	s.mu.Unlock()
	if changed {
		s.notify()
	}
}

// Availability values. AvailStopped marks a container or stack that is not
// running and is not expected to: it reads unknown, never down. AvailOff
// marks a virtual machine or container that is switched off on purpose (a
// stopped Proxmox guest that does not start on boot): it reads "off", never
// down, and no availability rule raises on it.
const (
	AvailOnline  = "online"
	AvailOffline = "offline"
	AvailStopped = "stopped"
	AvailOff     = "off"
)

// SetAvailability records an online or offline message for the node.
func (s *State) SetAvailability(id, source string, online bool) {
	v := AvailOffline
	if online {
		v = AvailOnline
	}
	s.SetAvailabilityValue(id, source, v)
}

// SetAvailabilityValue records online, offline or stopped for the node.
func (s *State) SetAvailabilityValue(id, source, v string) {
	s.mu.Lock()
	n := s.node(id, source)
	s.touchLocked(source)
	s.rankSeenLocked(id, source)
	changed := n.Availability != v
	if changed {
		n.Availability = v
		n.AvailabilityAt = s.now()
		s.dirtyNodes[id] = true
	}
	s.mu.Unlock()
	if changed {
		s.notify()
	}
}

// SetGone marks the node gone since t, or present again with a zero t. It
// reports whether anything changed.
func (s *State) SetGone(id string, t time.Time) bool {
	s.mu.Lock()
	n, ok := s.nodes[id]
	changed := ok && !n.GoneSince.Equal(t)
	if changed {
		n.GoneSince = t
		s.dirtyNodes[id] = true
	}
	s.mu.Unlock()
	if changed {
		s.notify()
	}
	return changed
}

// Heartbeat moves the node's last seen time forward, never back.
func (s *State) Heartbeat(id string, at time.Time) {
	s.mu.Lock()
	n, ok := s.nodes[id]
	moved := ok && at.After(n.LastSeen) && !at.After(s.now().Add(time.Minute))
	if moved {
		n.LastSeen = at
		s.dirtyNodes[id] = true
	}
	s.mu.Unlock()
	if moved {
		s.notify()
	}
}

// Forget removes a node and its items, and reports whether the node existed.
// Anything still dirty for them is dropped.
func (s *State) Forget(id string) bool {
	s.mu.Lock()
	_, ok := s.nodes[id]
	delete(s.nodes, id)
	delete(s.dirtyNodes, id)
	delete(s.agents, id)
	delete(s.agentConfigs, id)
	delete(s.smartRuns, id)
	delete(s.rankSeen, id)
	for iid, it := range s.items {
		if it.Node == id {
			delete(s.items, iid)
			delete(s.dirtyItems, iid)
		}
	}
	s.mu.Unlock()
	if ok {
		s.notify()
	}
	return ok
}

// ForgetItem removes one item and reports whether it existed. The store
// deletes it on the next flush (see TakeGone).
func (s *State) ForgetItem(node, key string) bool {
	id := ItemID(node, key)
	s.mu.Lock()
	_, ok := s.items[id]
	if ok {
		delete(s.items, id)
		delete(s.dirtyItems, id)
		s.goneItems = append(s.goneItems, id)
	}
	s.mu.Unlock()
	if ok {
		s.notify()
	}
	return ok
}

// TakeGone returns the ids of the items removed since the last call.
func (s *State) TakeGone() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.goneItems
	s.goneItems = nil
	return g
}

// Observe stores a value.
func (s *State) Observe(o Observation) {
	s.mu.Lock()
	n := s.node(o.Node, o.Source)
	id := ItemID(o.Node, o.Key)
	it, ok := s.items[id]
	if !ok {
		it = &Item{ID: id, Node: o.Node, Key: o.Key, Name: o.Key, Source: o.Source}
		s.items[id] = it
	}
	hint := o.Kind
	if hint == "" {
		hint = it.Kind
	}
	it.Value, it.Num, it.Kind = ParseValue(o.Raw, hint)
	it.Source = o.Source
	if !o.At.IsZero() {
		it.Seen = o.At
		if o.At.After(n.LastSeen) {
			n.LastSeen = o.At
			s.dirtyNodes[n.ID] = true
		}
	}
	s.dirtyItems[id] = true
	s.touchLocked(o.Source)
	if !o.At.IsZero() {
		s.rankSeenLocked(o.Node, o.Source)
	}
	s.mu.Unlock()
	s.notify()
}

// SetItemMeta records name, unit and kind, creating the item if needed.
func (s *State) SetItemMeta(node, key, source string, m Meta) {
	s.mu.Lock()
	s.node(node, source)
	id := ItemID(node, key)
	it, ok := s.items[id]
	if !ok {
		it = &Item{ID: id, Node: node, Key: key, Name: key, Source: source}
		s.items[id] = it
	}
	if m.Name != "" {
		it.Name = m.Name
	}
	it.Unit = m.Unit
	if m.Kind != "" && m.Kind != it.Kind {
		it.Kind = m.Kind
		if it.Value != "" {
			it.Value, it.Num, it.Kind = ParseValue(it.Value, m.Kind)
		}
	}
	s.dirtyItems[id] = true
	s.mu.Unlock()
}

// EnsureItem creates the item when it does not exist, without touching the
// name, unit or kind of an item that does. A source calls it before
// SetItemAttributes so the attributes land ahead of the first value.
func (s *State) EnsureItem(node, key, source string) {
	s.mu.Lock()
	id := ItemID(node, key)
	if _, ok := s.items[id]; !ok {
		s.node(node, source)
		s.items[id] = &Item{ID: id, Node: node, Key: key, Name: key, Source: source}
		s.dirtyItems[id] = true
	}
	s.mu.Unlock()
}

// SetItemMarks sets the class and the named nodes of an item, creating it
// if needed. Each webhook entry sets both, so a later entry without them
// clears them.
func (s *State) SetItemMarks(node, key, source, class string, nodes []string) {
	s.mu.Lock()
	s.node(node, source)
	id := ItemID(node, key)
	it, ok := s.items[id]
	if !ok {
		it = &Item{ID: id, Node: node, Key: key, Name: key, Source: source}
		s.items[id] = it
	}
	if len(nodes) == 0 {
		nodes = nil
	} else {
		nodes = append([]string(nil), nodes...)
	}
	if it.Class != class || !sameStrings(it.Nodes, nodes) {
		it.Class, it.Nodes = class, nodes
		s.dirtyItems[id] = true
	}
	s.mu.Unlock()
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// IngestPath names the path a source reports through: "mqtt" for
// server-status, "webhook" for any webhook sender, "probe" for the own
// probes, "integration" for any integration instance. Sender names and
// host names stay out of it.
func IngestPath(source string) string {
	switch {
	case source == SourceProbe:
		return "probe"
	case source == "server-status", source == "docker":
		return "mqtt"
	case strings.HasPrefix(source, "webhook:"):
		return "webhook"
	case strings.HasPrefix(source, SourceIntegrationPrefix):
		return "integration"
	}
	return "other"
}

func (s *State) touchLocked(source string) {
	now := s.now()
	s.lastIngest = now
	if s.lastBySource == nil {
		s.lastBySource = map[string]time.Time{}
	}
	s.lastBySource[IngestPath(source)] = now
}

// LastIngestByPath is the time of the last value per ingest path; a path
// that never reported is missing.
func (s *State) LastIngestByPath() map[string]time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]time.Time, len(s.lastBySource))
	for k, v := range s.lastBySource {
		out[k] = v
	}
	return out
}

func (s *State) LastIngest() time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastIngest
}

func (s *State) Nodes() []Node {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Node, 0, len(s.nodes))
	for _, n := range s.nodes {
		out = append(out, n.clone())
	}
	sort.Slice(out, func(i, j int) bool { return less(out[i].Name, out[j].Name) })
	return out
}

// Items lists the items of one node, or all items when node is empty.
func (s *State) Items(node string) []Item {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []Item{}
	for _, it := range s.items {
		if node == "" || it.Node == node {
			c := *it
			if c.Nodes != nil {
				c.Nodes = append([]string(nil), c.Nodes...)
			}
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// NodeState is unknown for a gone node and for a stopped container or
// stack, off for a guest that is switched off on purpose, down when the source said offline, stale when nothing arrived
// within the stale time, unknown before the first timed value, otherwise up.
// The stale time is the node's own when its agent sent a manifest
// (StaleAfterFor). An offline that follows a shutdown its agent announced
// reads unknown for the shutdown grace, so a planned reboot is no outage.
// A map node bound to source entities reads them too (follow.go).
func (s *State) NodeState(n Node) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.stateOfLocked(n)
}

func (s *State) nodeStateLocked(n Node) string {
	switch {
	case !n.GoneSince.IsZero(), n.Availability == AvailStopped:
		return "unknown"
	case n.Availability == AvailOff:
		return "off"
	case n.Availability == "offline" && s.plannedLocked(n):
		return "unknown"
	case n.Availability == "offline":
		return "down"
	case n.LastSeen.IsZero():
		return "unknown"
	case s.now().Sub(n.LastSeen) > s.staleForLocked(n.ID) && n.Source == "docker":
		// A container or stack whose host stopped sending is unknown, not
		// stale: the host's own state carries the fault, once.
		return "unknown"
	case s.now().Sub(n.LastSeen) > s.staleForLocked(n.ID):
		return "stale"
	}
	return "up"
}

// Hosts lists the nodes of kind host that a source reports or that have
// items from a source other than the probes, with a summary of their items.
func (s *State) Hosts() []Host {
	s.mu.RLock()
	defer s.mu.RUnlock()
	byNode := map[string][]*Item{}
	for _, it := range s.items {
		byNode[it.Node] = append(byNode[it.Node], it)
	}
	out := []Host{}
	for _, n := range s.nodes {
		// A host that no source reports and that has no items of its own (an
		// imported or hand-made node) stays on the map but not in the fleet
		// table, where it could only ever read "unknown". Items of
		// Panopticon's own probes do not count: they exist on every map node
		// with an address.
		if n.Kind != "host" || (n.Origin != OriginReported && !hasOwnItems(byNode[n.ID])) {
			continue
		}
		h := Host{ID: n.ID, Name: n.Name, Parent: n.Parent, LastSeen: n.LastSeen, State: s.stateOfLocked(*n)}
		for _, it := range byNode[n.ID] {
			h.Items++
			if it.Num == nil {
				continue
			}
			switch {
			case it.Key == "cpu_usage":
				h.CPU = round(it.Num)
			case it.Key == "memory_used":
				h.Mem = round(it.Num)
			case strings.HasPrefix(it.Key, "fs_usage/"):
				h.Disk = maxOf(h.Disk, it.Num)
			case strings.HasPrefix(it.Key, "temperature/"):
				h.TempC = maxOf(h.TempC, it.Num)
			case strings.HasPrefix(it.Key, "docker/docker_"):
				if h.Containers == nil {
					h.Containers = &ContainerCounts{}
				}
				v := int(*it.Num)
				switch it.Key {
				case "docker/docker_containers":
					h.Containers.Total = v
				case "docker/docker_running":
					h.Containers.Running = v
				case "docker/docker_unhealthy":
					h.Containers.Unhealthy = v
				case "docker/docker_restarting":
					h.Containers.Restarting = v
				case "docker/docker_updates_available":
					h.Containers.Updates = v
				}
			}
		}
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool { return less(out[i].Name, out[j].Name) })
	return out
}

// hasOwnItems reports whether any item comes from a source other than the
// probes.
func hasOwnItems(items []*Item) bool {
	for _, it := range items {
		if it.Source != SourceProbe {
			return true
		}
	}
	return false
}

// TakeDirty returns what changed since the last call, for the store to save.
func (s *State) TakeDirty() ([]Node, []Item) {
	s.mu.Lock()
	defer s.mu.Unlock()
	nodes := make([]Node, 0, len(s.dirtyNodes))
	for id := range s.dirtyNodes {
		nodes = append(nodes, s.nodes[id].clone())
	}
	items := make([]Item, 0, len(s.dirtyItems))
	for id := range s.dirtyItems {
		items = append(items, *s.items[id])
	}
	s.dirtyNodes = map[string]bool{}
	s.dirtyItems = map[string]bool{}
	return nodes, items
}

// Subscribe returns a channel that receives a signal after changes. Signals
// coalesce: a slow reader sees one signal for many changes.
func (s *State) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	s.mu.Lock()
	s.subs[ch] = struct{}{}
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		delete(s.subs, ch)
		s.mu.Unlock()
	}
}

// SetNotifyHookForTest makes every change call f synchronously, after the
// change is applied and outside the lock. For tests only; nil removes it.
func (s *State) SetNotifyHookForTest(f func()) {
	s.mu.Lock()
	s.notifyHook = f
	s.mu.Unlock()
}

func (s *State) notify() {
	s.mu.RLock()
	hook := s.notifyHook
	for ch := range s.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	s.mu.RUnlock()
	if hook != nil {
		hook()
	}
}

func less(a, b string) bool { return strings.ToLower(a) < strings.ToLower(b) }

func round(v *float64) *float64 {
	r := math.Round(*v*10) / 10
	return &r
}

func maxOf(cur, v *float64) *float64 {
	if cur == nil || *v > *cur {
		return round(v)
	}
	return cur
}
