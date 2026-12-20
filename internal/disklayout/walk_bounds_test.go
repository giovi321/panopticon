package disklayout

import (
	"encoding/json"
	"fmt"
	"runtime"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
)

// latticeOver builds n disks, each with one mount, under depth layers of two
// lvm devices; each device lists every device of the layer below as parent.
// comp names the component of disk i.
func latticeOver(n, depth, nameLen int, comp func(int) string) Payload {
	p := Payload{V: 1, Complete: true}
	var below []string
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("d%d", i)
		p.Devices = append(p.Devices, Device{ID: id, Type: "disk", Component: comp(i)})
		p.Mounts = append(p.Mounts, Mount{Target: "/m" + id, Device: id, FSType: "ext4"})
		below = append(below, id)
	}
	pad := strings.Repeat("x", nameLen)
	for i := 1; i <= depth; i++ {
		var cur []string
		for _, s := range []string{"a", "b"} {
			id := fmt.Sprintf("%s%d", s, i)
			p.Devices = append(p.Devices, Device{ID: id, Name: id + pad, Type: "lvm", Parents: below})
			cur = append(cur, id)
		}
		below = cur
	}
	return p
}

func oneComponent(int) string { return "disk-a" }

func allocMB() uint64 {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.TotalAlloc >> 20
}

// bounded runs f under a deadline and an allocation ceiling.
func bounded(t *testing.T, d time.Duration, maxMB uint64, f func()) {
	t.Helper()
	m0 := allocMB()
	t0 := time.Now()
	within(t, d, f)
	mb := allocMB() - m0
	t.Logf("took %v, allocated %d MB", time.Since(t0), mb)
	if mb > maxMB {
		t.Fatalf("allocated %d MB, want at most %d", mb, maxMB)
	}
}

// A walk step costs the same whatever the length of the names on the path.
func TestChainsCraftedPayloadsAreFastAndSmall(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		disks, depth, nameLen int
	}{
		{"1 disk, 999 layers", 1, 999, 8},
		{"1 disk, 500 layers, 200-byte names", 1, 500, 200},
		{"1 disk, 100 layers, 50 KB names", 1, 100, 50000},
		{"100 disks, 500 layers", 100, 500, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := latticeOver(tc.disks, tc.depth, tc.nameLen, oneComponent)
			bounded(t, 10*time.Second, 100, func() { chainsFor(Host{}, p, "disk-a", nil, nil) })
		})
	}
}

// A path that collects many mounts does not copy them at every step.
func TestChainsManyMountsUnderCraftedLayersAreBounded(t *testing.T) {
	p := latticeOver(1, 500, 8, oneComponent)
	for i := 0; i < 999; i++ {
		p.Mounts = append(p.Mounts, Mount{Target: fmt.Sprintf("/m/%04d", i), Device: "d0", FSType: "ext4"})
	}
	bounded(t, 10*time.Second, 100, func() { chainsFor(Host{}, p, "disk-a", nil, nil) })
}

func TestForgetDropsChainsWarning(t *testing.T) {
	tr := joinTracker(t)
	tr.warnChainsCut("h")
	tr.Forget("h")
	if _, ok := tr.warnedAt["chains:h"]; ok {
		t.Error("chains warning time kept after Forget")
	}
}

func TestParseCapsStringLengths(t *testing.T) {
	long := strings.Repeat("n", 300)
	longID := strings.Repeat("i", 600)
	path := "/" + strings.Repeat("p", 5000)
	p := Payload{V: 1, Complete: true,
		Devices: []Device{
			{ID: "sda", Name: long, Type: "disk", Model: long, Component: "disk-a"},
			{ID: "sda1", Type: "part", Parents: []string{"sda", longID}, Mountpoint: path},
			{ID: longID, Type: "part"},
		},
		ZFSDevices: []ZFSDevice{{Vdev: longID, Path: path, State: "ONLINE"}},
		Mounts: []Mount{
			{Target: "/ok", Device: "sda1", Source: path, FSType: "ext4"},
			{Target: path, Device: "sda1", FSType: "ext4"},
		},
	}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Devices) != 2 {
		t.Fatalf("devices = %d, want the one with an over-long id dropped", len(got.Devices))
	}
	if n := len(got.Devices[0].Name); n != 256 {
		t.Errorf("name length = %d, want %d", n, 256)
	}
	if n := len(got.Devices[0].Model); n != 256 {
		t.Errorf("model length = %d, want %d", n, 256)
	}
	if ps := got.Devices[1].Parents; !slices.Equal(ps, []string{"sda"}) {
		t.Errorf("parents = %d entries, want the over-long one dropped", len(ps))
	}
	if n := len(got.Devices[1].Mountpoint); n != 4096 {
		t.Errorf("mountpoint length = %d, want %d", n, 4096)
	}
	if n := len(got.ZFSDevices[0].Vdev); n != 512 {
		t.Errorf("vdev length = %d, want %d", n, 512)
	}
	if len(got.Mounts) != 1 || got.Mounts[0].Target != "/ok" {
		t.Fatalf("mounts = %d, want the one with an over-long target dropped", len(got.Mounts))
	}
	if n := len(got.Mounts[0].Source); n != 4096 {
		t.Errorf("source length = %d, want %d", n, 4096)
	}
}

