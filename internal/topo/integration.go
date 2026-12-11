package topo

import (
	"errors"
	"fmt"
	"strings"

	"github.com/giovi321/panopticon/internal/state"
)

// OriginIntegration prefixes the origin of a link an integration drew:
// "integration:<instance id>".
const OriginIntegration = "integration:"

// Declaration is what an integration says about one node: the map fields
// of an external object. Each field is applied at most once, recorded in
// map_imported under Key + "<field>=<value>", so an edit on the map is
// never undone; a changed value has a new key and is applied again under
// the same rules.
type Declaration struct {
	// Key is "int:<instance>:<ext>:", the prefix of the recorded keys.
	Key     string
	Name    string
	Kind    string
	Address string
	Doc     string
	Tags    []string
	// RunsOn is the node id of the object's parent; a runs_on link is drawn
	// when the node has none.
	RunsOn string
	// Via is the node id of the device the object reaches the network
	// through (its uplink); a network_via link is drawn to it, and follows
	// the source when the uplink changes.
	Via string
	// Origin is the origin of drawn links ("integration:<instance id>").
	Origin string
}

// ApplyIntegration fills a node from an integration's declaration, as
// ApplyManifest does for an agent: name, kind, address and doc are set when
// the node has none (a name equal to the id counts as none); tags are added
// when missing, and a tag removed on the map stays removed.
func (m *Map) ApplyIntegration(node string, d Declaration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, ok := m.st.Node(node)
	if !ok {
		return ErrNotFound
	}
	done, err := m.repo.ImportKeys()
	if err != nil {
		return err
	}
	var keys []string
	key := func(field, value string) (string, bool) {
		k := d.Key + field + "=" + value
		return k, done[k]
	}
	changed := false
	if name, err := checkName(d.Name); err == nil && name != "" {
		if k, seen := key("name", name); !seen {
			if n.Name == "" || n.Name == n.ID {
				n.Name, changed = name, true
			}
			keys = append(keys, k)
		}
	}
	if d.Kind != "" && checkKind(d.Kind) == nil {
		if k, seen := key("kind", d.Kind); !seen {
			if n.Kind == "" {
				n.Kind, changed = d.Kind, true
			}
			keys = append(keys, k)
		}
	}
	if a, err := checkAddress(d.Address); err == nil && a != "" {
		if k, seen := key("address", a); !seen {
			if n.Address == "" {
				n.Address, changed = a, true
			}
			keys = append(keys, k)
		}
	}
	if doc, err := checkDoc(d.Doc); err == nil && doc != "" {
		if k, seen := key("doc", doc); !seen {
			if n.Doc == "" {
				n.Doc, changed = doc, true
			}
			keys = append(keys, k)
		}
	}
	if tags, err := checkTags(d.Tags); err == nil {
		for _, t := range tags {
			k, seen := key("tag", t)
			if seen {
				continue
			}
			if !contains(n.Tags, t) {
				if next, err := checkTags(append(append([]string(nil), n.Tags...), t)); err == nil {
					n.Tags, changed = next, true
				}
			}
			keys = append(keys, k)
		}
	}
	if changed {
		if err := m.saveNode(n); err != nil {
			return err
		}
	}
	var linkErr error
	if p := strings.TrimSpace(d.RunsOn); p != "" && p != node {
		// A guest that moved: the link this integration drew follows the
		// source. A link of another origin (manual, agent) is left alone.
		stale := m.staleLinkLocked(node, RunsOn, p, d.Origin)
		if stale != 0 {
			if err := m.repo.DeleteLink(stale); err == nil {
				delete(m.links, stale)
				changed = true
			}
		}
		if k, seen := key("runs_on", p); !seen || stale != 0 {
			drawn, err := m.linkOnceLocked(node, p, RunsOn, d.Origin)
			if err != nil {
				linkErr = fmt.Errorf("runs_on %s: %w", p, err)
			} else {
				changed = changed || drawn
				keys = append(keys, k)
			}
		}
	}
	if v := strings.TrimSpace(d.Via); v != "" && v != node {
		// An uplink that changed: the link this integration drew follows
		// the source; a link of another origin is left alone.
		stale := m.staleLinkLocked(node, NetworkVia, v, d.Origin)
		if stale != 0 {
			if err := m.repo.DeleteLink(stale); err == nil {
				delete(m.links, stale)
				changed = true
			}
		}
		if k, seen := key("network_via", v); !seen || stale != 0 {
			drawn, err := m.linkOnceLocked(node, v, NetworkVia, d.Origin)
			if err != nil {
				linkErr = fmt.Errorf("network_via %s: %w", v, err)
			} else {
				changed = changed || drawn
				keys = append(keys, k)
			}
		}
	}
	if err := m.repo.MarkImported(keys, m.now()); err != nil {
		return err
	}
	if changed {
		m.notifyLocked()
	}
	return linkErr
}

