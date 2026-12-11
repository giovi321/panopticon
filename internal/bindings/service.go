package bindings

import (
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/state"
)

// Row states.
const (
	RowBound     = "bound"
	RowDismissed = "dismissed"
)

// Row is one stored node_bindings row.
type Row struct {
	Node  string
	Ref   string
	State string
	At    time.Time
	By    string
}

// Repo is what the service needs from the store.
type Repo interface {
	NodeBindings() ([]Row, error)
	PutNodeBinding(Row) error
	DeleteNodeBinding(node, ref string) error
}

// MaxPerNode caps the bindings of one node.
const MaxPerNode = 32

// Binding is one binding of a node as the API serves it.
type Binding struct {
	Resolved
	ProviderLabel string `json:"providerLabel"`
	// Missing is set when the entity no longer exists: the node reads it as
	// unknown and the panel warns.
	Missing bool `json:"missing"`
	// Stored says where the binding is kept: "node" (node_bindings) or
	// "source" (the source's own record, integration_bindings).
	Stored string `json:"stored"`
}

// Suggestion proposes binding a node to an entity. Nothing is bound until
// the owner confirms.
type Suggestion struct {
	Node     string `json:"node"`
	NodeName string `json:"nodeName"`
	Entity
	ProviderLabel string `json:"providerLabel"`
	// Reason is "id" (the entity's name is the node's id), "name" (it is
	// the node's name) or "inbox" (an integration proposed the node in its
	// discovery inbox).
	Reason string `json:"reason"`
}

// Group is one provider's entities in the picker.
type Group struct {
	Provider string   `json:"provider"`
	Label    string   `json:"label"`
	Entities []Entity `json:"entities"`
	// More counts the matches left out over the limit.
	More int `json:"more"`
}

// Summary counts a node's bindings for the map.
type Summary struct {
	Bound   int `json:"bound"`
	Missing int `json:"missing"`
}

// Service owns the bindings: the rows in node_bindings, the references the
// sources keep themselves, and the follows the state reads.
type Service struct {
	repo Repo
	st   *state.State
	reg  *Registry
	now  func() time.Time
	log  *slog.Logger

	mu   sync.Mutex
	rows map[string]map[string]Row // node -> ref -> row
}

// New builds a service; Load reads the rows.
func New(repo Repo, st *state.State, reg *Registry, now func() time.Time, log *slog.Logger) *Service {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Service{repo: repo, st: st, reg: reg, now: now, log: log, rows: map[string]map[string]Row{}}
}

// Registry returns the provider registry.
func (s *Service) Registry() *Registry { return s.reg }

// Load reads the stored rows and hands the follows to the state.
func (s *Service) Load() error {
	rows, err := s.repo.NodeBindings()
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.rows = map[string]map[string]Row{}
	for _, r := range rows {
		s.putLocked(r)
	}
	s.mu.Unlock()
	s.push()
	return nil
}

func (s *Service) putLocked(r Row) {
	m := s.rows[r.Node]
	if m == nil {
		m = map[string]Row{}
		s.rows[r.Node] = m
	}
	m[r.Ref] = r
}

// push hands the follows of every stored binding to the state.
func (s *Service) push() {
	s.mu.Lock()
	m := map[string][]state.Follow{}
	for node, refs := range s.rows {
		keys := make([]string, 0, len(refs))
		for ref, r := range refs {
			if r.State == RowBound {
				keys = append(keys, ref)
			}
		}
		sort.Strings(keys)
		for _, ref := range keys {
			pid, id, err := ParseRef(ref)
			if err != nil {
				continue
			}
			p, ok := s.reg.Provider(pid)
			if !ok {
				continue
			}
			if f := p.Follow(id); f != nil {
				m[node] = append(m[node], *f)
			}
		}
	}
	s.mu.Unlock()
	s.st.SetFollows(m)
}

// refsLocked lists the node's bound references: the stored ones and those
// the sources keep. Caller holds mu.
func (s *Service) refsLocked(node string) []string {
	var out []string
	for ref, r := range s.rows[node] {
		if r.State == RowBound {
			out = append(out, ref)
		}
	}
	for _, p := range s.reg.Providers() {
		if b, ok := p.(Binder); ok {
			for _, id := range b.Bound()[node] {
				out = append(out, p.ID()+":"+id)
			}
		}
	}
	sort.Strings(out)
	return out
}

