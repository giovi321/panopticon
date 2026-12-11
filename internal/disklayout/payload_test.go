package disklayout

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func load(t *testing.T, name string) Payload {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	p, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func device(p Payload, id string) (Device, bool) {
	for _, d := range p.Devices {
		if d.ID == id {
			return d, true
		}
	}
	return Device{}, false
}

func TestParseHost1(t *testing.T) {
	p := load(t, "host1.json")
	if !p.Complete || p.V != 1 || p.At.IsZero() {
		t.Fatalf("header: %+v", p)
	}
	md, ok := device(p, "md0")
	if !ok || md.MD == nil {
		t.Fatal("md0 missing")
	}
	if !slices.Equal(md.Parents, []string{"sda1", "sdb1"}) {
		t.Fatalf("parents %v", md.Parents)
	}
	if len(md.MD.Members) != 2 || md.MD.Members[0].Role != "active" || md.MD.Members[1].Role != "active" {
		t.Fatalf("members %+v", md.MD.Members)
	}
	var sdd1 *ZFSDevice
	for i := range p.ZFSDevices {
		if p.ZFSDevices[i].ID == "sdd1" {
			sdd1 = &p.ZFSDevices[i]
		}
	}
	if sdd1 == nil || sdd1.Cksum != 12 || sdd1.State != "FAULTED" {
		t.Fatalf("sdd1 %+v", sdd1)
	}
	var root *Mount
	for i := range p.Mounts {
		if p.Mounts[i].Target == "/" {
			root = &p.Mounts[i]
		}
	}
	if root == nil || root.Device != "md0" {
		t.Fatalf("root mount %+v", root)
	}
	if d, _ := device(p, "sda"); d.Component != "disk-ser0001" {
		t.Fatalf("sda component %q", d.Component)
	}
}

func TestParseVM1(t *testing.T) {
	p := load(t, "vm1.json")
	if !p.Complete || len(p.Devices) != 2 || len(p.Mounts) != 2 {
		t.Fatalf("%+v", p)
	}
	if m := p.Mounts[1]; m.FSType != "nfs4" || m.Source != "host1:/tank/media" || m.Device != "" {
		t.Fatalf("nfs mount %+v", m)
	}
}

func TestParseRejects(t *testing.T) {
	for _, in := range []string{`{"v":2}`, `{"v":0}`, `not json`, ``} {
		if _, err := Parse([]byte(in)); err == nil {
			t.Errorf("Parse(%q) accepted", in)
		}
	}
	p, err := Parse([]byte(`{"v":1,"complete":false,"error":"lsblk failed"}`))
	if err != nil {
		t.Fatal(err)
	}
	if p.Devices != nil || p.ZFSDevices != nil || p.Mounts != nil || p.Error != "lsblk failed" {
		t.Fatalf("%+v", p)
	}
}

func TestParseCapsAndDropsEmptyID(t *testing.T) {
	var sb strings.Builder
	sb.WriteString(`{"v":1,"complete":true,"devices":[{"id":"","type":"disk"}`)
	for i := 0; i < 2100; i++ {
		sb.WriteString(`,{"id":"d","type":"disk"}`)
	}
	sb.WriteString(`],"zfs_devices":[`)
	for i := 0; i < 1100; i++ {
		if i > 0 {
			sb.WriteString(",")
		}
		sb.WriteString(`{"vdev":"v","path":"p","state":"ONLINE"}`)
	}
	sb.WriteString(`],"mounts":[`)
	for i := 0; i < 1100; i++ {
		if i > 0 {
			sb.WriteString(",")
		}
		sb.WriteString(`{"target":"/x","fstype":"ext4"}`)
	}
	sb.WriteString(`]}`)
	p, err := Parse([]byte(sb.String()))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Devices) != 2000 || len(p.ZFSDevices) != 1000 || len(p.Mounts) != 1000 {
		t.Fatalf("got %d %d %d", len(p.Devices), len(p.ZFSDevices), len(p.Mounts))
	}
	for _, d := range p.Devices {
		if d.ID == "" {
			t.Fatal("empty id kept")
		}
	}
}

