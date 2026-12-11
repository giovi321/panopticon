package disklayout

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

func TestGuestVMID(t *testing.T) {
	for _, c := range []struct {
		name string
		id   int
		ok   bool
	}{
		{"zfs:rpool/data/vm-101-disk-0", 101, true},
		{"rpool/data/vm-101-disk-0", 101, true},
		{"base-9000-disk-1", 9000, true},
		{"tank/subvol-102-disk-0", 102, true},
		{"tank/media", 0, false},
		{"vm-x-disk-0", 0, false},
	} {
		id, ok := GuestVMID(c.name)
		if id != c.id || ok != c.ok {
			t.Errorf("GuestVMID(%q) = %d, %v", c.name, id, ok)
		}
	}
}

// guestDisks publishes a guest_disks item the way the Proxmox integration does.
func guestDisks(tr *Tracker, node, attrs string) {
	obs(tr, node, "pve/guest_disks", "1")
	tr.State.SetItemAttributes(node, "pve/guest_disks", "mqtt", []byte(attrs))
}

func rowLinks(h Host, id string) []Link {
	for _, s := range h.Stacks {
		if r, ok := rowByID(s, id); ok {
			return r.Links
		}
	}
	return nil
}

func linkTracker(t *testing.T) *Tracker {
	tr := seedHost1(t)
	feed(t, tr, "vm1", "vm1.json")
	tr.State.SetNodeInfo("vm1", "vm1", "host1", "mqtt")
	guestDisks(tr, "vm1", `{"vmid":101,"type":"qemu","pveNode":"host1","disks":[{"bus":"scsi0","volume":"local-zfs:vm-101-disk-0"}]}`)
	return tr
}

func TestZvolLinksGuest(t *testing.T) {
	tr := linkTracker(t)
	tr.State.SetNodeInfo("vm1", "vm1", "", "mqtt") // the link, not the manifest, makes the parent
	h, _ := tr.Host("host1")
	ls := rowLinks(h, "zfs:rpool/data/vm-101-disk-0")
	if len(ls) != 1 || ls[0].Node != "vm1" || ls[0].Text != "vm1 (101) scsi0" {
		t.Fatalf("links = %+v", ls)
	}
	if len(h.Guests) != 1 || h.Guests[0].Node != "vm1" || h.Guests[0].VMID != 101 || !h.Guests[0].Reported {
		t.Errorf("guests = %+v", h.Guests)
	}
	if len(rowLinks(h, "zfs:rpool/data/vm-102-disk-0")) != 0 {
		t.Error("vm-102 has no guest node and no link")
	}
	var order []string
	for _, s := range tr.Summaries() {
		order = append(order, s.Node)
		if s.Node == "vm1" && s.Parent != "host1" {
			t.Errorf("vm1 parent = %q", s.Parent)
		}
	}
	if strings.Join(order, ",") != "host1,vm1" {
		t.Errorf("order = %v", order)
	}
}

func TestZvolSeveralGuestsPreferParent(t *testing.T) {
	tr := linkTracker(t)
	obs(tr, "vm9", "x/y", "1")
	tr.State.SetNodeInfo("vm9", "vm9", "other", "mqtt")
	guestDisks(tr, "vm9", `{"vmid":101,"type":"qemu","pveNode":"other","disks":[]}`)
	h, _ := tr.Host("host1")
	if ls := rowLinks(h, "zfs:rpool/data/vm-101-disk-0"); len(ls) != 1 || ls[0].Node != "vm1" {
		t.Errorf("links = %+v", ls)
	}
	tr.State.SetNodeInfo("vm1", "vm1", "other", "mqtt")
	h, _ = tr.Host("host1")
	if ls := rowLinks(h, "zfs:rpool/data/vm-101-disk-0"); len(ls) != 0 {
		t.Errorf("no guest has the host as parent, links = %+v", ls)
	}
}

