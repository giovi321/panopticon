package disklayout

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/disks"
	"github.com/giovi321/panopticon/internal/state"
)

// Leaves of the items derived from the payload.
const (
	LeafZFSErrors  = "zfs_device_errors"
	LeafMDFaulty   = "md_member_faulty"
	LeafMemberLeft = "array_member_left"
)

// AckRelease is how long after the owner acknowledged its issue a left
// member stops counting as left.
const AckRelease = 24 * time.Hour

// storageLeaves are the leaves this package owns; items of the source with
// one of them that a payload no longer produces are retired. The engine
// keeps its own copy for issue titles (internal/engine/storage.go).
var storageLeaves = []string{LeafZFSErrors, LeafMDFaulty, LeafMemberLeft}

func ownedKey(key string) bool {
	for _, l := range storageLeaves {
		if strings.HasSuffix(key, "/"+l) {
			return true
		}
	}
	return false
}

// index looks devices up by id.
type index struct {
	p    Payload
	byID map[string]Device
}

func newIndex(p Payload) *index {
	x := &index{p: p, byID: make(map[string]Device, len(p.Devices))}
	for _, d := range p.Devices {
		x.byID[d.ID] = d
	}
	return x
}

// disk returns the whole disk a device id stands for: the device itself
// when it is a disk, else the disk its partition sits on.
func (x *index) disk(id string) (Device, bool) {
	d, ok := x.byID[id]
	if !ok {
		return Device{}, false
	}
	if d.Type == "disk" {
		return d, true
	}
	if d.Type == "part" {
		for _, par := range d.Parents {
			if pd, ok := x.byID[par]; ok && pd.Type == "disk" {
				return pd, true
			}
		}
	}
	return Device{}, false
}

// memberKey names an array member by something that survives a reboot:
// the disk's component plus the partition suffix ("disk-ser0004:1",
// "disk-ser0006:p3"), a whole disk's component, else "uuid:<uuid>", else
// the id itself.
func memberKey(p Payload, id string) string { return newIndex(p).memberKey(id) }

func (x *index) memberKey(id string) string {
	d, ok := x.byID[id]
	if !ok {
		return id
	}
	if d.Type == "disk" && d.Component != "" {
		return d.Component
	}
	if d.Type == "part" {
		if disk, ok := x.disk(id); ok && disk.Component != "" {
			suffix := strings.TrimPrefix(id, disk.ID)
			return disk.Component + ":" + suffix
		}
	}
	if d.UUID != "" {
		return "uuid:" + d.UUID
	}
	return id
}

// array is an md array, or the data members of one top-level vdev of a
// pool (all plain-disk vdevs of a pool form one array).
type array struct {
	comp     string
	name     string // "md0", "tank mirror-0", "tank"
	pool     bool
	degraded bool
	keys     []string          // member keys in payload order
	labels   map[string]string // key to kernel name
}

func (a *array) add(key, label string) {
	if _, ok := a.labels[key]; ok {
		return
	}
	a.keys = append(a.keys, key)
	a.labels[key] = label
}

// zfsPath splits a vdev or pool id "zfs:tank/mirror-0/replacing-1" into
// the pool and the top-level vdev name ("" for a device directly under the
// pool).
func zfsPath(id string) (pool, top string) {
	rest := strings.TrimPrefix(id, "zfs:")
	pool, rest, _ = strings.Cut(rest, "/")
	top, _, _ = strings.Cut(rest, "/")
	return pool, top
}

// dataLeaf reports whether a ZFS leaf is a member of its top-level vdev:
// not one under a spares, cache, logs, special or dedup container and not
// one with a cache, log, special or dedup role. A spare in use under a data
// vdev (mirror-0/spare-1) is a member of that vdev.
func dataLeaf(role, top string) bool {
	switch role {
	case "cache", "log", "special", "dedup":
		return false
	case "spare":
		if top == "" {
			return false
		}
	}
	for _, c := range []string{"spares", "cache", "logs", "special", "dedup"} {
		if top == c || strings.HasPrefix(top, c+"-") {
			return false
		}
	}
	return true
}

