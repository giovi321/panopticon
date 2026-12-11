package topo

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/giovi321/panopticon/internal/state"
)

// DepFile is the part of an outage-dependencies.json file the import
// reads. Everything else in the file is ignored; docs/PLAN.md A5
// lists what is not carried over and why.
type DepFile struct {
	Version   int                    `json:"version"`
	Hosts     map[string]DepHost     `json:"hosts"`
	Groups    map[string]DepGroup    `json:"groups"`
	Workflows map[string]DepWorkflow `json:"n8n_workflows"`
}

type DepHost struct {
	Address *string `json:"address"`
	Path    string  `json:"path"`
	Probe   string  `json:"probe"`
	Parent  string  `json:"parent"`
	Via     string  `json:"via"`
	Group   string  `json:"group"`
}

type DepGroup struct {
	Label string `json:"label"`
}

type DepWorkflow struct {
	Name      string   `json:"name"`
	DependsOn []string `json:"depends_on"`
	Service   string   `json:"service"`
}

// ParseDepFile reads outage-dependencies.json.
func ParseDepFile(b []byte) (DepFile, error) {
	var f DepFile
	if err := json.Unmarshal(b, &f); err != nil {
		return f, invalid("body: not an outage-dependencies.json file: %v", err)
	}
	if f.Version != 1 {
		return f, invalid("version: %d is not supported, expected 1", f.Version)
	}
	if len(f.Hosts) == 0 {
		return f, invalid("hosts: the file lists no hosts")
	}
	return f, nil
}

// PlanNode and PlanLink carry the key the import records once it has
// created or claimed the entry.
type PlanNode struct {
	Key  string
	Node state.Node
}

type PlanLink struct {
	Key  string
	Link Link
}

type Plan struct {
	Nodes []PlanNode
	Links []PlanLink
}

func nodeKey(id string) string { return "node:" + id }

func linkKey(l Link) string { return "link:" + l.From + ">" + l.To + ":" + l.Type }

// BuildPlan maps the file to nodes and links:
//
//   - every host becomes a node of kind host with its address and tags
//     path:<path>, probe:<probe> (local or none only) and group:<group>
//   - parent becomes a runs_on link; via, when it differs from parent, a
//     network_via link
//   - every group becomes a node of kind network, named by its label, and
//     its hosts get a network_via link to it
//   - every n8n workflow service becomes a node of kind service with a
//     runs_on link to each host it depends on
func BuildPlan(f DepFile) (Plan, error) {
	var p Plan
	hostIDs := make([]string, 0, len(f.Hosts))
	for id := range f.Hosts {
		hostIDs = append(hostIDs, id)
	}
	sort.Strings(hostIDs)
	known := map[string]bool{}
	for _, id := range hostIDs {
		if err := ValidID(id); err != nil {
			return p, invalid("hosts: %v", err)
		}
		h := f.Hosts[id]
		n := state.Node{ID: id, Name: id, Kind: "host", Origin: state.OriginManual}
		if h.Address != nil {
			n.Address = strings.TrimSpace(*h.Address)
		}
		if h.Path != "" {
			n.Tags = append(n.Tags, "path:"+h.Path)
		}
		if h.Probe == "local" || h.Probe == "none" {
			n.Tags = append(n.Tags, "probe:"+h.Probe)
		}
		if h.Group != "" {
			n.Tags = append(n.Tags, "group:"+h.Group)
		}
		p.Nodes = append(p.Nodes, PlanNode{Key: nodeKey(id), Node: n})
		known[id] = true
	}

	groupIDs := make([]string, 0, len(f.Groups))
	for id := range f.Groups {
		groupIDs = append(groupIDs, id)
	}
	sort.Strings(groupIDs)
	for _, id := range groupIDs {
		if err := ValidID(id); err != nil {
			return p, invalid("groups: %v", err)
		}
		if known[id] {
			return p, invalid("groups: %q is also a host", id)
		}
		name := strings.TrimSpace(f.Groups[id].Label)
		if name == "" {
			name = id
		}
		p.Nodes = append(p.Nodes, PlanNode{Key: nodeKey(id), Node: state.Node{ID: id, Name: name, Kind: "network", Origin: state.OriginManual}})
		known[id] = true
	}

	link := func(from, to, typ, note string) error {
		if !known[to] {
			return invalid("%s: %s names %q, which is neither a host nor a group in the file", from, typ, to)
		}
		l := Link{From: from, To: to, Type: typ, FailurePasses: DefaultPasses(typ), Note: note, Origin: OriginImport}
		p.Links = append(p.Links, PlanLink{Key: linkKey(l), Link: l})
		return nil
	}
	for _, id := range hostIDs {
		h := f.Hosts[id]
		if h.Parent != "" {
			if err := link(id, h.Parent, RunsOn, "import: hosts."+id+".parent"); err != nil {
				return p, err
			}
		}
		if h.Via != "" && h.Via != h.Parent {
			if err := link(id, h.Via, NetworkVia, "import: hosts."+id+".via (path "+h.Path+")"); err != nil {
				return p, err
			}
		}
		if h.Group != "" {
			if _, ok := f.Groups[h.Group]; !ok {
				return p, invalid("hosts.%s.group: no group %q in the file", id, h.Group)
			}
			if err := link(id, h.Group, NetworkVia, "import: hosts."+id+".group"); err != nil {
				return p, err
			}
		}
	}

	// Services from the n8n workflows: service -> host -> workflow names.
	type svcHost struct{ svc, host string }
	names := map[svcHost][]string{}
	for wid, w := range f.Workflows {
		svc := strings.TrimSpace(w.Service)
		if svc == "" {
			continue
		}
		for _, h := range w.DependsOn {
			name := w.Name
			if name == "" {
				name = wid
			}
			names[svcHost{svc, h}] = append(names[svcHost{svc, h}], name)
		}
	}
	pairs := make([]svcHost, 0, len(names))
	for k := range names {
		pairs = append(pairs, k)
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].svc != pairs[j].svc {
			return pairs[i].svc < pairs[j].svc
		}
		return pairs[i].host < pairs[j].host
	})
	services := map[string]bool{}
	for _, k := range pairs {
		if !services[k.svc] {
			if err := ValidID(k.svc); err != nil {
				return p, invalid("n8n_workflows service: %v", err)
			}
			if known[k.svc] {
				return p, invalid("n8n_workflows: service %q is also a host or group", k.svc)
			}
			p.Nodes = append(p.Nodes, PlanNode{Key: nodeKey(k.svc), Node: state.Node{ID: k.svc, Name: k.svc, Kind: "service", Origin: state.OriginManual}})
			services[k.svc] = true
		}
		wf := names[k]
		sort.Strings(wf)
		known[k.svc] = true
		if err := link(k.svc, k.host, RunsOn, "import: n8n_workflows ("+strings.Join(wf, ", ")+")"); err != nil {
			return p, err
		}
	}
	return p, nil
}

