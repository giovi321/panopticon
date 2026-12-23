package disklayout

import (
	"slices"
	"sort"
	"strings"

	"github.com/giovi321/panopticon/internal/disks"
)

// Stack kinds, in display order.
var kindOrder = map[string]int{"md": 0, "zpool": 1, "lvm": 2, "crypt": 3, "disk": 4, "other": 5}

// buildStacks groups the payload's devices into stacks. It builds structure
// only: figures (usage, scores, state levels) are added later.
//
// Every device id lands in exactly one stack. Devices that no head or disk
// reaches (an orphaned dataset whose pool is missing, a partition whose disk
// is not in the payload) head a stack of their own, of kind "other".
func buildStacks(p Payload) []Stack {
	b := newStackBuilder(p)
	var out []Stack

	// Heads that start a stack: those not folded into one lower head. The
	// highest go first so they claim the heads they are built on; an lvm
	// group is built once, from its first LV.
	var heads []Device
	for _, d := range p.Devices {
		if b.headKind(d) != "" && !b.folds(d.ID) {
			heads = append(heads, d)
		}
	}
	heights := map[string]int{}
	for _, d := range heads {
		heights[d.ID] = b.height(d.ID, map[string]bool{}, heights)
	}
	sort.SliceStable(heads, func(i, j int) bool { return heights[heads[i].ID] > heights[heads[j].ID] })
	seenGroup := map[string]bool{}
	for _, d := range heads {
		kind := b.headKind(d)
		if b.claimed[d.ID] {
			continue
		}
		var group []Device
		if kind == "lvm" {
			key := b.parentKey(d)
			if seenGroup[key] {
				continue
			}
			seenGroup[key] = true
			for _, o := range p.Devices {
				if o.Type == "lvm" && b.parentKey(o) == key {
					group = append(group, o)
				}
			}
		}
		out = append(out, b.headStack(d, kind, group))
	}

	// Disks that still own something unclaimed.
	for _, d := range p.Devices {
		if d.Type != "disk" || b.claimed[d.ID] {
			continue
		}
		var free []Device
		for _, part := range b.partitions(d.ID) {
			if !b.claimed[part.ID] {
				free = append(free, part)
			}
		}
		if len(free) == 0 && len(b.partitions(d.ID)) > 0 {
			b.claimed[d.ID] = true // used by heads, shown inside their stacks
			continue
		}
		out = append(out, b.diskStack(d, free))
	}

	// Whatever is left, from the roots down: a device with no unclaimed
	// parent heads the stack its unclaimed children join.
	for {
		var root *Device
		for i, d := range p.Devices {
			if b.claimed[d.ID] {
				continue
			}
			if root == nil {
				root = &p.Devices[i] // fallback when every device has an unclaimed parent
			}
			if !b.hasUnclaimedParent(d) {
				root = &p.Devices[i]
				break
			}
		}
		if root == nil {
			break
		}
		out = append(out, b.orphanStack(*root))
	}

	sort.SliceStable(out, func(i, j int) bool {
		a, c := out[i], out[j]
		if kindOrder[a.Kind] != kindOrder[c.Kind] {
			return kindOrder[a.Kind] < kindOrder[c.Kind]
		}
		if a.Kind == "disk" || a.Kind == "other" {
			return a.ID < c.ID
		}
		return naturalLess(a.Rows[0].Label, c.Rows[0].Label)
	})
	return out
}

type stackBuilder struct {
	byID     map[string]Device
	byKName  map[string]string
	children map[string][]string
	mounts   map[string][]Mount
	zfsRole  map[string]string
	claimed  map[string]bool
	p        Payload
}

func newStackBuilder(p Payload) *stackBuilder {
	b := &stackBuilder{
		p: p, byID: map[string]Device{}, byKName: map[string]string{},
		children: map[string][]string{}, mounts: map[string][]Mount{},
		zfsRole: map[string]string{}, claimed: map[string]bool{},
	}
	for _, d := range p.Devices {
		b.byID[d.ID] = d
		if d.KName != "" && d.KName != d.ID {
			b.byKName[d.KName] = d.ID
		}
	}
	for _, d := range p.Devices {
		for _, par := range d.Parents {
			if id, ok := b.resolve(par); ok {
				b.children[id] = append(b.children[id], d.ID)
			}
		}
	}
	for _, m := range p.Mounts {
		if id, ok := b.resolve(m.Device); ok {
			b.mounts[id] = append(b.mounts[id], m)
		}
	}
	for _, z := range p.ZFSDevices {
		if z.ID != "" && z.Role != "" && b.zfsRole[z.ID] == "" {
			b.zfsRole[z.ID] = z.Role
		}
	}
	return b
}

