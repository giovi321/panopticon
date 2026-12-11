package proxmox

import (
	"encoding/json"
	"reflect"
	"testing"
)

func rawCfg(t *testing.T, kv map[string]any) map[string]json.RawMessage {
	t.Helper()
	out := map[string]json.RawMessage{}
	for k, v := range kv {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		out[k] = b
	}
	return out
}

func TestParseGuestDisks(t *testing.T) {
	t.Run("qemu", func(t *testing.T) {
		cfg := rawCfg(t, map[string]any{
			"scsi0":     "local-zfs:vm-101-disk-0,size=32G",
			"scsi1":     "/dev/disk/by-id/ata-EXAMPLE_SER0005,size=8001563222016",
			"ide2":      "local:iso/x.iso,media=cdrom",
			"efidisk0":  "local-zfs:vm-101-disk-1",
			"tpmstate0": "local-zfs:vm-101-disk-2",
			"unused0":   "local-zfs:vm-101-disk-3",
			"hostpci0":  "0000:01:00.0,pcie=1",
			"onboot":    1,
			"memory":    4096,
		})
		disks, pci := parseGuestDisks(cfg)
		want := []GuestDisk{
			{Bus: "scsi0", Volume: "local-zfs:vm-101-disk-0"},
			{Bus: "scsi1", Device: "/dev/disk/by-id/ata-EXAMPLE_SER0005"},
		}
		if !reflect.DeepEqual(disks, want) {
			t.Fatalf("disks %+v", disks)
		}
		if !reflect.DeepEqual(pci, []string{"0000:01:00.0"}) {
			t.Fatalf("hostpci %v", pci)
		}
	})
	t.Run("lxc", func(t *testing.T) {
		cfg := rawCfg(t, map[string]any{
			"rootfs": "local-zfs:subvol-102-disk-0,size=8G",
			"mp0":    "local-zfs:subvol-102-disk-1,mp=/data",
			"mp1":    "/mnt/host/data,mp=/data2",
		})
		disks, pci := parseGuestDisks(cfg)
		want := []GuestDisk{
			{Bus: "rootfs", Volume: "local-zfs:subvol-102-disk-0"},
			{Bus: "mp0", Volume: "local-zfs:subvol-102-disk-1"},
			{Bus: "mp1", Volume: "/mnt/host/data"},
		}
		if !reflect.DeepEqual(disks, want) {
			t.Fatalf("disks %+v", disks)
		}
		if len(pci) != 0 {
			t.Fatalf("hostpci %v", pci)
		}
	})
}

func TestParseGuestDisksOrderAndPCI(t *testing.T) {
	cfg := rawCfg(t, map[string]any{
		"scsi10":   "local-zfs:vm-1-disk-10",
		"scsi2":    "local-zfs:vm-1-disk-2",
		"hostpci0": "0000:01:00.0;0000:01:00.1,pcie=1",
		"hostpci1": "mapping=gpu,pcie=1",
	})
	disks, pci := parseGuestDisks(cfg)
	if len(disks) != 2 || disks[0].Bus != "scsi2" || disks[1].Bus != "scsi10" {
		t.Fatalf("disks %+v", disks)
	}
	want := []string{"0000:01:00.0", "0000:01:00.1", "mapping=gpu"}
	if !reflect.DeepEqual(pci, want) {
		t.Fatalf("hostpci %v", pci)
	}
}