func TestPassthroughShownUnderGuest(t *testing.T) {
	tr := seedHost1(t)
	obs(tr, "vm2", "x/y", "1")
	tr.State.SetNodeInfo("vm2", "vm2", "host1", "mqtt")
	guestDisks(tr, "vm2", `{"vmid":102,"type":"qemu","pveNode":"host1","disks":[{"bus":"scsi1","device":"/dev/disk/by-id/ata-EXAMPLE_SER0005"}],"hostpci":["0000:01:00.0"]}`)
	feedJSON(t, tr, "vm2", `{"v":1,"complete":true,"devices":[
	{"id":"sdb","type":"disk","size":2000398934016,"serial":"ser0005","component":"disk-ser0005"}],"zfs_devices":[],"mounts":[]}`)
	h, _ := tr.Host("host1")
	s := stackByID(t, h.Stacks, "sde")
	if len(s.Rows) != 1 || !s.Rows[0].Ref {
		t.Fatalf("sde = %+v", s.Rows)
	}
	if ls := s.Rows[0].Links; len(ls) != 1 || ls[0].Node != "vm2" || ls[0].Text != "passed through to vm2 (102)" {
		t.Errorf("sde links = %+v", ls)
	}
	g, _ := tr.Host("vm2")
	ls := rowLinks(g, "sdb")
	if len(ls) != 1 || ls[0].Node != "host1" || ls[0].Text != "passed through from host1" {
		t.Errorf("vm2 links = %+v", ls)
	}
	if g.Note != "controller passed through from host1" {
		t.Errorf("note = %q", g.Note)
	}
	if len(h.Guests) != 1 || h.Guests[0].Node != "vm2" {
		t.Errorf("guests = %+v", h.Guests)
	}
	if got := tr.Holds("host1", "disk-ser0005"); got != "passed through to vm2" {
		t.Errorf("holds = %q", got)
	}
}

func TestPassthroughByWWN(t *testing.T) {
	d := Device{Serial: "S1", WWN: "0x5000c500aa"}
	for dev, want := range map[string]bool{
		"/dev/disk/by-id/wwn-0x5000C500AA":   true,
		"/dev/disk/by-id/ata-MODEL_s1":       true,
		"/dev/disk/by-id/ata-MODEL_S12":      false,
		"/dev/disk/by-id/ata-MODEL_S1-part1": false,
	} {
		if got := byIDMatches(dev, d); got != want {
			t.Errorf("byIDMatches(%q) = %v", dev, got)
		}
	}
}

func TestNetworkMount(t *testing.T) {
	tr := seedHost1(t)
	tr.State.SetAgentManifest("host1", state.AgentManifest{Hostname: "host1", Kind: "host"})
	feed(t, tr, "vm1", "vm1.json")
	h, _ := tr.Host("vm1")
	ls := rowLinks(h, "net:/mnt/media")
	if len(ls) != 1 || ls[0].Node != "host1" || ls[0].Text != "host1:/tank/media" {
		t.Fatalf("mount links = %+v", ls)
	}
	src, _ := tr.Host("host1")
	ls = rowLinks(src, "zfs:tank/media")
	if len(ls) != 1 || ls[0].Node != "vm1" || ls[0].Text != "mounted by vm1 at /mnt/media (nfs4)" {
		t.Errorf("source links = %+v", ls)
	}
	if len(src.ServedTo) != 1 || src.ServedTo[0].Node != "vm1" || src.ServedTo[0].Target != "/mnt/media" ||
		src.ServedTo[0].FSType != "nfs4" || src.ServedTo[0].Path != "/tank/media" {
		t.Errorf("servedTo = %+v", src.ServedTo)
	}

	feedJSON(t, tr, "vm1", `{"v":1,"complete":true,"devices":[],"zfs_devices":[],"mounts":[
	{"target":"/mnt/x","source":"nas:/x","fstype":"nfs","ro":false},
	{"target":"/mnt/deep","source":"HOST1:/tank/media/sub/dir","fstype":"nfs4","ro":false},
	{"target":"/mnt/share","source":"//host1/tank/media","fstype":"cifs","ro":false},
	{"target":"/mnt/9p","source":"host1:/tank/media","fstype":"9p","ro":false}]}`)
	h, _ = tr.Host("vm1")
	if ls := rowLinks(h, "net:/mnt/x"); len(ls) != 1 || ls[0].Node != "" || ls[0].Text != "nas:/x" {
		t.Errorf("unmatched = %+v", ls)
	}
	if ls := rowLinks(h, "net:/mnt/deep"); len(ls) != 1 || ls[0].Node != "host1" {
		t.Errorf("nearest parent = %+v", ls)
	}
	if ls := rowLinks(h, "net:/mnt/share"); len(ls) != 1 || ls[0].Node != "host1" {
		t.Errorf("cifs = %+v", ls)
	}
	if ls := rowLinks(h, "net:/mnt/9p"); len(ls) != 1 || ls[0].Node != "" {
		t.Errorf("9p must stay unmatched = %+v", ls)
	}
	src, _ = tr.Host("host1")
	if len(src.ServedTo) != 2 {
		t.Errorf("servedTo = %+v", src.ServedTo)
	}
}