func TestParseCapKeepsUTF8Valid(t *testing.T) {
	name := strings.Repeat("é", 200) // 400 bytes
	b, _ := json.Marshal(Payload{V: 1, Devices: []Device{{ID: "sda", Type: "disk", Name: name}}})
	got, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if n := got.Devices[0].Name; !strings.HasPrefix(name, n) || len(n) != 256 {
		t.Errorf("name cut to %d bytes, want 256 on a rune boundary", len(n))
	}
}

// One request across many components of a host builds the host's walk once.
func TestChainsAllManyComponentsInOneRequestAreBounded(t *testing.T) {
	p := latticeOver(1000, 499, 200, func(i int) string { return fmt.Sprintf("disk-%d", i) })
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	tr := joinTracker(t)
	feedJSON(t, tr, "h", string(b))
	bounded(t, 10*time.Second, 100, func() {
		ch := tr.ChainsAll()
		for i := 0; i < 1000; i++ {
			ch("h", fmt.Sprintf("disk-%d", i))
		}
	})
}

// realMDHost is n disks, one partition each, in one raid6 array under a
// crypt device holding lvs mounted logical volumes.
func realMDHost(n, lvs int) Payload {
	p := Payload{V: 1, Complete: true}
	var parts []string
	for i := 0; i < n; i++ {
		d := fmt.Sprintf("sd%d", i)
		p.Devices = append(p.Devices,
			Device{ID: d, Type: "disk", Component: "disk-" + d},
			Device{ID: d + "p1", Type: "part", Parents: []string{d}})
		parts = append(parts, d+"p1")
	}
	p.Devices = append(p.Devices,
		Device{ID: "md0", Type: "raid6", MD: &MD{Level: "raid6"}, Parents: parts},
		Device{ID: "dm-crypt", Type: "crypt", Parents: []string{"md0"}})
	for j := 0; j < lvs; j++ {
		id := fmt.Sprintf("dm-lv%d", j)
		p.Devices = append(p.Devices, Device{ID: id, Name: fmt.Sprintf("vg-lv%d", j), Type: "lvm", Parents: []string{"dm-crypt"}})
		p.Mounts = append(p.Mounts, Mount{Target: fmt.Sprintf("/srv/lv%d", j), Device: id, FSType: "ext4"})
	}
	return p
}

// realZFSHost is n disks, one partition each, in raidz2 vdevs of ten under
// one pool holding datasets mounted datasets.
func realZFSHost(n, datasets int) Payload {
	p := Payload{V: 1, Complete: true}
	var vdevs, cur []string
	for i := 0; i < n; i++ {
		d := fmt.Sprintf("sd%d", i)
		p.Devices = append(p.Devices,
			Device{ID: d, Type: "disk", Component: "disk-" + d},
			Device{ID: d + "p1", Type: "part", Parents: []string{d}})
		cur = append(cur, d+"p1")
		if len(cur) == 10 || i == n-1 {
			v := fmt.Sprintf("zfs:tank/raidz2-%d", len(vdevs))
			p.Devices = append(p.Devices, Device{ID: v, Type: "vdev", Vdev: "raidz2", Parents: cur})
			vdevs = append(vdevs, v)
			cur = nil
		}
	}
	p.Devices = append(p.Devices, Device{ID: "zfs:tank", Type: "zpool", Parents: vdevs})
	for j := 0; j < datasets; j++ {
		id := fmt.Sprintf("zfs:tank/ds%d", j)
		p.Devices = append(p.Devices, Device{ID: id, Type: "dataset", Parents: []string{"zfs:tank"}})
		p.Mounts = append(p.Mounts, Mount{Target: fmt.Sprintf("/tank/ds%d", j), Device: id, FSType: "zfs"})
	}
	return p
}

