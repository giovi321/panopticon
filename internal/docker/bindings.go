package docker

import (
	"sort"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

// Entity is one container or compose stack as the Docker source knows it:
// the one place a binding provider lists them from.
type Entity struct {
	// ID is the node id: <host>.<name> or <host>.stack.<project>
	// (ContainerID, StackID).
	ID      string `json:"id"`
	Kind    string `json:"kind"` // container or stack
	Name    string `json:"name"` // container name or project
	Host    string `json:"host"`
	Project string `json:"project,omitempty"`
	Service string `json:"service,omitempty"`
	// State is the node state (up, down, unknown); Docker the engine's word
	// for a container (running, exited...) or the stack state (up,
	// degraded, down, stopped).
	State     string    `json:"state"`
	Docker    string    `json:"docker"`
	GoneSince time.Time `json:"goneSince,omitzero"`
}

// Entities lists every container and stack node the Docker source reports,
// gone ones included, sorted by id.
func Entities(st *state.State) []Entity {
	var out []Entity
	for _, n := range st.Nodes() {
		if n.Source != Source || (n.Kind != KindContainer && n.Kind != KindStack) {
			continue
		}
		e := Entity{ID: n.ID, Kind: n.Kind, Name: n.Name, Host: n.Parent, State: st.NodeState(n), GoneSince: n.GoneSince}
		for _, it := range st.Items(n.ID) {
			switch it.Key {
			case KeyProject:
				e.Project = it.Value
			case KeyService:
				e.Service = it.Value
			case KeyState, KeyStackState:
				e.Docker = it.Value
			}
		}
		if n.Kind == KindStack {
			e.Project = n.Name
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Suggestion proposes that a hand-made or imported map node be bound to a
// container or stack the Docker source found under the same name. Nothing
// is merged: the operator confirms (the map-node bindings).
type Suggestion struct {
	Node   string    `json:"node"`   // the manual node
	Entity string    `json:"entity"` // the container or stack node
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

// manualIndex maps lowercased ids and names of the manual nodes (map and
// import) to their ids.
func manualIndex(st *state.State) map[string][]string {
	idx := map[string][]string{}
	for _, n := range st.Nodes() {
		if n.Origin != state.OriginManual || n.Source == Source {
			continue
		}
		keys := []string{strings.ToLower(n.ID)}
		if l := strings.ToLower(n.Name); l != keys[0] {
			keys = append(keys, l)
		}
		for _, k := range keys {
			idx[k] = append(idx[k], n.ID)
		}
	}
	return idx
}

// suggest records a suggestion for each manual node whose id or name equals
// one of the names (container name, compose service, project), ignoring
// case. Called with t.mu held.
func (t *Tracker) suggest(idx map[string][]string, entity string, names ...string) {
	for _, name := range names {
		if name == "" {
			continue
		}
		for _, node := range idx[strings.ToLower(name)] {
			if node == entity {
				continue
			}
			key := node + ">" + entity
			if _, ok := t.suggestions[key]; ok {
				continue
			}
			t.suggestions[key] = Suggestion{Node: node, Entity: entity, At: t.Now(),
				Reason: "same name as " + name}
		}
	}
}

// Suggestions lists the open binding suggestions, by node.
func (t *Tracker) Suggestions() []Suggestion {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]Suggestion, 0, len(t.suggestions))
	for _, s := range t.suggestions {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Node != out[j].Node {
			return out[i].Node < out[j].Node
		}
		return out[i].Entity < out[j].Entity
	})
	return out
}

// DropSuggestion removes a suggestion once the owner decided on it.
func (t *Tracker) DropSuggestion(node, entity string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.suggestions, node+">"+entity)
}

// dropSuggestionsOf removes the suggestions naming a forgotten node.
func (t *Tracker) dropSuggestionsOf(id string) {
	for k, s := range t.suggestions {
		if s.Node == id || s.Entity == id {
			delete(t.suggestions, k)
		}
	}
}
