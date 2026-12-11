package docker

import (
	"log/slog"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

// Source is the source of container and stack nodes and their items.
const Source = "docker"

// Node kinds.
const (
	KindContainer = "container"
	KindStack     = "stack"
)

// Link types drawn here (topo.MemberOf, topo.RunsOn).
const (
	linkMemberOf = "member_of"
	linkRunsOn   = "runs_on"
)

// Defaults.
const (
	// DefaultForgetAfter is how long a gone container or stack stays before
	// it is forgotten (DECISIONS 2026-12-08).
	DefaultForgetAfter = 7 * 24 * time.Hour
	// DefaultTopicFresh is how long a host's panopticon/containers topic is
	// preferred over its attributes list after it last arrived.
	DefaultTopicFresh = 30 * time.Minute
	// RestartWindow and RestartBurst: a restart count that grows by
	// RestartBurst or more within RestartWindow reads as restarting, which a
	// poll of the state alone can miss in a crash loop.
	RestartWindow = 10 * time.Minute
	RestartBurst  = 3
	// TopicWarnEvery is the least time between two warnings about a host's
	// unreadable panopticon/containers payload.
	TopicWarnEvery = 10 * time.Minute
)

// Links is what the tracker needs from the map. topo.Map implements it.
type Links interface {
	// DockerParent draws the node's one structural link and removes its
	// other Docker links.
	DockerParent(from, typ, to string) (bool, error)
	// HasManualLink reports whether a hand-made link names the node.
	HasManualLink(id string) bool
	// HasBindings reports whether the node holds a binding; such a node is
	// never forgotten.
	HasBindings(node, exceptInstance string) (bool, error)
}

// Tracker applies each host's container list to the state and the map.
type Tracker struct {
	State *state.State
	// Map draws the links; nil leaves the map alone.
	Map Links
	// Forget removes a node for good: its issues close, its items, links
	// and import keys go. Nil never forgets.
	Forget func(id string) error
	Now    func() time.Time
	// ForgetAfter is the forget time; 0 means DefaultForgetAfter and a
	// negative value never forgets.
	ForgetAfter time.Duration
	// TopicFresh: 0 means DefaultTopicFresh.
	TopicFresh time.Duration
	Log        *slog.Logger

	mu       sync.Mutex
	topicAt  map[string]time.Time      // host -> last panopticon/containers
	warnedAt map[string]time.Time      // host -> last unreadable-topic warning
	restarts map[string][]restartPoint // container node -> restart counts
	lastID   map[string]string         // container node -> container id
	meta     map[string]bool           // item ids whose name was set
	// suggestions: manual nodes that look like a container or stack, by
	// "<node>><entity>". In memory: they are found again on the next list.
	suggestions map[string]Suggestion
}

type restartPoint struct {
	at    time.Time
	count int
}

func (t *Tracker) init() {
	if t.topicAt == nil {
		t.topicAt = map[string]time.Time{}
		t.warnedAt = map[string]time.Time{}
		t.restarts = map[string][]restartPoint{}
		t.lastID = map[string]string{}
		t.meta = map[string]bool{}
		t.suggestions = map[string]Suggestion{}
	}
}

func (t *Tracker) forgetAfter() time.Duration {
	if t.ForgetAfter == 0 {
		return DefaultForgetAfter
	}
	return t.ForgetAfter
}

func (t *Tracker) topicFresh() time.Duration {
	if t.TopicFresh <= 0 {
		return DefaultTopicFresh
	}
	return t.TopicFresh
}

// Attributes takes the attributes of a host's docker/docker_containers item
// (K0). It is ignored while the host sends the panopticon/containers topic.
func (t *Tracker) Attributes(host string, payload []byte, retained bool) {
	l, err := ParseAttributes(payload)
	if err != nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.init()
	if at, ok := t.topicAt[host]; ok && t.Now().Sub(at) < t.topicFresh() {
		return
	}
	t.apply(host, l, retained)
}

// Topic takes a host's panopticon/containers payload (K1). An empty payload
// (the retained topic cleared) is ignored; one Panopticon cannot read is
// ignored with a warning, at most one per host every TopicWarnEvery.
func (t *Tracker) Topic(host string, payload []byte, retained bool) {
	if len(payload) == 0 {
		return
	}
	l, err := ParseTopic(payload)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.init()
	now := t.Now()
	if err != nil {
		// Rate-limited per host: the agent republishes the same payload.
		if last, ok := t.warnedAt[host]; (!ok || now.Sub(last) >= TopicWarnEvery) && t.Log != nil {
			t.warnedAt[host] = now
			t.Log.Warn("docker: panopticon/containers payload not read", "host", host, "retained", retained,
				"bytes", len(payload), "err", err)
		}
		return
	}
	if _, seen := t.topicAt[host]; !seen && t.Log != nil {
		t.Log.Info("docker: panopticon/containers topic in use", "host", host, "containers", len(l.Containers),
			"complete", l.Complete, "retained", retained)
	}
	t.topicAt[host] = now
	t.apply(host, l, retained)
}

type stackSum struct {
	project                          string
	members, running, unhealthy      int
	troubled, expected, expectedDown int
	known                            bool
}

// apply writes one host's list. A retained message replayed by the broker
// keeps its values without a time, like every retained value, and never
// marks anything gone; neither does an incomplete list or a list from a
// host that is not up.
func (t *Tracker) apply(host string, l List, retained bool) {
	now := t.Now()
	var at time.Time
	if !retained {
		at = now
	}
	st := t.State
	st.EnsureNode(host, "host", "server-status")

	names := make([]string, 0, len(l.Containers))
	for _, c := range l.Containers {
		names = append(names, c.Name)
	}
	ids := containerIDs(host, names)
	idx := manualIndex(st)
	present := map[string]bool{}
	stacks := map[string]*stackSum{}

	for _, c := range l.Containers {
		id := ids[c.Name]
		present[id] = true
		st.EnsureNode(id, KindContainer, Source)
		st.SetNodeInfo(id, c.Name, host, Source)
		st.SetGone(id, time.Time{})
		t.containerItems(id, c, at, now)
		t.suggest(idx, id, c.Name, c.Service)

		want, known := c.expected()
		switch {
		case c.running() || c.State == "restarting" || c.State == "paused":
			st.SetAvailabilityValue(id, Source, state.AvailOnline)
		case known && want:
			st.SetAvailabilityValue(id, Source, state.AvailOffline)
		default:
			st.SetAvailabilityValue(id, Source, state.AvailStopped)
		}

		if c.Project == "" {
			t.link(id, linkRunsOn, host)
			continue
		}
		sid := StackID(host, c.Project)
		s := stacks[sid]
		if s == nil {
			s = &stackSum{project: c.Project}
			stacks[sid] = s
		}
		s.members++
		if c.running() {
			s.running++
		}
		if c.Health == "unhealthy" {
			s.unhealthy++
		}
		if c.Health == "unhealthy" || c.State == "restarting" || c.State == "dead" {
			s.troubled++
		}
		if known {
			s.known = true
			if want {
				s.expected++
				if !c.running() && c.State != "restarting" && c.State != "paused" {
					s.expectedDown++
				}
			}
		}
		// The stack node first, so the member_of link has both ends.
		st.EnsureNode(sid, KindStack, Source)
		st.SetNodeInfo(sid, c.Project, host, Source)
		t.link(id, linkMemberOf, sid)
	}

	sids := make([]string, 0, len(stacks))
	for sid := range stacks {
		sids = append(sids, sid)
	}
	sort.Strings(sids)
	for _, sid := range sids {
		s := stacks[sid]
		present[sid] = true
		st.SetGone(sid, time.Time{})
		t.suggest(idx, sid, s.project)
		t.stackItems(sid, s, at)
		t.link(sid, linkRunsOn, host)
	}

	if !l.Complete || retained || st.NodeState(mustNode(st, host)) != "up" {
		return
	}
	for _, n := range st.Nodes() {
		if n.Source != Source || n.Parent != host || present[n.ID] || !n.GoneSince.IsZero() {
			continue
		}
		if n.Kind != KindContainer && n.Kind != KindStack {
			continue
		}
		st.SetGone(n.ID, now)
		delete(t.restarts, n.ID)
	}
}

func mustNode(st *state.State, id string) state.Node {
	n, _ := st.Node(id)
	return n
}

func (t *Tracker) link(from, typ, to string) {
	if t.Map == nil {
		return
	}
	if _, err := t.Map.DockerParent(from, typ, to); err != nil && t.Log != nil {
		t.Log.Warn("docker link not drawn", "from", from, "type", typ, "to", to, "err", err)
	}
}

func boolRaw(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// item observes one value and names the item the first time.
func (t *Tracker) item(node, key, name, raw string, kind state.Kind, at time.Time) {
	t.State.Observe(state.Observation{Node: node, Key: key, Source: Source, Raw: raw, Kind: kind, At: at})
	id := state.ItemID(node, key)
	if !t.meta[id] {
		t.meta[id] = true
		t.State.SetItemMeta(node, key, Source, state.Meta{Name: name, Kind: kind})
	}
}

// Item keys of a container node.
const (
	KeyState         = "container/state"
	KeyRunning       = "container/running"
	KeyHealthy       = "container/healthy"
	KeyRestarting    = "container/restarting"
	KeyUpdate        = "container/update_available"
	KeyImage         = "container/image"
	KeyDown          = "container/down"
	KeyRestartCount  = "container/restart_count"
	KeyExitCode      = "container/exit_code"
	KeyRestartPolicy = "container/restart_policy"
	KeyID            = "container/id"
	KeyStarted       = "container/started"
	KeyProject       = "container/project"
	KeyService       = "container/service"
	KeyWorkingDir    = "container/working_dir"
)

// Item keys of a stack node.
const (
	KeyStackState      = "stack/state"
	KeyStackContainers = "stack/containers"
	KeyStackRunning    = "stack/running"
	KeyStackUnhealthy  = "stack/unhealthy"
	KeyStackExpected   = "stack/expected"
)

func (t *Tracker) containerItems(id string, c Container, at, now time.Time) {
	t.item(id, KeyState, "State", c.State, state.KindText, at)
	t.item(id, KeyRunning, "Running", boolRaw(c.running()), state.KindBool, at)
	t.item(id, KeyImage, "Image", c.Image, state.KindText, at)
	if c.Project != "" {
		t.item(id, KeyProject, "Compose project", c.Project, state.KindText, at)
	}
	if c.Update != nil {
		t.item(id, KeyUpdate, "Image update available", boolRaw(*c.Update), state.KindBool, at)
	}

	restarting := c.State == "restarting"
	if c.Full {
		if prev, ok := t.lastID[id]; ok && prev != c.ID {
			// Recreated: same name, new container. The node stays; the
			// restart count starts again.
			delete(t.restarts, id)
		}
		t.lastID[id] = c.ID
		pts := append(t.restarts[id], restartPoint{at: now, count: c.RestartCount})
		cut := 0
		for cut < len(pts) && now.Sub(pts[cut].at) > RestartWindow {
			cut++
		}
		pts = pts[cut:]
		t.restarts[id] = pts
		low := pts[0].count
		for _, p := range pts {
			low = min(low, p.count)
		}
		if c.RestartCount-low >= RestartBurst {
			restarting = true
		}
		t.item(id, KeyRestartCount, "Restart count", strconv.Itoa(c.RestartCount), state.KindNumber, at)
		t.item(id, KeyExitCode, "Exit code", strconv.Itoa(c.ExitCode), state.KindNumber, at)
		t.item(id, KeyRestartPolicy, "Restart policy", c.RestartPolicy, state.KindText, at)
		t.item(id, KeyID, "Container id", c.ID, state.KindText, at)
		if c.Started != "" {
			t.item(id, KeyStarted, "Started", c.Started, state.KindText, at)
		}
		if c.Service != "" {
			t.item(id, KeyService, "Compose service", c.Service, state.KindText, at)
		}
		if c.WorkingDir != "" {
			t.item(id, KeyWorkingDir, "Compose working directory", c.WorkingDir, state.KindText, at)
		}
	}
	if !c.watched() {
		return // panopticon.watch: "false": no items the rules raise on
	}
	switch c.Health {
	case "healthy", "unhealthy":
		t.item(id, KeyHealthy, "Healthy", boolRaw(c.Health == "healthy"), state.KindBool, at)
	}
	t.item(id, KeyRestarting, "Restarting", boolRaw(restarting), state.KindBool, at)
	if want, known := c.expected(); known {
		down := want && c.stopped()
		t.item(id, KeyDown, "Down", boolRaw(down), state.KindBool, at)
	}
}

// stackItems writes the stack's counts and state, and its availability: the
// stack is the only availability writer of its node. It is down only when
// some member is known to be expected (restart policy, from the topic) and
// none of those runs; a stack whose members have all stopped without that
// knowledge is stopped, not down.
func (t *Tracker) stackItems(sid string, s *stackSum, at time.Time) {
	stateWord := "up"
	avail := state.AvailOnline
	switch {
	case s.running == 0 && s.expected > 0:
		stateWord, avail = "down", state.AvailOffline
	case s.running == 0 && s.troubled > 0:
		stateWord = "degraded"
	case s.running == 0:
		stateWord, avail = "stopped", state.AvailStopped
	case s.troubled > 0 || s.expectedDown > 0:
		stateWord = "degraded"
	}
	t.item(sid, KeyStackState, "State", stateWord, state.KindText, at)
	t.item(sid, KeyStackContainers, "Containers", strconv.Itoa(s.members), state.KindNumber, at)
	t.item(sid, KeyStackRunning, "Running", strconv.Itoa(s.running), state.KindNumber, at)
	t.item(sid, KeyStackUnhealthy, "Unhealthy", strconv.Itoa(s.unhealthy), state.KindNumber, at)
	if s.known {
		t.item(sid, KeyStackExpected, "Expected to run", strconv.Itoa(s.expected), state.KindNumber, at)
	}
	t.State.SetAvailabilityValue(sid, Source, avail)
}

// Sweep forgets the containers and stacks gone for longer than the forget
// time. A node with manual edits (a position, a doc, a tag, a hand-made
// link or a binding) is kept and turned into a manual node instead, so map work is never
// lost. It reports the ids forgotten and the ids kept.
func (t *Tracker) Sweep() (forgotten, kept []string) {
	after := t.forgetAfter()
	if after < 0 {
		return nil, nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.init()
	now := t.Now()
	for _, n := range t.State.Nodes() {
		if n.Source != Source || n.Origin != state.OriginReported || n.GoneSince.IsZero() {
			continue
		}
		if n.Kind != KindContainer && n.Kind != KindStack {
			continue
		}
		if now.Sub(n.GoneSince) < after {
			continue
		}
		edited := n.X != nil || n.Y != nil || n.Doc != "" || len(n.Tags) > 0 ||
			(t.Map != nil && t.Map.HasManualLink(n.ID))
		if !edited && t.Map != nil {
			bound, err := t.Map.HasBindings(n.ID, "")
			if err != nil {
				if t.Log != nil {
					t.Log.Warn("check bindings of gone container", "node", n.ID, "err", err)
				}
				continue
			}
			edited = bound
		}
		if edited {
			n.Origin = state.OriginManual
			t.State.PutNode(n)
			t.State.SetGone(n.ID, time.Time{})
			kept = append(kept, n.ID)
			continue
		}
		if t.Forget == nil {
			continue
		}
		if err := t.Forget(n.ID); err != nil {
			if t.Log != nil {
				t.Log.Warn("gone container not forgotten", "node", n.ID, "err", err)
			}
			continue
		}
		delete(t.restarts, n.ID)
		delete(t.lastID, n.ID)
		t.dropSuggestionsOf(n.ID)
		for id := range t.meta {
			if len(id) > len(n.ID) && id[:len(n.ID)+1] == n.ID+"/" {
				delete(t.meta, id)
			}
		}
		forgotten = append(forgotten, n.ID)
	}
	return forgotten, kept
}

// Run sweeps every interval until done is closed.
func (t *Tracker) Run(done <-chan struct{}, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-done:
			return
		case <-tick.C:
			if f, k := t.Sweep(); (len(f) > 0 || len(k) > 0) && t.Log != nil {
				t.Log.Info("gone containers swept", "forgotten", f, "kept", k)
			}
		}
	}
}
