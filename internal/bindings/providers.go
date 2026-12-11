package bindings

import (
	"regexp"
	"sort"
	"strings"

	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/state"
)

// nodeName is the display name of a node, or its id.
func nodeName(st *state.State, id string) string {
	if n, ok := st.Node(id); ok && n.Name != "" {
		return n.Name
	}
	return id
}

func valueText(it state.Item) string {
	if it.Value == "" {
		return "no value yet"
	}
	v := it.Value
	if len(v) > 60 {
		v = v[:57] + "..."
	}
	if it.Unit != "" {
		return v + " " + it.Unit
	}
	return v
}

// ownItems lists a node's items without the probes' ones, which belong to
// the probe provider.
func ownItems(st *state.State, node string) []state.Item {
	var out []state.Item
	for _, it := range st.Items(node) {
		if it.Source != state.SourceProbe {
			out = append(out, it)
		}
	}
	return out
}

// ---------------------------------------------------------------- agent

// AgentHosts lists the hosts a server-status-go agent reports. A bound
// node reads the host's own state.
type AgentHosts struct{ St *state.State }

func (AgentHosts) ID() string    { return "agent" }
func (AgentHosts) Label() string { return "Agent hosts" }

func (p AgentHosts) entity(n state.Node) Entity {
	kind := n.Kind
	if kind == "" {
		kind = "host"
	}
	return Entity{Ref: "agent:" + n.ID, Provider: "agent", Kind: kind, Label: n.Name, Detail: kind,
		State: p.St.NodeState(n), Node: n.ID, Match: []string{n.ID, integrations.Slug(n.Name)}}
}

func (p AgentHosts) List(q string) []Entity {
	var out []Entity
	for _, n := range p.St.Nodes() {
		if n.Source == state.SourceServerStatus && contains(q, n.ID, n.Name, n.Kind) {
			out = append(out, p.entity(n))
		}
	}
	return out
}

func (p AgentHosts) Resolve(id string) (Resolved, bool) {
	n, ok := p.St.Node(id)
	if !ok || n.Source != state.SourceServerStatus {
		return Resolved{Entity: Entity{Ref: "agent:" + id, Provider: "agent", Kind: "host", Label: id, State: "unknown"}}, false
	}
	return Resolved{Entity: p.entity(n), Items: ownItems(p.St, id)}, true
}

func (AgentHosts) Follow(id string) *state.Follow {
	return &state.Follow{Node: id, Rank: state.RankFromSource}
}

// ---------------------------------------------------------------- items

// HostItems lists every item of every node, the probes' aside. A bound
// node reads the item: a bool is up when true, down when false; any other
// value is up while it is fresh.
type HostItems struct{ St *state.State }

func (HostItems) ID() string    { return "item" }
func (HostItems) Label() string { return "Host items" }

func (p HostItems) entity(it state.Item) Entity {
	st, _ := p.St.FollowState(state.Follow{Node: it.Node, Key: it.Key, Rank: state.RankFromSource})
	label := it.Name
	if label == "" || label == it.Key {
		label = it.Key
	}
	return Entity{Ref: "item:" + it.ID, Provider: "item", Kind: "item", Label: label, Group: nodeName(p.St, it.Node),
		State: st, Detail: it.Key + " · " + valueText(it), Node: it.Node}
}

func (p HostItems) List(q string) []Entity {
	names := map[string]string{}
	for _, n := range p.St.Nodes() {
		names[n.ID] = n.Name
	}
	var out []Entity
	for _, it := range p.St.Items("") {
		if it.Source == state.SourceProbe || !contains(q, it.ID, it.Name, names[it.Node]) {
			continue
		}
		out = append(out, p.entity(it))
	}
	return out
}

func splitItem(id string) (node, key string, ok bool) {
	node, key, ok = strings.Cut(id, "/")
	return node, key, ok && node != "" && key != ""
}

func (p HostItems) Resolve(id string) (Resolved, bool) {
	node, key, ok := splitItem(id)
	missing := Resolved{Entity: Entity{Ref: "item:" + id, Provider: "item", Kind: "item", Label: key, Group: nodeName(p.St, node), State: "unknown", Node: node}}
	if !ok {
		return missing, false
	}
	for _, it := range p.St.Items(node) {
		if it.Key == key {
			return Resolved{Entity: p.entity(it), Items: []state.Item{it}}, true
		}
	}
	return missing, false
}

