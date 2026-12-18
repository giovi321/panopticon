package integrations

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/topo"
)

// lastSeenEvery is how often an unchanged binding's last_seen is written.
const lastSeenEvery = time.Minute

// coreSink is the Sink of one running instance.
type coreSink struct {
	m        *Manager
	id       string
	name     string // display name of the instance, may be empty
	source   string
	prefix   string // item key prefix with the slash
	autoAdd  bool
	merge    bool
	mu       sync.Mutex
	bind     map[string]*Binding
	scopes   map[string]map[string]bool
	applied  map[string]string // ext -> hash of the last applied declaration
	links    map[string]bool   // link keys applied
	meta     map[string]state.Meta
	created  map[string]bool // items created ahead of their attributes
	refused  int
	lastNote string
}

func newCoreSink(m *Manager, rec Record, t Type, list []Binding) *coreSink {
	s := &coreSink{
		m:       m,
		id:      rec.ID,
		name:    rec.Name,
		source:  state.SourceIntegrationPrefix + rec.ID,
		prefix:  ItemKeyPrefix(t.Manifest().KeyPrefix, rec),
		autoAdd: rec.Config.String(FieldAutoAdd) == "all",
		merge:   rec.Config.String(FieldMerge) == "auto",
		bind:    map[string]*Binding{},
		scopes:  map[string]map[string]bool{},
		applied: map[string]string{},
		links:   map[string]bool{},
		meta:    map[string]state.Meta{},
		created: map[string]bool{},
	}
	for i := range list {
		b := list[i]
		s.bind[b.Ext] = &b
	}
	return s
}

func (s *coreSink) now() time.Time { return s.m.clock.Now() }

// note records a refused declaration for the health detail; logged once
// per distinct text.
func (s *coreSink) note(format string, a ...any) {
	text := fmt.Sprintf(format, a...)
	s.refused++
	if text != s.lastNote {
		s.lastNote = text
		s.m.log.Warn("integration declaration refused", "instance", s.id, "why", text)
	}
}

func (s *coreSink) save(b *Binding) {
	if err := s.m.repo.PutBinding(*b); err != nil {
		s.m.log.Error("save binding", "instance", s.id, "ext", b.Ext, "err", err)
	}
}

var slugBad = regexp.MustCompile(`[^a-z0-9._-]+`)

// Slug turns a name into a node id: lower case, runs of other characters
// as "-", at most 64 characters, starting with a letter or digit. A name
// with nothing left gets "obj-" and a short hash.
func Slug(name string) string {
	s := slugBad.ReplaceAllString(strings.ToLower(strings.TrimSpace(name)), "-")
	s = strings.TrimLeft(s, "._-")
	s = strings.TrimRight(s, "-")
	if len(s) > 64 {
		sum := sha256.Sum256([]byte(name))
		s = strings.TrimRight(s[:57], "._-") + "-" + hex.EncodeToString(sum[:])[:6]
	}
	if s == "" {
		sum := sha256.Sum256([]byte(name))
		s = "obj-" + hex.EncodeToString(sum[:])[:8]
	}
	return s
}

func (s *coreSink) nodeExists(id string) bool {
	_, ok := s.m.st.Node(id)
	return ok
}

