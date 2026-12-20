package disklayout

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/giovi321/panopticon/internal/docker"
	"github.com/giovi321/panopticon/internal/integrations/proxmox"
)

var guestVolume = regexp.MustCompile(`^(?:vm|base|subvol)-(\d+)-disk-\d+$`)

// GuestVMID reads the VM id out of a zvol, dataset or logical volume name:
// its last path element is vm-, base- or subvol-<vmid>-disk-<n>.
func GuestVMID(name string) (int, bool) {
	m := guestVolume.FindStringSubmatch(path.Base(strings.TrimSuffix(name, "/")))
	if m == nil {
		return 0, false
	}
	id, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, false
	}
	return id, true
}

// rowLink is a link added to the row with the given id. When the host has no
// such row, the first partition row of the disk component takes it.
type rowLink struct {
	ID        string
	Component string
	Link      Link
}

// linkIndex holds what ties the hosts to each other: it is built once from
// every layout and every guest_disks item, then applied to each host.
type linkIndex struct {
	rows     map[string][]rowLink
	collapse map[string]map[string]bool // host -> disk id shown only as a reference
	guests   map[string][]NodeRef       // hypervisor -> guests
	parent   map[string]string          // guest -> hypervisor
	served   map[string][]Served
	notes    map[string]string
}

type linkNode struct {
	id, name, parent, hostname, address string
	layout                              *Layout
	guest                               []proxmox.GuestDisks
}

func (t *Tracker) newLinkIndex() *linkIndex {
	idx := &linkIndex{rows: map[string][]rowLink{}, collapse: map[string]map[string]bool{},
		guests: map[string][]NodeRef{}, parent: map[string]string{}, served: map[string][]Served{},
		notes: map[string]string{}}
	ids := t.hostIDs()
	for _, n := range t.State.Nodes() {
		if !slices.Contains(ids, n.ID) {
			ids = append(ids, n.ID)
		}
	}
	sort.Strings(ids)
	nodes := map[string]*linkNode{}
	for _, id := range ids {
		ln := &linkNode{id: id, name: id}
		if n, ok := t.State.Node(id); ok {
			ln.parent = n.Parent
			if n.Name != "" {
				ln.name = n.Name
			}
		}
		if a, ok := t.State.Agent(id); ok {
			ln.hostname, ln.address = a.Hostname, a.Address
			if ln.parent == "" {
				ln.parent = a.Parent
			}
		}
		if l, ok := t.Layout(id); ok {
			ln.layout = &l
		}
		for _, it := range t.State.Items(id) {
			if !strings.HasSuffix(it.Key, "/"+proxmox.KeyGuestDisks) || len(it.Attributes) == 0 {
				continue
			}
			var g proxmox.GuestDisks
			if json.Unmarshal(it.Attributes, &g) == nil && g.VMID != 0 {
				ln.guest = append(ln.guest, g)
			}
		}
		nodes[id] = ln
	}
	idx.zvolLinks(ids, nodes)
	idx.passthrough(ids, nodes)
	idx.hostPCI(ids, nodes)
	idx.networkMounts(ids, nodes)
	for h := range idx.guests {
		g := idx.guests[h]
		sort.SliceStable(g, func(i, j int) bool {
			if g[i].Name != g[j].Name {
				return g[i].Name < g[j].Name
			}
			return g[i].Node < g[j].Node
		})
	}
	return idx
}

func (idx *linkIndex) addGuest(hv string, g *linkNode, vmid int) {
	for _, r := range idx.guests[hv] {
		if r.Node == g.id {
			return
		}
	}
	idx.guests[hv] = append(idx.guests[hv], NodeRef{Node: g.id, Name: g.name, VMID: vmid, Reported: g.layout != nil})
}

// lvName decodes a device-mapper name ("pve-vm--101--disk--0") to the
// logical volume name; a name without a volume group part comes back as is.
func lvName(n string) string {
	const mark = "\x00"
	s := strings.ReplaceAll(n, "--", mark)
	if i := strings.Index(s, "-"); i >= 0 {
		s = s[i+1:]
	}
	return strings.ReplaceAll(s, mark, "-")
}

// volumeName is the name a guest config refers to a zvol, dataset or LV by.
func volumeName(d Device) string {
	switch d.Type {
	case "zvol", "dataset":
		return path.Base(zfsName(d.ID))
	case "lvm":
		n := d.Name
		if n == "" {
			n = d.ID
		}
		if _, ok := GuestVMID(n); ok {
			return n
		}
		return lvName(n)
	}
	return ""
}