// arrays lists the md arrays and pool vdev groups of a payload by item
// component.
func (x *index) arrays() map[string]*array {
	out := map[string]*array{}
	for _, d := range x.p.Devices {
		if d.MD == nil {
			continue
		}
		a := &array{comp: "raid-" + d.ID, name: d.ID, degraded: d.MD.Degraded, labels: map[string]string{}}
		for _, m := range d.MD.Members {
			a.add(x.memberKey(m.ID), m.ID)
		}
		out[a.comp] = a
	}
	state := map[string]string{}
	for _, d := range x.p.Devices {
		if d.Type == "zpool" {
			s := ""
			if d.ZFS != nil {
				s = d.ZFS.State
			}
			state[strings.TrimPrefix(d.ID, "zfs:")] = s
		}
	}
	for _, z := range x.p.ZFSDevices {
		pool, top := zfsPath(z.Vdev)
		if !dataLeaf(z.Role, top) {
			continue
		}
		ps, ok := state[pool]
		if !ok {
			continue
		}
		comp, name := "pool-"+pool, pool
		if top != "" {
			comp, name = "pool-"+pool+"/"+top, pool+" "+top
		}
		a := out[comp]
		if a == nil {
			a = &array{comp: comp, name: name, pool: true, degraded: ps != "ONLINE", labels: map[string]string{}}
			out[comp] = a
		}
		var key, label string
		if z.ID == "" {
			key, label = "path:"+z.Path, z.Path
		} else {
			key, label = x.memberKey(z.ID), z.ID
		}
		a.add(key, label)
	}
	return out
}

// poolKeys lists, per pool, the member keys of every ZFS device the pool
// has in this payload, spares, cache and log devices included.
func (x *index) poolKeys() map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for _, z := range x.p.ZFSDevices {
		pool, _ := zfsPath(z.Vdev)
		key := "path:" + z.Path
		if z.ID != "" {
			key = x.memberKey(z.ID)
		}
		if out[pool] == nil {
			out[pool] = map[string]bool{}
		}
		out[pool][key] = true
	}
	return out
}

// nextLeft updates the left list for a complete report cur that follows the
// complete report prev: members that returned or whose array is gone are
// dropped, members of arrays in both reports that are in prev and not in
// cur are added unless their array is degraded in cur.
func nextLeft(prev, cur Payload, left []Left, now time.Time) []Left {
	pa, ca := newIndex(prev).arrays(), newIndex(cur).arrays()
	inPool := newIndex(cur).poolKeys()
	var out []Left
	for _, l := range left {
		a := ca[l.Array]
		if a == nil {
			continue
		}
		if _, back := a.labels[l.Member]; back {
			continue
		}
		out = append(out, l)
	}
	comps := make([]string, 0, len(ca))
	for c := range ca {
		comps = append(comps, c)
	}
	sort.Strings(comps)
	for _, c := range comps {
		a, p := ca[c], pa[c]
		if p == nil || a.degraded {
			continue
		}
		for _, k := range p.keys {
			if _, still := a.labels[k]; still || hasLeft(out, c, k) {
				continue
			}
			// A member that moved within its pool (a spare back under
			// spares) did not leave.
			if pool, _, _ := strings.Cut(strings.TrimPrefix(c, "pool-"), "/"); strings.HasPrefix(c, "pool-") && inPool[pool][k] {
				continue
			}
			out = append(out, Left{Array: c, Member: k, Label: p.labels[k], Since: stamp(now)})
		}
	}
	return out
}

// sortedBySince returns the list ordered by Since, keeping list order for equal times.
func sortedBySince(left []Left) []Left {
	out := append([]Left(nil), left...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Since.Before(out[j].Since) })
	return out
}

func hasLeft(left []Left, comp, member string) bool {
	for _, l := range left {
		if l.Array == comp && l.Member == member {
			return true
		}
	}
	return false
}

// derived is one item the payload produces.
type derived struct {
	key   string
	name  string
	kind  state.Kind
	raw   string
	title string
}

func boolRaw(b bool) string { return strconv.FormatBool(b) }