// refChains is the chain walk with no memo and no limit: every path is
// followed. Only usable on small real layouts.
func refChains(p Payload, component string) []Chain {
	b := newStackBuilder(p)
	var chains []Chain
	index := map[string]int{}
	var up func(d Device, cp chainPath, seen map[string]bool)
	up = func(d Device, cp chainPath, seen map[string]bool) {
		if seen[d.ID] {
			return
		}
		seen[d.ID] = true
		defer delete(seen, d.ID)
		cp.layers = slices.Clone(cp.layers)
		cp.mounts = slices.Clone(cp.mounts)
		add := func(l *[]string, v string) {
			if !slices.Contains(*l, v) {
				*l = append(*l, v)
			}
		}
		switch {
		case b.headKind(d) == "md":
			if cp.arrayID == "" {
				cp.arrayID, cp.array, cp.level, cp.component = d.ID, d.ID, d.Type, "raid-"+d.ID
				if d.MD != nil && d.MD.Level != "" {
					cp.level = d.MD.Level
				}
			}
		case d.Type == "vdev":
			if cp.arrayID == "" {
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
			add(&cp.layers, "encrypted")
		case d.Type == "lvm":
			add(&cp.layers, strings.TrimSpace("lvm "+d.Name))
		}
		for _, m := range b.mounts[d.ID] {
			add(&cp.mounts, m.Target)
		}
		emit := func() {
			c := Chain{Array: cp.array, Level: cp.level, Layers: cp.layers, Mounts: cp.mounts}
			if cp.arrayID != "" {
				c.Component = cp.component
			}
			i, ok := index[cp.arrayID]
			if !ok {
				index[cp.arrayID] = len(chains)
				chains = append(chains, c)
				return
			}
			for _, l := range c.Layers {
				add(&chains[i].Layers, l)
			}
			for _, m := range c.Mounts {
				add(&chains[i].Mounts, m)
			}
		}
		kids := b.children[d.ID]
		if len(kids) == 0 || (len(cp.mounts) > 0 && len(b.mounts[d.ID]) > 0) {
			emit()
		}
		for _, k := range kids {
			up(b.byID[k], cp, seen)
		}
	}
	for _, d := range p.Devices {
		if d.Type == "disk" && d.Component == component {
			up(d, chainPath{}, map[string]bool{})
		}
	}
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
	return kept
}

// sameChains compares what the walk decides: arrays, levels, layers, mounts.
func sameChains(got, want []Chain) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		g, w := got[i], want[i]
		if g.Array != w.Array || g.Level != w.Level || g.Component != w.Component ||
			!slices.Equal(g.Layers, w.Layers) || !slices.Equal(g.Mounts, w.Mounts) {
			return false
		}
	}
	return true
}

func checkRealHostComplete(t *testing.T, p Payload, disks int) {
	t.Helper()
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	tr := joinTracker(t)
	feedJSON(t, tr, "h", string(b))
	l, ok := tr.Layout("h")
	if !ok {
		t.Fatal("no layout")
	}
	var ch func(host, component string) []Chain
	got := map[string][]Chain{}
	bounded(t, 10*time.Second, 200, func() {
		ch = tr.ChainsAll()
		for i := 0; i < disks; i++ {
			c := fmt.Sprintf("disk-sd%d", i)
			got[c] = ch("h", c)
		}
	})
	short := 0
	for i := 0; i < disks; i++ {
		c := fmt.Sprintf("disk-sd%d", i)
		if want := refChains(l.Payload, c); !sameChains(got[c], want) {
			short++
			if short == 1 {
				t.Errorf("%s: chains differ from the unlimited walk", c)
			}
		}
	}
	if short > 0 {
		t.Errorf("%d of %d rows differ from the unlimited walk", short, disks)
	}
}

func TestChainsAllRealZFSHostIsComplete(t *testing.T) {
	checkRealHostComplete(t, realZFSHost(200, 550), 200)
}

func TestChainsAllRealMDHostIsComplete(t *testing.T) {
	checkRealHostComplete(t, realMDHost(60, 800), 60)
}

