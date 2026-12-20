package disklayout

import (
	"crypto/sha256"
	"encoding/binary"
	"slices"
	"sort"
	"strings"

	"github.com/giovi321/panopticon/internal/disks"
)

// Chain is one thing a drive holds; see disks.Chain.
type Chain = disks.Chain

// ChainsText joins the chains of one drive.
func ChainsText(cs []Chain) string { return disks.ChainsText(cs) }

// Limits of the upward walk. A layered payload can give a device many
// parents, so the number of distinct paths grows exponentially while the
// number of devices stays small. Real stacks are under about 10 levels deep.
const (
	maxChainSteps = 100000 // work units of one host's walk, all chainsFor calls of a request together
	// Output of the rows, in bytes of the strings returned (see outBytes).
	// A host of 200 drives each holding 1000 mounted datasets with 24-byte
	// paths costs about 16 MB; a request covers four such hosts. A crafted
	// layout of long names returns at most this much, not gigabytes.
	maxChainOutput        = 16 << 20 // one host's rows in a request
	maxChainRequestOutput = 64 << 20 // every host's rows in a request
	maxChainDepth         = 64       // devices on one path
)

// chainWalk is the upward walk of one host, shared by every chainsFor call
// of a request: a walk state reached again, from the same or another disk,
// reuses the chains it found the first time.
type chainWalk struct {
	b *stackBuilder
	h Host
	// done holds the chains found above each walk state already followed.
	done    map[[sha256.Size]byte]*chainResult
	onPath  map[string]bool
	left    int  // work units the walk may still spend
	outLeft int  // output bytes the host's rows may still return
	reqLeft *int // output bytes the request may still return, nil for no request limit
	// lvmName and sums hold the layer name of each lvm device and the hash
	// of each layer and mount, made once per walk.
	lvmName map[string]string
	sums    map[string][sha256.Size]byte
	// kind holds the head kind of each device: for a crypt device it looks
	// at every parent.
	kind map[string]string
	// states holds the state level of each row of the host, by id.
	states map[string]string
	own    map[string][]ownMount
}

// chainResult is what a walk state emits: its chains merged by array, in
// emission order. cut is set when a limit stopped the walk below it, so the
// chains are incomplete.
type chainResult struct {
	chains []chainPath
	cut    bool
}

// cutShort is the result of a walk state a limit did not let run.
var cutShort = &chainResult{cut: true}

func newChainWalk(h Host, p Payload) *chainWalk {
	return &chainWalk{b: newStackBuilder(p), h: h, done: map[[sha256.Size]byte]*chainResult{},
		onPath: map[string]bool{}, left: maxChainSteps, outLeft: maxChainOutput, lvmName: map[string]string{}, kind: map[string]string{}, own: map[string][]ownMount{}, sums: map[string][sha256.Size]byte{}}
}

// spend takes n work units from the budget and reports whether they were
// left.
func (w *chainWalk) spend(n int) bool {
	if w.left < n {
		w.left = 0
		return false
	}
	w.left -= n
	return true
}

// chainPath is the walk state: what the path from the disk up to a device
// has collected. layersSum and mountsSum hash layers and mounts in order and
// change only when an entry is added, so a state is keyed in constant time.
type chainPath struct {
	arrayID, array, level, component string
	layers                           []string
	mounts                           []string
	layersSum, mountsSum             [sha256.Size]byte
}

// key identifies the walk state at device id. The level is part of it: a
// pool reached through two vdevs gives each disk its own vdev as level.
// Each string is length-prefixed, so no two states share a key.
func (cp chainPath) key(id string) [sha256.Size]byte {
	h := sha256.New()
	for _, s := range []string{id, cp.arrayID, cp.level} {
		h.Write(binary.AppendUvarint(nil, uint64(len(s))))
		h.Write([]byte(s))
	}
	h.Write(cp.layersSum[:])
	h.Write(cp.mountsSum[:])
	var k [sha256.Size]byte
	h.Sum(k[:0])
	return k
}

// addSum appends v to the running hash sum.
func (w *chainWalk) addSum(sum *[sha256.Size]byte, v string) {
	vs, ok := w.sums[v]
	if !ok {
		vs = sha256.Sum256([]byte(v))
		w.sums[v] = vs
	}
	*sum = sha256.Sum256(append(sum[:], vs[:]...))
}

