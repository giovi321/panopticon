package disklayout

import (
	"slices"
	"testing"
)

func stackIDs(ss []Stack) []string {
	var ids []string
	for _, s := range ss {
		ids = append(ids, s.ID)
	}
	return ids
}

func rowByID(s Stack, id string) (Row, bool) {
	for _, r := range s.Rows {
		if r.ID == id {
			return r, true
		}
	}
	return Row{}, false
}

func stackByID(t *testing.T, ss []Stack, id string) Stack {
	t.Helper()
	for _, s := range ss {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("no stack %q in %v", id, stackIDs(ss))
	return Stack{}
}

func TestStacksHost1(t *testing.T) {
	ss := buildStacks(load(t, "host1.json"))
	if got, want := stackIDs(ss), []string{"md0", "zfs:rpool", "zfs:tank", "sde"}; !slices.Equal(got, want) {
		t.Fatalf("stacks = %v, want %v", got, want)
	}
	md := ss[0]
	if md.Kind != "md" || len(md.Rows) != 3 {
		t.Fatalf("md0 = %+v", md)
	}
	if r := md.Rows[0]; r.ID != "md0" || r.Depth != 0 || r.Mount != "/" || r.Type != "raid1" {
		t.Errorf("md0 header = %+v", r)
	}
	for i, want := range []struct{ id, disk, comp string }{
		{"sda1", "Disk sda", "disk-ser0001"}, {"sdb1", "Disk sdb", "disk-ser0002"},
	} {
		r := md.Rows[i+1]
		if r.ID != want.id || r.Depth != 1 || r.Disk != want.disk || r.Component != want.comp || r.Label != want.id {
			t.Errorf("row %d = %+v, want %+v", i+1, r, want)
		}
	}
	tank := stackByID(t, ss, "zfs:tank")
	if tank.Kind != "zpool" || tank.Rows[0].Label != "tank" {
		t.Errorf("tank header = %+v", tank.Rows[0])
	}
	if r, ok := rowByID(tank, "zfs:tank/mirror-0"); !ok || r.Depth != 1 || r.Label != "mirror-0" {
		t.Errorf("mirror-0 = %+v", r)
	}
	for _, id := range []string{"sdc1", "sdd1"} {
		if r, ok := rowByID(tank, id); !ok || r.Depth != 2 {
			t.Errorf("%s = %+v", id, r)
		}
	}
	if r, ok := rowByID(tank, "zfs:tank/media"); !ok || r.Mount != "/tank/media" || r.Label != "tank/media" || r.Depth != 1 {
		t.Errorf("tank/media = %+v", r)
	}
	rp := stackByID(t, ss, "zfs:rpool")
	if r, ok := rowByID(rp, "zfs:rpool/data/vm-101-disk-0"); !ok || r.Label != "rpool/data/vm-101-disk-0" || r.Type != "zvol" {
		t.Errorf("zvol = %+v", r)
	}
	sde := stackByID(t, ss, "sde")
	if sde.Kind != "disk" || len(sde.Rows) != 1 || sde.Rows[0].Component != "disk-ser0005" {
		t.Errorf("sde = %+v", sde)
	}
}

func TestStacksEachDeviceOnce(t *testing.T) {
	for _, name := range []string{"host1.json", "vm1.json"} {
		p := load(t, name)
		count := map[string]int{}
		for _, s := range buildStacks(p) {
			for _, r := range s.Rows {
				count[r.ID]++
			}
		}
		for _, d := range p.Devices {
			if count[d.ID] == 1 {
				continue
			}
			// A disk whose partitions all sit in other stacks has no row of
			// its own: it shows as the Disk tag on those partitions.
			parts := 0
			for _, q := range p.Devices {
				if q.Type == "part" && slices.Contains(q.Parents, d.ID) {
					parts++
					if count[q.ID] != 1 {
						t.Errorf("%s: partition %s appears %d times", name, q.ID, count[q.ID])
					}
				}
			}
			if d.Type != "disk" || parts == 0 || count[d.ID] != 0 {
				t.Errorf("%s: device %s appears %d times", name, d.ID, count[d.ID])
			}
		}
	}
}

func TestStacksLvmOnMd(t *testing.T) {
	p := load(t, "host1.json")
	p.Devices = []Device{
		{ID: "sda", Type: "disk", Component: "disk-ser0001"},
		{ID: "sda1", Type: "part", Parents: []string{"sda"}},
		{ID: "sdb", Type: "disk", Component: "disk-ser0002"},
		{ID: "sdb1", Type: "part", Parents: []string{"sdb"}},
		{ID: "md0", Type: "raid1", Parents: []string{"sda1", "sdb1"}, MD: &MD{Members: []MDMember{{ID: "sda1", Role: "active"}, {ID: "sdb1", Role: "active"}}}},
		{ID: "dm-0", Name: "vg-root", Type: "lvm", Parents: []string{"md0"}},
	}
	p.ZFSDevices = nil
	p.Mounts = []Mount{{Target: "/", Device: "dm-0", FSType: "ext4"}}
	ss := buildStacks(p)
	if got := stackIDs(ss); !slices.Equal(got, []string{"md0"}) {
		t.Fatalf("stacks = %v", got)
	}
	r, ok := rowByID(ss[0], "dm-0")
	if !ok || r.Depth != 1 || r.Mount != "/" {
		t.Errorf("dm-0 = %+v", r)
	}
}

func TestStacksSharedDisk(t *testing.T) {
	p := Payload{V: 1, Complete: true,
		Devices: []Device{
			{ID: "sda", Type: "disk", Component: "disk-a"},
			{ID: "sda1", Type: "part", Parents: []string{"sda"}, Size: 10},
			{ID: "sda2", Type: "part", Parents: []string{"sda"}, Size: 20},
			{ID: "sda3", Type: "part", Parents: []string{"sda"}, Size: 30},
			{ID: "sdb", Type: "disk", Component: "disk-b"},
			{ID: "sdb1", Type: "part", Parents: []string{"sdb"}},
			{ID: "sdb2", Type: "part", Parents: []string{"sdb"}},
			{ID: "md0", Type: "raid1", Parents: []string{"sda1", "sdb1"}},
			{ID: "md1", Type: "raid1", Parents: []string{"sda2", "sdb2"}},
		},
		Mounts: []Mount{{Target: "/boot/efi", Device: "sda3", FSType: "vfat"}},
	}
	ss := buildStacks(p)
	if got := stackIDs(ss); !slices.Equal(got, []string{"md0", "md1", "sda"}) {
		t.Fatalf("stacks = %v", got)
	}
	d := ss[2]
	if d.Kind != "disk" || len(d.Rows) != 2 || d.Rows[1].ID != "sda3" || d.Rows[1].Mount != "/boot/efi" {
		t.Errorf("disk stack = %+v", d)
	}
	if len(d.Rows[0].Parts) != 3 || d.Rows[0].Parts[2] != (Part{ID: "sda3", Size: 30}) {
		t.Errorf("parts = %+v", d.Rows[0].Parts)
	}
}

func TestStacksComponents(t *testing.T) {
	ss := buildStacks(load(t, "host1.json"))
	md := stackByID(t, ss, "md0")
	if want := []string{"raid-md0", "disk-ser0001", "disk-ser0002"}; !slices.Equal(md.Components, want) {
		t.Errorf("md0 components = %v", md.Components)
	}
	if want := []string{"root"}; !slices.Equal(md.Mounts, want) {
		t.Errorf("md0 mounts = %v", md.Mounts)
	}
	tank := stackByID(t, ss, "zfs:tank")
	if tank.Components[0] != "pool-tank" || tank.Components[1] != "pool-tank/mirror-0" || !slices.Contains(tank.Components, "disk-ser0003") {
		t.Errorf("tank components = %v", tank.Components)
	}
	if !slices.Equal(tank.Mounts, []string{"tank-media"}) {
		t.Errorf("tank mounts = %v", tank.Mounts)
	}
}

func TestStacksPoolOrderAndRoles(t *testing.T) {
	p := Payload{V: 1, Complete: true,
		Devices: []Device{
			{ID: "sda", Type: "disk", Component: "disk-a"},
			{ID: "sda1", Type: "part", Parents: []string{"sda"}},
			{ID: "sdb", Type: "disk", Component: "disk-b"},
			{ID: "sdc", Type: "disk", Component: "disk-c"},
			{ID: "sdd", Type: "disk", Component: "disk-d"},
			{ID: "zfs:p", Type: "zpool", Parents: []string{"zfs:p/logs", "zfs:p/spares", "zfs:p/mirror-0", "sdd"}},
			{ID: "zfs:p/logs", Type: "vdev", Vdev: "logs", Parents: []string{"sdb"}},
			{ID: "zfs:p/spares", Type: "vdev", Vdev: "spares", Parents: []string{"sdc"}},
			{ID: "zfs:p/mirror-0", Type: "vdev", Vdev: "mirror", Parents: []string{"zfs:p/mirror-0/replacing-1"}},
			{ID: "zfs:p/mirror-0/replacing-1", Type: "vdev", Vdev: "replacing", Parents: []string{"sda1"}},
		},
		ZFSDevices: []ZFSDevice{
			{Vdev: "zfs:p/logs", ID: "sdb", Role: "log"},
			{Vdev: "zfs:p/spares", ID: "sdc", Role: "spare"},
		},
	}
	ss := buildStacks(p)
	if got := stackIDs(ss); !slices.Equal(got, []string{"zfs:p"}) {
		t.Fatalf("stacks = %v", got)
	}
	var ids []string
	for _, r := range ss[0].Rows {
		ids = append(ids, r.ID)
	}
	want := []string{"zfs:p", "zfs:p/mirror-0", "zfs:p/mirror-0/replacing-1", "sda1", "sdd", "zfs:p/logs", "sdb", "zfs:p/spares", "sdc"}
	if !slices.Equal(ids, want) {
		t.Fatalf("rows = %v, want %v", ids, want)
	}
	if r, _ := rowByID(ss[0], "sdb"); r.Role != "log" || r.Depth != 2 {
		t.Errorf("sdb = %+v", r)
	}
	if r, _ := rowByID(ss[0], "zfs:p/spares"); r.Role != "spare" {
		t.Errorf("spares vdev = %+v", r)
	}
	if r, _ := rowByID(ss[0], "sdd"); r.Depth != 1 || r.Disk != "Disk sdd" {
		t.Errorf("sdd = %+v", r)
	}
}

func TestStacksMdRolesAndSecondMount(t *testing.T) {
	p := Payload{V: 1, Complete: true,
		Devices: []Device{
			{ID: "sda", Type: "disk", Component: "disk-a"},
			{ID: "sda1", Type: "part", Parents: []string{"sda"}},
			{ID: "sdb", Type: "disk", Component: "disk-b"},
			{ID: "sdb1", Type: "part", Parents: []string{"sdb"}},
			{ID: "md0", Type: "raid1", Parents: []string{"sda1", "sdb1"}, MD: &MD{Members: []MDMember{{ID: "sdb1", Role: "faulty"}, {ID: "sda1", Role: "active"}}}},
		},
		Mounts: []Mount{{Target: "/", Device: "md0", FSType: "ext4"}, {Target: "/srv", Device: "md0", FSType: "ext4", RO: true}},
	}
	s := buildStacks(p)[0]
	var ids []string
	for _, r := range s.Rows {
		ids = append(ids, r.ID)
	}
	if want := []string{"md0", "mount:md0:/srv", "sdb1", "sda1"}; !slices.Equal(ids, want) {
		t.Fatalf("rows = %v, want %v", ids, want)
	}
	if r := s.Rows[1]; r.Type != "mount" || r.Mount != "/srv" || !r.ReadOnly || r.Depth != 1 {
		t.Errorf("mount row = %+v", r)
	}
	if s.Rows[2].Role != "faulty" || s.Rows[3].Role != "" {
		t.Errorf("roles = %q %q", s.Rows[2].Role, s.Rows[3].Role)
	}
	if !slices.Equal(s.Mounts, []string{"root", "srv"}) {
		t.Errorf("mounts = %v", s.Mounts)
	}
}

func ids(s Stack) []string {
	var out []string
	for _, r := range s.Rows {
		out = append(out, r.ID)
	}
	return out
}

func cryptPayload() Payload {
	return Payload{V: 1, Complete: true, Devices: []Device{
		{ID: "sda", Type: "disk", Component: "disk-ser0001"},
		{ID: "sda1", Type: "part", Parents: []string{"sda"}},
		{ID: "sdb", Type: "disk", Component: "disk-ser0002"},
		{ID: "sdb1", Type: "part", Parents: []string{"sdb"}},
		{ID: "dm-0", Type: "crypt", Parents: []string{"sda1"}},
		{ID: "dm-1", Type: "crypt", Parents: []string{"sdb1"}},
	}}
}

func TestStacksPoolOverTwoCrypts(t *testing.T) {
	p := cryptPayload()
	p.Devices = append(p.Devices,
		Device{ID: "zfs:tank", Type: "zpool", Parents: []string{"zfs:tank/mirror-0"}},
		Device{ID: "zfs:tank/mirror-0", Type: "vdev", Vdev: "mirror", Parents: []string{"dm-0", "dm-1"}},
		Device{ID: "zfs:tank/media", Type: "dataset", Parents: []string{"zfs:tank"}},
	)
	ss := buildStacks(p)
	if got := stackIDs(ss); !slices.Equal(got, []string{"zfs:tank"}) {
		t.Fatalf("stacks = %v", got)
	}
	want := []string{"zfs:tank", "zfs:tank/mirror-0", "dm-0", "sda1", "dm-1", "sdb1", "zfs:tank/media"}
	if got := ids(ss[0]); !slices.Equal(got, want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
	if r, _ := rowByID(ss[0], "sda1"); r.Depth != 3 || r.Disk != "Disk sda" || r.Component != "disk-ser0001" {
		t.Errorf("sda1 = %+v", r)
	}
	for _, c := range []string{"pool-tank", "disk-ser0001", "disk-ser0002"} {
		if !slices.Contains(ss[0].Components, c) {
			t.Errorf("components %v lack %s", ss[0].Components, c)
		}
	}
}

func TestStacksMdOverTwoCrypts(t *testing.T) {
	p := cryptPayload()
	p.Devices = append(p.Devices, Device{ID: "md0", Type: "raid1", Parents: []string{"dm-0", "dm-1"},
		MD: &MD{Members: []MDMember{{ID: "dm-0", Role: "active"}, {ID: "dm-1", Role: "active"}}}})
	ss := buildStacks(p)
	if got := stackIDs(ss); !slices.Equal(got, []string{"md0"}) {
		t.Fatalf("stacks = %v", got)
	}
	if got, want := ids(ss[0]), []string{"md0", "dm-0", "sda1", "dm-1", "sdb1"}; !slices.Equal(got, want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
	if !slices.Equal(ss[0].Components, []string{"raid-md0", "disk-ser0001", "disk-ser0002"}) {
		t.Errorf("components = %v", ss[0].Components)
	}
}

func TestStacksCryptStack(t *testing.T) {
	p := cryptPayload()
	p.Mounts = []Mount{{Target: "/data", Device: "dm-0", FSType: "ext4"}}
	ss := buildStacks(p)
	if got := stackIDs(ss); !slices.Equal(got, []string{"dm-0", "dm-1"}) {
		t.Fatalf("stacks = %v", got)
	}
	s := ss[0]
	if s.Kind != "crypt" || !slices.Equal(ids(s), []string{"dm-0", "sda1"}) || s.Rows[0].Mount != "/data" || !slices.Equal(s.Mounts, []string{"data"}) {
		t.Errorf("crypt stack = %+v", s)
	}
}

func TestStacksStandaloneLvm(t *testing.T) {
	p := Payload{V: 1, Complete: true, Devices: []Device{
		{ID: "sda", Type: "disk", Component: "disk-a"},
		{ID: "sda1", Type: "part", Parents: []string{"sda"}},
		{ID: "dm-0", Name: "vg-root", Type: "lvm", Parents: []string{"sda1"}},
		{ID: "dm-1", Name: "vg-home", Type: "lvm", Parents: []string{"sda1"}},
	}, Mounts: []Mount{{Target: "/home", Device: "dm-1", FSType: "ext4"}}}
	ss := buildStacks(p)
	if got := stackIDs(ss); !slices.Equal(got, []string{"dm-0"}) {
		t.Fatalf("stacks = %v", got)
	}
	if ss[0].Kind != "lvm" || !slices.Equal(ids(ss[0]), []string{"dm-0", "sda1", "dm-1"}) {
		t.Errorf("lvm stack = %v", ids(ss[0]))
	}
	if r := ss[0].Rows[2]; r.Depth != 0 || r.Mount != "/home" {
		t.Errorf("dm-1 = %+v", r)
	}
}

func TestStacksMissingPoolStaysInDisk(t *testing.T) {
	p := Payload{V: 1, Complete: true, Devices: []Device{
		{ID: "sda", Type: "disk", Component: "disk-a"},
		{ID: "sda1", Type: "part", Parents: []string{"sda"}, FSType: "zfs_member"},
	}}
	ss := buildStacks(p)
	if len(ss) != 1 || ss[0].ID != "sda" || ss[0].Kind != "disk" || !slices.Equal(ids(ss[0]), []string{"sda", "sda1"}) {
		t.Fatalf("stacks = %+v", ss)
	}
	if ss[0].Rows[0].Disk != "Disk sda" {
		t.Errorf("header disk tag = %q", ss[0].Rows[0].Disk)
	}
}

func TestStacksOrphansShareRootStack(t *testing.T) {
	p := Payload{V: 1, Complete: true, Devices: []Device{
		{ID: "z-child", Type: "weird", Parents: []string{"x1"}},
		{ID: "x1", Type: "weird"},
		{ID: "z-grandchild", Type: "weird", Parents: []string{"z-child"}},
	}}
	ss := buildStacks(p)
	if len(ss) != 1 || ss[0].Kind != "other" || ss[0].ID != "x1" || len(ss[0].Rows) != 3 {
		t.Fatalf("stacks = %+v", ss)
	}
}

func TestNaturalLess(t *testing.T) {
	if !naturalLess("md2", "md10") || naturalLess("md10", "md2") || !naturalLess("md1", "md2") {
		t.Error("natural order wrong")
	}
}

func TestStacksLvmOverMdAndPartition(t *testing.T) {
	p := Payload{V: 1, Complete: true, Devices: []Device{
		{ID: "sda", Type: "disk", Component: "disk-a"},
		{ID: "sda1", Type: "part", Parents: []string{"sda"}},
		{ID: "sdb", Type: "disk", Component: "disk-b"},
		{ID: "sdb1", Type: "part", Parents: []string{"sdb"}},
		{ID: "sdc", Type: "disk", Component: "disk-c"},
		{ID: "sdc1", Type: "part", Parents: []string{"sdc"}},
		{ID: "md0", Type: "raid1", Parents: []string{"sda1", "sdb1"}},
		{ID: "dm-5", Name: "vg-data", Type: "lvm", Parents: []string{"md0", "sdc1"}},
	}, Mounts: []Mount{{Target: "/data", Device: "dm-5", FSType: "ext4"}}}
	ss := buildStacks(p)
	if got := stackIDs(ss); !slices.Equal(got, []string{"dm-5"}) {
		t.Fatalf("stacks = %v", got)
	}
	if got, want := ids(ss[0]), []string{"dm-5", "md0", "sda1", "sdb1", "sdc1"}; !slices.Equal(got, want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
	if want := []string{"raid-md0", "disk-a", "disk-b", "disk-c"}; !slices.Equal(ss[0].Components, want) {
		t.Errorf("components = %v", ss[0].Components)
	}
}

func TestStacksPoolOverTwoMd(t *testing.T) {
	md := func(id string, a, b string) Device {
		return Device{ID: id, Type: "raid1", Parents: []string{a, b}}
	}
	p := Payload{V: 1, Complete: true, Devices: []Device{
		{ID: "sda", Type: "disk", Component: "disk-a"}, {ID: "sda1", Type: "part", Parents: []string{"sda"}},
		{ID: "sdb", Type: "disk", Component: "disk-b"}, {ID: "sdb1", Type: "part", Parents: []string{"sdb"}},
		{ID: "sdc", Type: "disk", Component: "disk-c"}, {ID: "sdc1", Type: "part", Parents: []string{"sdc"}},
		{ID: "sdd", Type: "disk", Component: "disk-d"}, {ID: "sdd1", Type: "part", Parents: []string{"sdd"}},
		md("md0", "sda1", "sdb1"), md("md1", "sdc1", "sdd1"),
		{ID: "zfs:tank", Type: "zpool", Parents: []string{"zfs:tank/mirror-0"}},
		{ID: "zfs:tank/mirror-0", Type: "vdev", Vdev: "mirror", Parents: []string{"md0", "md1"}},
	}}
	ss := buildStacks(p)
	if got := stackIDs(ss); !slices.Equal(got, []string{"zfs:tank"}) {
		t.Fatalf("stacks = %v", got)
	}
	for _, c := range []string{"pool-tank", "pool-tank/mirror-0", "raid-md0", "raid-md1", "disk-a", "disk-d"} {
		if !slices.Contains(ss[0].Components, c) {
			t.Errorf("components %v lack %s", ss[0].Components, c)
		}
	}
}

func TestStacksFoldedPoolComponents(t *testing.T) {
	// A pool on one crypt device folds into the crypt stack.
	p := cryptPayload()
	p.Devices = append(p.Devices,
		Device{ID: "zfs:tank", Type: "zpool", Parents: []string{"dm-0"}},
		Device{ID: "zfs:tank/media", Type: "dataset", Parents: []string{"zfs:tank"}})
	ss := buildStacks(p)
	if got := stackIDs(ss); !slices.Equal(got, []string{"dm-0", "dm-1"}) {
		t.Fatalf("stacks = %v", got)
	}
	if !slices.Contains(ss[0].Components, "pool-tank") {
		t.Errorf("crypt stack components = %v", ss[0].Components)
	}
	// A pool on md0 folds into md0's stack.
	q := Payload{V: 1, Complete: true, Devices: []Device{
		{ID: "sda", Type: "disk", Component: "disk-a"}, {ID: "sda1", Type: "part", Parents: []string{"sda"}},
		{ID: "sdb", Type: "disk", Component: "disk-b"}, {ID: "sdb1", Type: "part", Parents: []string{"sdb"}},
		{ID: "md0", Type: "raid1", Parents: []string{"sda1", "sdb1"}},
		{ID: "zfs:tank", Type: "zpool", Parents: []string{"md0"}},
	}}
	ss = buildStacks(q)
	if len(ss) != 1 || ss[0].ID != "md0" || !slices.Contains(ss[0].Components, "pool-tank") || !slices.Contains(ss[0].Components, "raid-md0") {
		t.Errorf("md stack = %+v", ss)
	}
}

func mdPartPayload() Payload {
	return Payload{V: 1, Complete: true, Devices: []Device{
		{ID: "sda", Type: "disk", Component: "disk-ser0001"}, {ID: "sda1", Type: "part", Parents: []string{"sda"}},
		{ID: "sdb", Type: "disk", Component: "disk-ser0002"}, {ID: "sdb1", Type: "part", Parents: []string{"sdb"}},
		{ID: "md0", Type: "raid1", Parents: []string{"sda1", "sdb1"}},
		{ID: "md0p1", Type: "part", Parents: []string{"md0"}},
	}}
}

func TestStacksLvmOnMdPartition(t *testing.T) {
	p := mdPartPayload()
	p.Devices = append(p.Devices, Device{ID: "dm-0", Type: "lvm", Parents: []string{"md0p1"}})
	p.Mounts = []Mount{{Target: "/", Device: "dm-0", FSType: "ext4"}}
	ss := buildStacks(p)
	if got := stackIDs(ss); !slices.Equal(got, []string{"md0"}) {
		t.Fatalf("stacks = %v", got)
	}
	if got, want := ids(ss[0]), []string{"md0", "sda1", "sdb1", "md0p1", "dm-0"}; !slices.Equal(got, want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
	if r, _ := rowByID(ss[0], "md0p1"); r.Depth != 1 {
		t.Errorf("md0p1 = %+v", r)
	}
	if r, _ := rowByID(ss[0], "dm-0"); r.Depth != 2 || r.Mount != "/" {
		t.Errorf("dm-0 = %+v", r)
	}
	if want := []string{"raid-md0", "disk-ser0001", "disk-ser0002"}; !slices.Equal(ss[0].Components, want) {
		t.Errorf("components = %v", ss[0].Components)
	}
}

func TestStacksCryptOnMdPartition(t *testing.T) {
	p := mdPartPayload()
	p.Devices = append(p.Devices, Device{ID: "dm-0", Type: "crypt", Parents: []string{"md0p1"}})
	ss := buildStacks(p)
	if got := stackIDs(ss); !slices.Equal(got, []string{"md0"}) {
		t.Fatalf("stacks = %v", got)
	}
	if !slices.Contains(ids(ss[0]), "dm-0") {
		t.Errorf("rows = %v", ids(ss[0]))
	}
}