// ImportResult says what an import did.
type ImportResult struct {
	NodesCreated []string `json:"nodesCreated"`
	NodesUpdated []string `json:"nodesUpdated"`
	LinksCreated []Link   `json:"linksCreated"`
	// AlreadyImported counts entries a previous import created or claimed;
	// they are left as they are now, edited or deleted.
	AlreadyImported int `json:"alreadyImported"`
	// Skipped names entries that could not be applied, with the reason.
	Skipped []string `json:"skipped"`
}

// Import applies an outage-dependencies.json file. It is idempotent: every
// node and link it creates, or finds already there, is recorded by key, and a
// recorded key is never applied again. So a later run neither duplicates nor
// overwrites what was edited or deleted on the map since.
//
// A node that exists already (reported by server-status-go) keeps its name,
// kind and origin; the import fills only its empty address and tags.
func (m *Map) Import(b []byte) (ImportResult, error) {
	res := ImportResult{NodesCreated: []string{}, NodesUpdated: []string{}, LinksCreated: []Link{}, Skipped: []string{}}
	f, err := ParseDepFile(b)
	if err != nil {
		return res, err
	}
	plan, err := BuildPlan(f)
	if err != nil {
		return res, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	done, err := m.repo.ImportKeys()
	if err != nil {
		return res, err
	}
	now := m.now()
	mark := func(key string) error {
		done[key] = true
		return m.repo.MarkImported([]string{key}, now)
	}
	changed := false
	for _, pn := range plan.Nodes {
		if done[pn.Key] {
			res.AlreadyImported++
			continue
		}
		n := pn.Node
		if cur, ok := m.st.Node(n.ID); ok {
			upd := false
			if cur.Address == "" && n.Address != "" {
				cur.Address, upd = n.Address, true
			}
			if len(cur.Tags) == 0 && len(n.Tags) > 0 {
				cur.Tags, upd = n.Tags, true
			}
			if cur.Kind == "" {
				cur.Kind, upd = n.Kind, true
			}
			if upd {
				if err := m.saveNode(cur); err != nil {
					return res, err
				}
				res.NodesUpdated = append(res.NodesUpdated, n.ID)
				changed = true
			}
		} else {
			if err := m.saveNode(n); err != nil {
				return res, err
			}
			res.NodesCreated = append(res.NodesCreated, n.ID)
			changed = true
		}
		if err := mark(pn.Key); err != nil {
			return res, err
		}
	}
	for _, pl := range plan.Links {
		if done[pl.Key] {
			res.AlreadyImported++
			continue
		}
		l := pl.Link
		exists := false
		for _, o := range m.links {
			if o.From == l.From && o.To == l.To && o.Type == l.Type {
				exists = true
			}
		}
		if exists {
			// Drawn by hand before the import: claim it, leave it as drawn.
			if err := mark(pl.Key); err != nil {
				return res, err
			}
			res.AlreadyImported++
			continue
		}
		saved, err := m.insertLinkLocked(l)
		if err != nil {
			res.Skipped = append(res.Skipped, fmt.Sprintf("%s link %s -> %s: %v", l.Type, l.From, l.To, err))
			continue
		}
		res.LinksCreated = append(res.LinksCreated, saved)
		changed = true
		if err := mark(pl.Key); err != nil {
			return res, err
		}
	}
	if changed {
		m.notifyLocked()
	}
	return res, nil
}