// chainMerge merges emitted chains by array: the first chain of an array
// keeps its name and level, later ones add their layers and mounts.
type chainMerge struct {
	out   []chainPath
	index map[string]int
	has   []chainSeen
	cut   bool
}

type chainSeen struct{ layers, mounts map[string]bool }

func (m *chainMerge) add(cp chainPath) {
	if m.index == nil {
		m.index = map[string]int{}
	}
	i, ok := m.index[cp.arrayID]
	if !ok {
		m.index[cp.arrayID] = len(m.out)
		seen := chainSeen{make(map[string]bool, len(cp.layers)), make(map[string]bool, len(cp.mounts))}
		for _, s := range cp.layers {
			seen.layers[s] = true
		}
		for _, s := range cp.mounts {
			seen.mounts[s] = true
		}
		cp.layers, cp.mounts = slices.Clip(cp.layers), slices.Clip(cp.mounts)
		m.out = append(m.out, cp)
		m.has = append(m.has, seen)
		return
	}
	c, seen := &m.out[i], m.has[i]
	for _, s := range cp.layers {
		if !seen.layers[s] {
			seen.layers[s] = true
			c.layers = append(c.layers, s)
		}
	}
	for _, s := range cp.mounts {
		if !seen.mounts[s] {
			seen.mounts[s] = true
			c.mounts = append(c.mounts, s)
		}
	}
}

func (m *chainMerge) merge(r *chainResult) {
	if r == nil {
		return
	}
	m.cut = m.cut || r.cut
	for _, cp := range r.chains {
		m.add(cp)
	}
}

func (m *chainMerge) result() *chainResult {
	return &chainResult{chains: m.out, cut: m.cut}
}

// size is the work of merging r: one unit per chain, layer and mount.
func (r *chainResult) size() int {
	if r == nil {
		return 0
	}
	n := 0
	for _, cp := range r.chains {
		n += 1 + len(cp.layers) + len(cp.mounts)
	}
	return n
}

// chainsFor walks up from every disk device carrying component, through
// partitions, arrays, vdevs, crypt and lvm layers, to the mounts. Chains
// that end in the same array or pool are merged. w is the host's walk,
// shared by the calls of one request; nil walks with a new one. The bool
// reports that a walk limit left the chains incomplete.
func chainsFor(h Host, p Payload, component string, j *joiner, w *chainWalk) ([]Chain, bool) {
	if w == nil {
		w = newChainWalk(h, p)
	}
	if w.outLeft <= 0 || (w.reqLeft != nil && *w.reqLeft <= 0) {
		return nil, true
	}
	var results []*chainResult
	seen := map[*chainResult]bool{}
	for _, d := range p.Devices {
		if d.Type == "disk" && d.Component == component {
			if r := w.up(d, chainPath{}); r != nil && !seen[r] {
				seen[r] = true
				results = append(results, r)
			}
		}
	}
	// One result, the usual case, is used as is; several are merged, which
	// costs their output.
	var out []chainPath
	var cut bool
	switch len(results) {
	case 0:
	case 1:
		out, cut = results[0].chains, results[0].cut
	default:
		n := 0
		for _, r := range results {
			for _, cp := range r.chains {
				n += cp.outBytes(len(cp.mounts))
			}
		}
		if !w.spendOut(n) {
			return nil, true
		}
		var m chainMerge
		for _, r := range results {
			m.merge(r)
		}
		out, cut = m.out, m.cut
	}
	// One row returns at most maxMounts mounts, as many as a payload holds.
	var chains []Chain
	cost, mounts := 0, 0
	for _, cp := range out {
		ms := cp.mounts
		if mounts+len(ms) > maxMounts {
			ms, cut = ms[:maxMounts-mounts], true
		}
		mounts += len(ms)
		cost += cp.outBytes(len(ms))
		c := Chain{Array: cp.array, Level: cp.level, Layers: slices.Clip(cp.layers), Mounts: slices.Clip(ms)}
		if cp.arrayID != "" {
			c.Component, c.StateLevel = cp.component, w.stateOf(cp.arrayID)
		}
		chains = append(chains, c)
	}
	if !w.spendOut(cost) {
		return nil, true
	}
	// A bare partition with nothing on it only counts when the drive holds
	// nothing else; the walk emits it as an empty chain, drop those.
	var kept []Chain
	for _, c := range chains {
		if c.Array != "" || len(c.Mounts) > 0 {
			kept = append(kept, c)
		}
	}
	if len(kept) == 0 && len(chains) > 0 {
		kept = []Chain{{Mounts: []string{}}}
	}
	sort.SliceStable(kept, func(i, j int) bool {
		a, c := kept[i], kept[j]
		if (a.Array == "") != (c.Array == "") {
			return a.Array == ""
		}
		return naturalLess(a.Array, c.Array)
	})
	for i := range kept {
		if kept[i].Mounts == nil {
			kept[i].Mounts = []string{}
		}
	}
	if j != nil {
		for i := range kept {
			j.chainUsage(&kept[i])
		}
	}
	return kept, cut
}

