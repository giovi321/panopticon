package disklayout

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/disks"
	"github.com/giovi321/panopticon/internal/state"
)

// Level words.
const (
	LevelOK       Level = "ok"
	LevelWarning  Level = "warning"
	LevelCritical Level = "critical"
)

// Summary is one line of the host list.
type Summary struct {
	Node     string    `json:"node"`
	Name     string    `json:"name"`
	Kind     string    `json:"kind"`
	State    string    `json:"state"`            // the node state, as GET /api/hosts gives it
	Parent   string    `json:"parent,omitempty"` // the hypervisor, for a guest
	Reported bool      `json:"reported"`
	AsOf     time.Time `json:"asOf,omitzero"`
	Complete bool      `json:"complete"`
	Error    string    `json:"error,omitempty"`
	Disks    int       `json:"diskCount"` // physical disks only
	// VirtualDisks counts the virtual disks the stacks show.
	VirtualDisks int  `json:"virtualDiskCount,omitempty"`
	Stacks       int  `json:"stackCount"`
	Mounts       int  `json:"mountCount"`
	WorstScore   *int `json:"worstScore,omitempty"`
	Attention    int  `json:"attention"` // stacks that need attention
}

// Host is the layout of one node.
type Host struct {
	Summary
	// LastCompleteAt is set when the view mixes in an older full report.
	LastCompleteAt time.Time   `json:"lastCompleteAt,omitzero"`
	Note           string      `json:"note,omitempty"`
	Stacks         []Stack     `json:"stacks"`
	Guests         []NodeRef   `json:"guests"`
	ServedTo       []Served    `json:"servedTo"`
	Disks          []disks.Row `json:"disks,omitempty"` // only when Reported is false
	// VirtualDisks are the host's virtual disks (QEMU, virtio, cloud disks
	// seen from inside a guest), which carry no score or SMART fields.
	VirtualDisks []disks.VirtualRow `json:"virtualDisks,omitempty"`
}

// NodeRef names a guest of a hypervisor.
type NodeRef struct {
	Node     string `json:"node"`
	Name     string `json:"name"`
	VMID     int    `json:"vmid"`
	Reported bool   `json:"reported"`
}

// Served is a mount of another node that this node's storage serves.
type Served struct {
	Node   string `json:"node"`
	Name   string `json:"name"`
	Target string `json:"target"`
	FSType string `json:"fstype"`
	Path   string `json:"path"`
}

// Host builds the view of one node. It is false when the node is known
// neither to the state nor to the tracker.
func (t *Tracker) Host(node string) (Host, bool) {
	return t.hostWith(node, t.newLinkIndex())
}

func (t *Tracker) hostWith(node string, idx *linkIndex) (Host, bool) {
	l, hasLayout := t.Layout(node)
	n, hasNode := t.State.Node(node)
	_, hasAgent := t.State.Agent(node)
	if !hasLayout && !hasNode && !hasAgent {
		return Host{}, false
	}
	return t.buildHost(node, n, hasNode, l, hasLayout, idx), true
}

// Hosts builds every host, in the order of Summaries.
func (t *Tracker) Hosts() []Host {
	ids := t.hostIDs()
	idx := t.newLinkIndex()
	hosts := make([]Host, 0, len(ids))
	for _, id := range ids {
		if h, ok := t.hostWith(id, idx); ok {
			hosts = append(hosts, h)
		}
	}
	return orderHosts(hosts)
}

// Summaries lists every host that has a layout or an agent.
func (t *Tracker) Summaries() []Summary {
	hosts := t.Hosts()
	out := make([]Summary, len(hosts))
	for i, h := range hosts {
		out[i] = h.Summary
	}
	return out
}

