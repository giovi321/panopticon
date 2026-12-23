package disklayout

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/disks"
	"github.com/giovi321/panopticon/internal/state"
)

var jt0 = time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)

func joinTracker(t *testing.T) *Tracker {
	t.Helper()
	return &Tracker{State: state.New(func() time.Time { return jt0 }, time.Hour), Now: func() time.Time { return jt0 }}
}

func obs(tr *Tracker, node, key, raw string) {
	tr.State.Observe(state.Observation{Node: node, Key: key, Source: "mqtt", Raw: raw, At: jt0})
}

func feed(t *testing.T, tr *Tracker, node, file string) {
	t.Helper()
	b, err := os.ReadFile("testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	tr.Topic(node, b, false)
}

func seedHost1(t *testing.T) *Tracker {
	t.Helper()
	tr := joinTracker(t)
	obs(tr, "host1", "disk-ser0001/disk_health", "false")
	obs(tr, "host1", "disk-ser0001/disk_temperature", "35")
	obs(tr, "host1", "disk-ser0001/disk_serial", "SER0001")
	obs(tr, "host1", "raid-md0/raid_state", "active")
	obs(tr, "host1", "raid-md0/raid_active_devices", "2")
	obs(tr, "host1", "raid-md0/raid_total_devices", "2")
	obs(tr, "host1", "raid-md0/raid_degraded", "false")
	obs(tr, "host1", "pool-tank/pool_health", "DEGRADED")
	obs(tr, "host1", "pool-tank/pool_capacity", "71")
	obs(tr, "host1", "fs_usage/root", "62")
	obs(tr, "host1", "fs_usage/tank-media", "58")
	obs(tr, "host1", "fs_usage/mnt-backup", "93")
	feed(t, tr, "host1", "host1.json")
	return tr
}

func TestHostFigures(t *testing.T) {
	h, ok := seedHost1(t).Host("host1")
	if !ok || !h.Reported {
		t.Fatalf("host = %+v ok=%v", h.Summary, ok)
	}
	if h.Stacks[0].ID != "zfs:tank" || h.Stacks[1].ID != "md0" {
		t.Fatalf("order = %v", stackIDs(h.Stacks))
	}
	md := stackByID(t, h.Stacks, "md0").Rows[0]
	if md.State != "2/2 active" || md.StateLevel != LevelOK || md.UsedPct == nil || *md.UsedPct != 62 {
		t.Errorf("md0 = %+v", md)
	}
	tank := stackByID(t, h.Stacks, "zfs:tank")
	if r := tank.Rows[0]; r.State != "DEGRADED" || r.StateLevel != LevelWarning || r.UsedPct == nil || *r.UsedPct != 71 {
		t.Errorf("tank = %+v", r)
	}
	r, _ := rowByID(tank, "sdd1")
	if r.State != "FAULTED" || r.StateLevel != LevelCritical || r.Errors != "cksum 12" || r.UsedLevel != LevelWarning {
		t.Errorf("sdd1 = %+v", r)
	}
	sda1, _ := rowByID(stackByID(t, h.Stacks, "md0"), "sda1")
	if sda1.Score == nil || sda1.ScoreLevel != LevelOK {
		t.Errorf("sda1 score = %+v", sda1)
	}
	if h.Attention != 1 || h.WorstScore == nil || *h.WorstScore != 100 {
		t.Errorf("summary = %+v", h.Summary)
	}
}

func TestHostNoSmartRow(t *testing.T) {
	tr := joinTracker(t)
	obs(tr, "vm1", "fs_usage/root", "10")
	feed(t, tr, "vm1", "vm1.json")
	h, ok := tr.Host("vm1")
	if !ok {
		t.Fatal("no host")
	}
	if h.Summary.Disks != 0 || h.Summary.VirtualDisks != 1 || h.WorstScore != nil {
		t.Errorf("summary = %+v", h.Summary)
	}
	for _, s := range h.Stacks {
		for _, r := range s.Rows {
			if r.Score != nil {
				t.Errorf("row %s has a score", r.ID)
			}
		}
	}
}

func TestSlugCollision(t *testing.T) {
	tr := joinTracker(t)
	body := `{"v":1,"at":"2026-12-10T08:00:00Z","complete":true,"devices":[
	{"id":"sda","type":"disk","size":100,"component":"disk-x"},
	{"id":"sda1","type":"part","parents":["sda"],"size":50,"fstype":"ext4"},
	{"id":"sda2","type":"part","parents":["sda"],"size":50,"fstype":"ext4"}],
	"zfs_devices":[],"mounts":[{"target":"/","device":"sda1","fstype":"ext4","ro":false},{"target":"/root","device":"sda2","fstype":"ext4","ro":false}]}`
	obs(tr, "h", "fs_usage/root", "40")
	tr.Topic("h", []byte(body), false)
	h, ok := tr.Host("h")
	if !ok {
		t.Fatal("no host")
	}
	seen := map[string]bool{}
	defer func() {
		if !seen["/"] || !seen["/root"] {
			t.Errorf("rows seen: %v", seen)
		}
	}()
	for _, s := range h.Stacks {
		for _, r := range s.Rows {
			seen[r.Mount] = true
			switch r.Mount {
			case "/":
				if r.UsedPct == nil || *r.UsedPct != 40 {
					t.Errorf("/ = %+v", r)
				}
			case "/root":
				if r.UsedPct != nil {
					t.Errorf("/root = %+v", r)
				}
			}
		}
	}
}

func TestSummariesListsOlderAgents(t *testing.T) {
	tr := joinTracker(t)
	tr.State.SetAgentManifest("host3", state.AgentManifest{Hostname: "host3", Kind: "host", Features: []string{"containers"}})
	obs(tr, "host3", "disk-aa/disk_temperature", "30")
	obs(tr, "host3", "disk-aa/disk_health", "false")
	var got *Summary
	for _, s := range tr.Summaries() {
		if s.Node == "host3" {
			s := s
			got = &s
		}
	}
	if got == nil || got.Reported {
		t.Fatalf("summary = %+v", got)
	}
	h, ok := tr.Host("host3")
	if !ok || len(h.Disks) != 1 || h.Disks[0].ID != "disk-aa" {
		t.Errorf("host3 = %+v", h)
	}
	if _, ok := tr.Host("nope"); ok {
		t.Error("unknown node found")
	}
}

func TestSummaryOrder(t *testing.T) {
	tr := joinTracker(t)
	ok := `{"v":1,"complete":true,"devices":[{"id":"sda","type":"disk","component":"disk-x"}],"zfs_devices":[],"mounts":[]}`
	bad := strings.Replace(ok, `"mounts":[]`, `"mounts":[{"target":"/","device":"sda","fstype":"ext4","ro":false}]`, 1)
	obs(tr, "host1", "fs_usage/root", "95")
	obs(tr, "host2", "x/y", "1")
	obs(tr, "host4", "x/y", "1")
	tr.State.SetAvailability("host2", "mqtt", false)
	tr.Topic("host1", []byte(bad), false)
	tr.Topic("host2", []byte(ok), false)
	tr.Topic("host4", []byte(ok), false)
	var order []string
	for _, s := range tr.Summaries() {
		order = append(order, s.Node)
	}
	if strings.Join(order, ",") != "host2,host1,host4" {
		t.Errorf("order = %v", order)
	}
}

func feedJSON(t *testing.T, tr *Tracker, node, body string) {
	t.Helper()
	tr.Topic(node, []byte(body), false)
}

func TestPoolFoldedIntoCryptStack(t *testing.T) {
	tr := joinTracker(t)
	obs(tr, "h", "pool-tank/pool_health", "DEGRADED")
	obs(tr, "h", "pool-tank/pool_capacity", "55")
	feedJSON(t, tr, "h", `{"v":1,"complete":true,"devices":[
	{"id":"sda","type":"disk","size":100,"component":"disk-x"},
	{"id":"sda1","type":"part","parents":["sda"],"size":50},
	{"id":"dm-0","type":"crypt","parents":["sda1"],"size":50},
	{"id":"zfs:tank","type":"zpool","parents":["zfs:tank/dm-0"],"zfs":{"state":"ONLINE"}},
	{"id":"zfs:tank/dm-0","type":"vdev","vdev":"disk","parents":["dm-0"],"zfs":{"state":"DEGRADED"}}],
	"zfs_devices":[{"vdev":"zfs:tank/dm-0","id":"dm-0","path":"/dev/dm-0","state":"DEGRADED","read":3,"write":0,"cksum":0}],"mounts":[]}`)
	h, _ := tr.Host("h")
	found := false
	for _, s := range h.Stacks {
		if r, ok := rowByID(s, "zfs:tank"); ok {
			found = true
			if r.State != "DEGRADED" || r.StateLevel != LevelWarning || r.UsedPct == nil || *r.UsedPct != 55 || !s.Attention {
				t.Errorf("zpool row = %+v attention=%v (kind %s)", r, s.Attention, s.Kind)
			}
			if v, _ := rowByID(s, "zfs:tank/dm-0"); v.State != "DEGRADED" {
				t.Errorf("vdev = %+v", v)
			}
			if d, _ := rowByID(s, "dm-0"); d.Errors != "read 3" {
				t.Errorf("device = %+v", d)
			}
		}
	}
	if !found {
		t.Fatal("no zpool row")
	}
}

func mdBody(state string, degraded bool, memberRole string) string {
	deg := "false"
	if degraded {
		deg = "true"
	}
	return `{"v":1,"complete":true,"devices":[
	{"id":"sda","type":"disk","size":100,"component":"disk-a"},
	{"id":"sda1","type":"part","parents":["sda"],"size":50},
	{"id":"sdb","type":"disk","size":100,"component":"disk-b"},
	{"id":"sdb1","type":"part","parents":["sdb"],"size":50},
	{"id":"md0","type":"raid1","parents":["sda1","sdb1"],"size":50,"md":{"state":"` + state + `","degraded":` + deg + `,"members":[
	{"id":"sda1","slot":0,"role":"active"},{"id":"sdb1","slot":1,"role":"` + memberRole + `"}]}}],
	"zfs_devices":[],"mounts":[]}`
}

func TestMdLevels(t *testing.T) {
	for _, c := range []struct {
		name, state string
		degraded    bool
		role, want  string
		level       Level
	}{
		{"degraded", "active", true, "active", "1/2 degraded", LevelWarning},
		{"inactive wins over degraded", "inactive", true, "active", "1/2 degraded", LevelCritical},
	} {
		t.Run(c.name, func(t *testing.T) {
			tr := joinTracker(t)
			obs(tr, "h", "raid-md0/raid_state", c.state)
			obs(tr, "h", "raid-md0/raid_active_devices", "1")
			obs(tr, "h", "raid-md0/raid_total_devices", "2")
			obs(tr, "h", "raid-md0/raid_degraded", map[bool]string{true: "true", false: "false"}[c.degraded])
			feedJSON(t, tr, "h", mdBody(c.state, c.degraded, c.role))
			h, _ := tr.Host("h")
			r := stackByID(t, h.Stacks, "md0").Rows[0]
			if r.State != c.want || r.StateLevel != c.level {
				t.Errorf("md0 = %+v", r)
			}
		})
	}
}

func TestMdFaultyMemberAndFallbackTotal(t *testing.T) {
	tr := joinTracker(t)
	feedJSON(t, tr, "h", mdBody("active", true, "faulty"))
	h, _ := tr.Host("h")
	s := stackByID(t, h.Stacks, "md0")
	if s.Rows[0].State != "1/2 degraded" {
		t.Errorf("header = %+v", s.Rows[0])
	}
	r, _ := rowByID(s, "sdb1")
	if r.Role != "faulty" || r.StateLevel != LevelCritical || !s.Attention {
		t.Errorf("sdb1 = %+v", r)
	}
}

func TestZFSRoleWords(t *testing.T) {
	tr := joinTracker(t)
	feedJSON(t, tr, "h", `{"v":1,"complete":true,"devices":[
	{"id":"sda","type":"disk","size":100},{"id":"sda1","type":"part","parents":["sda"],"size":50},
	{"id":"sdb","type":"disk","size":100},{"id":"sdb1","type":"part","parents":["sdb"],"size":50},
	{"id":"sdc","type":"disk","size":100},{"id":"sdc1","type":"part","parents":["sdc"],"size":50},
	{"id":"sdd","type":"disk","size":100},{"id":"sdd1","type":"part","parents":["sdd"],"size":50},
	{"id":"zfs:tank","type":"zpool","parents":["zfs:tank/sda1","sdb1","sdc1","sdd1"],"zfs":{"state":"ONLINE"}},
	{"id":"zfs:tank/sda1","type":"vdev","vdev":"disk","parents":["sda1"],"zfs":{"state":"ONLINE"}}],
	"zfs_devices":[
	{"vdev":"zfs:tank/sda1","id":"sda1","state":"ONLINE"},
	{"vdev":"zfs:tank","id":"sdb1","state":"AVAIL","role":"spare"},
	{"vdev":"zfs:tank","id":"sdc1","state":"ONLINE","role":"cache"},
	{"vdev":"zfs:tank","id":"sdd1","state":"ONLINE","role":"log"}],"mounts":[]}`)
	h, _ := tr.Host("h")
	s := stackByID(t, h.Stacks, "zfs:tank")
	for id, want := range map[string]string{"sdb1": "spare", "sdc1": "cache", "sdd1": "log"} {
		if r, _ := rowByID(s, id); r.Role != want {
			t.Errorf("%s role = %q, want %q", id, r.Role, want)
		}
	}
}

func TestLastCompleteAtOnlyWhenMixed(t *testing.T) {
	c := jt0
	tr := &Tracker{State: state.New(func() time.Time { return c }, time.Hour), Now: func() time.Time { return c }}
	feed(t, tr, "host1", "host1.json")
	if h, _ := tr.Host("host1"); !h.LastCompleteAt.IsZero() || !h.Complete {
		t.Fatalf("complete host = %+v", h.Summary)
	}
	c = c.Add(time.Minute)
	tr.Topic("host1", []byte(`{"v":1,"at":"2026-12-10T08:01:00Z","complete":false,"error":"lsblk failed"}`), false)
	h, _ := tr.Host("host1")
	if h.LastCompleteAt.IsZero() || h.Complete || h.Error != "lsblk failed" || len(h.Stacks) == 0 {
		t.Fatalf("mixed host = %+v stacks=%d", h.Summary, len(h.Stacks))
	}
}

func TestGuestFollowsHypervisor(t *testing.T) {
	tr := joinTracker(t)
	ok := `{"v":1,"complete":true,"devices":[{"id":"sda","type":"disk"}],"zfs_devices":[],"mounts":[]}`
	for _, n := range []string{"a-host", "hv", "z-guest"} {
		obs(tr, n, "x/y", "1")
		tr.Topic(n, []byte(ok), false)
	}
	tr.State.SetNodeInfo("z-guest", "", "hv", "mqtt")
	var order []string
	for _, s := range tr.Summaries() {
		order = append(order, s.Node)
	}
	if strings.Join(order, ",") != "a-host,hv,z-guest" {
		t.Errorf("order = %v", order)
	}
	tr.State.SetNodeInfo("a-host", "", "hv", "mqtt")
	order = nil
	for _, s := range tr.Summaries() {
		order = append(order, s.Node)
	}
	if strings.Join(order, ",") != "hv,a-host,z-guest" {
		t.Errorf("grouped order = %v", order)
	}
}

func TestHostJSONKeepsCountsAndStacks(t *testing.T) {
	tr := seedHost1(t)
	h, _ := tr.Host("host1")
	b, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	var stacks []Stack
	if err := json.Unmarshal(m["stacks"], &stacks); err != nil || len(stacks) != len(h.Stacks) || len(stacks) == 0 {
		t.Fatalf("stacks %s: %v", m["stacks"], err)
	}
	for k, want := range map[string]string{"diskCount": fmt.Sprint(h.Summary.Disks), "stackCount": fmt.Sprint(h.Summary.Stacks), "mountCount": fmt.Sprint(h.Summary.Mounts)} {
		if string(m[k]) != want || want == "0" {
			t.Errorf("%s = %s, want %s", k, m[k], want)
		}
	}
	tr.State.EnsureNode("h9", "host", "test")
	obs(tr, "h9", "disk-ser0009/disk_health", "false")
	obs(tr, "h9", "disk-ser0009/disk_serial", "SER0009")
	un, ok := tr.Host("h9")
	if !ok || un.Reported || len(un.Disks) == 0 {
		t.Fatalf("unreported host %+v ok=%v", un.Summary, ok)
	}
	b, _ = json.Marshal(un)
	m = map[string]json.RawMessage{}
	json.Unmarshal(b, &m)
	var rows []disks.Row
	if err := json.Unmarshal(m["disks"], &rows); err != nil {
		t.Fatalf("disks %s: %v", m["disks"], err)
	}
	if _, ok := m["diskCount"]; !ok {
		t.Error("diskCount missing")
	}
}

func TestHostVirtualDiskKeepsItsStackWithoutScore(t *testing.T) {
	tr := joinTracker(t)
	obs(tr, "vm1", "fs_usage/root", "10")
	obs(tr, "vm1", "disk-sda/disk_model", "QEMU HARDDISK")
	obs(tr, "vm1", "disk-sda/disk_serial", "SER0001")
	obs(tr, "vm1", "disk-sda/disk_temperature", "30")
	feed(t, tr, "vm1", "vm1.json")
	h, ok := tr.Host("vm1")
	if !ok {
		t.Fatal("no host")
	}
	if len(h.VirtualDisks) != 1 || h.VirtualDisks[0].ID != "disk-sda" || !h.VirtualDisks[0].Virtual {
		t.Fatalf("virtual disks = %+v", h.VirtualDisks)
	}
	if h.WorstScore != nil || len(h.Stacks) == 0 {
		t.Errorf("summary = %+v, stacks %d", h.Summary, len(h.Stacks))
	}
	for _, s := range h.Stacks {
		for _, r := range s.Rows {
			if r.Score != nil {
				t.Errorf("row %s has a score", r.ID)
			}
		}
	}
}

func TestHostVirtualDiskRowAndCounts(t *testing.T) {
	tr := joinTracker(t)
	feed(t, tr, "vm1", "vm1.json")
	h, _ := tr.Host("vm1")
	if h.Summary.Disks != 0 || h.Summary.VirtualDisks != 1 {
		t.Fatalf("counts = %+v", h.Summary)
	}
	n := 0
	for _, s := range h.Stacks {
		for _, r := range s.Rows {
			if r.Type == "disk" {
				n++
				if !r.Virtual || !s.Virtual {
					t.Errorf("disk row %s virtual=%v stack virtual=%v", r.ID, r.Virtual, s.Virtual)
				}
			} else if r.Virtual {
				t.Errorf("row %s is marked virtual", r.ID)
			}
		}
	}
	if n != 1 {
		t.Errorf("disk rows = %d", n)
	}
	b, _ := json.Marshal(h)
	if !strings.Contains(string(b), `"virtualDiskCount":1`) || !strings.Contains(string(b), `"virtual":true`) {
		t.Errorf("json = %s", b)
	}
}

func TestHostPassedThroughDiskStaysPhysical(t *testing.T) {
	tr := joinTracker(t)
	body := `{"v":1,"at":"2026-12-10T08:00:00Z","complete":true,"devices":[
	{"id":"sda","type":"disk","size":100,"model":"EXAMPLE SSD 1TB","serial":"SER0002","component":"disk-sda"},
	{"id":"sda1","type":"part","parents":["sda"],"size":50,"fstype":"ext4"},
	{"id":"vdb","type":"disk","size":100,"model":"QEMU HARDDISK","component":"disk-vdb"}],
	"zfs_devices":[],"mounts":[{"target":"/","device":"sda1","fstype":"ext4","ro":false}]}`
	feedJSON(t, tr, "vm1", body)
	h, _ := tr.Host("vm1")
	if h.Summary.Disks != 1 || h.Summary.VirtualDisks != 1 {
		t.Fatalf("counts = %+v", h.Summary)
	}
	for _, s := range h.Stacks {
		for _, r := range s.Rows {
			if r.Type == "disk" && r.Virtual != (r.ID == "vdb") {
				t.Errorf("disk %s virtual = %v", r.ID, r.Virtual)
			}
		}
	}
}