// zvolLinks ties the zvols, datasets and LVs of a hypervisor to the guest
// that owns them. A guest whose volume is replicated on several hypervisors
// gets a row link on each, but is a guest of one: its own parent or the node
// its PVE node names when that is one of them, else the first.
func (idx *linkIndex) zvolLinks(ids []string, nodes map[string]*linkNode) {
	linkers := map[string][]string{}
	vmids := map[string]int{}
	for _, hv := range ids {
		h := nodes[hv]
		if h.layout == nil {
			continue
		}
		for _, d := range h.layout.Payload.Devices {
			vol := volumeName(d)
			vmid, ok := GuestVMID(vol)
			if !ok {
				continue
			}
			var match []*linkNode
			for _, id := range ids {
				if id == hv {
					continue
				}
				for _, gd := range nodes[id].guest {
					if gd.VMID == vmid {
						match = append(match, nodes[id])
						break
					}
				}
			}
			var g *linkNode
			switch {
			case len(match) == 1:
				g = match[0]
			case len(match) > 1:
				for _, m := range match {
					if m.parent == hv {
						g = m
						break
					}
				}
			}
			if g == nil {
				continue
			}
			idx.rows[hv] = append(idx.rows[hv], rowLink{ID: d.ID, Link: Link{Node: g.id, Text: guestVolumeText(g, vmid, vol)}})
			if !slices.Contains(linkers[g.id], hv) {
				linkers[g.id] = append(linkers[g.id], hv)
			}
			vmids[g.id] = vmid
		}
	}
	for _, gid := range ids {
		ls := linkers[gid]
		if len(ls) == 0 {
			continue
		}
		g := nodes[gid]
		p := ls[0]
		if len(ls) > 1 {
			if slices.Contains(ls, g.parent) {
				p = g.parent
			} else if pn := pveNodeOf(g, ids, nodes); slices.Contains(ls, pn) {
				p = pn
			}
		}
		idx.parent[gid] = p
		idx.addGuest(p, g, vmids[gid])
	}
}

// guestVolumeText is the link text of a volume: guest, vmid and the bus of
// the guest disk that uses the volume.
func guestVolumeText(g *linkNode, vmid int, vol string) string {
	text := fmt.Sprintf("%s (%d)", g.name, vmid)
	for _, gd := range g.guest {
		for _, disk := range gd.Disks {
			v := disk.Volume
			if v != "" && strings.HasSuffix(v, vol) &&
				(len(v) == len(vol) || strings.ContainsRune(":/", rune(v[len(v)-len(vol)-1]))) {
				return text + " " + disk.Bus
			}
		}
	}
	return text
}

// pveNodeOf is the node a guest's PVE node name points to, "" when none.
func pveNodeOf(g *linkNode, ids []string, nodes map[string]*linkNode) string {
	for _, gd := range g.guest {
		if gd.PVENode == "" {
			continue
		}
		for _, id := range ids {
			if id != g.id && (strings.EqualFold(nodes[id].name, gd.PVENode) || strings.EqualFold(id, gd.PVENode)) {
				return id
			}
		}
	}
	return ""
}

// hypervisorOf is the hypervisor a guest is known to run on: the one its
// volumes linked it to, its parent, or the node its PVE node name points to.
func (idx *linkIndex) hypervisorOf(g *linkNode, ids []string, nodes map[string]*linkNode) string {
	if p := idx.parent[g.id]; p != "" {
		return p
	}
	if g.parent != "" {
		return g.parent
	}
	return pveNodeOf(g, ids, nodes)
}

// byIDMatches says whether a /dev/disk/by-id path names the disk with this
// serial or WWN: the base name ends with _<serial> or equals wwn-<wwn>.
func byIDMatches(dev string, d Device) bool {
	base := strings.ToLower(path.Base(dev))
	if d.Serial != "" && strings.HasSuffix(base, "_"+strings.ToLower(d.Serial)) {
		return true
	}
	return d.WWN != "" && base == "wwn-"+strings.ToLower(d.WWN)
}

func sameDisk(a, b Device) bool {
	return (a.Serial != "" && strings.EqualFold(a.Serial, b.Serial)) ||
		(a.WWN != "" && strings.EqualFold(a.WWN, b.WWN))
}