// resolve decides where a new object goes (section 5.1 of the spec): its
// declared node id, a node whose id or name slug is the slug of its name, a
// node with its address, else a new node.
func (s *coreSink) resolve(n ExtNode) (node, reason string, auto bool) {
	if n.NodeID != "" && topo.ValidID(n.NodeID) == nil {
		if s.nodeExists(n.NodeID) {
			return n.NodeID, ProposeNodeID, true
		}
		return n.NodeID, ProposeNew, s.autoAdd
	}
	name := n.Name
	if name == "" {
		name = n.Ext
	}
	slug := Slug(name)
	// A match with a hand-made or imported node is only proposed, whatever
	// merge says: binding a node the owner drew is the owner's decision
	// (map node bindings, DECISIONS 2026-12-08). The proposal shows in the
	// inbox and as a suggestion on the node.
	if nd, ok := s.m.st.Node(slug); ok {
		return slug, ProposeName, s.merge && nd.Origin != state.OriginManual
	}
	nodes := s.m.st.Nodes()
	for _, nd := range nodes {
		if nd.Name != "" && nd.Name != nd.ID && Slug(nd.Name) == slug {
			return nd.ID, ProposeName, s.merge && nd.Origin != state.OriginManual
		}
	}
	if n.Address != "" {
		for _, nd := range nodes {
			if nd.Address != "" && strings.EqualFold(nd.Address, n.Address) {
				return nd.ID, ProposeAddress, s.merge && nd.Origin != state.OriginManual
			}
		}
	}
	id := slug
	if s.nodeExists(id) {
		id = Slug(s.id + "." + slug)
	}
	return id, ProposeNew, s.autoAdd
}

// activate binds b to node, creating the node when it does not exist.
func (s *coreSink) activate(b *Binding, node, kind string) {
	if !s.nodeExists(node) {
		k := ""
		if oneOf(kind, topo.Kinds) {
			k = kind
		}
		s.m.st.EnsureNode(node, k, s.source)
	}
	b.NodeID, b.State, b.GoneSince = node, BindActive, time.Time{}
	b.ProposedNode, b.Proposal = "", ""
	delete(s.applied, b.Ext)
}

func (s *coreSink) Node(n ExtNode) {
	if n.Ext == "" || len(n.Ext) > 256 {
		s.mu.Lock()
		s.note("node without an ext id or with one longer than 256 characters")
		s.mu.Unlock()
		return
	}
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scopes[n.Scope] == nil {
		s.scopes[n.Scope] = map[string]bool{}
	}
	s.scopes[n.Scope][n.Ext] = true
	b, ok := s.bind[n.Ext]
	dirty := false
	if !ok {
		b = &Binding{Instance: s.id, Ext: n.Ext, FirstSeen: now, LastSeen: now}
		s.bind[n.Ext] = b
		node, reason, auto := s.resolve(n)
		if auto {
			s.activate(b, node, n.Kind)
		} else {
			b.State, b.ProposedNode, b.Proposal = BindProposed, node, reason
		}
		dirty = true
	}
	if b.State == BindGone {
		switch {
		case b.NodeID != "" && s.nodeExists(b.NodeID):
			b.State, b.GoneSince = BindActive, time.Time{}
		case b.NodeID != "":
			// The node was deleted meanwhile: decide again.
			node, reason, auto := s.resolve(n)
			if auto {
				s.activate(b, node, n.Kind)
			} else {
				b.NodeID, b.State, b.ProposedNode, b.Proposal = "", BindProposed, node, reason
			}
		default:
			b.State = BindProposed
		}
		b.GoneSince = time.Time{}
		dirty = true
	}
	if b.ExtName != n.Name || b.ExtKind != n.Kind || b.Scope != n.Scope {
		b.ExtName, b.ExtKind, b.Scope = n.Name, n.Kind, n.Scope
		dirty = true
	}
	if dirty || now.Sub(b.LastSeen) >= lastSeenEvery {
		b.LastSeen = now
		s.save(b)
	}
	if b.State != BindActive {
		return
	}
	d := topo.Declaration{Key: "int:" + s.id + ":" + n.Ext + ":", Name: n.Name, Kind: n.Kind, Address: n.Address,
		Doc: n.Doc, Tags: n.Tags, Origin: topo.OriginIntegration + s.id}
	if n.Parent != "" {
		if p, ok := s.bind[n.Parent]; ok && p.State == BindActive {
			d.RunsOn = p.NodeID
		}
	}
	if n.Via != "" {
		if p, ok := s.bind[n.Via]; ok && p.State == BindActive {
			d.Via = p.NodeID
		}
	}
	raw, _ := json.Marshal(d)
	sum := sha256.Sum256(raw)
	h := hex.EncodeToString(sum[:])
	if s.applied[n.Ext] == h {
		return
	}
	if err := s.m.mp.ApplyIntegration(b.NodeID, d); err != nil {
		s.note("node %s: %v", b.NodeID, err)
		return
	}
	s.applied[n.Ext] = h
}