// outBytes is what returning the chain with its first n mounts costs: the
// bytes of its strings plus 16 for each, mounts twice since their usage
// repeats them.
func (cp chainPath) outBytes(n int) int {
	b := 64 + len(cp.array) + len(cp.level) + len(cp.component)
	for _, l := range cp.layers {
		b += 16 + len(l)
	}
	for _, m := range cp.mounts[:n] {
		b += 2 * (16 + len(m))
	}
	return b
}

// spendOut takes n output bytes from the host's and the request's budgets
// and reports whether they were left.
func (w *chainWalk) spendOut(n int) bool {
	if w.outLeft < n || (w.reqLeft != nil && *w.reqLeft < n) {
		w.outLeft = 0
		return false
	}
	w.outLeft -= n
	if w.reqLeft != nil {
		*w.reqLeft -= n
	}
	return true
}

// mountUsage is the usage figure of a mount, nil when it has none. It is
// worked out once per joiner: many rows of a request share mounts.
func (j *joiner) mountUsage(m string) *disks.MountUsage {
	if u, ok := j.usage[m]; ok {
		return u
	}
	var u *disks.MountUsage
	slug := mountSlug(m)
	if j.slugOwner[slug] == m {
		if v := j.num("fs_usage/" + slug); v != nil {
			u = &disks.MountUsage{Mount: m, UsedPct: *v}
			if t := j.num("fs_total_bytes/" + slug); t != nil && *t > 0 {
				u.SetTotal(int64(*t))
			}
		}
	}
	if j.usage == nil {
		j.usage = map[string]*disks.MountUsage{}
	}
	j.usage[m] = u
	return u
}

// chainUsage fills the usage of a chain from the items of its host. A mount
// whose slug is shared with another mount (and is not the owner) gets no
// figure, never another mount's.
func (j *joiner) chainUsage(c *Chain) {
	for _, m := range c.Mounts {
		if u := j.mountUsage(m); u != nil {
			c.MountUsage = append(c.MountUsage, *u)
		}
	}
	if strings.HasPrefix(c.Component, "pool-") {
		name := strings.TrimPrefix(c.Component, "pool-")
		if v := j.num(c.Component + "/pool_capacity"); v != nil {
			u := disks.MountUsage{UsedPct: *v}
			if d, ok := j.dev["zfs:"+name]; ok && d.Size > 0 {
				u.SetTotal(d.Size)
			}
			c.Usage = &u
		}
		return
	}
	for i := range c.MountUsage {
		u := c.MountUsage[i]
		if c.Usage == nil || (u.TotalBytes != nil && (c.Usage.TotalBytes == nil || *u.TotalBytes > *c.Usage.TotalBytes)) {
			c.Usage = &u
		}
	}
}