func TestHolds(t *testing.T) {
	tr := seedHost1(t)
	for comp, want := range map[string]string{
		"disk-ser0001": "md0 raid1 /",
		"disk-ser0004": "tank mirror-0 /tank/media",
		"disk-ser0005": "not mounted",
		"nope":         "",
	} {
		if got := tr.Holds("host1", comp); got != want {
			t.Errorf("Holds(%q) = %q, want %q", comp, got, want)
		}
	}
	if got := tr.Holds("nohost", "disk-ser0001"); got != "" {
		t.Errorf("unknown host = %q", got)
	}
}

func TestHoldsCutAndLvm(t *testing.T) {
	long := strings.Repeat("x", 80)
	if got := cut(long, 60); len([]rune(got)) != 60 || !strings.HasSuffix(got, "…") {
		t.Errorf("cut = %q", got)
	}
	tr := joinTracker(t)
	feedJSON(t, tr, "h", `{"v":1,"complete":true,"devices":[
	{"id":"sda","type":"disk","size":100,"component":"disk-a"},
	{"id":"sda1","type":"part","parents":["sda"],"size":50},
	{"id":"dm-0","type":"lvm","name":"vg0-root","parents":["sda1"],"size":50}],
	"zfs_devices":[],"mounts":[{"target":"/","device":"dm-0","fstype":"ext4","ro":false}]}`)
	if got := tr.Holds("h", "disk-a"); got != "/" {
		t.Errorf("lvm holds = %q", got)
	}
}

func TestZFSFiguresOnMdMember(t *testing.T) {
	tr := joinTracker(t)
	feedJSON(t, tr, "h", `{"v":1,"complete":true,"devices":[
	{"id":"sda","type":"disk","size":100,"component":"disk-a"},{"id":"sda1","type":"part","parents":["sda"],"size":50},
	{"id":"sdb","type":"disk","size":100,"component":"disk-b"},{"id":"sdb1","type":"part","parents":["sdb"],"size":50},
	{"id":"sdc","type":"disk","size":100,"component":"disk-c"},{"id":"sdc1","type":"part","parents":["sdc"],"size":50},
	{"id":"sdd","type":"disk","size":100,"component":"disk-d"},{"id":"sdd1","type":"part","parents":["sdd"],"size":50},
	{"id":"md0","type":"raid1","parents":["sda1","sdb1"],"size":50,"md":{"state":"active","degraded":false,"members":[{"id":"sda1","slot":0,"role":"active"},{"id":"sdb1","slot":1,"role":"active"}]}},
	{"id":"md1","type":"raid1","parents":["sdc1","sdd1"],"size":50,"md":{"state":"active","degraded":false,"members":[{"id":"sdc1","slot":0,"role":"active"},{"id":"sdd1","slot":1,"role":"active"}]}},
	{"id":"zfs:tank","type":"zpool","parents":["zfs:tank/mirror-0"],"zfs":{"state":"DEGRADED"}},
	{"id":"zfs:tank/mirror-0","type":"vdev","vdev":"mirror","parents":["md0","md1"],"zfs":{"state":"DEGRADED"}}],
	"zfs_devices":[
	{"vdev":"zfs:tank/mirror-0","id":"md0","state":"ONLINE"},
	{"vdev":"zfs:tank/mirror-0","id":"md1","state":"FAULTED","cksum":4}],"mounts":[]}`)
	h, _ := tr.Host("h")
	var md0, md1 Row
	for _, s := range h.Stacks {
		if r, ok := rowByID(s, "md0"); ok {
			md0 = r
		}
		if r, ok := rowByID(s, "md1"); ok {
			md1 = r
		}
	}
	if md1.State != "FAULTED" || md1.StateLevel != LevelCritical || md1.Errors != "cksum 4" {
		t.Errorf("md1 = %+v", md1)
	}
	if md0.StateLevel == LevelCritical || md0.State == "FAULTED" || md0.State == "" {
		t.Errorf("md0 = %+v", md0)
	}
}