func (idx *linkIndex) passthrough(ids []string, nodes map[string]*linkNode) {
	for _, gid := range ids {
		g := nodes[gid]
		for _, gd := range g.guest {
			for _, disk := range gd.Disks {
				if disk.Device == "" {
					continue
				}
				type hit struct {
					hv string
					d  Device
				}
				var hits []hit
				for _, hv := range ids {
					h := nodes[hv]
					if hv == gid || h.layout == nil {
						continue
					}
					for _, d := range h.layout.Payload.Devices {
						if d.Type == "disk" && byIDMatches(disk.Device, d) {
							hits = append(hits, hit{hv, d})
							break
						}
					}
				}
				want := idx.hypervisorOf(g, ids, nodes)
				var pick *hit
				for i := range hits {
					if hits[i].hv == want {
						pick = &hits[i]
					}
				}
				if pick == nil && len(hits) == 1 {
					pick = &hits[0]
				}
				if pick == nil {
					continue
				}
				hv, d := nodes[pick.hv], pick.d
				idx.rows[hv.id] = append(idx.rows[hv.id], rowLink{ID: d.ID,
					Link: Link{Node: g.id, Text: fmt.Sprintf("passed through to %s (%d)", g.name, gd.VMID)}})
				if idx.parent[g.id] == "" {
					idx.parent[g.id] = hv.id
				}
				if idx.parent[g.id] == hv.id {
					idx.addGuest(hv.id, g, gd.VMID)
				}
				if g.layout == nil {
					continue
				}
				for _, gdev := range g.layout.Payload.Devices {
					if gdev.Type == "disk" && sameDisk(gdev, d) {
						if idx.collapse[hv.id] == nil {
							idx.collapse[hv.id] = map[string]bool{}
						}
						idx.collapse[hv.id][d.ID] = true
						idx.rows[g.id] = append(idx.rows[g.id], rowLink{ID: gdev.ID, Component: gdev.Component,
							Link: Link{Node: hv.id, Text: "passed through from " + hv.name}})
						break
					}
				}
			}
		}
	}
}

func (idx *linkIndex) hostPCI(ids []string, nodes map[string]*linkNode) {
	for _, gid := range ids {
		g := nodes[gid]
		pci := false
		for _, gd := range g.guest {
			pci = pci || len(gd.HostPCI) > 0
		}
		if !pci {
			continue
		}
		if hv := idx.hypervisorOf(g, ids, nodes); hv != "" {
			idx.notes[gid] = "controller passed through from " + nodes[hv].name
		}
	}
}

// networkMounts lists the mounts shown as a row of their own: those that
// name a source and no device of the payload.
func networkMounts(p Payload) []Mount {
	known := map[string]bool{}
	for _, d := range p.Devices {
		known[d.ID] = true
		if d.KName != "" {
			known[d.KName] = true
		}
	}
	var out []Mount
	for _, m := range p.Mounts {
		if pseudoMount(m) {
			continue
		}
		if m.Source != "" && m.FSType != "zfs" && !known[m.Device] {
			out = append(out, m)
		}
	}
	return out
}

// pseudoMount reports mounts that are not storage: the kernel and fuse
// service mounts that agents before the fix still publish (pmxcfs, nfsd,
// lxcfs). The rule is the agent's: these fstypes by whole name, and fstype
// fuse unless the source names a host.
func pseudoMount(m Mount) bool {
	switch m.FSType {
	case "nfsd", "fuse.lxcfs", "fusectl":
		return true
	case "fuse":
		return !networkSource(m.Source)
	}
	return false
}

// networkSource reports a source of the form //host/share, \\host\share,
// [addr]:path or host:path.
func networkSource(src string) bool {
	if strings.HasPrefix(src, "//") || strings.HasPrefix(src, `\\`) {
		return true
	}
	if strings.HasPrefix(src, "[") {
		return strings.Contains(src, "]:")
	}
	return strings.Index(src, ":") > 0 && !strings.HasPrefix(src, "/")
}

