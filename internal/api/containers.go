package api

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/docker"
	"github.com/giovi321/panopticon/internal/state"
)

// containerOut is one container of GET /api/containers.
type containerOut struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	State string `json:"state"` // node state: up, down, unknown
	// Docker is the engine's state word: running, exited, restarting...
	Docker string `json:"docker"`
	// Health is healthy, unhealthy or "" without a healthcheck.
	Health        string    `json:"health"`
	Restarting    bool      `json:"restarting"`
	Image         string    `json:"image"`
	Update        *bool     `json:"update"`
	RestartCount  *int      `json:"restartCount"`
	ExitCode      *int      `json:"exitCode"`
	RestartPolicy string    `json:"restartPolicy,omitempty"`
	Started       string    `json:"started,omitempty"`
	Detail        string    `json:"detail"`
	GoneSince     time.Time `json:"goneSince,omitzero"`
	Issues        int       `json:"issues"`
	FoldedInto    *int64    `json:"foldedInto"`
}

type stackOut struct {
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	State      string         `json:"state"`
	Stack      string         `json:"stack"` // up, degraded, down, stopped
	Total      int            `json:"total"`
	Running    int            `json:"running"`
	Unhealthy  int            `json:"unhealthy"`
	Detail     string         `json:"detail"`
	GoneSince  time.Time      `json:"goneSince,omitzero"`
	Issues     int            `json:"issues"`
	FoldedInto *int64         `json:"foldedInto"`
	Containers []containerOut `json:"containers"`
}

type containerHostOut struct {
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	State      string         `json:"state"`
	Stacks     []stackOut     `json:"stacks"`
	Containers []containerOut `json:"containers"`
}

type itemSet map[string]state.Item

func (m itemSet) text(k string) string { return m[k].Value }

func (m itemSet) truth(k string) (bool, bool) {
	it, ok := m[k]
	if !ok || it.Num == nil {
		return false, false
	}
	return *it.Num == 1, true
}

func (m itemSet) num(k string) *int {
	it, ok := m[k]
	if !ok || it.Num == nil {
		return nil
	}
	v := int(*it.Num)
	return &v
}

func itemsByKey(items []state.Item) itemSet {
	out := make(itemSet, len(items))
	for _, it := range items {
		out[it.Key] = it
	}
	return out
}

// dockerDetail is the short state phrase of a container or stack node, as
// the map sign and the Status rows show it; "" for anything else, and for a
// running, healthy container (quiet when healthy).
func dockerDetail(n state.Node, items itemSet) string {
	if !n.GoneSince.IsZero() {
		return "gone"
	}
	switch n.Kind {
	case docker.KindContainer:
		if r, _ := items.truth(docker.KeyRestarting); r {
			return "restarting"
		}
		if h, ok := items.truth(docker.KeyHealthy); ok && !h {
			return "unhealthy"
		}
		st := items.text(docker.KeyState)
		if st == "" || st == "running" {
			return ""
		}
		if code := items.num(docker.KeyExitCode); st == "exited" && code != nil {
			return fmt.Sprintf("exited (%d)", *code)
		}
		return st
	case docker.KindStack:
		total, running, unhealthy := items.num(docker.KeyStackContainers), items.num(docker.KeyStackRunning), items.num(docker.KeyStackUnhealthy)
		if total == nil || running == nil {
			return ""
		}
		parts := []string{fmt.Sprintf("%d of %d running", *running, *total)}
		if unhealthy != nil && *unhealthy > 0 {
			parts = append(parts, fmt.Sprintf("%d unhealthy", *unhealthy))
		}
		return strings.Join(parts, ", ")
	}
	return ""
}