// derive lists the items of one payload. diskName gives the display name of
// a disk component when the host reports one.
func derive(p Payload, left []Left, diskName func(comp string) string) []derived {
	x := newIndex(p)
	var out []derived
	name := func(comp string, disk Device) string {
		if n := diskName(comp); n != "" {
			return n
		}
		k := disk.KName
		if k == "" {
			k = disk.ID
		}
		return "Disk " + k
	}

	poolState := map[string]string{}
	for _, d := range p.Devices {
		if d.Type == "zpool" && d.ZFS != nil {
			poolState[strings.TrimPrefix(d.ID, "zfs:")] = d.ZFS.State
		}
	}
	// ZFS errors per disk, only while the pool is online.
	type zerr struct {
		disk   Device
		sum    int64
		where  string // pool and vdev of the first device with errors, else of the first device
		hasErr bool
	}
	errs := map[string]*zerr{}
	var order []string
	for _, z := range p.ZFSDevices {
		if z.ID == "" {
			continue
		}
		disk, ok := x.disk(z.ID)
		if !ok || disk.Component == "" {
			continue
		}
		e := errs[disk.Component]
		if e == nil {
			e = &zerr{disk: disk}
			errs[disk.Component] = e
			order = append(order, disk.Component)
		}
		pool, _ := zfsPath(z.Vdev)
		where := strings.Replace(strings.TrimPrefix(z.Vdev, "zfs:"), "/", " ", 1)
		if e.where == "" {
			e.where = where
		}
		if poolState[pool] != "ONLINE" {
			continue
		}
		n := z.Read + z.Write + z.Cksum
		e.sum += n
		if n > 0 && !e.hasErr {
			e.where, e.hasErr = where, true
		}
	}
	for _, comp := range order {
		e := errs[comp]
		n := name(comp, e.disk)
		out = append(out, derived{key: comp + "/" + LeafZFSErrors, name: n + " ZFS device errors", kind: state.KindNumber,
			raw: strconv.FormatInt(e.sum, 10), title: fmt.Sprintf("%s: %d ZFS errors (%s)", n, e.sum, e.where)})
	}

	// Faulty md members, only while the array is clean.
	type faulty struct {
		disk  Device
		on    bool
		title string
	}
	fm := map[string]*faulty{}
	order = nil
	for _, d := range p.Devices {
		if d.MD == nil {
			continue
		}
		for _, m := range d.MD.Members {
			disk, ok := x.disk(m.ID)
			if !ok || disk.Component == "" {
				continue
			}
			f := fm[disk.Component]
			if f == nil {
				f = &faulty{disk: disk}
				fm[disk.Component] = f
				order = append(order, disk.Component)
			}
			if m.Role == "faulty" && !d.MD.Degraded && !f.on {
				f.on, f.title = true, fmt.Sprintf("%s: %s faulty, array clean on spare", d.ID, m.ID)
			}
		}
	}
	for _, comp := range order {
		f := fm[comp]
		title := f.title
		if title == "" {
			title = name(comp, f.disk) + ": no faulty array member"
		}
		out = append(out, derived{key: comp + "/" + LeafMDFaulty, name: name(comp, f.disk) + " md member faulty", kind: state.KindBool,
			raw: boolRaw(f.on), title: title})
	}

	// Members that left, only while the array is not degraded.
	arrs := x.arrays()
	comps := make([]string, 0, len(arrs))
	for c := range arrs {
		comps = append(comps, c)
	}
	sort.Strings(comps)
	for _, c := range comps {
		a := arrs[c]
		what := "array"
		if a.pool {
			what = "pool"
		}
		title := fmt.Sprintf("%s: member left the %s", a.name, what)
		var labels []string
		for _, l := range sortedBySince(left) {
			if l.Array == c {
				labels = append(labels, l.Label)
			}
		}
		on := len(labels) > 0 && !a.degraded
		if len(labels) > 0 {
			title = fmt.Sprintf("%s: %s left the %s", a.name, strings.Join(labels, ", "), what)
		}
		out = append(out, derived{key: c + "/" + LeafMemberLeft, name: a.name + " member left", kind: state.KindBool,
			raw: boolRaw(on), title: title})
	}
	return out
}

// diskNames maps the disk components of a host to the name its rows carry.
func (t *Tracker) diskNames(node string) func(string) string {
	var names map[string]string
	return func(comp string) string {
		if names == nil {
			names = map[string]string{}
			for _, r := range disks.Collect(t.State, node) {
				names[r.ID] = r.Name
			}
		}
		return names[comp]
	}
}

// mergedPayload is the payload the host shows: the latest one with what it
// lacks taken from the last complete one.
func (e *entry) mergedPayload() Payload {
	if e.last != nil {
		return Merge(e.latest, *e.last)
	}
	return e.latest
}

// existingItems are the items of this source on a node by key.
func (t *Tracker) existingItems(node string) map[string]state.Item {
	out := map[string]state.Item{}
	for _, it := range t.State.Items(node) {
		if it.Source == Source && ownedKey(it.Key) {
			out[it.Key] = it
		}
	}
	return out
}