// splitSource splits the source of a network mount into host and path.
func splitSource(fstype, src string) (host, p string, ok bool) {
	switch fstype {
	case "nfs", "nfs4":
		var rest string
		if strings.HasPrefix(src, "[") {
			end := strings.Index(src, "]")
			if end < 0 || !strings.HasPrefix(src[end+1:], ":") {
				return "", "", false
			}
			host, rest = src[1:end], src[end+2:]
		} else {
			i := strings.Index(src, ":")
			if i <= 0 {
				return "", "", false
			}
			host, rest = src[:i], src[i+1:]
		}
		if !strings.HasPrefix(rest, "/") {
			rest = "/" + rest
		}
		return host, rest, host != ""
	case "cifs", "smb3":
		s := strings.ReplaceAll(src, `\`, "/")
		if !strings.HasPrefix(s, "//") {
			return "", "", false
		}
		s = s[2:]
		i := strings.Index(s, "/")
		if i <= 0 {
			return "", "", false
		}
		return s[:i], "/" + strings.TrimLeft(s[i+1:], "/"), true
	}
	return "", "", false
}

type mountCandidate struct {
	path, row string
}

// mountCandidates lists the mount points of a node's payload with the id of
// the row that shows each.
func mountCandidates(p Payload) []mountCandidate {
	byID := map[string]string{}
	for _, d := range p.Devices {
		byID[d.ID] = d.ID
		if d.KName != "" {
			byID[d.KName] = d.ID
		}
	}
	var out []mountCandidate
	seen := map[string]int{}
	paths := map[string]bool{}
	for _, m := range p.Mounts {
		id, ok := byID[m.Device]
		if !ok {
			continue
		}
		row := id
		if seen[id] > 0 {
			row = "mount:" + id + ":" + m.Target
		}
		seen[id]++
		out = append(out, mountCandidate{m.Target, row})
		paths[m.Target] = true
	}
	for _, d := range p.Devices {
		mp := d.Mountpoint
		if d.Type == "dataset" && strings.HasPrefix(mp, "/") && !paths[mp] {
			out = append(out, mountCandidate{mp, d.ID})
		}
	}
	return out
}

func (idx *linkIndex) networkMounts(ids []string, nodes map[string]*linkNode) {
	find := func(host string) *linkNode {
		for _, id := range ids {
			n := nodes[id]
			if strings.EqualFold(host, id) || (n.hostname != "" && strings.EqualFold(host, n.hostname)) ||
				(n.address != "" && strings.EqualFold(host, n.address)) {
				return n
			}
		}
		return nil
	}
	for _, mid := range ids {
		m := nodes[mid]
		if m.layout == nil {
			continue
		}
		for _, mt := range networkMounts(m.layout.Payload) {
			row := "net:" + mt.Target
			host, p, ok := splitSource(mt.FSType, mt.Source)
			var src *linkNode
			if ok {
				src = find(host)
			}
			if src == nil {
				idx.rows[mid] = append(idx.rows[mid], rowLink{ID: row, Link: Link{Text: mt.Source}})
				continue
			}
			idx.rows[mid] = append(idx.rows[mid], rowLink{ID: row, Link: Link{Node: src.id, Text: mt.Source}})
			idx.served[src.id] = append(idx.served[src.id], Served{Node: mid, Name: m.name, Target: mt.Target, FSType: mt.FSType, Path: p})
			if src.layout == nil {
				continue
			}
			best := -1
			var cands = mountCandidates(src.layout.Payload)
			for i, c := range cands {
				if p == c.path || c.path == "/" || strings.HasPrefix(p, strings.TrimSuffix(c.path, "/")+"/") {
					if best < 0 || len(c.path) > len(cands[best].path) {
						best = i
					}
				}
			}
			if best >= 0 {
				idx.rows[src.id] = append(idx.rows[src.id], rowLink{ID: cands[best].row,
					Link: Link{Node: mid, Text: fmt.Sprintf("mounted by %s at %s (%s)", m.name, mt.Target, mt.FSType)}})
			}
		}
	}
}

// netStacks are the rows of the mounts the stack builder leaves out because
// they have no device: one single-row stack each.
func netStacks(p Payload) []Stack {
	var out []Stack
	for _, m := range networkMounts(p) {
		id := "net:" + m.Target
		out = append(out, Stack{ID: id, Kind: "other", Components: []string{}, Mounts: []string{mountSlug(m.Target)},
			Rows: []Row{{ID: id, Label: m.Target, Type: "mount", Mount: m.Target, ReadOnly: m.RO}}})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// apply adds the links of one host to its built stacks and summary.
func (idx *linkIndex) apply(h *Host) {
	for _, rl := range idx.rows[h.Node] {
		if r := findRow(h.Stacks, rl); r != nil {
			r.Links = append(r.Links, rl.Link)
		}
	}
	for i := range h.Stacks {
		s := &h.Stacks[i]
		if s.Kind == "disk" && len(s.Rows) > 0 && s.Rows[0].Type == "disk" && idx.collapse[h.Node][s.Rows[0].ID] {
			s.Rows = s.Rows[:1]
			s.Rows[0].Ref = true
		}
	}
	if g := idx.guests[h.Node]; len(g) > 0 {
		h.Guests = g
	}
	if sv := idx.served[h.Node]; len(sv) > 0 {
		h.ServedTo = append([]Served{}, sv...)
		sort.SliceStable(h.ServedTo, func(i, j int) bool {
			if h.ServedTo[i].Node != h.ServedTo[j].Node {
				return h.ServedTo[i].Node < h.ServedTo[j].Node
			}
			return h.ServedTo[i].Target < h.ServedTo[j].Target
		})
	}
	if p := idx.parent[h.Node]; p != "" {
		h.Parent = p
	}
	if n := idx.notes[h.Node]; n != "" {
		if h.Note != "" {
			h.Note += " "
		}
		h.Note += n
	}
}

func findRow(stacks []Stack, rl rowLink) *Row {
	for i := range stacks {
		for j := range stacks[i].Rows {
			if stacks[i].Rows[j].ID == rl.ID {
				return &stacks[i].Rows[j]
			}
		}
	}
	if rl.Component != "" {
		for i := range stacks {
			for j := range stacks[i].Rows {
				if r := &stacks[i].Rows[j]; r.Type == "part" && r.Component == rl.Component {
					return r
				}
			}
		}
	}
	return nil
}

const holdsMax = 60

var passedTo = regexp.MustCompile(`^passed through to (.*) \(\d+\)$`)

// Holds says what a disk is used for: the first stack of the host that
// holds the disk component. It is empty when the disk is in no layout.
func (t *Tracker) Holds(host, component string) string {
	return t.HoldsFor(host)(component)
}

// HoldsFor is Holds for many disks of one host: the host is built once.
func (t *Tracker) HoldsFor(host string) func(component string) string {
	all := t.HoldsAll()
	return func(component string) string { return all(host, component) }
}

// HoldsAll is Holds for many disks of many hosts, as one request needs it:
// the link index is built once and each host is built on first use. The text
// is built from the same chains as ChainsAll.
func (t *Tracker) HoldsAll() func(host, component string) string {
	chains := t.ChainsAll()
	return func(host, component string) string {
		return HoldsText(chains(host, component))
	}
}

// HoldsText is the holds string of a drive's chains, cut to its limit.
func HoldsText(cs []Chain) string {
	if len(cs) == 0 {
		return ""
	}
	return cut(ChainsText(cs), holdsMax)
}

// ChainsAll lists, for a disk component of a host, every chain from the disk
// up to its top: the array or pool, the encryption and LVM layers, the
// mounts. It is nil when the disk is in no layout.
func (t *Tracker) ChainsAll() func(host, component string) []Chain {
	idx := t.newLinkIndex()
	hosts := map[string]*Host{}
	joiners := map[string]*joiner{}
	walks := map[string]*chainWalk{}
	reqLeft := maxChainRequestOutput
	return func(host, component string) []Chain {
		if component == "" {
			return nil
		}
		h, seen := hosts[host]
		if !seen {
			if built, ok := t.hostWith(host, idx); ok {
				h = &built
			}
			hosts[host] = h
		}
		if h == nil {
			return nil
		}
		for _, s := range h.Stacks {
			if s.Kind != "disk" || !slices.Contains(s.Components, component) {
				continue
			}
			for _, l := range s.Rows[0].Links {
				if m := passedTo.FindStringSubmatch(l.Text); m != nil {
					return []Chain{{Passed: m[1], Mounts: []string{}}}
				}
			}
		}
		l, ok := t.Layout(host)
		if !ok {
			return nil
		}
		for _, s := range h.Stacks {
			if slices.Contains(s.Components, component) {
				if joiners[host] == nil {
					joiners[host] = newJoiner(t.State, host, l.Payload)
				}
				if walks[host] == nil {
					walks[host] = newChainWalk(*h, l.Payload)
					walks[host].reqLeft = &reqLeft
				}
				cs, cut := chainsFor(*h, l.Payload, component, joiners[host], walks[host])
				if cut {
					t.warnChainsCut(host)
				}
				return cs
			}
		}
		return nil
	}
}

// warnChainsCut logs that a walk limit left a host's chains incomplete, at
// most once per host every docker.TopicWarnEvery.
func (t *Tracker) warnChainsCut(host string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.init()
	now := stamp(t.now())
	key := "chains:" + host
	if last, ok := t.warnedAt[key]; ok && now.Sub(last) < docker.TopicWarnEvery {
		return
	}
	t.warnedAt[key] = now
	t.warn("storage layout chains cut short by the walk limit", "node", host)
}

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