// resolve maps an id or a kernel name to a device id.
func (b *stackBuilder) resolve(ref string) (string, bool) {
	if ref == "" {
		return "", false
	}
	if _, ok := b.byID[ref]; ok {
		return ref, true
	}
	id, ok := b.byKName[ref]
	return id, ok
}

func (b *stackBuilder) parents(d Device) []Device {
	var out []Device
	for _, par := range d.Parents {
		if id, ok := b.resolve(par); ok {
			out = append(out, b.byID[id])
		}
	}
	return out
}

func (b *stackBuilder) parentKey(d Device) string {
	var ids []string
	for _, par := range b.parents(d) {
		ids = append(ids, par.ID)
	}
	sort.Strings(ids)
	return strings.Join(ids, ",")
}

func (b *stackBuilder) headKind(d Device) string {
	switch {
	case d.MD != nil, strings.HasPrefix(d.Type, "raid"), d.Type == "md", d.Type == "linear":
		return "md"
	case d.Type == "zpool":
		return "zpool"
	case d.Type == "lvm":
		return "lvm"
	case d.Type == "crypt":
		for _, par := range d.Parents {
			if id, ok := b.resolve(par); ok && b.onDisk(b.byID[id]) {
				return "crypt"
			}
		}
	}
	return ""
}

// lowerHeads returns the nearest heads a device is built on, following
// parents until each path meets a head.
func (b *stackBuilder) lowerHeads(id string) map[string]bool {
	out := map[string]bool{}
	seen := map[string]bool{id: true}
	todo := []Device{b.byID[id]}
	for len(todo) > 0 {
		d := todo[0]
		todo = todo[1:]
		for _, par := range b.parents(d) {
			if seen[par.ID] {
				continue
			}
			seen[par.ID] = true
			if b.headKind(par) != "" {
				out[par.ID] = true
				continue
			}
			todo = append(todo, par)
		}
	}
	return out
}

// onDisk reports whether a device is a disk or a partition of a disk (or of
// nothing the payload knows): the bottom of a stack. A partition of an array
// or zvol is not.
func (b *stackBuilder) onDisk(d Device) bool {
	if d.Type == "disk" {
		return true
	}
	if d.Type != "part" {
		return false
	}
	pars := b.parents(d)
	if len(pars) == 0 {
		return true
	}
	for _, par := range pars {
		if par.Type == "disk" {
			return true
		}
	}
	return false
}

// folds reports whether a head belongs to the stack of a lower head: every
// path down from it reaches the same single head. A path that ends at a
// partition or disk without meeting a head is a different destination.
func (b *stackBuilder) folds(id string) bool {
	heads := map[string]bool{}
	bare := false
	seen := map[string]bool{id: true}
	todo := []Device{b.byID[id]}
	for len(todo) > 0 {
		d := todo[0]
		todo = todo[1:]
		for _, par := range b.parents(d) {
			if seen[par.ID] {
				continue
			}
			seen[par.ID] = true
			switch {
			case b.headKind(par) != "":
				heads[par.ID] = true
			case b.onDisk(par):
				bare = true
			default:
				todo = append(todo, par)
			}
		}
	}
	return len(heads) == 1 && !bare
}

// height is the number of head levels below a head. memo holds the heights
// already computed, so each head is walked once. A head met again on the
// current path counts as 0, which stops cycles.
func (b *stackBuilder) height(id string, path map[string]bool, memo map[string]int) int {
	if path[id] {
		return 0
	}
	if h, ok := memo[id]; ok {
		return h
	}
	path[id] = true
	h := 0
	for low := range b.lowerHeads(id) {
		h = max(h, 1+b.height(low, path, memo))
	}
	delete(path, id)
	memo[id] = h
	return h
}

func (b *stackBuilder) hasUnclaimedParent(d Device) bool {
	for _, par := range b.parents(d) {
		if !b.claimed[par.ID] {
			return true
		}
	}
	return false
}

func (b *stackBuilder) partitions(diskID string) []Device {
	var out []Device
	for _, id := range b.children[diskID] {
		if d := b.byID[id]; d.Type == "part" {
			out = append(out, d)
		}
	}
	return out
}

func zfsName(id string) string { return strings.TrimPrefix(id, "zfs:") }

