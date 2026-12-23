package disks

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

func TestIsVirtualModel(t *testing.T) {
	for _, m := range []string{
		"QEMU HARDDISK", "QEMU DVD-ROM", "qemu harddisk", "VBOX HARDDISK", "VMware Virtual S", "VMware Virtual disk",
		"Msft Virtual Disk", "Virtual disk", "Red Hat VirtIO", "virtio", "Xen virtual block", "Google PersistentDisk",
		"Amazon Elastic Block Store", "  QEMU HARDDISK ",
	} {
		if !IsVirtualModel(m) {
			t.Errorf("%q should be virtual", m)
		}
	}
	for _, m := range []string{"ST4000VN008-2DR166", "WDC WD40EFRX-68N32N0", "Samsung SSD 980 PRO 1TB", "Amazon EC2 NVMe Instance Storage", "Xenon SSD", "", "  "} {
		if IsVirtualModel(m) {
			t.Errorf("%q should be physical", m)
		}
	}
}

func TestIsVirtualDisk(t *testing.T) {
	cases := []struct {
		model, device, serial string
		want                  bool
	}{
		{"QEMU HARDDISK", "Disk sda", "SER0001", true},
		{"ST4000VN008-2DR166", "Disk sda", "SER0001", false},
		// A disk passed through into a guest keeps its own model and serial.
		{"ST4000VN008-2DR166", "Disk vdb", "SER0002", false},
		{"ST4000VN008-2DR166", "Disk vdb", "", false},
		{"", "Disk vda", "", true},
		{"", "xvda", "", true},
		{"", "Disk vda", "SER0003", false},
		{"", "Disk sda", "", false},
		{"", "Disk vda1", "", false},
	}
	for _, c := range cases {
		if got := IsVirtualDisk(c.model, c.device, c.serial); got != c.want {
			t.Errorf("IsVirtualDisk(%q, %q, %q) = %v, want %v", c.model, c.device, c.serial, got, c.want)
		}
	}
}

func TestVirtualDisksAreNotScored(t *testing.T) {
	c := &clock{time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)}
	st := state.New(c.now, 10*time.Minute)
	st.EnsureNode("guest1", "vm", "server-status")
	st.SetNodeInfo("guest1", "guest1", "", "server-status")
	feed(st, c.t, "guest1", "disk-ser0001/disk_model", "QEMU HARDDISK")
	feed(st, c.t, "guest1", "disk-ser0001/disk_serial", "SER0001")
	feed(st, c.t, "guest1", "disk-ser0001/disk_temperature", "40")
	feed(st, c.t, "guest1", "disk-ser0001/disk_capacity", "32000000000")
	feed(st, c.t, "guest1", "disk-ser0002/disk_model", "ST4000VN008-2DR166")
	feed(st, c.t, "guest1", "disk-ser0002/disk_serial", "SER0002")
	// A score item written while the disk was still taken for physical.
	st.Observe(state.Observation{Node: "guest1", Key: ScoreKey("disk-ser0001"), Source: Source, Raw: "100", Kind: state.KindNumber, At: c.t})

	rows := Collect(st, "")
	if len(rows) != 1 || rows[0].ID != "disk-ser0002" {
		t.Fatalf("physical rows %+v", rows)
	}
	virt := CollectVirtual(st, "")
	if len(virt) != 1 || virt[0].ID != "disk-ser0001" || !virt[0].Virtual || virt[0].Model != "QEMU HARDDISK" || virt[0].Serial != "SER0001" {
		t.Fatalf("virtual rows %+v", virt)
	}
	b, _ := json.Marshal(virt[0])
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	for _, k := range []string{"score", "reasons", "temperature", "failed", "selfTest", "scoreItem", "powerOnHours"} {
		if _, has := m[k]; has {
			t.Errorf("virtual row has %q: %s", k, b)
		}
	}
	if m["virtual"] != true {
		t.Errorf("virtual flag missing: %s", b)
	}

	(&Service{State: st}).Update()
	keys := map[string]bool{}
	for _, it := range st.Items("guest1") {
		keys[it.Key] = true
	}
	if keys[ScoreKey("disk-ser0001")] {
		t.Errorf("score item of the virtual disk remains")
	}
	if !keys[ScoreKey("disk-ser0002")] {
		t.Errorf("score item of the physical disk is missing")
	}
}