func (HostItems) Follow(id string) *state.Follow {
	node, key, ok := splitItem(id)
	if !ok {
		return nil
	}
	return &state.Follow{Node: node, Key: key, Rank: state.RankFromSource}
}

// ---------------------------------------------------------------- units

// FailedListKey is the server-status-go item whose attributes list the
// failed systemd units.
const FailedListKey = state.FailedListKey

// SystemdUnits lists systemd units of the agent hosts. The agent reports
// only the failed ones, so a unit is listed when it is failed now, or when
// the search names a unit ("nextcloud.service") on a host that reports its
// failed-unit list. A bound node reads down while the unit is failed, up
// once the agent has reported it failed and it has left the list, and
// unknown while the agent has never reported it (DECISIONS 2026-12-08).
type SystemdUnits struct{ St *state.State }

func (SystemdUnits) ID() string    { return "unit" }
func (SystemdUnits) Label() string { return "Systemd units" }

var unitName = regexp.MustCompile(`^[A-Za-z0-9@:._\\-]+\.(service|socket|timer|mount|path|target)$`)

func unitBase(u string) string {
	if i := strings.LastIndex(u, "."); i > 0 {
		return u[:i]
	}
	return u
}

func (p SystemdUnits) entity(host, unit string) Entity {
	st, _ := p.St.FollowState(state.Follow{Node: host, Key: FailedListKey, Unit: unit, Rank: state.RankFromSource})
	detail := "not in the failed-unit list"
	if st == "down" {
		detail = "failed"
	}
	notReported := !p.St.UnitReported(host, unit)
	if st == "unknown" && notReported {
		detail = "not reported by the agent"
	}
	return Entity{Ref: "unit:" + host + "/" + unit, Provider: "unit", Kind: "unit", Label: unit, Group: nodeName(p.St, host),
		State: st, Detail: detail, Node: host, Match: []string{unitBase(unit)}, NotReported: st != "down" && notReported}
}

// hosts lists the nodes that report the failed-unit list, with it.
func (p SystemdUnits) hosts() map[string]state.Item {
	out := map[string]state.Item{}
	for _, it := range p.St.Items("") {
		if it.Key == FailedListKey {
			out[it.Node] = it
		}
	}
	return out
}

func (p SystemdUnits) List(q string) []Entity {
	hosts := p.hosts()
	ids := make([]string, 0, len(hosts))
	for h := range hosts {
		ids = append(ids, h)
	}
	sort.Strings(ids)
	typed := strings.TrimSpace(q)
	var out []Entity
	for _, h := range ids {
		named := false
		for _, u := range state.UnitsOf(hosts[h].Attributes) {
			if contains(q, u, h, nodeName(p.St, h)) {
				out = append(out, p.entity(h, u))
			}
			named = named || strings.EqualFold(u, typed)
		}
		if !named && unitName.MatchString(typed) {
			out = append(out, p.entity(h, typed))
		}
	}
	return out
}

func (p SystemdUnits) Resolve(id string) (Resolved, bool) {
	host, unit, ok := splitItem(id)
	if !ok {
		return Resolved{Entity: Entity{Ref: "unit:" + id, Provider: "unit", Kind: "unit", Label: id, State: "unknown"}}, false
	}
	e := p.entity(host, unit)
	it, ok := p.hosts()[host]
	if !ok {
		e.State, e.Detail = "unknown", ""
		return Resolved{Entity: e}, false
	}
	return Resolved{Entity: e, Items: []state.Item{it}}, true
}

func (SystemdUnits) Follow(id string) *state.Follow {
	host, unit, ok := splitItem(id)
	if !ok {
		return nil
	}
	return &state.Follow{Node: host, Key: FailedListKey, Unit: unit, Rank: state.RankFromSource}
}

// ---------------------------------------------------------------- probes

// Probes lists Panopticon's own probes: items "probe/<id>/up" written by
// the probe scheduler. A bound node reads up while the probe answers.
type Probes struct{ St *state.State }

func (Probes) ID() string    { return "probe" }
func (Probes) Label() string { return "Probes" }

func probeKey(key string) (string, bool) {
	if !strings.HasPrefix(key, "probe/") || !strings.HasSuffix(key, "/up") {
		return "", false
	}
	id := strings.TrimSuffix(strings.TrimPrefix(key, "probe/"), "/up")
	return id, id != ""
}