func TestReplicatedVolumeKeepsGuestParent(t *testing.T) {
	tr := linkTracker(t)
	feedJSON(t, tr, "host2", `{"v":1,"complete":true,"devices":[
	{"id":"zfs:rpool/data/vm-101-disk-0","type":"zvol","size":100}],"zfs_devices":[],"mounts":[]}`)
	tr.State.SetNodeInfo("vm1", "vm1", "host2", "mqtt")
	h1, _ := tr.Host("host1")
	h2, _ := tr.Host("host2")
	for _, h := range []Host{h1, h2} {
		if ls := rowLinks(h, "zfs:rpool/data/vm-101-disk-0"); len(ls) != 1 || ls[0].Node != "vm1" {
			t.Errorf("%s links = %+v", h.Node, ls)
		}
	}
	if len(h1.Guests) != 0 || len(h2.Guests) != 1 || h2.Guests[0].Node != "vm1" {
		t.Errorf("guests host1 = %+v, host2 = %+v", h1.Guests, h2.Guests)
	}
	g, _ := tr.Host("vm1")
	if g.Parent != "host2" {
		t.Errorf("parent = %q", g.Parent)
	}
	// A parent that is not a linking hypervisor gives way to the PVE node.
	tr.State.SetNodeInfo("vm1", "vm1", "elsewhere", "mqtt")
	if g, _ = tr.Host("vm1"); g.Parent != "host1" {
		t.Errorf("parent by PVE node = %q", g.Parent)
	}
}

func TestLvmUnderMapperName(t *testing.T) {
	tr := joinTracker(t)
	feedJSON(t, tr, "pve", `{"v":1,"complete":true,"devices":[
	{"id":"dm-3","type":"lvm","name":"pve-vm--101--disk--0","size":100}],"zfs_devices":[],"mounts":[]}`)
	obs(tr, "vm1", "x/y", "1")
	guestDisks(tr, "vm1", `{"vmid":101,"type":"qemu","pveNode":"pve","disks":[{"bus":"virtio0","volume":"local-lvm:vm-101-disk-0"}]}`)
	h, _ := tr.Host("pve")
	if ls := rowLinks(h, "dm-3"); len(ls) != 1 || ls[0].Text != "vm1 (101) virtio0" {
		t.Errorf("links = %+v", ls)
	}
}

func TestUnmatchedMountNotServedAndNotCounted(t *testing.T) {
	tr := seedHost1(t)
	feedJSON(t, tr, "vm1", `{"v":1,"complete":true,"devices":[],"zfs_devices":[],"mounts":[
	{"target":"/mnt/x","source":"nas:/x","fstype":"nfs","ro":false}]}`)
	h, _ := tr.Host("vm1")
	if len(h.Stacks) != 1 || h.Summary.Stacks != 0 {
		t.Errorf("stacks = %d, counted %d", len(h.Stacks), h.Summary.Stacks)
	}
	if src, _ := tr.Host("host1"); len(src.ServedTo) != 0 {
		t.Errorf("servedTo = %+v", src.ServedTo)
	}
}

func TestHoldsAllReusesIndex(t *testing.T) {
	tr := seedHost1(t)
	all := tr.HoldsAll()
	if all("host1", "disk-ser0001") != "md0 raid1 /" || all("host1", "disk-ser0004") != "tank mirror-0 /tank/media" ||
		all("nohost", "x") != "" || tr.HoldsFor("host1")("disk-ser0005") != "not mounted" {
		t.Error("batch holds differ from Holds")
	}
}

func TestIncompleteWithoutMountsKeepsHolds(t *testing.T) {
	tr := joinTracker(t)
	feed(t, tr, "host1", "host1.json")
	full := load(t, "host1.json")
	latest := Payload{V: 1, At: full.At.Add(time.Minute), Error: "mountinfo failed", Missing: []string{"mounts"}, Devices: full.Devices, ZFSDevices: full.ZFSDevices}
	b, err := json.Marshal(latest)
	if err != nil {
		t.Fatal(err)
	}
	tr.Topic("host1", b, false)
	if l, _ := tr.Layout("host1"); l.Latest.Complete || l.Latest.Mounts != nil {
		t.Fatalf("latest %+v", l.Latest)
	}
	if got := tr.Holds("host1", "disk-ser0001"); got != "md0 raid1 /" {
		t.Errorf("Holds = %q", got)
	}
	h, _ := tr.Host("host1")
	if h.LastCompleteAt.IsZero() || h.Summary.Mounts != len(full.Mounts) {
		t.Errorf("host %v mounts %d", h.LastCompleteAt, h.Summary.Mounts)
	}
}