// ApplyIntegrationLink draws a link an integration declared, once: key
// records it, so a link deleted on the map is not drawn again. Both nodes
// must exist. A runs_on link is drawn only when from runs on nothing yet.
func (m *Map) ApplyIntegrationLink(from, to, typ, key, origin string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	done, err := m.repo.ImportKeys()
	if err != nil {
		return err
	}
	if done[key] {
		return nil
	}
	drawn, err := m.linkOnceLocked(from, to, typ, origin)
	if err != nil {
		return err
	}
	if err := m.repo.MarkImported([]string{key}, m.now()); err != nil {
		return err
	}
	if drawn {
		m.notifyLocked()
	}
	return nil
}

func (m *Map) linkOnceLocked(from, to, typ, origin string) (bool, error) {
	if !m.hasNode(from) {
		return false, fmt.Errorf("%w: no node %q", ErrNotFound, from)
	}
	if !m.hasNode(to) {
		return false, fmt.Errorf("%w: no node %q", ErrNotFound, to)
	}
	for _, l := range m.links {
		if l.From == from && typ == RunsOn && l.Type == RunsOn {
			return false, nil
		}
		if l.From == from && l.To == to && l.Type == typ {
			return false, nil
		}
	}
	_, err := m.insertLinkLocked(Link{From: from, To: to, Type: typ, FailurePasses: DefaultPasses(typ),
		Note: "declared by " + strings.TrimPrefix(origin, OriginIntegration), Origin: origin})
	if errors.Is(err, ErrConflict) {
		return false, nil
	}
	return err == nil, err
}

// HasManualEdits reports whether a node carries work done on the map: a
// stored position, a manual or imported link, or a name, address, doc or
// tag that no declaration under keys recorded, or a binding (see
// HasBindings; exceptInstance's own do not count). Such a node is kept as a
// manual node when its object is forgotten.
func (m *Map) HasManualEdits(node, exceptInstance string, keys []string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, ok := m.st.Node(node)
	if !ok {
		return false, nil
	}
	if n.X != nil || n.Y != nil {
		return true, nil
	}
	if bound, err := m.repo.NodeHasBindings(node, exceptInstance); err != nil || bound {
		return bound, err
	}
	for _, l := range m.links {
		if (l.From == node || l.To == node) && (l.Origin == OriginManual || l.Origin == OriginImport) {
			return true, nil
		}
	}
	done, err := m.repo.ImportKeys()
	if err != nil {
		return false, err
	}
	declared := func(field, value string) bool {
		for _, k := range keys {
			if done[k+field+"="+value] {
				return true
			}
		}
		return false
	}
	if n.Name != "" && n.Name != n.ID && !declared("name", n.Name) {
		return true, nil
	}
	if n.Address != "" && !declared("address", n.Address) {
		return true, nil
	}
	if n.Doc != "" && !declared("doc", n.Doc) {
		return true, nil
	}
	for _, t := range n.Tags {
		if !declared("tag", t) {
			return true, nil
		}
	}
	return false, nil
}

// MakeManual turns a node into a manual node, kept on the map without a
// source.
func (m *Map) MakeManual(node string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, ok := m.st.Node(node)
	if !ok {
		return ErrNotFound
	}
	if n.Origin == state.OriginManual {
		return nil
	}
	n.Origin = state.OriginManual
	if err := m.saveNode(n); err != nil {
		return err
	}
	m.notifyLocked()
	return nil
}

// staleLinkLocked finds the link of type typ from node that origin drew to
// another node than want, or 0.
func (m *Map) staleLinkLocked(node, typ, want, origin string) int64 {
	if origin == "" {
		return 0
	}
	for id, l := range m.links {
		if l.From == node && l.Type == typ && l.Origin == origin && l.To != want {
			return id
		}
	}
	return 0
}