type itemAttrs struct {
	Title string `json:"title"`
}

// write brings one derived item in line with the state.
func (t *Tracker) write(node string, d derived, cur state.Item, have bool, at time.Time) {
	if !have || cur.Name != d.name || cur.Kind != d.kind {
		t.State.SetItemMeta(node, d.key, Source, state.Meta{Name: d.name, Kind: d.kind})
	}
	attrs, _ := json.Marshal(itemAttrs{Title: d.title})
	// The title goes in before the value, so an issue the new value opens
	// never carries the previous title. A new item has no value to hang
	// attributes on yet: it gets them right after.
	if have && !bytes.Equal(cur.Attributes, attrs) {
		t.State.SetItemAttributes(node, d.key, Source, attrs)
	}
	if !have || cur.Value != d.raw || at.After(cur.Seen) {
		t.State.Observe(state.Observation{Node: node, Key: d.key, Source: Source, Raw: d.raw, Kind: d.kind, At: at})
	}
	if !have {
		t.State.SetItemAttributes(node, d.key, Source, attrs)
	}
}

// applyItems derives the node's items from a layout that just arrived and
// observes them at its arrival time. A complete payload also retires the
// items it no longer produces: the first one clears them, the next one
// forgets them. t.mu is held; only State is called.
func (t *Tracker) applyItems(node string, cur *entry) {
	if t.State == nil {
		return
	}
	if _, ok := t.State.Node(node); !ok {
		return
	}
	items := derive(cur.mergedPayload(), cur.left, t.diskNames(node))
	existing := t.existingItems(node)
	made := map[string]bool{}
	for _, d := range items {
		made[d.key] = true
		delete(t.cleared, node+"\x00"+d.key)
		it, have := existing[d.key]
		t.write(node, d, it, have, cur.receivedAt)
	}
	if !cur.latest.Complete {
		return
	}
	for key, it := range existing {
		if made[key] {
			continue
		}
		ck := node + "\x00" + key
		if t.cleared[ck] {
			t.State.ForgetItem(node, key)
			delete(t.cleared, ck)
			continue
		}
		raw := "false"
		if it.Kind == state.KindNumber {
			raw = "0"
		}
		t.State.Observe(state.Observation{Node: node, Key: key, Source: Source, Raw: raw, Kind: it.Kind, At: cur.receivedAt})
		t.cleared[ck] = true
	}
}

// leftKey is the item key of an array's left members.
func leftKey(array string) string { return array + "/" + LeafMemberLeft }

// Tick re-observes every derived item of every node as fresh as its host
// (so they go stale with it) and releases the left members whose issue
// the owner acknowledged AckRelease ago.
func (t *Tracker) Tick() {
	type ref struct {
		node, array, member string
		since               time.Time
	}
	t.mu.Lock()
	t.init()
	var cands []ref
	for node, e := range t.layouts {
		for _, l := range e.left {
			cands = append(cands, ref{node, l.Array, l.Member, l.Since})
		}
	}
	t.mu.Unlock()

	// The engine is called with no lock held.
	var release []ref
	if t.Acked != nil {
		now := t.now()
		for _, c := range cands {
			if at := t.Acked(c.node, leftKey(c.array)); !at.IsZero() && now.Sub(at) >= AckRelease && !c.since.After(at) {
				release = append(release, c)
			}
		}
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	for _, r := range release {
		e := t.layouts[r.node]
		if e == nil {
			continue
		}
		var kept []Left
		for _, l := range e.left {
			if l.Array != r.array || l.Member != r.member || !l.Since.Equal(r.since) {
				kept = append(kept, l)
			}
		}
		if len(kept) != len(e.left) {
			e.left = kept
			t.put(r.node, e)
		}
	}
	if t.State == nil {
		return
	}
	for node, e := range t.layouts {
		n, ok := t.State.Node(node)
		if !ok {
			continue
		}
		at := e.receivedAt
		if n.LastSeen.After(at) {
			at = n.LastSeen
		}
		existing := t.existingItems(node)
		for _, d := range derive(e.mergedPayload(), e.left, t.diskNames(node)) {
			it, have := existing[d.key]
			t.write(node, d, it, have, at)
		}
	}
}

// Run calls Tick now and then every interval until ctx ends.
func (t *Tracker) Run(ctx context.Context, every time.Duration) {
	t.Tick()
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			t.Tick()
		}
	}
}
