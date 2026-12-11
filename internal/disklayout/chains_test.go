package disklayout

import (
	"reflect"
	"testing"
)

// orion-like: two arrays on the same two disks, one under LVM and one
// under LUKS, a third array under LUKS on other disks, a lone mounted disk
// and an unmounted one.
const chainsFixture = `{"v":1,"complete":true,"devices":[
{"id":"sdi","type":"disk","size":100,"component":"disk-sdi"},
{"id":"sdi1","type":"part","parents":["sdi"],"size":10},
{"id":"sdi2","type":"part","parents":["sdi"],"size":90},
{"id":"sdj","type":"disk","size":100,"component":"disk-sdj"},
{"id":"sdj1","type":"part","parents":["sdj"],"size":10},
{"id":"sdj2","type":"part","parents":["sdj"],"size":90},
{"id":"md0","type":"raid1","parents":["sdj1","sdi1"],"size":10,"md":{"level":"raid1","state":"active","degraded":false,"members":[{"id":"sdj1","slot":0,"role":"active"},{"id":"sdi1","slot":1,"role":"active"}]}},
{"id":"dm-0","type":"lvm","name":"vg1-root","parents":["md0"],"size":10},
{"id":"md125","type":"raid1","parents":["sdj2","sdi2"],"size":90,"md":{"level":"raid1","state":"active","degraded":false,"members":[{"id":"sdj2","slot":0,"role":"active"},{"id":"sdi2","slot":1,"role":"active"}]}},
{"id":"dm-4","type":"crypt","parents":["md125"],"size":90},
{"id":"sdf","type":"disk","size":100,"component":"disk-sdf"},
{"id":"sdf1","type":"part","parents":["sdf"],"size":100},
{"id":"sdh","type":"disk","size":100,"component":"disk-sdh"},
{"id":"sdh1","type":"part","parents":["sdh"],"size":100},
{"id":"md2","type":"raid1","parents":["sdf1","sdh1"],"size":100,"md":{"level":"raid1","state":"clean, degraded","degraded":true,"members":[{"id":"sdf1","slot":0,"role":"active"},{"id":"sdh1","slot":1,"role":"active"}]}},
{"id":"dm-3","type":"crypt","parents":["md2"],"size":100},
{"id":"sda","type":"disk","size":100,"component":"disk-sda"},
{"id":"sda1","type":"part","parents":["sda"],"size":50},
{"id":"sda2","type":"part","parents":["sda"],"size":50},
{"id":"sdb","type":"disk","size":100,"component":"disk-sdb"}],
"zfs_devices":[],"mounts":[
{"target":"/","device":"dm-0","fstype":"ext4","ro":false},
{"target":"/media/vm","device":"dm-4","fstype":"ext4","ro":false},
{"target":"/media/backup","device":"dm-3","fstype":"ext4","ro":false},
{"target":"/boot","device":"sda1","fstype":"ext4","ro":false},
{"target":"/data","device":"sda2","fstype":"ext4","ro":false}]}`

func chainsOf(t *testing.T, comp string) ([]Chain, string) {
	t.Helper()
	tr := joinTracker(t)
	feedJSON(t, tr, "orion", chainsFixture)
	return tr.ChainsAll()("orion", comp), tr.Holds("orion", comp)
}

func TestChainsTwoArraysOnOneDrive(t *testing.T) {
	cs, text := chainsOf(t, "disk-sdi")
	if len(cs) != 2 {
		t.Fatalf("chains = %+v", cs)
	}
	c0, c1 := cs[0], cs[1]
	if c0.Array != "md0" || c0.Level != "raid1" || !reflect.DeepEqual(c0.Layers, []string{"lvm vg1-root"}) || !reflect.DeepEqual(c0.Mounts, []string{"/"}) {
		t.Errorf("chain 0 = %+v", c0)
	}
	if c1.Array != "md125" || c1.Level != "raid1" || !reflect.DeepEqual(c1.Layers, []string{"encrypted"}) || !reflect.DeepEqual(c1.Mounts, []string{"/media/vm"}) {
		t.Errorf("chain 1 = %+v", c1)
	}
	if c0.Component != "raid-md0" || c1.Component != "raid-md125" {
		t.Errorf("components: %+v", cs)
	}
	if text != "md0 raid1 /, md125 raid1 /media/vm" {
		t.Errorf("holds = %q", text)
	}
}

func TestChainsEncryptedDegradedArray(t *testing.T) {
	cs, _ := chainsOf(t, "disk-sdf")
	if len(cs) == 1 && cs[0].StateLevel == "" {
		t.Errorf("degraded array has no state level: %+v", cs[0])
	}
	if len(cs) != 1 || cs[0].Array != "md2" || !reflect.DeepEqual(cs[0].Layers, []string{"encrypted"}) ||
		!reflect.DeepEqual(cs[0].Mounts, []string{"/media/backup"}) {
		t.Fatalf("chains = %+v", cs)
	}
}

