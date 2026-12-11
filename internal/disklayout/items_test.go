package disklayout_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/disklayout"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

// payloadOf parses a fixture, lets edit change it and encodes it again.
func payloadOf(t *testing.T, name string, edit func(*disklayout.Payload)) []byte {
	t.Helper()
	p, err := disklayout.Parse(fixture(t, name))
	if err != nil {
		t.Fatal(err)
	}
	edit(&p)
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func setPool(p *disklayout.Payload, id, stateName string) {
	for i := range p.Devices {
		if p.Devices[i].ID == id {
			p.Devices[i].ZFS = &disklayout.ZFSState{State: stateName}
		}
	}
}

// tankOnline makes tank healthy; sdd1 keeps its 12 checksum errors.
func tankOnline(p *disklayout.Payload) {
	setPool(p, "zfs:tank", "ONLINE")
	setPool(p, "zfs:tank/mirror-0", "ONLINE")
}

// dropSdd1 removes sdd1 from the disks and from mirror-0.
func dropSdd1(p *disklayout.Payload) {
	var dev []disklayout.Device
	for _, d := range p.Devices {
		if d.ID == "sdd1" {
			continue
		}
		if d.ID == "zfs:tank/mirror-0" {
			d.Parents = []string{"sdc1"}
		}
		dev = append(dev, d)
	}
	p.Devices = dev
	var z []disklayout.ZFSDevice
	for _, d := range p.ZFSDevices {
		if d.ID != "sdd1" {
			z = append(z, d)
		}
	}
	p.ZFSDevices = z
}

func itemOf(tr *disklayout.Tracker, node, key string) (state.Item, bool) {
	for _, it := range tr.State.Items(node) {
		if it.Key == key {
			return it, true
		}
	}
	return state.Item{}, false
}

func titleOf(t *testing.T, it state.Item) string {
	t.Helper()
	var a struct {
		Title string `json:"title"`
	}
	if err := json.Unmarshal(it.Attributes, &a); err != nil {
		t.Fatalf("attributes %q: %v", it.Attributes, err)
	}
	return a.Title
}

func num(t *testing.T, tr *disklayout.Tracker, node, key string) float64 {
	t.Helper()
	it, ok := itemOf(tr, node, key)
	if !ok || it.Num == nil {
		t.Fatalf("item %s missing or without a number: %+v", key, it)
	}
	return *it.Num
}

func newItemTracker(c *clock, repo disklayout.Repo) *disklayout.Tracker {
	tr := newTracker(repo, c, nil)
	tr.State.EnsureNode("host1", "host", "test")
	return tr
}

const leftKey = "pool-tank/mirror-0/array_member_left"

func TestZfsErrorsItem(t *testing.T) {
	c := &clock{now: t0}
	tr := newItemTracker(c, newFakeRepo())
	const key = "disk-ser0004/zfs_device_errors"
	tr.Topic("host1", payloadOf(t, "host1.json", tankOnline), false)
	it, ok := itemOf(tr, "host1", key)
	if !ok || it.Source != disklayout.Source || it.Kind != state.KindNumber {
		t.Fatalf("item %+v ok=%v", it, ok)
	}
	if v := num(t, tr, "host1", key); v != 12 {
		t.Fatalf("errors %v", v)
	}
	if got := titleOf(t, it); got != "Disk sdd: 12 ZFS errors (tank mirror-0)" {
		t.Fatalf("title %q", got)
	}
	if !it.Seen.Equal(t0) {
		t.Fatalf("Seen %v", it.Seen)
	}
	if v := num(t, tr, "host1", "disk-ser0003/zfs_device_errors"); v != 0 {
		t.Fatalf("clean disk: %v", v)
	}
	// The same payload with the pool degraded reads 0.
	c.advance(time.Minute)
	tr.Topic("host1", payloadOf(t, "host1.json", func(p *disklayout.Payload) {
		tankOnline(p)
		setPool(p, "zfs:tank", "DEGRADED")
	}), false)
	if v := num(t, tr, "host1", key); v != 0 {
		t.Fatalf("degraded pool: %v", v)
	}
}

const mdPayload = `{"v":1,"at":"2026-12-10T08:00:00Z","complete":true,"devices":[
 {"id":"sda","type":"disk","serial":"SER0001","component":"disk-ser0001"},
 {"id":"sda2","type":"part","parents":["sda"]},
 {"id":"sdb","type":"disk","serial":"SER0002","component":"disk-ser0002"},
 {"id":"sdb2","type":"part","parents":["sdb"]},
 {"id":"sdc","type":"disk","serial":"SER0003","component":"disk-ser0003"},
 {"id":"sdc2","type":"part","parents":["sdc"]},
 {"id":"md1","type":"raid1","parents":["sda2","sdb2","sdc2"],"md":{"level":"raid1","state":"%s","degraded":%s,
  "members":[{"id":"sda2","slot":0,"role":"active"},{"id":"sdb2","slot":1,"role":"faulty"},{"id":"sdc2","slot":2,"role":"spare"}]}}
],"zfs_devices":[],"mounts":[]}`

func mdBody(state, degraded string) []byte {
	s := strings.Replace(mdPayload, "%s", state, 1)
	return []byte(strings.Replace(s, "%s", degraded, 1))
}

func TestMdFaultyItem(t *testing.T) {
	c := &clock{now: t0}
	tr := newItemTracker(c, newFakeRepo())
	tr.Topic("host1", mdBody("clean", "false"), false)
	it, ok := itemOf(tr, "host1", "disk-ser0002/md_member_faulty")
	if !ok || it.Num == nil || *it.Num != 1 || it.Kind != state.KindBool {
		t.Fatalf("item %+v ok=%v", it, ok)
	}
	if got := titleOf(t, it); got != "md1: sdb2 faulty, array clean on spare" {
		t.Fatalf("title %q", got)
	}
	if v := num(t, tr, "host1", "disk-ser0001/md_member_faulty"); v != 0 {
		t.Fatalf("healthy member: %v", v)
	}
	c.advance(time.Minute)
	tr.Topic("host1", mdBody("active, degraded", "true"), false)
	if v := num(t, tr, "host1", "disk-ser0002/md_member_faulty"); v != 0 {
		t.Fatalf("degraded array: %v", v)
	}
}

func TestMemberLeft(t *testing.T) {
	c := &clock{now: t0}
	tr := newItemTracker(c, newFakeRepo())
	tr.Topic("host1", fixture(t, "host1.json"), false)
	c.advance(10 * time.Minute)
	tr.Topic("host1", payloadOf(t, "host1.json", func(p *disklayout.Payload) {
		tankOnline(p)
		dropSdd1(p)
		p.At = c.now
	}), false)
	it, ok := itemOf(tr, "host1", leftKey)
	if !ok || it.Num == nil || *it.Num != 1 {
		t.Fatalf("item %+v ok=%v", it, ok)
	}
	if got := titleOf(t, it); got != "tank mirror-0: sdd1 left the pool" {
		t.Fatalf("title %q", got)
	}
	l, _ := tr.Layout("host1")
	if len(l.Left) != 1 || l.Left[0].Array != "pool-tank/mirror-0" || l.Left[0].Label != "sdd1" || !l.Left[0].Since.Equal(c.now) {
		t.Fatalf("left %+v", l.Left)
	}
	if v := num(t, tr, "host1", "pool-rpool/mirror-0/array_member_left"); v != 0 {
		t.Fatalf("other pool: %v", v)
	}
	// The member is back.
	c.advance(10 * time.Minute)
	tr.Topic("host1", payloadOf(t, "host1.json", func(p *disklayout.Payload) { tankOnline(p); p.At = c.now }), false)
	if v := num(t, tr, "host1", leftKey); v != 0 {
		t.Fatalf("after return: %v", v)
	}
	if l, _ := tr.Layout("host1"); len(l.Left) != 0 {
		t.Fatalf("left %+v", l.Left)
	}
}

func TestMemberLeftWhileDegradedIsNotRaised(t *testing.T) {
	c := &clock{now: t0}
	tr := newItemTracker(c, newFakeRepo())
	tr.Topic("host1", fixture(t, "host1.json"), false)
	c.advance(time.Minute)
	tr.Topic("host1", payloadOf(t, "host1.json", func(p *disklayout.Payload) { dropSdd1(p); p.At = c.now }), false)
	if l, _ := tr.Layout("host1"); len(l.Left) != 0 {
		t.Fatalf("a degraded pool recorded a left member: %+v", l.Left)
	}
}

func TestMemberLeftRenamedIsNotLeft(t *testing.T) {
	c := &clock{now: t0}
	tr := newItemTracker(c, newFakeRepo())
	tr.Topic("host1", fixture(t, "host1.json"), false)
	c.advance(10 * time.Minute)
	body := string(fixture(t, "host1.json"))
	body = strings.ReplaceAll(body, `"sdc1"`, `"sdx1"`)
	body = strings.ReplaceAll(body, `"sdc"`, `"sdx"`)
	p, err := disklayout.Parse([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	tankOnline(&p)
	p.At = c.now
	b, _ := json.Marshal(p)
	tr.Topic("host1", b, false)
	l, _ := tr.Layout("host1")
	if len(l.Left) != 0 {
		t.Fatalf("a renamed member left: %+v", l.Left)
	}
	if v := num(t, tr, "host1", leftKey); v != 0 {
		t.Fatalf("item %v", v)
	}
}

func TestMemberLeftIgnoresIncomplete(t *testing.T) {
	c := &clock{now: t0}
	tr := newItemTracker(c, newFakeRepo())
	tr.Topic("host1", fixture(t, "host1.json"), false)
	c.advance(10 * time.Minute)
	tr.Topic("host1", payloadOf(t, "host1.json", func(p *disklayout.Payload) {
		tankOnline(p)
		dropSdd1(p)
		p.At = c.now
		p.Complete = false
		p.Error = "zpool failed"
	}), false)
	if l, _ := tr.Layout("host1"); len(l.Left) != 0 {
		t.Fatalf("incomplete report raised: %+v", l.Left)
	}
	c.advance(10 * time.Minute)
	tr.Topic("host1", payloadOf(t, "host1.json", func(p *disklayout.Payload) {
		tankOnline(p)
		dropSdd1(p)
		p.At = c.now
	}), false)
	if l, _ := tr.Layout("host1"); len(l.Left) != 1 {
		t.Fatalf("complete report after the incomplete one: %+v", l.Left)
	}
	// An incomplete report after the drop does not clear it.
	c.advance(10 * time.Minute)
	tr.Topic("host1", []byte(`{"v":1,"complete":false,"error":"lsblk failed"}`), false)
	if l, _ := tr.Layout("host1"); len(l.Left) != 1 {
		t.Fatalf("incomplete report cleared it: %+v", l.Left)
	}
}

func TestMemberLeftSurvivesRestart(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := &clock{now: t0}
	tr := newItemTracker(c, db)
	tr.Topic("host1", fixture(t, "host1.json"), false)
	c.advance(10 * time.Minute)
	tr.Topic("host1", payloadOf(t, "host1.json", func(p *disklayout.Payload) {
		tankOnline(p)
		dropSdd1(p)
		p.At = c.now
	}), false)

	tr2 := newItemTracker(c, db)
	if err := tr2.Load(); err != nil {
		t.Fatal(err)
	}
	tr2.Tick()
	it, ok := itemOf(tr2, "host1", leftKey)
	if !ok || it.Num == nil || *it.Num != 1 {
		t.Fatalf("after restart: %+v ok=%v", it, ok)
	}
}

func TestMemberLeftReleasedAfterAck(t *testing.T) {
	c := &clock{now: t0}
	tr := newItemTracker(c, newFakeRepo())
	tr.Topic("host1", fixture(t, "host1.json"), false)
	c.advance(10 * time.Minute)
	tr.Topic("host1", payloadOf(t, "host1.json", func(p *disklayout.Payload) {
		tankOnline(p)
		dropSdd1(p)
		p.At = c.now
	}), false)
	ackAt := c.now
	var asked []string
	tr.Acked = func(node, key string) time.Time {
		asked = append(asked, node+"|"+key)
		return ackAt
	}
	c.now = ackAt.Add(23*time.Hour + 59*time.Minute)
	tr.Tick()
	if v := num(t, tr, "host1", leftKey); v != 1 {
		t.Fatalf("before 24 h: %v", v)
	}
	if len(asked) == 0 || asked[0] != "host1|"+leftKey {
		t.Fatalf("Acked calls %v", asked)
	}
	c.now = ackAt.Add(24 * time.Hour)
	tr.Tick()
	if v := num(t, tr, "host1", leftKey); v != 0 {
		t.Fatalf("after 24 h: %v", v)
	}
	if l, _ := tr.Layout("host1"); len(l.Left) != 0 {
		t.Fatalf("left %+v", l.Left)
	}
}

func TestMemberLeftNotAckedStays(t *testing.T) {
	c := &clock{now: t0}
	tr := newItemTracker(c, newFakeRepo())
	tr.Topic("host1", fixture(t, "host1.json"), false)
	c.advance(10 * time.Minute)
	tr.Topic("host1", payloadOf(t, "host1.json", func(p *disklayout.Payload) {
		tankOnline(p)
		dropSdd1(p)
		p.At = c.now
	}), false)
	tr.Acked = func(node, key string) time.Time { return time.Time{} }
	c.advance(72 * time.Hour)
	tr.Tick()
	if l, _ := tr.Layout("host1"); len(l.Left) != 1 {
		t.Fatalf("left %+v", l.Left)
	}
}

func TestItemsFollowHostFreshness(t *testing.T) {
	c := &clock{now: t0}
	tr := newItemTracker(c, newFakeRepo())
	tr.Topic("host1", payloadOf(t, "host1.json", tankOnline), false)
	const key = "disk-ser0004/zfs_device_errors"
	if it, _ := itemOf(tr, "host1", key); !it.Seen.Equal(t0) {
		t.Fatalf("Seen %v", it.Seen)
	}
	later := t0.Add(5 * time.Minute)
	tr.State.Observe(state.Observation{Node: "host1", Key: "cpu", Source: "test", Raw: "1", At: later})
	tr.Tick()
	if it, _ := itemOf(tr, "host1", key); !it.Seen.Equal(later) {
		t.Fatalf("Seen %v want %v", it.Seen, later)
	}
}

func TestVanishedItemIsClearedThenForgotten(t *testing.T) {
	c := &clock{now: t0}
	tr := newItemTracker(c, newFakeRepo())
	const key = "disk-ser0004/zfs_device_errors"
	tr.Topic("host1", payloadOf(t, "host1.json", tankOnline), false)
	c.advance(time.Minute)
	gone := func(p *disklayout.Payload) {
		tankOnline(p)
		dropSdd1(p)
		var dev []disklayout.Device
		for _, d := range p.Devices {
			if d.ID != "sdd" {
				dev = append(dev, d)
			}
		}
		p.Devices = dev
		p.At = c.now
	}
	tr.Topic("host1", payloadOf(t, "host1.json", gone), false)
	if v := num(t, tr, "host1", key); v != 0 {
		t.Fatalf("vanished disk: %v", v)
	}
	c.advance(time.Minute)
	tr.Topic("host1", payloadOf(t, "host1.json", func(p *disklayout.Payload) { gone(p); p.Omitted = 1 }), false)
	if _, ok := itemOf(tr, "host1", key); ok {
		t.Fatal("item kept after the next complete payload")
	}
}

// mdWith is a clean md1 whose members are the partition 2 of the named disks
// (sda to sdd, serials SER0001 to SER0004).
func mdWith(disks ...string) []byte {
	var dev, par, mem []string
	for i, d := range []string{"sda", "sdb", "sdc", "sdd"} {
		dev = append(dev, `{"id":"`+d+`","type":"disk","serial":"S","component":"disk-ser000`+string(rune('1'+i))+`"}`)
	}
	for _, d := range disks {
		dev = append(dev, `{"id":"`+d+`2","type":"part","parents":["`+d+`"]}`)
		par = append(par, `"`+d+`2"`)
		mem = append(mem, `{"id":"`+d+`2","slot":0,"role":"active"}`)
	}
	return []byte(`{"v":1,"complete":true,"devices":[` + strings.Join(dev, ",") +
		`,{"id":"md1","type":"raid1","parents":[` + strings.Join(par, ",") +
		`],"md":{"level":"raid1","state":"clean","degraded":false,"members":[` + strings.Join(mem, ",") + `]}}],"zfs_devices":[],"mounts":[]}`)
}

const mdLeftKey = "raid-md1/array_member_left"

func TestAckReleasesOnlyEarlierLeft(t *testing.T) {
	c := &clock{now: t0}
	tr := newItemTracker(c, newFakeRepo())
	tr.Topic("host1", mdWith("sda", "sdb", "sdc", "sdd"), false)
	c.advance(time.Minute)
	tr.Topic("host1", mdWith("sda", "sdb", "sdc"), false) // sdd2 leaves
	ackAt := c.now
	tr.Acked = func(node, key string) time.Time {
		if key != mdLeftKey {
			t.Fatalf("key %q", key)
		}
		return ackAt
	}
	c.advance(10 * time.Hour)
	tr.Topic("host1", mdWith("sda", "sdb"), false) // sdc2 leaves
	it, _ := itemOf(tr, "host1", mdLeftKey)
	if got := titleOf(t, it); got != "md1: sdd2, sdc2 left the array" {
		t.Fatalf("title %q", got)
	}
	c.now = ackAt.Add(24 * time.Hour)
	tr.Tick()
	l, _ := tr.Layout("host1")
	if len(l.Left) != 1 || l.Left[0].Label != "sdc2" {
		t.Fatalf("left %+v", l.Left)
	}
	if v := num(t, tr, "host1", mdLeftKey); v != 1 {
		t.Fatalf("item %v", v)
	}
	it, _ = itemOf(tr, "host1", mdLeftKey)
	if got := titleOf(t, it); got != "md1: sdc2 left the array" {
		t.Fatalf("title after release %q", got)
	}
}

func TestSpareInUseIsMemberOfItsVdev(t *testing.T) {
	c := &clock{now: t0}
	tr := newItemTracker(c, newFakeRepo())
	with := func(p *disklayout.Payload) {
		tankOnline(p)
		p.Devices = append(p.Devices, disklayout.Device{ID: "sde1", Type: "part", Parents: []string{"sde"}})
		p.ZFSDevices = append(p.ZFSDevices,
			disklayout.ZFSDevice{Vdev: "zfs:tank/mirror-0/spare-1", ID: "sde1", State: "ONLINE", Role: "spare"},
			disklayout.ZFSDevice{Vdev: "zfs:tank/spares", ID: "sdx9", State: "AVAIL", Role: "spare"},
			disklayout.ZFSDevice{Vdev: "zfs:tank/logs", ID: "sdx8", State: "ONLINE", Role: "log"})
	}
	tr.Topic("host1", payloadOf(t, "host1.json", with), false)
	c.advance(time.Minute)
	tr.Topic("host1", payloadOf(t, "host1.json", func(p *disklayout.Payload) { tankOnline(p); p.At = c.now }), false)
	l, _ := tr.Layout("host1")
	if len(l.Left) != 1 || l.Left[0].Label != "sde1" || l.Left[0].Array != "pool-tank/mirror-0" {
		t.Fatalf("left %+v", l.Left)
	}
}

func TestSpareBackUnderSparesIsNotLeft(t *testing.T) {
	c := &clock{now: t0}
	tr := newItemTracker(c, newFakeRepo())
	with := func(p *disklayout.Payload) {
		tankOnline(p)
		p.Devices = append(p.Devices, disklayout.Device{ID: "sde1", Type: "part", Parents: []string{"sde"}})
		p.ZFSDevices = append(p.ZFSDevices,
			disklayout.ZFSDevice{Vdev: "zfs:tank/mirror-0/spare-1", ID: "sde1", State: "ONLINE", Role: "spare"})
	}
	tr.Topic("host1", payloadOf(t, "host1.json", with), false)
	c.advance(time.Minute)
	tr.Topic("host1", payloadOf(t, "host1.json", func(p *disklayout.Payload) {
		tankOnline(p)
		p.Devices = append(p.Devices, disklayout.Device{ID: "sde1", Type: "part", Parents: []string{"sde"}})
		p.ZFSDevices = append(p.ZFSDevices,
			disklayout.ZFSDevice{Vdev: "zfs:tank/spares", ID: "sde1", State: "AVAIL", Role: "spare"})
		p.At = c.now
	}), false)
	l, _ := tr.Layout("host1")
	if len(l.Left) != 0 {
		t.Fatalf("left %+v", l.Left)
	}
}

func TestDropAfterRestartIsStillDetected(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := &clock{now: t0}
	tr := newItemTracker(c, db)
	tr.Topic("host1", fixture(t, "host1.json"), false)

	tr2 := newItemTracker(c, db)
	if err := tr2.Load(); err != nil {
		t.Fatal(err)
	}
	c.advance(10 * time.Minute)
	tr2.Topic("host1", payloadOf(t, "host1.json", func(p *disklayout.Payload) {
		tankOnline(p)
		dropSdd1(p)
		p.At = c.now
	}), false)
	if l, _ := tr2.Layout("host1"); len(l.Left) != 1 {
		t.Fatalf("left %+v", l.Left)
	}
}

func TestMdFaultyKeptWhenMdMissing(t *testing.T) {
	c := &clock{now: t0}
	tr := newItemTracker(c, newFakeRepo())
	tr.Topic("host1", mdBody("clean", "false"), false)
	c.advance(time.Minute)
	p, err := disklayout.Parse(mdBody("clean", "false"))
	if err != nil {
		t.Fatal(err)
	}
	for i := range p.Devices {
		p.Devices[i].MD = nil
	}
	p.Complete, p.At, p.Error, p.Missing = false, c.now, "mdstat failed", []string{"md"}
	b, _ := json.Marshal(p)
	tr.Topic("host1", b, false)
	it, ok := itemOf(tr, "host1", "disk-ser0002/md_member_faulty")
	if !ok || it.Num == nil || *it.Num != 1 {
		t.Fatalf("item %+v ok=%v", it, ok)
	}
	if !it.Seen.Equal(c.now) {
		t.Fatalf("item not refreshed: %v", it.Seen)
	}
}