func TestZfsMountsAreNotNetworkMountsWhenZfsFailed(t *testing.T) {
	tr := joinTracker(t)
	feed(t, tr, "host1", "host1.json")
	full := load(t, "host1.json")
	var block []Device
	for _, d := range full.Devices {
		if !strings.HasPrefix(d.ID, "zfs:") {
			block = append(block, d)
		}
	}
	latest := Payload{V: 1, At: full.At.Add(time.Minute), Error: "zpool status failed", Missing: []string{"zfs"},
		Devices: block, ZFSDevices: []ZFSDevice{},
		Mounts: []Mount{{Target: "/", Device: "md0", FSType: "ext4"}, {Target: "/tank/media", Source: "tank/media", FSType: "zfs"}}}
	b, _ := json.Marshal(latest)
	tr.Topic("host1", b, false)
	h, _ := tr.Host("host1")
	for _, s := range h.Stacks {
		if strings.HasPrefix(s.ID, "net:") {
			t.Errorf("network stack %s", s.ID)
		}
	}
	found := false
	for _, s := range h.Stacks {
		for _, r := range s.Rows {
			if r.Mount == "/tank/media" {
				found = true
			}
		}
	}
	if !found {
		t.Error("dataset row without its mount")
	}
	if got := networkMounts(Payload{Mounts: []Mount{{Target: "/z", Source: "pool/z", FSType: "zfs"}}}); len(got) != 0 {
		t.Errorf("networkMounts %+v", got)
	}
}

func TestPseudoMount(t *testing.T) {
	for _, c := range []struct {
		fstype, source string
		want           bool
	}{
		{"fuse", "/dev/fuse", true},
		{"nfsd", "nfsd", true},
		{"fuse.lxcfs", "lxcfs", true},
		{"fusectl", "fusectl", true},
		{"fuse", "", true},
		{"fuse", "host1:/data", false},
		{"fuse", "//host1/share", false},
		{"fuse", `\\host1\share`, false},
		{"fuse", "[fd00::1]:/data", false},
		{"fuse", ":/data", true},
		{"fuse", "[fd00::1/data", true},
		{"fuse", "/x:y", true},
		{"fuse.sshfs", "/dev/fuse", false},
		{"nfs4", "nas:/export", false},
	} {
		if got := pseudoMount(Mount{FSType: c.fstype, Source: c.source}); got != c.want {
			t.Errorf("pseudoMount(%q, %q) = %v, want %v", c.fstype, c.source, got, c.want)
		}
	}
}

func TestPseudoMountsAreNotShownNorCounted(t *testing.T) {
	tr := seedHost1(t)
	feedJSON(t, tr, "vm1", `{"v":1,"complete":true,"devices":[],"zfs_devices":[],"mounts":[
	{"target":"/etc/pve","source":"/dev/fuse","fstype":"fuse","ro":false},
	{"target":"/proc/fs/nfsd","source":"nfsd","fstype":"nfsd","ro":false},
	{"target":"/var/lib/lxcfs","source":"lxcfs","fstype":"fuse.lxcfs","ro":false},
	{"target":"/mnt/nas","source":"nas:/export","fstype":"nfs4","ro":false},
	{"target":"/mnt/ssh","source":"host1:/data","fstype":"fuse","ro":false}]}`)
	h, _ := tr.Host("vm1")
	var net []string
	for _, s := range h.Stacks {
		if strings.HasPrefix(s.ID, "net:") {
			net = append(net, s.ID)
		}
	}
	if len(net) != 2 || net[0] != "net:/mnt/nas" || net[1] != "net:/mnt/ssh" {
		t.Errorf("net stacks = %v", net)
	}
	if h.Summary.Mounts != 2 {
		t.Errorf("mount count = %d, want 2", h.Summary.Mounts)
	}
}

func TestPseudoMountDoesNotBlankRealMountUsage(t *testing.T) {
	tr := seedHost1(t)
	obs(tr, "vm1", "fs_usage/etc-pve", "44")
	feedJSON(t, tr, "vm1", `{"v":1,"complete":true,"devices":[
	{"id":"sda","type":"disk","size":100,"component":"disk-x"},
	{"id":"sda1","type":"part","parents":["sda"],"size":50}],"zfs_devices":[],"mounts":[
	{"target":"/etc-pve","device":"sda1","fstype":"ext4","ro":false},
	{"target":"/etc/pve","source":"/dev/fuse","fstype":"fuse","ro":false}]}`)
	h, _ := tr.Host("vm1")
	for _, s := range h.Stacks {
		if r, ok := rowByID(s, "sda1"); ok {
			if r.UsedPct == nil || *r.UsedPct != 44 {
				t.Errorf("usedPct = %v, want 44", r.UsedPct)
			}
			return
		}
	}
	t.Error("row sda1 not found")
}
