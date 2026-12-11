package topo

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

// Repo is what the map needs from the store.
type Repo interface {
	Links() ([]Link, error)
	InsertLink(Link) (Link, error)
	UpdateLink(Link) error
	DeleteLink(id int64) error
	ImportKeys() (map[string]bool, error)
	MarkImported(keys []string, at time.Time) error
	SaveNodes([]state.Node) error
	// DeleteNode removes the node, its items and every link naming it.
	DeleteNode(id string) error
	// NodeHasBindings says whether the node holds a binding (node_bindings
	// or an active integration object), ignoring those of exceptInstance.
	NodeHasBindings(node, exceptInstance string) (bool, error)
}

// Map owns the links and the map fields of the nodes. Nodes themselves live
// in the state; the map writes its node edits through to the store at once.
type Map struct {
	repo Repo
	st   *state.State
	now  func() time.Time

	mu    sync.Mutex
	links map[int64]Link
	subs  map[chan struct{}]struct{}
}

func New(repo Repo, st *state.State, now func() time.Time) (*Map, error) {
	ls, err := repo.Links()
	if err != nil {
		return nil, err
	}
	m := &Map{repo: repo, st: st, now: now, links: map[int64]Link{}, subs: map[chan struct{}]struct{}{}}
	for _, l := range ls {
		m.links[l.ID] = l
	}
	return m, nil
}

// Subscribe returns a channel signalled after a map change.
func (m *Map) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	m.mu.Lock()
	m.subs[ch] = struct{}{}
	m.mu.Unlock()
	return ch, func() {
		m.mu.Lock()
		delete(m.subs, ch)
		m.mu.Unlock()
	}
}