func (b *stackBuilder) label(d Device) string {
	switch d.Type {
	case "vdev":
		n := zfsName(d.ID)
		return n[strings.LastIndex(n, "/")+1:]
	case "zpool", "dataset", "zvol":
		return zfsName(d.ID)
	}
	if d.Type == "lvm" && d.Name != "" {
		return d.Name
	}
	return d.ID
}

// diskOf returns the disk a partition or disk row sits on.
func (b *stackBuilder) diskOf(d Device) (Device, bool) {
	if d.Type == "disk" {
		return d, true
	}
	if d.Type == "part" {
		for _, par := range b.parents(d) {
			if par.Type == "disk" {
				return par, true
			}
		}
	}
	return Device{}, false
}

func diskName(d Device) string {
	if d.KName != "" {
		return d.KName
	}
	return d.ID
}

func (b *stackBuilder) row(d Device, depth int, role string) Row {
	r := Row{ID: d.ID, Label: b.label(d), Type: d.Type, Depth: depth, Role: role}
	if d.Size > 0 {
		s := d.Size
		r.Size = &s
	}
	if d.Type == "disk" && disks.IsVirtualDisk(d.Model, diskName(d), d.Serial) {
		r.Virtual = true
	}
	if disk, ok := b.diskOf(d); ok {
		r.Disk = "Disk " + diskName(disk)
		r.Component = disk.Component
	}
	if d.Type == "vdev" && role == "" {
		r.Role = vdevRole(d.Vdev)
	}
	return r
}

func vdevRole(kind string) string {
	switch kind {
	case "logs":
		return "log"
	case "cache":
		return "cache"
	case "spares":
		return "spare"
	case "special":
		return "special"
	case "dedup":
		return "dedup"
	}
	return ""
}

// emit claims a device and appends its row, then one row per extra mount.
func (b *stackBuilder) emit(rows *[]Row, d Device, depth int, role string) {
	b.claimed[d.ID] = true
	r := b.row(d, depth, role)
	ms := b.mounts[d.ID]
	if len(ms) > 0 {
		r.Mount, r.ReadOnly = ms[0].Target, ms[0].RO
	}
	*rows = append(*rows, r)
	for _, m := range ms[min(1, len(ms)):] {
		*rows = append(*rows, Row{ID: "mount:" + d.ID + ":" + m.Target, Label: m.Target, Type: "mount",
			Depth: depth + 1, Mount: m.Target, ReadOnly: m.RO})
	}
}

// member emits a device a head is built from. Vdevs, crypt, lvm and md
// devices are followed down to their partitions and disks; a partition or
// disk ends the chain.
func (b *stackBuilder) member(rows *[]Row, d Device, depth int, role string) {
	if b.claimed[d.ID] {
		return
	}
	b.emit(rows, d, depth, role)
	switch {
	case d.Type == "vdev":
		for _, par := range b.parents(d) {
			r := ""
			if par.Type != "vdev" {
				r = b.zfsRole[par.ID]
			}
			b.member(rows, par, depth+1, r)
		}
	case b.headKind(d) == "md":
		b.mdMembers(rows, d, depth+1)
	case d.Type == "crypt" || d.Type == "lvm":
		for _, par := range b.parents(d) {
			b.member(rows, par, depth+1, "")
		}
	}
}

// mdMembers emits an array's members in md.members order, then any other
// parent, with their roles ("active" is not shown).
func (b *stackBuilder) mdMembers(rows *[]Row, h Device, depth int) {
	roles := map[string]string{}
	var order []string
	if h.MD != nil {
		for _, m := range h.MD.Members {
			if id, ok := b.resolve(m.ID); ok {
				roles[id] = m.Role
				order = append(order, id)
			}
		}
	}
	for _, par := range b.parents(h) {
		if !slices.Contains(order, par.ID) {
			order = append(order, par.ID)
		}
	}
	for _, id := range order {
		role := roles[id]
		if role == "active" {
			role = ""
		}
		b.member(rows, b.byID[id], depth, role)
	}
}

// descend emits everything built on a device, depth first. Datasets and
// zvols come last, sorted by name.
func (b *stackBuilder) descend(rows *[]Row, id string, depth int) {
	var plain, sets []string
	for _, c := range b.children[id] {
		if t := b.byID[c].Type; t == "dataset" || t == "zvol" {
			sets = append(sets, c)
		} else {
			plain = append(plain, c)
		}
	}
	sort.Strings(sets)
	for _, c := range append(plain, sets...) {
		if b.claimed[c] {
			continue
		}
		b.emit(rows, b.byID[c], depth, "")
		b.descend(rows, c, depth+1)
	}
}