// up returns the chains above d for the walk state cp, the path below d.
func (w *chainWalk) up(d Device, cp chainPath) *chainResult {
	if w.onPath[d.ID] {
		return nil
	}
	if len(w.onPath) >= maxChainDepth || !w.spend(1) {
		return cutShort
	}
	kind, ok := w.kind[d.ID]
	if !ok {
		kind = w.b.headKind(d)
		w.kind[d.ID] = kind
	}
	switch {
	case kind == "md":
		if cp.arrayID == "" {
			cp.arrayID, cp.array, cp.level, cp.component = d.ID, d.ID, d.Type, "raid-"+d.ID
			if d.MD != nil && d.MD.Level != "" {
				cp.level = d.MD.Level
			}
		}
	case d.Type == "vdev":
		if cp.arrayID == "" {
			// zfs:tank/mirror-0: the pool is the array, the vdev the level.
			n := zfsName(d.ID)
			if i := strings.Index(n, "/"); i > 0 {
				cp.arrayID, cp.array, cp.level, cp.component = "zfs:"+n[:i], n[:i], n[i+1:], "pool-"+n[:i]
			}
		}
	case d.Type == "zpool":
		if cp.arrayID == "" {
			cp.arrayID, cp.array, cp.component = d.ID, zfsName(d.ID), "pool-"+zfsName(d.ID)
		}
	case d.Type == "crypt":
		if !w.addLayer(&cp, "encrypted") {
			return cutShort
		}
	case d.Type == "lvm":
		name, ok := w.lvmName[d.ID]
		if !ok {
			name = "lvm"
			if d.Name != "" {
				name += " " + d.Name
			}
			w.lvmName[d.ID] = name
		}
		if !w.addLayer(&cp, name) {
			return cutShort
		}
	}
	own := w.ownMounts(d.ID)
	if len(own) > 0 {
		// Copying the path's mounts costs their number; a set keeps the
		// duplicate check linear.
		if !w.spend(len(cp.mounts) + len(own)) {
			return cutShort
		}
		var set map[string]bool
		if len(cp.mounts) > 0 {
			set = make(map[string]bool, len(cp.mounts))
			for _, m := range cp.mounts {
				set[m] = true
			}
		}
		mounts := slices.Clip(cp.mounts)
		for _, m := range own {
			if !set[m.target] {
				mounts = append(mounts, m.target)
				cp.mountsSum = sha256.Sum256(append(cp.mountsSum[:], m.sum[:]...))
			}
		}
		cp.mounts = mounts
	}
	key := cp.key(d.ID)
	if r, ok := w.done[key]; ok {
		return r
	}
	kids := w.b.children[d.ID]
	emits := len(kids) == 0 || (len(cp.mounts) > 0 && len(own) > 0)
	var r *chainResult
	switch {
	case len(kids) == 0:
		r = &chainResult{chains: []chainPath{cp}}
	case len(kids) == 1 && !emits:
		w.onPath[d.ID] = true
		r = w.up(w.b.byID[kids[0]], cp)
		delete(w.onPath, d.ID)
	default:
		var m chainMerge
		if emits {
			m.add(cp)
		}
		w.onPath[d.ID] = true
		for _, k := range kids {
			kr := w.up(w.b.byID[k], cp)
			if !w.spend(kr.size()) {
				m.cut = true
				break
			}
			m.merge(kr)
		}
		delete(w.onPath, d.ID)
		r = m.result()
	}
	w.done[key] = r
	return r
}

// ownMount is a mount target of a device with the hash of the target.
type ownMount struct {
	target string
	sum    [sha256.Size]byte
}

// ownMounts are the distinct mount targets of a device, worked out once per
// walk.
func (w *chainWalk) ownMounts(id string) []ownMount {
	if o, ok := w.own[id]; ok {
		return o
	}
	var o []ownMount
	seen := map[string]bool{}
	for _, m := range w.b.mounts[id] {
		if !seen[m.Target] {
			seen[m.Target] = true
			o = append(o, ownMount{m.Target, sha256.Sum256([]byte(m.Target))})
		}
	}
	w.own[id] = o
	return o
}

// addLayer adds a layer to the path unless it is there, paying for the
// check and the copy.
func (w *chainWalk) addLayer(cp *chainPath, name string) bool {
	if !w.spend(len(cp.layers)) {
		return false
	}
	if slices.Contains(cp.layers, name) {
		return true
	}
	cp.layers = append(slices.Clip(cp.layers), name)
	w.addSum(&cp.layersSum, name)
	return true
}

// stateOf is the level of the state row of an array or pool, "" when it has
// none or is healthy.
func (w *chainWalk) stateOf(id string) string {
	if w.states == nil {
		w.states = map[string]string{}
		for _, s := range w.h.Stacks {
			for _, r := range s.Rows {
				if _, ok := w.states[r.ID]; !ok {
					w.states[r.ID] = string(r.StateLevel)
				}
			}
		}
	}
	return w.states[id]
}