func (p Probes) entity(it state.Item, id string) Entity {
	st, _ := p.St.FollowState(state.Follow{Node: it.Node, Key: it.Key, Rank: state.RankProbe})
	label := it.Name
	if label == "" || label == it.Key {
		label = id + " probe"
	}
	return Entity{Ref: "probe:" + it.Node + "/" + id, Provider: "probe", Kind: "probe", Label: label, Group: nodeName(p.St, it.Node),
		State: st, Detail: it.Key, Node: it.Node}
}

func (p Probes) List(q string) []Entity {
	var out []Entity
	for _, it := range p.St.Items("") {
		id, ok := probeKey(it.Key)
		if !ok || it.Source != state.SourceProbe || !contains(q, it.Node, id, it.Name, nodeName(p.St, it.Node)) {
			continue
		}
		out = append(out, p.entity(it, id))
	}
	return out
}

func (p Probes) Resolve(id string) (Resolved, bool) {
	node, pid, ok := splitItem(id)
	if ok {
		for _, it := range p.St.Items(node) {
			if it.Key == "probe/"+pid+"/up" {
				return Resolved{Entity: p.entity(it, pid), Items: []state.Item{it}}, true
			}
		}
	}
	return Resolved{Entity: Entity{Ref: "probe:" + id, Provider: "probe", Kind: "probe", Label: pid + " probe", Group: nodeName(p.St, node),
		State: "unknown", Node: node}}, false
}

func (Probes) Follow(id string) *state.Follow {
	node, pid, ok := splitItem(id)
	if !ok {
		return nil
	}
	return &state.Follow{Node: node, Key: "probe/" + pid + "/up", Rank: state.RankProbe}
}

// ---------------------------------------------------------------- docker

// DockerSource is the source of the container and stack nodes (docs/PLAN.md
// K0): they come from the agent's container list, so they rank
// as the agent.
const DockerSource = "docker"

// Docker lists the container and compose stack nodes the Docker source
// reports. It reads the state only, so it works before and after the
// Docker package's own listing (docker.Entities) is merged; that listing
// can replace List here to add the engine's own word for the state.
type Docker struct{ St *state.State }

func (Docker) ID() string    { return "docker" }
func (Docker) Label() string { return "Docker" }

func (p Docker) entity(n state.Node) Entity {
	group := n.Parent
	if group == "" {
		group, _, _ = strings.Cut(n.ID, ".")
	}
	return Entity{Ref: "docker:" + n.ID, Provider: "docker", Kind: n.Kind, Label: n.Name, Group: nodeName(p.St, group),
		State: p.St.NodeState(n), Node: n.ID, Match: []string{integrations.Slug(n.Name)}}
}

func dockerNode(n state.Node) bool {
	return n.Source == DockerSource && (n.Kind == "container" || n.Kind == "stack")
}

func (p Docker) List(q string) []Entity {
	var out []Entity
	for _, n := range p.St.Nodes() {
		if dockerNode(n) && contains(q, n.ID, n.Name, n.Kind, n.Parent) {
			out = append(out, p.entity(n))
		}
	}
	return out
}

func (p Docker) Resolve(id string) (Resolved, bool) {
	n, ok := p.St.Node(id)
	if !ok || !dockerNode(n) {
		return Resolved{Entity: Entity{Ref: "docker:" + id, Provider: "docker", Kind: "container", Label: id, State: "unknown"}}, false
	}
	return Resolved{Entity: p.entity(n), Items: ownItems(p.St, id)}, true
}

func (Docker) Follow(id string) *state.Follow {
	return &state.Follow{Node: id, Rank: state.RankAgent}
}

// ---------------------------------------------------------------- integrations

// Objects is what the integration provider needs from the manager.
type Objects interface {
	Objects() []integrations.Object
	Decide(id string, ds []integrations.Decision, who string) ([]integrations.Binding, error)
}

// Integrations lists the objects every integration instance has reported
// (integration_bindings): Home Assistant devices, Proxmox nodes and guests,
// anything a future type reports, with no code per type. The binding lives
// in integration_bindings: binding maps the object to the node, and the
// instance then writes its items and availability onto that node.
type Integrations struct {
	M  Objects
	St *state.State
}

func (Integrations) ID() string    { return "integration" }
func (Integrations) Label() string { return "Integrations" }