// nodeOf is the node of an active binding.
func (s *coreSink) nodeOf(ext string) (string, bool) {
	b, ok := s.bind[ext]
	if !ok || b.State != BindActive || b.NodeID == "" {
		return "", false
	}
	return b.NodeID, true
}

func (s *coreSink) Link(l ExtLink) {
	s.mu.Lock()
	defer s.mu.Unlock()
	from, ok := s.nodeOf(l.From)
	if !ok {
		return
	}
	to, toKey := l.ToNode, "node:"+l.ToNode
	if to == "" {
		var ok bool
		if to, ok = s.nodeOf(l.To); !ok {
			return
		}
		toKey = l.To
	}
	key := "int:" + s.id + ":link:" + l.From + ">" + toKey + ":" + l.Type
	if s.links[key] {
		return
	}
	if !oneOf(l.Type, topo.LinkTypes) {
		s.note("link type %q: not one of %s", l.Type, strings.Join(topo.LinkTypes, ", "))
		return
	}
	if err := s.m.mp.ApplyIntegrationLink(from, to, l.Type, key, topo.OriginIntegration+s.id); err != nil {
		s.note("link %s to %s: %v", from, to, err)
		return
	}
	s.links[key] = true
}

var keyBad = regexp.MustCompile(`[\x00-\x1f\x7f]`)

func (s *coreSink) Item(v ExtValue) { s.item(v, "") }

// fallbackSink is a coreSink whose items of an object without an active
// binding go to the fallback node instead of being dropped.
type fallbackSink struct {
	*coreSink
	node string
}

func (f fallbackSink) Item(v ExtValue) { f.coreSink.item(v, f.node) }

// WithFallback returns a sink that puts an item of an unbound object on node
// (created as a service node when missing), key unchanged. The receiver
// still drops such items.
func (s *coreSink) WithFallback(node string) Sink { return fallbackSink{coreSink: s, node: node} }

func (s *coreSink) item(v ExtValue, fallback string) {
	s.mu.Lock()
	node := v.NodeID
	onFallback := false
	if node != "" {
		if !s.nodeExists(node) {
			s.mu.Unlock()
			return
		}
	} else {
		var ok bool
		if node, ok = s.nodeOf(v.Node); !ok {
			if fallback == "" {
				s.mu.Unlock()
				return
			}
			node = fallback
			onFallback = true
		}
	}
	if v.Key == "" || len(v.Key) > 200 || keyBad.MatchString(v.Key) {
		s.note("item key %q: empty, longer than 200 characters or with control characters", v.Key)
		s.mu.Unlock()
		return
	}
	if onFallback {
		ensureInstanceNode(s.m.st, node, s.id, s.name, s.source)
	}
	key := s.prefix + v.Key
	id := state.ItemID(node, key)
	m := state.Meta{Name: v.Name, Unit: v.Unit, Kind: state.Kind(v.Kind)}
	setMeta := (v.Name != "" || v.Unit != "" || v.Kind != "") && s.meta[id] != m
	if setMeta {
		s.meta[id] = m
	}
	// An item with attributes must exist before its value does:
	// SetItemAttributes drops attributes of an item that does not exist, and
	// without a name, unit or kind only Observe would create it. Creating it
	// here lets the attributes land before Observe notifies, so a subscriber
	// (the engine reads them for raise text) never sees the first value
	// without them.
	create := !setMeta && len(v.Attributes) > 0 && !s.created[id]
	if create {
		s.created[id] = true
		m = s.meta[id]
	}
	s.mu.Unlock()
	if setMeta || create {
		s.m.st.SetItemMeta(node, key, s.source, m)
	}
	if len(v.Attributes) > 0 {
		s.m.st.SetItemAttributes(node, key, s.source, v.Attributes)
	}
	// An unknown value is not written: the item keeps its last value and
	// time, and goes stale instead of showing a made-up one.
	if !v.Unknown {
		s.m.st.Observe(state.Observation{Node: node, Key: key, Source: s.source, Raw: v.Raw, Kind: state.Kind(v.Kind), At: v.At})
	}
}