func (s *Service) resolve(ref string) (Binding, bool) {
	pid, id, err := ParseRef(ref)
	if err != nil {
		return Binding{}, false
	}
	p, ok := s.reg.Provider(pid)
	if !ok {
		return Binding{Resolved: Resolved{Entity: Entity{Ref: ref, Provider: pid, Label: id, State: "unknown"}},
			ProviderLabel: pid, Missing: true, Stored: "node"}, true
	}
	r, exists := p.Resolve(id)
	r.Ref, r.Provider = ref, pid
	if r.Items == nil {
		r.Items = []state.Item{}
	}
	stored := "node"
	if _, ok := p.(Binder); ok {
		stored = "source"
	}
	return Binding{Resolved: r, ProviderLabel: p.Label(), Missing: !exists, Stored: stored}, true
}

// Bindings lists a node's bindings, resolved now.
func (s *Service) Bindings(node string) ([]Binding, error) {
	if _, ok := s.st.Node(node); !ok {
		return nil, fmt.Errorf("%w: no node %q", ErrNotFound, node)
	}
	s.mu.Lock()
	refs := s.refsLocked(node)
	s.mu.Unlock()
	out := []Binding{}
	for _, ref := range refs {
		if b, ok := s.resolve(ref); ok {
			out = append(out, b)
		}
	}
	return out, nil
}

// Set replaces a node's bindings with refs. A new reference must name an
// entity that exists now; one already bound stays even when its entity is
// gone, so a binding is only dropped on purpose.
func (s *Service) Set(node string, refs []string, who string) ([]Binding, error) {
	n, ok := s.st.Node(node)
	if !ok {
		return nil, fmt.Errorf("%w: no node %q", ErrNotFound, node)
	}
	want := map[string]bool{}
	for i, ref := range refs {
		ref = strings.TrimSpace(ref)
		pid, id, err := ParseRef(ref)
		if err != nil {
			return nil, fmt.Errorf("refs[%d]: %w", i, err)
		}
		if _, ok := s.reg.Provider(pid); !ok {
			return nil, fmt.Errorf("%w: refs[%d]: no provider %q", ErrInvalid, i, pid)
		}
		want[pid+":"+id] = true
	}
	if len(want) > MaxPerNode {
		return nil, fmt.Errorf("%w: refs: at most %d bindings per node", ErrInvalid, MaxPerNode)
	}

	s.mu.Lock()
	cur := map[string]bool{}
	for _, ref := range s.refsLocked(node) {
		cur[ref] = true
	}
	s.mu.Unlock()

	// Check every new reference before changing anything.
	var add, drop []string
	for ref := range want {
		if cur[ref] {
			continue
		}
		pid, id, _ := ParseRef(ref)
		p, _ := s.reg.Provider(pid)
		r, exists := p.Resolve(id)
		if !exists {
			return nil, fmt.Errorf("%w: %s: no such %s entity now", ErrInvalid, ref, p.Label())
		}
		if r.Node == node && p.Follow(id) != nil && p.Follow(id).Key == "" {
			return nil, fmt.Errorf("%w: %s is %s itself", ErrInvalid, ref, n.Name)
		}
		add = append(add, ref)
	}
	for ref := range cur {
		if !want[ref] {
			drop = append(drop, ref)
		}
	}
	sort.Strings(add)
	sort.Strings(drop)

	at := s.now()
	var errs []error
	for _, ref := range drop {
		pid, id, _ := ParseRef(ref)
		p, ok := s.reg.Provider(pid)
		if b, isB := p.(Binder); ok && isB {
			if err := b.Unbind(id, node, who); err != nil {
				errs = append(errs, fmt.Errorf("unbind %s: %w", ref, err))
			}
			continue
		}
		if err := s.repo.DeleteNodeBinding(node, ref); err != nil {
			errs = append(errs, err)
			continue
		}
		s.mu.Lock()
		delete(s.rows[node], ref)
		s.mu.Unlock()
	}
	for _, ref := range add {
		pid, id, _ := ParseRef(ref)
		p, _ := s.reg.Provider(pid)
		if b, isB := p.(Binder); isB {
			if err := b.Bind(id, node, who); err != nil {
				errs = append(errs, fmt.Errorf("bind %s: %w", ref, err))
			}
			continue
		}
		row := Row{Node: node, Ref: ref, State: RowBound, At: at, By: who}
		if err := s.repo.PutNodeBinding(row); err != nil {
			errs = append(errs, err)
			continue
		}
		s.mu.Lock()
		s.putLocked(row)
		s.mu.Unlock()
	}
	s.push()
	if len(add)+len(drop) > 0 {
		s.log.Info("node bindings set", "node", node, "by", who, "added", len(add), "removed", len(drop))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return s.Bindings(node)
}

// Dismiss records that the owner turned a suggestion down.
func (s *Service) Dismiss(node, ref, who string) error {
	if _, ok := s.st.Node(node); !ok {
		return fmt.Errorf("%w: no node %q", ErrNotFound, node)
	}
	if _, _, err := ParseRef(ref); err != nil {
		return err
	}
	s.mu.Lock()
	if r, ok := s.rows[node][ref]; ok && r.State == RowBound {
		s.mu.Unlock()
		return fmt.Errorf("%w: %s is bound to %s; unbind it instead", ErrInvalid, ref, node)
	}
	s.mu.Unlock()
	row := Row{Node: node, Ref: ref, State: RowDismissed, At: s.now(), By: who}
	if err := s.repo.PutNodeBinding(row); err != nil {
		return err
	}
	s.mu.Lock()
	s.putLocked(row)
	s.mu.Unlock()
	return nil
}

// boundIndex maps each bound reference to the nodes bound to it.
func (s *Service) boundIndex() map[string][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string][]string{}
	for node, refs := range s.rows {
		for ref, r := range refs {
			if r.State == RowBound {
				out[ref] = append(out[ref], node)
			}
		}
	}
	for _, v := range out {
		sort.Strings(v)
	}
	return out
}