func TestKeyIgnoresAt(t *testing.T) {
	a := load(t, "host1.json")
	b := load(t, "host1.json")
	b.At = a.At.Add(10 * time.Minute)
	if a.Key() != b.Key() {
		t.Fatal("key changed with at")
	}
	c := load(t, "host1.json")
	c.Mounts[0].RO = true
	if a.Key() == c.Key() {
		t.Fatal("key ignored a changed mount")
	}
}

func TestMergeKeepsPoolsOnZfsFailure(t *testing.T) {
	full := load(t, "host1.json")
	var block []Device
	for _, d := range full.Devices {
		if !strings.HasPrefix(d.ID, "zfs:") {
			block = append(block, d)
		}
	}
	latest := Payload{V: 1, At: full.At.Add(time.Minute), Error: "zpool status failed", Missing: []string{"zfs"}, Devices: block, Mounts: full.Mounts[:1]}
	got := Merge(latest, full)
	if _, ok := device(got, "zfs:tank"); !ok {
		t.Fatal("zfs:tank missing")
	}
	if _, ok := device(got, "md0"); !ok {
		t.Fatal("md0 missing")
	}
	if len(got.ZFSDevices) != len(full.ZFSDevices) {
		t.Fatalf("zfs devices %d", len(got.ZFSDevices))
	}
	foundSdd1 := false
	for _, z := range got.ZFSDevices {
		if z.ID == "sdd1" && z.State == "FAULTED" && z.Cksum == 12 {
			foundSdd1 = true
		}
	}
	if !foundSdd1 {
		t.Fatal("FAULTED sdd1 with cksum 12 missing")
	}
	if got.Complete || got.Error != "zpool status failed" || !got.At.Equal(latest.At) {
		t.Fatalf("header %+v", got)
	}
	if len(got.Mounts) != 1 {
		t.Fatalf("mounts %d", len(got.Mounts))
	}
	if len(latest.Devices) != len(block) {
		t.Fatal("latest was modified")
	}
}

func TestMergeWithoutDevices(t *testing.T) {
	full := load(t, "host1.json")
	latest := Payload{V: 1, At: full.At.Add(time.Minute), Error: "lsblk failed"}
	got := Merge(latest, full)
	if len(got.Devices) != len(full.Devices) || len(got.ZFSDevices) != len(full.ZFSDevices) || len(got.Mounts) != len(full.Mounts) {
		t.Fatalf("%d %d %d", len(got.Devices), len(got.ZFSDevices), len(got.Mounts))
	}
	if got.Complete || got.Error != "lsblk failed" {
		t.Fatalf("%+v", got)
	}
}

func TestMergeCompleteUnchanged(t *testing.T) {
	full := load(t, "host1.json")
	vm := load(t, "vm1.json")
	if got := Merge(vm, full); got.Key() != vm.Key() {
		t.Fatal("complete payload changed")
	}
}

func TestMergeDropsZvolBlockDuplicates(t *testing.T) {
	full := load(t, "host1.json")
	var block []Device
	for _, d := range full.Devices {
		if !strings.HasPrefix(d.ID, "zfs:") {
			block = append(block, d)
		}
	}
	block = append(block,
		Device{ID: "zd0", Type: "disk", Size: 34359738368},
		Device{ID: "zd0p1", Type: "part", Parents: []string{"zd0"}},
		Device{ID: "zd16", Type: "disk", Size: 68719476736})
	latest := Payload{V: 1, Error: "zpool status failed", Missing: []string{"zfs"}, Devices: block}
	got := Merge(latest, full)
	count := map[string]int{}
	for _, d := range got.Devices {
		count[d.ID]++
	}
	for _, id := range []string{"zd0", "zd0p1", "zd16"} {
		if count[id] != 0 {
			t.Errorf("%s still present", id)
		}
	}
	for _, id := range []string{"zfs:rpool/data/vm-101-disk-0", "zfs:rpool/data/vm-102-disk-0"} {
		if count[id] != 1 {
			t.Errorf("%s present %d times", id, count[id])
		}
	}
	if count["sda"] != 1 || count["md0"] != 1 {
		t.Error("block devices lost")
	}
}