func TestChainsDirectMountsAndUnmounted(t *testing.T) {
	cs, text := chainsOf(t, "disk-sda")
	if len(cs) != 1 || cs[0].Array != "" || !reflect.DeepEqual(cs[0].Mounts, []string{"/boot", "/data"}) {
		t.Fatalf("direct = %+v", cs)
	}
	if text != "/boot /data" {
		t.Errorf("text = %q", text)
	}
	cs, text = chainsOf(t, "disk-sdb")
	if len(cs) != 1 || cs[0].Array != "" || len(cs[0].Mounts) != 0 || text != "not mounted" {
		t.Errorf("bare = %+v %q", cs, text)
	}
	if cs, _ := chainsOf(t, "nope"); cs != nil {
		t.Errorf("unknown = %+v", cs)
	}
}

func TestChainsZFS(t *testing.T) {
	tr := seedHost1(t)
	cs := tr.ChainsAll()("host1", "disk-ser0004")
	if len(cs) != 1 || cs[0].Array != "tank" || cs[0].Level != "mirror-0" {
		t.Fatalf("zfs = %+v", cs)
	}
	if cs[0].Text() == "" {
		t.Error("empty text")
	}
	if got := (Chain{Array: "tank", Level: "mirror-0", Mounts: []string{"/a", "/b", "/c"}}).Text(); got != "tank mirror-0 3 mounts" {
		t.Errorf("many mounts = %q", got)
	}
}

func TestChainsUsage(t *testing.T) {
	tr := joinTracker(t)
	obs(tr, "orion", "fs_usage/root", "41")
	obs(tr, "orion", "fs_total_bytes/root", "1000")
	obs(tr, "orion", "fs_usage/media-vm", "92.5")
	obs(tr, "orion", "fs_total_bytes/media-vm", "2000")
	feedJSON(t, tr, "orion", chainsFixture)
	cs := tr.ChainsAll()("orion", "disk-sdi")
	if len(cs) != 2 {
		t.Fatalf("chains = %+v", cs)
	}
	for i, want := range []struct {
		mount       string
		used        float64
		total, free int64
	}{{"/", 41, 1000, 590}, {"/media/vm", 92.5, 2000, 150}} {
		u := cs[i].Usage
		if u == nil || u.Mount != want.mount || u.UsedPct != want.used || u.TotalBytes == nil || *u.TotalBytes != want.total || u.FreeBytes == nil || *u.FreeBytes != want.free {
			t.Errorf("chain %d usage = %+v", i, u)
		}
	}
	// A drive with nothing mounted has no figure.
	if cs := tr.ChainsAll()("orion", "disk-sdb"); len(cs) == 1 && cs[0].Usage != nil {
		t.Errorf("unmounted usage = %+v", cs[0].Usage)
	}
}

func TestChainsUsageAmbiguousSlug(t *testing.T) {
	tr := joinTracker(t)
	// /media/vm and /media-vm share the slug media-vm and neither is "/".
	obs(tr, "h", "fs_usage/media-vm", "50")
	feedJSON(t, tr, "h", `{"v":1,"complete":true,"devices":[
{"id":"sda","type":"disk","size":100,"component":"disk-a"},
{"id":"sda1","type":"part","parents":["sda"],"size":50},
{"id":"sda2","type":"part","parents":["sda"],"size":50}],"zfs_devices":[],"mounts":[
{"target":"/media/vm","device":"sda1","fstype":"ext4","ro":false},
{"target":"/media-vm","device":"sda2","fstype":"ext4","ro":false}]}`)
	for _, c := range tr.ChainsAll()("h", "disk-a") {
		if c.Usage != nil || len(c.MountUsage) > 0 {
			t.Errorf("ambiguous slug got a figure: %+v", c)
		}
	}
}

func TestChainsPoolUsage(t *testing.T) {
	tr := joinTracker(t)
	obs(tr, "h", "pool-tank/pool_capacity", "64")
	feedJSON(t, tr, "h", `{"v":1,"complete":true,"devices":[
{"id":"sda","type":"disk","size":100,"component":"disk-a"},
{"id":"zfs:tank","type":"zpool","size":1000,"parents":["zfs:tank/disk-a"],"zfs":{"state":"ONLINE"}},
{"id":"zfs:tank/disk-a","type":"vdev","vdev":"disk","parents":["sda"],"zfs":{"state":"ONLINE"}}],"zfs_devices":[],"mounts":[]}`)
	cs := tr.ChainsAll()("h", "disk-a")
	if len(cs) != 1 || cs[0].Usage == nil || cs[0].Usage.UsedPct != 64 || cs[0].Usage.FreeBytes == nil || *cs[0].Usage.FreeBytes != 360 {
		t.Errorf("pool chain = %+v", cs)
	}
}
