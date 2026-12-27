package engine

import (
	"maps"
	"slices"
)

// RuleCover says which enabled rule pages for the item key of a node: "item"
// and the name of a threshold rule that watches it, else, when affects (the
// item decides the node's availability), "availability" and the name of an
// availability rule that watches the node, else "none". Of several rules of
// one kind the lowest id is named.
func (e *Engine) RuleCover(node, key string, affects bool) (kind, name string) {
	n, ok := e.st.Node(node)
	if !ok {
		return "none", ""
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	kind = "none"
	for _, id := range slices.Sorted(maps.Keys(e.rules)) {
		r := e.rules[id]
		switch {
		case !r.Enabled:
		case r.Selects(n.ID, n.Kind, n.Tags, key):
			return "item", r.Name
		case affects && kind == "none" && r.Type == TypeAvailability && r.matchesNode(n.ID, n.Kind, n.Tags):
			kind, name = "availability", r.Name
		}
	}
	return kind, name
}