func TestMergeDoesNotAliasLastComplete(t *testing.T) {
	full := load(t, "host1.json")
	latest := Payload{V: 1, Error: "zpool status failed", Missing: []string{"zfs"}, Devices: []Device{{ID: "sda", Type: "disk"}}}
	got := Merge(latest, full)
	for i := range got.Devices {
		d := &got.Devices[i]
		if d.ID == "zfs:tank" {
			d.Parents[0] = "changed"
			d.ZFS.State = "ONLINE"
		}
	}
	orig, _ := device(full, "zfs:tank")
	if orig.Parents[0] != "zfs:tank/mirror-0" || orig.ZFS.State != "DEGRADED" {
		t.Fatalf("lastComplete altered: %+v", orig)
	}
}

func TestMergeKeepsMountsAndMdWhenMissing(t *testing.T) {
	full := load(t, "host1.json")
	var block []Device
	for _, d := range full.Devices {
		if d.MD != nil {
			d.MD = nil
		}
		block = append(block, d)
	}
	latest := Payload{V: 1, At: full.At.Add(time.Minute), Error: "mdstat failed", Missing: []string{"md", "mounts"}, Devices: block}
	got := Merge(latest, full)
	if len(got.Mounts) != len(full.Mounts) {
		t.Fatalf("mounts %d, want %d", len(got.Mounts), len(full.Mounts))
	}
	md, _ := device(got, "md0")
	if md.MD == nil || len(md.MD.Members) != 2 {
		t.Fatalf("md0 md = %+v", md.MD)
	}
	md.MD.Members[0].ID = "changed"
	orig, _ := device(full, "md0")
	if orig.MD.Members[0].ID == "changed" {
		t.Fatal("md aliases lastComplete")
	}
	if d, _ := device(latest, "md0"); d.MD != nil {
		t.Fatal("latest modified")
	}
}

func TestMergeZfsMountsPointAtRestoredDatasets(t *testing.T) {
	full := load(t, "host1.json")
	var block []Device
	for _, d := range full.Devices {
		if !strings.HasPrefix(d.ID, "zfs:") {
			block = append(block, d)
		}
	}
	latest := Payload{V: 1, Error: "zfs list failed", Missing: []string{"zfs"}, Devices: block,
		Mounts: []Mount{{Target: "/tank/media", Source: "tank/media", FSType: "zfs"},
			{Target: "/x", Source: "nopool/x", FSType: "zfs"}}}
	got := Merge(latest, full)
	if got.Mounts[0].Device != "zfs:tank/media" || got.Mounts[1].Device != "" {
		t.Fatalf("mounts %+v", got.Mounts)
	}
	if latest.Mounts[0].Device != "" {
		t.Fatal("latest modified")
	}
}

func TestMergeRestoresZvolPartitions(t *testing.T) {
	full := load(t, "host1.json")
	full.Devices = append(full.Devices, Device{ID: "zd0p1", Type: "part", Parents: []string{"zfs:rpool/data/vm-101-disk-0"}})
	var block []Device
	for _, d := range full.Devices {
		if !strings.HasPrefix(d.ID, "zfs:") && d.ID != "zd0p1" {
			block = append(block, d)
		}
	}
	latest := Payload{V: 1, Error: "zpool status failed", Missing: []string{"zfs"}, Devices: block}
	got := Merge(latest, full)
	n := 0
	for _, d := range got.Devices {
		if d.ID == "zd0p1" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("zd0p1 present %d times", n)
	}
}
