package disklayout

import (
	"sort"
	"strings"

	"github.com/giovi321/panopticon/internal/disks"
)

// Chain is one thing a drive holds; see disks.Chain.
type Chain = disks.Chain

// ChainsText joins the chains of one drive.
func ChainsText(cs []Chain) string { return disks.ChainsText(cs) }

type chainWalk struct {
	b      *stackBuilder
	h      Host
	levels map[string]string
}

type chainPath struct {
	arrayID, array, level, component string
	layers                           []string
	mounts                           []string
}

// chainsFor walks up from every disk device carrying component, through
// partitions, arrays, vdevs, crypt and lvm layers, to the mounts. Chains
// that end in the same array or pool are merged.
func chainsFor(h Host, p Payload, component string, j *joiner) []Chain {
	b := newStackBuilder(p)
	w := &chainWalk{b: b, h: h}
	var chains []Chain
	index := map[string]int{}
	add := func(cp chainPath) {
		c := Chain{Array: cp.array, Level: cp.level, Layers: cp.layers, Mounts: cp.mounts}
		if cp.arrayID != "" {
			c.Component, c.StateLevel = cp.component, w.stateOf(cp.arrayID)
		}
		i, ok := index[cp.arrayID]
		if !ok {
			index[cp.arrayID] = len(chains)
			chains = append(chains, c)
			return
		}
		m := &chains[i]
		for _, l := range c.Layers {
			m.Layers = appendUnique(m.Layers, l)
		}
		for _, mt := range c.Mounts {
			m.Mounts = appendUnique(m.Mounts, mt)
		}
	}
	for _, d := range p.Devices {
		if d.Type == "disk" && d.Component == component {
			w.up(d, chainPath{}, map[string]bool{}, add)
		}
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
	return kept
}

// chainUsage fills the usage of a chain from the items of its host. A mount
// whose slug is shared with another mount (and is not the owner) gets no
// figure, never another mount's.
func (j *joiner) chainUsage(c *Chain) {
	for _, m := range c.Mounts {
		slug := mountSlug(m)
		if j.slugOwner[slug] != m {
			continue
		}
		v := j.num("fs_usage/" + slug)
		if v == nil {
			continue
		}
		u := disks.MountUsage{Mount: m, UsedPct: *v}
		if t := j.num("fs_total_bytes/" + slug); t != nil && *t > 0 {
			u.SetTotal(int64(*t))
		}
		c.MountUsage = append(c.MountUsage, u)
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

func appendUnique(s []string, v string) []string {
	for _, x := range s {
		if x == v {
			return s
		}
	}
	return append(s, v)
}

func (w *chainWalk) up(d Device, cp chainPath, seen map[string]bool, add func(chainPath)) {
	if seen[d.ID] {
		return
	}
	seen = cloneSet(seen)
	seen[d.ID] = true
	cp.layers = append([]string(nil), cp.layers...)
	cp.mounts = append([]string(nil), cp.mounts...)
	switch {
	case w.b.headKind(d) == "md":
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
		cp.layers = appendUnique(cp.layers, "encrypted")
	case d.Type == "lvm":
		name := "lvm"
		if d.Name != "" {
			name += " " + d.Name
		}
		cp.layers = appendUnique(cp.layers, name)
	}
	for _, m := range w.b.mounts[d.ID] {
		cp.mounts = appendUnique(cp.mounts, m.Target)
	}
	kids := w.b.children[d.ID]
	if len(kids) == 0 {
		add(cp)
		return
	}
	if len(cp.mounts) > 0 && len(w.b.mounts[d.ID]) > 0 {
		add(cp)
	}
	for _, k := range kids {
		w.up(w.b.byID[k], cp, seen, add)
	}
}

func cloneSet(m map[string]bool) map[string]bool {
	out := make(map[string]bool, len(m)+1)
	for k := range m {
		out[k] = true
	}
	return out
}

// stateOf is the level of the state row of an array or pool, "" when it has
// none or is healthy.
func (w *chainWalk) stateOf(id string) string {
	for _, s := range w.h.Stacks {
		for _, r := range s.Rows {
			if r.ID == id {
				return string(r.StateLevel)
			}
		}
	}
	return ""
}