func (m *Map) notifyLocked() {
	for ch := range m.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (m *Map) linksLocked() []Link {
	out := make([]Link, 0, len(m.links))
	for _, l := range m.links {
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Links lists every link by id.
func (m *Map) Links() []Link {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.linksLocked()
}

// FailureAncestors lists the nodes id depends on over failure-passing links,
// nearest first. The engine walks them to find a root cause.
func (m *Map) FailureAncestors(id string) []Ancestor {
	m.mu.Lock()
	defer m.mu.Unlock()
	return Ancestors(m.linksLocked(), id)
}

func (m *Map) hasNode(id string) bool {
	_, ok := m.st.Node(id)
	return ok
}

func (m *Map) saveNode(n state.Node) error {
	m.st.PutNode(n)
	stored, _ := m.st.Node(n.ID)
	return m.repo.SaveNodes([]state.Node{stored})
}

// CreateNode adds a manual node.
func (m *Map) CreateNode(in NodeInput) (state.Node, error) {
	n, err := nodeFromInput(in)
	if err != nil {
		return state.Node{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.hasNode(n.ID) {
		return state.Node{}, fmt.Errorf("%w: id %q: a node with this id exists already", ErrConflict, n.ID)
	}
	if err := m.saveNode(n); err != nil {
		return state.Node{}, err
	}
	m.notifyLocked()
	out, _ := m.st.Node(n.ID)
	return out, nil
}

func nodeFromInput(in NodeInput) (state.Node, error) {
	if in.ID == "" {
		return state.Node{}, invalid("id is required")
	}
	if err := ValidID(in.ID); err != nil {
		return state.Node{}, err
	}
	n := state.Node{ID: in.ID, Kind: in.Kind, Origin: state.OriginManual, X: in.X, Y: in.Y}
	var err error
	if n.Name, err = checkName(in.Name); err != nil {
		return n, err
	}
	if n.Name == "" {
		n.Name = n.ID
	}
	if in.Kind == "" {
		return n, invalid("kind is required: one of site, host, vm, container, service, device, network")
	}
	if err := checkKind(in.Kind); err != nil {
		return n, err
	}
	if n.Doc, err = checkDoc(in.Doc); err != nil {
		return n, err
	}
	if n.Tags, err = checkTags(in.Tags); err != nil {
		return n, err
	}
	if n.Address, err = checkAddress(in.Address); err != nil {
		return n, err
	}
	if err := checkCoord("x", in.X); err != nil {
		return n, err
	}
	if err := checkCoord("y", in.Y); err != nil {
		return n, err
	}
	if (in.X == nil) != (in.Y == nil) {
		return n, invalid("x and y: give both or neither")
	}
	return n, nil
}

func decodeField(fields map[string]json.RawMessage, key string, v any) error {
	dec := json.NewDecoder(bytes.NewReader(fields[key]))
	if err := dec.Decode(v); err != nil {
		return invalid("%s: %v", key, err)
	}
	return nil
}

// PatchNode changes the map fields that are present in fields. name, kind,
// doc, tags, address, x and y may be sent; x and y may be null to clear the
// position. A reported node's name comes from its source and cannot change.
func (m *Map) PatchNode(id string, fields map[string]json.RawMessage) (state.Node, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, ok := m.st.Node(id)
	if !ok {
		return state.Node{}, ErrNotFound
	}
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		var err error
		switch k {
		case "name":
			var s string
			if err = decodeField(fields, k, &s); err != nil {
				return n, err
			}
			if n.Origin != state.OriginManual {
				return n, invalid("name: node %s is reported by %s, which sets its name", id, n.Source)
			}
			if n.Name, err = checkName(s); err != nil {
				return n, err
			}
			if n.Name == "" {
				n.Name = n.ID
			}
		case "kind":
			var s string
			if err = decodeField(fields, k, &s); err != nil {
				return n, err
			}
			if err = checkKind(s); err != nil {
				return n, err
			}
			n.Kind = s
		case "doc":
			var s string
			if err = decodeField(fields, k, &s); err != nil {
				return n, err
			}
			if n.Doc, err = checkDoc(s); err != nil {
				return n, err
			}
		case "tags":
			var t []string
			if err = decodeField(fields, k, &t); err != nil {
				return n, err
			}
			if n.Tags, err = checkTags(t); err != nil {
				return n, err
			}
		case "address":
			var s string
			if err = decodeField(fields, k, &s); err != nil {
				return n, err
			}
			if n.Address, err = checkAddress(s); err != nil {
				return n, err
			}
		case "x", "y":
			var v *float64
			if err = decodeField(fields, k, &v); err != nil {
				return n, err
			}
			if err = checkCoord(k, v); err != nil {
				return n, err
			}
			if k == "x" {
				n.X = v
			} else {
				n.Y = v
			}
		default:
			return n, invalid("unknown field %q: a node accepts name, kind, doc, tags, address, x and y", k)
		}
	}
	if (n.X == nil) != (n.Y == nil) {
		return n, invalid("x and y: set both or clear both")
	}
	if err := m.saveNode(n); err != nil {
		return state.Node{}, err
	}
	m.notifyLocked()
	out, _ := m.st.Node(id)
	return out, nil
}

// DeleteNode removes a manual node and its links. A reported node is
// forgotten through DELETE /api/nodes/{id} instead, which also closes its
// issues.
func (m *Map) DeleteNode(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, ok := m.st.Node(id)
	if !ok {
		return ErrNotFound
	}
	if n.Origin != state.OriginManual {
		return fmt.Errorf("%w: node %s is reported by %s; forget it with DELETE /api/nodes/%s", ErrConflict, id, n.Source, id)
	}
	if err := m.repo.DeleteNode(id); err != nil {
		return err
	}
	m.st.Forget(id)
	m.dropLinksLocked(id)
	m.notifyLocked()
	return nil
}

// NodeForgotten drops the links of a node removed elsewhere; the store has
// deleted them already.
func (m *Map) NodeForgotten(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.dropLinksLocked(id) {
		m.notifyLocked()
	}
}

func (m *Map) dropLinksLocked(id string) bool {
	dropped := false
	for lid, l := range m.links {
		if l.From == id || l.To == id {
			delete(m.links, lid)
			dropped = true
		}
	}
	return dropped
}

// LinkInput is the body of POST /api/map/links. Without failurePasses the
// type's default applies.
type LinkInput struct {
	From          string `json:"from"`
	To            string `json:"to"`
	Type          string `json:"type"`
	FailurePasses *bool  `json:"failurePasses"`
	Note          string `json:"note"`
}

// CreateLink validates and stores a manual link.
func (m *Map) CreateLink(in LinkInput) (Link, error) {
	l := Link{From: in.From, To: in.To, Type: in.Type, Note: in.Note, Origin: OriginManual, FailurePasses: DefaultPasses(in.Type)}
	if in.FailurePasses != nil {
		l.FailurePasses = *in.FailurePasses
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.insertLinkLocked(l)
}

func (m *Map) insertLinkLocked(l Link) (Link, error) {
	l, err := ValidateLink(l, m.hasNode, m.linksLocked())
	if err != nil {
		return l, err
	}
	saved, err := m.repo.InsertLink(l)
	if err != nil {
		return l, err
	}
	m.links[saved.ID] = saved
	m.notifyLocked()
	return saved, nil
}

// PatchLink changes from, to, type, failurePasses or note. A changed type
// without failurePasses takes the new type's default.
func (m *Map) PatchLink(id int64, fields map[string]json.RawMessage) (Link, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.links[id]
	if !ok {
		return Link{}, ErrNotFound
	}
	_, passesSent := fields["failurePasses"]
	for k := range fields {
		var err error
		switch k {
		case "from":
			err = decodeField(fields, k, &l.From)
		case "to":
			err = decodeField(fields, k, &l.To)
		case "type":
			var t string
			if err = decodeField(fields, k, &t); err == nil && t != l.Type {
				l.Type = t
				if !passesSent {
					l.FailurePasses = DefaultPasses(t)
				}
			}
		case "failurePasses":
			err = decodeField(fields, k, &l.FailurePasses)
		case "note":
			err = decodeField(fields, k, &l.Note)
		default:
			err = invalid("unknown field %q: a link accepts from, to, type, failurePasses and note", k)
		}
		if err != nil {
			return Link{}, err
		}
	}
	l, err := ValidateLink(l, m.hasNode, m.linksLocked())
	if err != nil {
		return Link{}, err
	}
	if err := m.repo.UpdateLink(l); err != nil {
		return Link{}, err
	}
	m.links[id] = l
	m.notifyLocked()
	return l, nil
}

func (m *Map) DeleteLink(id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.links[id]; !ok {
		return ErrNotFound
	}
	if err := m.repo.DeleteLink(id); err != nil {
		return err
	}
	delete(m.links, id)
	m.notifyLocked()
	return nil
}