func objectID(o integrations.Object) string { return o.Instance + "/" + o.Ext }

func (p Integrations) entity(o integrations.Object) Entity {
	label := o.ExtName
	if label == "" {
		label = o.Ext
	}
	kind := o.ExtKind
	if kind == "" {
		kind = "object"
	}
	e := Entity{Ref: "integration:" + objectID(o), Provider: "integration", Kind: kind, Label: label, Group: o.InstanceName,
		State: "unknown", Match: []string{integrations.Slug(label)}}
	switch o.State {
	case integrations.BindActive:
		if n, ok := p.St.Node(o.NodeID); ok {
			e.State = p.St.NodeState(n)
		}
		e.Node, e.Detail = o.NodeID, "on "+nodeName(p.St, o.NodeID)
		e.BoundTo = []string{o.NodeID}
	case integrations.BindProposed:
		e.Detail = "in the discovery inbox"
	case integrations.BindIgnored:
		e.Detail = "ignored in the inbox"
	case integrations.BindGone:
		e.Detail = "gone since " + o.GoneSince.UTC().Format("2006-01-02 15:04") + " UTC"
		if o.NodeID != "" {
			e.BoundTo = []string{o.NodeID}
		}
	}
	return e
}

func (p Integrations) List(q string) []Entity {
	var out []Entity
	for _, o := range p.M.Objects() {
		if contains(q, o.Ext, o.ExtName, o.ExtKind, o.InstanceName, o.Instance, o.TypeName) {
			out = append(out, p.entity(o))
		}
	}
	return out
}

func (p Integrations) find(id string) (integrations.Object, bool) {
	inst, ext, ok := strings.Cut(id, "/")
	if !ok {
		return integrations.Object{}, false
	}
	for _, o := range p.M.Objects() {
		if o.Instance == inst && o.Ext == ext {
			return o, true
		}
	}
	return integrations.Object{}, false
}

// Resolve: a gone object, or one whose instance was deleted, does not
// exist.
func (p Integrations) Resolve(id string) (Resolved, bool) {
	o, ok := p.find(id)
	if !ok {
		_, ext, _ := strings.Cut(id, "/")
		return Resolved{Entity: Entity{Ref: "integration:" + id, Provider: "integration", Kind: "object", Label: ext, State: "unknown"}}, false
	}
	r := Resolved{Entity: p.entity(o)}
	if o.State == integrations.BindActive {
		for _, it := range p.St.Items(o.NodeID) {
			if it.Source == state.SourceIntegrationPrefix+o.Instance {
				r.Items = append(r.Items, it)
			}
		}
	}
	return r, o.State != integrations.BindGone
}

func (Integrations) Follow(string) *state.Follow { return nil }

func (p Integrations) Bind(id, node, who string) error {
	inst, ext, ok := strings.Cut(id, "/")
	if !ok {
		return ErrInvalid
	}
	_, err := p.M.Decide(inst, []integrations.Decision{{Ext: ext, Action: "map", Node: node}}, who)
	return err
}

// Unbind puts the object back in the instance's discovery inbox, so it is
// not bound again without a decision.
func (p Integrations) Unbind(id, node, who string) error {
	inst, ext, ok := strings.Cut(id, "/")
	if !ok {
		return ErrInvalid
	}
	o, found := p.find(id)
	if !found || o.NodeID != node {
		return nil
	}
	_, err := p.M.Decide(inst, []integrations.Decision{{Ext: ext, Action: "reset"}}, who)
	return err
}

func (p Integrations) Bound() map[string][]string {
	out := map[string][]string{}
	for _, o := range p.M.Objects() {
		if o.NodeID != "" && (o.State == integrations.BindActive || o.State == integrations.BindGone) {
			out[o.NodeID] = append(out[o.NodeID], objectID(o))
		}
	}
	return out
}

// Proposals are the inbox objects proposed for an existing node on a name,
// id or address match.
func (p Integrations) Proposals() map[string][]string {
	out := map[string][]string{}
	for _, o := range p.M.Objects() {
		if o.State != integrations.BindProposed || o.ProposedNode == "" || o.Proposal == integrations.ProposeNew {
			continue
		}
		if _, ok := p.St.Node(o.ProposedNode); ok {
			out[o.ProposedNode] = append(out[o.ProposedNode], objectID(o))
		}
	}
	return out
}