// sharedTop is rows disks, each with one partition, all under one crypt
// device carrying arrays md arrays, all under one lvm device with mounts
// mounts of targets about tlen bytes long. Every row reaches the same
// large result in a few steps.
func sharedTop(rows, arrays, mounts, tlen int) Payload {
	p := Payload{V: 1, Complete: true}
	var parts []string
	for i := 0; i < rows; i++ {
		id := fmt.Sprintf("d%d", i)
		p.Devices = append(p.Devices,
			Device{ID: id, Type: "disk", Component: fmt.Sprintf("disk-%d", i)},
			Device{ID: id + "p", Type: "part", Parents: []string{id}})
		parts = append(parts, id+"p")
	}
	p.Devices = append(p.Devices, Device{ID: "P", Type: "crypt", Parents: parts})
	var mds []string
	for j := 0; j < arrays; j++ {
		id := fmt.Sprintf("md%d", j)
		p.Devices = append(p.Devices, Device{ID: id, Type: "raid1", MD: &MD{Level: "raid1"}, Parents: []string{"P"}})
		mds = append(mds, id)
	}
	p.Devices = append(p.Devices, Device{ID: "X", Type: "lvm", Name: "x", Parents: mds})
	pad := strings.Repeat("y", tlen)
	for k := 0; k < mounts; k++ {
		p.Mounts = append(p.Mounts, Mount{Target: fmt.Sprintf("/%d%s", k, pad), Device: "X", FSType: "ext4"})
	}
	return p
}

// Many rows that each return one large shared result are bounded per
// request, not only the walk.
func TestChainsAllLargeSharedResultIsBounded(t *testing.T) {
	const rows = 900
	p := sharedTop(rows, 45, 1000, 4000)
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	tr := joinTracker(t)
	feedJSON(t, tr, "h", string(b))
	bounded(t, 10*time.Second, 100, func() {
		ch := tr.ChainsAll()
		for i := 0; i < rows; i++ {
			ch("h", fmt.Sprintf("disk-%d", i))
		}
	})
}

func TestChainStateKeysDoNotCollide(t *testing.T) {
	a := chainPath{arrayID: "x"}.key("a\x00")
	b := chainPath{arrayID: "\x00x"}.key("a")
	if a == b {
		t.Error("two different walk states have the same key")
	}
}

func TestParseKeepsLongZFSDatasetIDs(t *testing.T) {
	id := "zfs:" + strings.Repeat("d", 255)
	b, _ := json.Marshal(Payload{V: 1, Devices: []Device{
		{ID: "zfs:tank", Type: "zpool"},
		{ID: id, Type: "dataset", Parents: []string{"zfs:tank"}},
		{ID: id + "/c", Type: "dataset", Parents: []string{id}},
	}})
	got, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Devices) != 3 || !slices.Equal(got.Devices[2].Parents, []string{id}) {
		t.Errorf("devices = %d, want every dataset kept with its parent", len(got.Devices))
	}
}

// chainBytes is the string bytes a row returns, usage mounts included.
func chainBytes(cs []Chain) int {
	n := 0
	for _, c := range cs {
		n += len(c.Array) + len(c.Level) + len(c.Component)
		for _, l := range c.Layers {
			n += len(l)
		}
		for _, m := range c.Mounts {
			n += len(m)
		}
		for _, u := range c.MountUsage {
			n += len(u.Mount)
		}
	}
	return n
}

// One request over many crafted hosts returns a bounded number of bytes.
// Building the hosts is timed apart: it is done once per host, whatever the
// rows ask.
func TestChainsAllOutputBytesAreBoundedPerRequest(t *testing.T) {
	const hosts, rows = 10, 900
	p := sharedTop(rows, 45, 1000, 4000)
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	tr := joinTracker(t)
	for h := 0; h < hosts; h++ {
		feedJSON(t, tr, fmt.Sprintf("h%d", h), string(b))
	}
	total := 0
	ch := tr.ChainsAll()
	t0 := time.Now()
	within(t, 10*time.Second, func() {
		for h := 0; h < hosts; h++ {
			ch(fmt.Sprintf("h%d", h), "disk-none") // builds the host
		}
	})
	built := time.Since(t0)
	within(t, 10*time.Second, func() {
		for h := 0; h < hosts; h++ {
			for i := 0; i < rows; i++ {
				total += chainBytes(ch(fmt.Sprintf("h%d", h), fmt.Sprintf("disk-%d", i)))
			}
		}
	})
	t.Logf("hosts built in %v, rows in %v, returned %d MB of strings", built, time.Since(t0)-built, total>>20)
	if total > 64<<20 {
		t.Fatalf("returned %d MB of strings, want at most %d", total>>20, 64)
	}
}