func poolRank(b *stackBuilder, d Device) int {
	kind := d.Vdev
	if d.Type != "vdev" {
		kind = ""
		switch b.zfsRole[d.ID] {
		case "log":
			kind = "logs"
		case "cache":
			kind = "cache"
		case "spare":
			kind = "spares"
		case "special":
			kind = "special"
		case "dedup":
			kind = "dedup"
		}
	}
	switch kind {
	case "logs":
		return 1
	case "cache":
		return 2
	case "spares":
		return 3
	case "special":
		return 4
	case "dedup":
		return 5
	}
	return 0
}

func (b *stackBuilder) headStack(h Device, kind string, group []Device) Stack {
	var rows []Row
	b.emit(&rows, h, 0, "")
	switch kind {
	case "md":
		b.mdMembers(&rows, h, 1)
	case "zpool":
		pars := b.parents(h)
		sort.SliceStable(pars, func(i, j int) bool { return poolRank(b, pars[i]) < poolRank(b, pars[j]) })
		for _, par := range pars {
			role := ""
			if par.Type != "vdev" {
				role = b.zfsRole[par.ID]
			}
			b.member(&rows, par, 1, role)
		}
	default:
		for _, par := range b.parents(h) {
			b.member(&rows, par, 1, "")
		}
	}
	b.descend(&rows, h.ID, 1)
	for _, o := range group {
		if b.claimed[o.ID] {
			continue
		}
		b.emit(&rows, o, 0, "")
		b.descend(&rows, o.ID, 1)
	}
	return b.finish(h, kind, rows)
}

func (b *stackBuilder) diskStack(d Device, free []Device) Stack {
	var rows []Row
	b.emit(&rows, d, 0, "")
	for _, part := range b.partitions(d.ID) {
		rows[0].Parts = append(rows[0].Parts, Part{ID: part.ID, Size: part.Size})
	}
	for _, part := range free {
		b.emit(&rows, part, 1, "")
		b.descend(&rows, part.ID, 2)
	}
	b.descend(&rows, d.ID, 1)
	s := b.finish(d, "disk", rows)
	s.Virtual = rows[0].Virtual
	return s
}

func (b *stackBuilder) orphanStack(d Device) Stack {
	var rows []Row
	b.emit(&rows, d, 0, "")
	b.descend(&rows, d.ID, 1)
	return b.finish(d, "other", rows)
}

// finish fills the item components and mount slugs a stack covers.
func (b *stackBuilder) finish(h Device, kind string, rows []Row) Stack {
	s := Stack{ID: h.ID, Kind: kind, Rows: rows, Components: []string{}, Mounts: []string{}}
	add := func(list *[]string, v string) {
		if v != "" && !slices.Contains(*list, v) {
			*list = append(*list, v)
		}
	}
	for _, r := range rows {
		// Array, pool and vdev items of everything in the stack, however
		// the device got there (header, folded or absorbed as a member).
		if d, ok := b.byID[r.ID]; ok {
			switch {
			case b.headKind(d) == "md":
				add(&s.Components, "raid-"+d.ID)
			case d.Type == "zpool":
				add(&s.Components, "pool-"+zfsName(d.ID))
			case d.Type == "vdev":
				add(&s.Components, "pool-"+zfsName(d.ID))
			}
		}
		add(&s.Components, r.Component)
		if r.Mount != "" {
			add(&s.Mounts, mountSlug(r.Mount))
		}
	}
	return s
}

// mountSlug is the agent's InstanceSlug of a mount point: lower case, every
// run of characters outside [a-z0-9] one "-", trimmed of "-", "root" when
// nothing is left.
func mountSlug(target string) string {
	b := make([]byte, 0, len(target))
	dash := false
	for _, c := range strings.ToLower(target) {
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' {
			b = append(b, byte(c))
			dash = false
		} else if !dash {
			b = append(b, '-')
			dash = true
		}
	}
	s := strings.Trim(string(b), "-")
	if s == "" {
		return "root"
	}
	return s
}

// naturalLess orders labels so that md2 comes before md10.
func naturalLess(a, b string) bool {
	for a != "" && b != "" {
		ia, ib := digitRun(a), digitRun(b)
		if ia > 0 && ib > 0 {
			na, nb := strings.TrimLeft(a[:ia], "0"), strings.TrimLeft(b[:ib], "0")
			if len(na) != len(nb) {
				return len(na) < len(nb)
			}
			if na != nb {
				return na < nb
			}
			a, b = a[ia:], b[ib:]
			continue
		}
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

// digitRun is the length of the leading run of digits.
func digitRun(s string) int {
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	return n
}