// Entities lists what the picker offers for q, grouped by provider, at
// most limit per group.
func (s *Service) Entities(q string, limit int) []Group {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	q = strings.ToLower(strings.TrimSpace(q))
	bound := s.boundIndex()
	out := []Group{}
	for _, p := range s.reg.Providers() {
		list := p.List(q)
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].Group != list[j].Group {
				return strings.ToLower(list[i].Group) < strings.ToLower(list[j].Group)
			}
			return strings.ToLower(list[i].Label) < strings.ToLower(list[j].Label)
		})
		g := Group{Provider: p.ID(), Label: p.Label(), Entities: []Entity{}}
		for i, e := range list {
			if i >= limit {
				g.More = len(list) - limit
				break
			}
			if nodes := bound[e.Ref]; len(nodes) > 0 {
				e.BoundTo = mergeIDs(e.BoundTo, nodes)
			}
			g.Entities = append(g.Entities, e)
		}
		out = append(out, g)
	}
	return out
}

func mergeIDs(a, b []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range append(append([]string(nil), a...), b...) {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	sort.Strings(out)
	return out
}

// Summary counts the bindings of every node that has any, and how many of
// them name an entity that no longer exists.
func (s *Service) Summary() map[string]Summary {
	s.mu.Lock()
	nodes := map[string][]string{}
	for node := range s.rows {
		nodes[node] = nil
	}
	s.mu.Unlock()
	for _, p := range s.reg.Providers() {
		if b, ok := p.(Binder); ok {
			for node := range b.Bound() {
				nodes[node] = nil
			}
		}
	}
	out := map[string]Summary{}
	for node := range nodes {
		bs, err := s.Bindings(node)
		if err != nil || len(bs) == 0 {
			continue
		}
		sm := Summary{Bound: len(bs)}
		for _, b := range bs {
			if b.Missing {
				sm.Missing++
			}
		}
		out[node] = sm
	}
	return out
}

// suggestKeys are the names a node is matched on: its id and the slug of
// its name.
func suggestKeys(n state.Node) map[string]string {
	k := map[string]string{strings.ToLower(n.ID): "id"}
	if n.Name != "" {
		if sl := integrations.Slug(n.Name); sl != strings.ToLower(n.ID) {
			k[sl] = "name"
		}
	}
	return k
}

// Suggestions lists the suggestions for one node, or for every node when
// node is empty. A name match is offered for hand-made and imported nodes
// only, which have no source of their own; an integration's inbox proposal
// is offered for any node. Bound and dismissed pairs are left out.
func (s *Service) Suggestions(node string) []Suggestion {
	var nodes []state.Node
	if node != "" {
		n, ok := s.st.Node(node)
		if !ok {
			return []Suggestion{}
		}
		nodes = []state.Node{n}
	} else {
		nodes = s.st.Nodes()
	}
	byKey := map[string][]Entity{}
	byRef := map[string]Entity{}
	labels := map[string]string{}
	proposals := map[string][]string{} // node -> refs
	for _, p := range s.reg.Providers() {
		labels[p.ID()] = p.Label()
		for _, e := range p.List("") {
			byRef[e.Ref] = e
			for _, m := range e.Match {
				m = strings.ToLower(m)
				if m != "" {
					byKey[m] = append(byKey[m], e)
				}
			}
		}
		if pr, ok := p.(Proposer); ok {
			for nd, ids := range pr.Proposals() {
				for _, id := range ids {
					proposals[nd] = append(proposals[nd], p.ID()+":"+id)
				}
			}
		}
	}
	s.mu.Lock()
	skip := map[string]bool{}
	for nd, refs := range s.rows {
		for ref := range refs {
			skip[nd+"\x00"+ref] = true
		}
	}
	s.mu.Unlock()

	out := []Suggestion{}
	for _, n := range nodes {
		seen := map[string]bool{}
		add := func(e Entity, reason string) {
			if seen[e.Ref] || skip[n.ID+"\x00"+e.Ref] || e.Node == n.ID {
				return
			}
			for _, b := range e.BoundTo {
				if b == n.ID {
					return
				}
			}
			seen[e.Ref] = true
			out = append(out, Suggestion{Node: n.ID, NodeName: n.Name, Entity: e, ProviderLabel: labels[e.Provider], Reason: reason})
		}
		for _, ref := range proposals[n.ID] {
			if e, ok := byRef[ref]; ok {
				add(e, "inbox")
			}
		}
		if n.Origin != state.OriginManual {
			continue
		}
		for key, reason := range suggestKeys(n) {
			for _, e := range byKey[key] {
				add(e, reason)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Node != out[j].Node {
			return out[i].Node < out[j].Node
		}
		return out[i].Ref < out[j].Ref
	})
	return out
}

// Accept binds a suggestion: the node keeps its other bindings.
func (s *Service) Accept(node, ref, who string) ([]Binding, error) {
	s.mu.Lock()
	refs := s.refsLocked(node)
	s.mu.Unlock()
	for _, r := range refs {
		if r == ref {
			return s.Bindings(node)
		}
	}
	return s.Set(node, append(refs, ref), who)
}

// ExportYAML writes every node's bindings as a map.bindings block, sources'
// own references included, for backups and review.
func (s *Service) ExportYAML() ([]byte, error) {
	type entry struct {
		Node string   `yaml:"node"`
		Refs []string `yaml:"refs"`
	}
	sm := s.Summary()
	ids := make([]string, 0, len(sm))
	for id := range sm {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	list := []entry{}
	for _, id := range ids {
		s.mu.Lock()
		refs := s.refsLocked(id)
		s.mu.Unlock()
		if len(refs) > 0 {
			list = append(list, entry{Node: id, Refs: refs})
		}
	}
	return yaml.Marshal(map[string]any{"map": map[string]any{"bindings": list}})
}

// Forget drops what is held in memory for a deleted node; the store
// deleted its rows with the node.
func (s *Service) Forget(node string) {
	s.mu.Lock()
	_, had := s.rows[node]
	delete(s.rows, node)
	s.mu.Unlock()
	if had {
		s.push()
	}
}
