package topo

import (
	"fmt"
	"strings"

	"github.com/giovi321/panopticon/internal/state"
)

// OriginAgent marks a link drawn from a server-status-go manifest.
const OriginAgent = "agent"

// ApplyManifest fills a node from its server-status-go agent's manifest, the
// way the import does: every declaration is applied at most once and recorded
// by key ("agent:<node>:<field>=<value>"), so the map always wins.
//
//   - kind, address and doc are set when the node has none (kind also when it
//     is still the "host" every reported node starts with); a value already
//     set on the map stays, and the declaration is recorded as seen
//   - each tag is added when missing; a tag removed on the map stays removed
//   - parent draws a runs_on link to it, creating the parent as a manual
//     host node when it is not on the map yet. When the node already has a
//     runs_on link, nothing is drawn
//
// A changed declaration (a new parent, another doc) has a new key and is
// applied again under the same rules.
func (m *Map) ApplyManifest(node string, mf state.AgentManifest) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, ok := m.st.Node(node)
	if !ok {
		return nil
	}
	done, err := m.repo.ImportKeys()
	if err != nil {
		return err
	}
	var keys []string
	key := func(field, value string) (string, bool) {
		k := "agent:" + node + ":" + field + "=" + value
		return k, done[k]
	}
	changed := false
	if mf.Kind != "" && checkKind(mf.Kind) == nil {
		if k, seen := key("kind", mf.Kind); !seen {
			if n.Kind == "" || (n.Kind == "host" && mf.Kind != "host") {
				n.Kind, changed = mf.Kind, true
			}
			keys = append(keys, k)
		}
	}
	if a, err := checkAddress(mf.Address); err == nil && a != "" {
		if k, seen := key("address", a); !seen {
			if n.Address == "" {
				n.Address, changed = a, true
			}
			keys = append(keys, k)
		}
	}
	if d, err := checkDoc(mf.Doc); err == nil && d != "" {
		if k, seen := key("doc", d); !seen {
			if n.Doc == "" {
				n.Doc, changed = d, true
			}
			keys = append(keys, k)
		}
	}
	if tags, err := checkTags(mf.Tags); err == nil {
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
	if p := strings.TrimSpace(mf.Parent); p != "" && p != node {
		if k, seen := key("runs_on", p); !seen {
			drawn, err := m.agentParentLocked(node, p)
			if err != nil {
				linkErr = fmt.Errorf("runs_on %s: %w", p, err)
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

// agentParentLocked draws node runs_on parent and reports whether it drew
// anything. A node that already runs on something keeps its link.
func (m *Map) agentParentLocked(node, parent string) (bool, error) {
	if err := ValidID(parent); err != nil {
		return false, err
	}
	for _, l := range m.links {
		if l.From == node && l.Type == RunsOn {
			return false, nil
		}
	}
	if !m.hasNode(parent) {
		if err := m.saveNode(state.Node{ID: parent, Name: parent, Kind: "host", Origin: state.OriginManual}); err != nil {
			return false, err
		}
	}
	_, err := m.insertLinkLocked(Link{From: node, To: parent, Type: RunsOn, FailurePasses: true,
		Note: "agent: server-status-go manifest of " + node, Origin: OriginAgent})
	if err != nil {
		return false, err
	}
	return true, nil
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}