func (s *Server) containerView(n state.Node, items itemSet, open map[string]int, folded map[string]int64) containerOut {
	c := containerOut{ID: n.ID, Name: n.Name, State: s.State.NodeState(n), Docker: items.text(docker.KeyState),
		Image: items.text(docker.KeyImage), RestartCount: items.num(docker.KeyRestartCount),
		ExitCode: items.num(docker.KeyExitCode), RestartPolicy: items.text(docker.KeyRestartPolicy),
		Started: items.text(docker.KeyStarted), Detail: dockerDetail(n, items), GoneSince: n.GoneSince,
		Issues: open[n.ID]}
	if h, ok := items.truth(docker.KeyHealthy); ok {
		c.Health = "unhealthy"
		if h {
			c.Health = "healthy"
		}
	}
	c.Restarting, _ = items.truth(docker.KeyRestarting)
	if u, ok := items.truth(docker.KeyUpdate); ok {
		c.Update = &u
	}
	if pid, ok := folded[n.ID]; ok {
		c.FoldedInto = &pid
	}
	return c
}

// containers serves GET /api/containers: per host, its compose stacks with
// their containers, then the containers without a compose project.
func (s *Server) containers(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.ContainerList(""))
}

// ContainerList is the answer of GET /api/containers, limited to one host
// when node is set; the MCP tool list_containers calls it.
func (s *Server) ContainerList(node string) map[string]any {
	open, folded := s.summary()
	all := s.State.Items("")
	byNode := map[string][]state.Item{}
	for _, it := range all {
		byNode[it.Node] = append(byNode[it.Node], it)
	}
	hosts := map[string]*containerHostOut{}
	stacks := map[string]*stackOut{}
	host := func(id string) *containerHostOut {
		h := hosts[id]
		if h == nil {
			h = &containerHostOut{ID: id, Name: id, State: "unknown", Stacks: []stackOut{}, Containers: []containerOut{}}
			if n, ok := s.State.Node(id); ok {
				h.Name, h.State = n.Name, s.State.NodeState(n)
			}
			hosts[id] = h
		}
		return h
	}
	nodes := s.State.Nodes()
	for _, n := range nodes {
		if n.Source != docker.Source || n.Kind != docker.KindStack || n.Parent == "" {
			continue
		}
		items := itemsByKey(byNode[n.ID])
		so := &stackOut{ID: n.ID, Name: n.Name, State: s.State.NodeState(n), Stack: items.text(docker.KeyStackState),
			Detail: dockerDetail(n, items), GoneSince: n.GoneSince, Issues: open[n.ID], Containers: []containerOut{}}
		if v := items.num(docker.KeyStackContainers); v != nil {
			so.Total = *v
		}
		if v := items.num(docker.KeyStackRunning); v != nil {
			so.Running = *v
		}
		if v := items.num(docker.KeyStackUnhealthy); v != nil {
			so.Unhealthy = *v
		}
		if pid, ok := folded[n.ID]; ok {
			so.FoldedInto = &pid
		}
		stacks[n.ID] = so
		host(n.Parent)
	}
	for _, n := range nodes {
		if n.Source != docker.Source || n.Kind != docker.KindContainer || n.Parent == "" {
			continue
		}
		items := itemsByKey(byNode[n.ID])
		c := s.containerView(n, items, open, folded)
		if p := items.text(docker.KeyProject); p != "" {
			if so := stacks[docker.StackID(n.Parent, p)]; so != nil {
				so.Containers = append(so.Containers, c)
				continue
			}
		}
		h := host(n.Parent)
		h.Containers = append(h.Containers, c)
	}
	for _, so := range stacks {
		n, _ := s.State.Node(so.ID)
		h := host(n.Parent)
		sort.Slice(so.Containers, func(i, j int) bool { return so.Containers[i].Name < so.Containers[j].Name })
		h.Stacks = append(h.Stacks, *so)
	}
	out := make([]containerHostOut, 0, len(hosts))
	for _, h := range hosts {
		sort.Slice(h.Stacks, func(i, j int) bool { return h.Stacks[i].Name < h.Stacks[j].Name })
		sort.Slice(h.Containers, func(i, j int) bool { return h.Containers[i].Name < h.Containers[j].Name })
		out = append(out, *h)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	sugg := []docker.Suggestion{}
	if s.Containers != nil {
		sugg = s.Containers.Suggestions()
	}
	if node != "" {
		kept := out[:0]
		for _, h := range out {
			if h.ID == node {
				kept = append(kept, h)
			}
		}
		out = kept
	}
	return map[string]any{"hosts": out, "suggestions": sugg}
}