func (s *coreSink) Availability(ext string, up bool) {
	s.mu.Lock()
	node, ok := s.nodeOf(ext)
	s.mu.Unlock()
	if !ok {
		return
	}
	s.m.st.SetAvailabilityRanked(node, s.source, up)
}

func (s *coreSink) Off(ext string) {
	s.mu.Lock()
	node, ok := s.nodeOf(ext)
	s.mu.Unlock()
	if !ok {
		return
	}
	s.m.st.SetAvailabilityValueRanked(node, s.source, state.AvailOff)
}

func (s *coreSink) Gone(ext string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.goneLocked(ext, at)
}

func (s *coreSink) goneLocked(ext string, at time.Time) {
	b, ok := s.bind[ext]
	if !ok || b.State == BindGone || b.State == BindIgnored {
		return
	}
	if at.IsZero() {
		at = s.now()
	}
	b.State, b.GoneSince = BindGone, at
	s.save(b)
	for _, seen := range s.scopes {
		delete(seen, ext)
	}
}

func (s *coreSink) Complete(scope string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := s.scopes[scope]
	for ext, b := range s.bind {
		if b.Scope != scope || seen[ext] {
			continue
		}
		s.goneLocked(ext, at)
	}
	s.scopes[scope] = map[string]bool{}
}

// NewRun starts a run: the objects a partial run declared do not count
// towards the next Complete, which only sees declarations of its own run.
func (s *coreSink) NewRun() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scopes = map[string]map[string]bool{}
}

// counts reports the active and proposed bindings and the last refused
// declaration.
func (s *coreSink) counts() (nodes, proposed int, note string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	note = s.lastNote
	for _, b := range s.bind {
		switch b.State {
		case BindActive:
			nodes++
		case BindProposed:
			proposed++
		}
	}
	return nodes, proposed, note
}

// snapshot copies the bindings.
func (s *coreSink) snapshot() []Binding {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Binding, 0, len(s.bind))
	for _, b := range s.bind {
		out = append(out, *b)
	}
	return out
}

// drop removes a binding, after its object was forgotten.
func (s *coreSink) drop(ext string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.bind, ext)
	delete(s.applied, ext)
	for _, seen := range s.scopes {
		delete(seen, ext)
	}
	if err := s.m.repo.DeleteBinding(s.id, ext); err != nil {
		s.m.log.Error("delete binding", "instance", s.id, "ext", ext, "err", err)
	}
}

// decide applies one inbox decision.
func (s *coreSink) decide(d Decision) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.bind[d.Ext]
	if !ok {
		return fmt.Errorf("%w: no object %q", ErrNotFound, d.Ext)
	}
	switch d.Action {
	case "accept":
		node := b.ProposedNode
		if b.State == BindActive {
			return nil
		}
		if node == "" {
			return fmt.Errorf("%w: %s has no proposed node; map it to one", ErrInvalid, d.Ext)
		}
		s.activate(b, node, b.ExtKind)
	case "map":
		if err := topo.ValidID(d.Node); err != nil {
			return fmt.Errorf("%w: node: %v", ErrInvalid, err)
		}
		s.activate(b, d.Node, b.ExtKind)
	case "ignore":
		b.State, b.NodeID, b.GoneSince = BindIgnored, "", time.Time{}
	case "reset":
		b.State, b.NodeID, b.GoneSince = BindProposed, "", time.Time{}
		if b.ProposedNode == "" {
			b.ProposedNode, b.Proposal = Slug(b.ExtName), ProposeNew
		}
	default:
		return fmt.Errorf("%w: action %q: accept, map, ignore or reset", ErrInvalid, d.Action)
	}
	s.save(b)
	return nil
}