func (t *Tracker) hostIDs() []string {
	ids := t.Nodes()
	for _, id := range t.State.AgentNodes() {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

func (t *Tracker) buildHost(id string, n state.Node, hasNode bool, l Layout, hasLayout bool, idx *linkIndex) Host {
	if !hasNode {
		n = state.Node{ID: id, Name: id}
	}
	h := Host{Stacks: []Stack{}, Guests: []NodeRef{}, ServedTo: []Served{}}
	h.Node, h.Name, h.Kind, h.Parent = id, n.Name, n.Kind, n.Parent
	if h.Name == "" {
		h.Name = id
	}
	if a, ok := t.State.Agent(id); ok {
		if h.Kind == "" {
			h.Kind = a.Kind
		}
		if h.Parent == "" {
			h.Parent = a.Parent
		}
	}
	h.State = "unknown"
	if hasNode {
		h.State = t.State.NodeState(n)
	}
	h.VirtualDisks = disks.CollectVirtual(t.State, id)
	if !hasLayout {
		h.Note = "No storage layout has been reported by this node."
		h.Disks = disks.Collect(t.State, id)
		idx.apply(&h)
		return h
	}
	h.Reported = true
	h.AsOf = l.AsOf
	h.Complete = l.Latest.Complete
	h.Error = l.Latest.Error
	if !l.Latest.Complete && !l.LastCompleteAt.IsZero() &&
		(l.Latest.Devices == nil || l.Latest.Mounts == nil ||
			slices.Contains(l.Latest.Missing, "zfs") || slices.Contains(l.Latest.Missing, "md")) {
		h.LastCompleteAt = l.LastCompleteAt
	}
	j := newJoiner(t.State, id, l.Payload)
	h.Stacks = append(buildStacks(l.Payload), netStacks(l.Payload)...)
	for i := range h.Stacks {
		j.stack(&h.Stacks[i])
	}
	sort.SliceStable(h.Stacks, func(a, b int) bool { return h.Stacks[a].Attention && !h.Stacks[b].Attention })
	h.Stacks = append([]Stack{}, h.Stacks...)
	idx.apply(&h)
	for _, s := range h.Stacks {
		if !strings.HasPrefix(s.ID, "net:") {
			h.Summary.Stacks++
		}
	}
	for _, m := range l.Payload.Mounts {
		if !pseudoMount(m) {
			h.Summary.Mounts++
		}
	}
	for _, s := range h.Stacks {
		if s.Attention {
			h.Attention++
		}
	}
	h.Summary.Disks, h.Summary.VirtualDisks, h.WorstScore = countDisks(h.Stacks)
	return h
}

// countDisks counts the distinct physical and virtual disks the stacks show,
// as disk rows or as the disk of a partition row, and finds the lowest score
// among the physical ones.
func countDisks(stacks []Stack) (int, int, *int) {
	type seen struct {
		score   *int
		virtual bool
	}
	diskSeen := map[string]*seen{}
	virtual := map[string]bool{}
	key := func(r Row) string {
		switch {
		case r.Component != "":
			return r.Component
		case r.Disk != "":
			return r.Disk
		}
		return "Disk " + r.Label
	}
	for _, s := range stacks {
		for _, r := range s.Rows {
			if r.Type == "disk" && r.Virtual {
				virtual[key(r)] = true
			}
		}
	}
	for _, s := range stacks {
		for _, r := range s.Rows {
			var k string
			switch {
			case r.Type == "disk":
				k = key(r)
			case r.Type == "part" && r.Disk != "":
				k = r.Component
				if k == "" {
					k = r.Disk
				}
			default:
				continue
			}
			if diskSeen[k] == nil {
				diskSeen[k] = &seen{score: r.Score, virtual: virtual[k]}
			}
		}
	}
	var worst *int
	phys, virt := 0, 0
	for _, d := range diskSeen {
		if d.virtual {
			virt++
			continue
		}
		phys++
		if d.score != nil && (worst == nil || *d.score < *worst) {
			v := *d.score
			worst = &v
		}
	}
	return phys, virt, worst
}

// joiner adds figures to the rows of one host.
type joiner struct {
	items  map[string]state.Item
	scores map[string]disks.Row
	p      Payload
	dev    map[string]Device
	zdev   map[string]ZFSDevice // ZFS device by device id, over every pool of the host
	// slugOwner maps a mount slug to the target that gets its figures;
	// a slug shared by mounts none of which is "/" has no entry.
	slugOwner map[string]string
	usage     map[string]*disks.MountUsage // mountUsage by target
}

func newJoiner(st *state.State, node string, p Payload) *joiner {
	j := &joiner{items: map[string]state.Item{}, scores: map[string]disks.Row{}, p: p,
		dev: map[string]Device{}, zdev: map[string]ZFSDevice{}, slugOwner: map[string]string{}}
	for _, it := range st.Items(node) {
		j.items[it.Key] = it
	}
	for _, r := range disks.Collect(st, node) {
		j.scores[r.ID] = r
	}
	for _, d := range p.Devices {
		j.dev[d.ID] = d
	}
	for _, z := range p.ZFSDevices {
		if _, dup := j.zdev[z.ID]; z.ID != "" && !dup {
			j.zdev[z.ID] = z
		}
	}
	bySlug := map[string][]string{}
	for _, m := range p.Mounts {
		if pseudoMount(m) {
			continue
		}
		s := mountSlug(m.Target)
		if !slices.Contains(bySlug[s], m.Target) {
			bySlug[s] = append(bySlug[s], m.Target)
		}
	}
	for s, targets := range bySlug {
		switch {
		case len(targets) == 1:
			j.slugOwner[s] = targets[0]
		case slices.Contains(targets, "/"):
			j.slugOwner[s] = "/"
		}
	}
	return j
}

func (j *joiner) num(key string) *float64 {
	if it, ok := j.items[key]; ok && it.Num != nil {
		return it.Num
	}
	return nil
}

func (j *joiner) text(key string) string {
	if it, ok := j.items[key]; ok {
		return strings.TrimSpace(it.Value)
	}
	return ""
}

func scoreLevel(s int) Level {
	switch {
	case s < 30:
		return LevelCritical
	case s < 60:
		return LevelWarning
	}
	return LevelOK
}

func severity(l Level) int {
	switch l {
	case LevelWarning:
		return 1
	case LevelCritical:
		return 2
	}
	return 0
}

func zfsLevel(s string) Level {
	switch strings.ToUpper(s) {
	case "ONLINE", "AVAIL", "INUSE":
		return LevelOK
	case "DEGRADED", "OFFLINE":
		return LevelWarning
	case "FAULTED", "UNAVAIL", "REMOVED", "SUSPENDED":
		return LevelCritical
	}
	return ""
}

func needsAttention(r Row) bool {
	for _, l := range []Level{r.StateLevel, r.UsedLevel, r.ScoreLevel} {
		if l == LevelWarning || l == LevelCritical {
			return true
		}
	}
	return false
}

func (j *joiner) stack(s *Stack) {
	for i := range s.Rows {
		r := &s.Rows[i]
		d := j.dev[r.ID]
		switch {
		case r.Type == "zpool":
			j.poolHeader(r)
		case d.MD != nil:
			j.mdHeader(r)
		case r.Type == "vdev":
			j.vdevRow(r)
		}
		j.deviceRow(r)
		if r.Component != "" {
			if sc, ok := j.scores[r.Component]; ok {
				v := sc.Score
				r.Score, r.ScoreLevel = &v, scoreLevel(v)
			}
		}
		if r.Role == "faulty" {
			r.StateLevel = LevelCritical
		}
		if r.Mount != "" {
			j.mountRow(r)
		}
		if needsAttention(*r) {
			s.Attention = true
		}
	}
}

func (j *joiner) mdHeader(r *Row) {
	comp := "raid-" + r.ID
	d := j.dev[r.ID]
	var active, total *int
	if v := j.num(comp + "/raid_active_devices"); v != nil {
		a := int(*v)
		active = &a
	}
	if v := j.num(comp + "/raid_total_devices"); v != nil {
		t := int(*v)
		total = &t
	}
	if (active == nil || total == nil) && d.MD != nil && len(d.MD.Members) > 0 {
		a, t := 0, 0
		for _, m := range d.MD.Members {
			if m.Role == "spare" {
				continue
			}
			t++
			if m.Role == "active" {
				a++
			}
		}
		active, total = &a, &t
	}
	degraded := d.MD != nil && d.MD.Degraded
	if v := j.num(comp + "/raid_degraded"); v != nil {
		degraded = degraded || *v != 0
	}
	word := j.text(comp + "/raid_state")
	if word == "" && d.MD != nil {
		word = d.MD.State
	}
	raw := word
	if degraded {
		word = "degraded"
	}
	r.State = word
	if active != nil && total != nil {
		r.State = fmt.Sprintf("%d/%d %s", *active, *total, word)
	}
	if r.State == "" {
		return
	}
	switch {
	case raw == "inactive" || (active != nil && *active == 0):
		r.StateLevel = LevelCritical
	case degraded:
		r.StateLevel = LevelWarning
	default:
		r.StateLevel = LevelOK
	}
}

func (j *joiner) poolHeader(r *Row) {
	comp := "pool-" + zfsName(r.ID)
	st := j.text(comp + "/pool_health")
	if st == "" {
		if d := j.dev[r.ID]; d.ZFS != nil {
			st = d.ZFS.State
		}
	}
	r.State, r.StateLevel = st, zfsLevel(st)
	if v := j.num(comp + "/pool_capacity"); v != nil {
		u := *v
		r.UsedPct = &u
	}
}

func (j *joiner) vdevRow(r *Row) {
	if d := j.dev[r.ID]; d.ZFS != nil {
		r.State, r.StateLevel = d.ZFS.State, zfsLevel(d.ZFS.State)
	}
}

// deviceRow reads the state, role and error counts of a pool member, of any
// row type: a partition, a disk, or an md array or mpath device used whole.
// A ZFS state replaces the row's own only when it is worse.
func (j *joiner) deviceRow(r *Row) {
	z, ok := j.zdev[r.ID]
	if !ok {
		return
	}
	if lvl := zfsLevel(z.State); r.State == "" || severity(lvl) > severity(r.StateLevel) {
		r.State, r.StateLevel = z.State, lvl
	}
	if r.Role == "" {
		r.Role = z.Role
	}
	var parts []string
	for _, e := range []struct {
		name string
		n    int64
	}{{"read", z.Read}, {"write", z.Write}, {"cksum", z.Cksum}} {
		if e.n != 0 {
			parts = append(parts, fmt.Sprintf("%s %d", e.name, e.n))
		}
	}
	if len(parts) > 0 {
		r.Errors = strings.Join(parts, ", ")
		r.UsedLevel = LevelWarning
	}
}

func (j *joiner) mountRow(r *Row) {
	slug := mountSlug(r.Mount)
	if j.slugOwner[slug] != r.Mount {
		return
	}
	if v := j.num("fs_usage/" + slug); v != nil {
		u := *v
		r.UsedPct = &u
		if u >= 90 {
			r.UsedLevel = LevelWarning
		}
	}
	if r.Size == nil {
		if v := j.num("fs_total_bytes/" + slug); v != nil && *v > 0 {
			s := int64(*v)
			r.Size = &s
		}
	}
	if v := j.num("fs_read_only/" + slug); v != nil {
		r.ReadOnly = *v != 0
	}
}

// orderHosts groups hypervisors with their guests and ranks the groups by
// their worst member: down first, then any attention, then the rest.
func orderHosts(hosts []Host) []Host {
	byID := map[string]bool{}
	for _, h := range hosts {
		byID[h.Node] = true
	}
	groups := map[string][]Host{}
	var heads []string
	for _, h := range hosts {
		key := h.Node
		if h.Parent != "" && h.Parent != h.Node && byID[h.Parent] {
			key = h.Parent
		}
		if _, ok := groups[key]; !ok {
			heads = append(heads, key)
		}
		groups[key] = append(groups[key], h)
	}
	less := func(a, b Host) bool {
		an, bn := strings.ToLower(a.Name), strings.ToLower(b.Name)
		if an != bn {
			return an < bn
		}
		return a.Node < b.Node
	}
	rank := func(g []Host) int {
		r := 2
		for _, h := range g {
			if h.State == "down" {
				return 0
			}
			if h.Attention > 0 {
				r = 1
			}
		}
		return r
	}
	for _, k := range heads {
		g := groups[k]
		sort.SliceStable(g, func(i, j int) bool {
			if (g[i].Node == k) != (g[j].Node == k) {
				return g[i].Node == k
			}
			return less(g[i], g[j])
		})
	}
	sort.SliceStable(heads, func(i, j int) bool {
		ri, rj := rank(groups[heads[i]]), rank(groups[heads[j]])
		if ri != rj {
			return ri < rj
		}
		return less(groups[heads[i]][0], groups[heads[j]][0])
	})
	out := make([]Host, 0, len(hosts))
	for _, k := range heads {
		out = append(out, groups[k]...)
	}
	return out
}
