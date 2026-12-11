package proxmox

import (
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// KeyGuestDisks is the item key, under the instance prefix, on a guest's
// node. Its attributes hold the GuestDisks JSON.
const KeyGuestDisks = "guest_disks"

// GuestDisk is one disk entry of a guest config.
type GuestDisk struct {
	Bus    string `json:"bus"`              // "scsi0", "virtio1", "sata2", "ide0", "rootfs", "mp0"
	Volume string `json:"volume,omitempty"` // "local-zfs:vm-101-disk-0"
	Device string `json:"device,omitempty"` // "/dev/disk/by-id/ata-EXAMPLE_SER0005" for a passed-through disk
}

// GuestDisks is the attribute object of the KeyGuestDisks item.
type GuestDisks struct {
	VMID    int         `json:"vmid"`
	Type    string      `json:"type"` // "qemu" or "lxc"
	PVENode string      `json:"pveNode"`
	Disks   []GuestDisk `json:"disks"`
	HostPCI []string    `json:"hostpci,omitempty"` // "0000:01:00.0"
}

var (
	diskKey    = regexp.MustCompile(`^((scsi|virtio|sata|ide)\d+|rootfs|mp\d+)$`)
	hostpciKey = regexp.MustCompile(`^hostpci\d+$`)
)

// parseGuestDisks picks the disk entries and the passed-through PCI devices
// out of a guest config. A CD-ROM, an EFI disk, a TPM state and an unused
// disk are not disks of the guest. A value is a comma-separated list whose
// first element is the volume, or a /dev/ path for a passed-through disk.
// The disks come back sorted by bus name, the PCI devices by option name.
func parseGuestDisks(cfg map[string]json.RawMessage) ([]GuestDisk, []string) {
	keys := make([]string, 0, len(cfg))
	for k := range cfg {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(a, b int) bool { return keyLess(keys[a], keys[b]) })
	var disks []GuestDisk
	var pci []string
	for _, k := range keys {
		isDisk, isPCI := diskKey.MatchString(k), hostpciKey.MatchString(k)
		if !isDisk && !isPCI {
			continue
		}
		var v string
		if err := json.Unmarshal(cfg[k], &v); err != nil {
			continue
		}
		parts := strings.Split(v, ",")
		first := strings.TrimSpace(parts[0])
		if first == "" {
			continue
		}
		if isPCI {
			// A "mapping=<name>" first element is recorded verbatim so a
			// consumer can tell a resource mapping from an address. A
			// multi-function value "0000:01:00.0;0000:01:00.1" is split.
			for _, a := range strings.Split(first, ";") {
				if a = strings.TrimSpace(a); a != "" {
					pci = append(pci, a)
				}
			}
			continue
		}
		cdrom := false
		for _, o := range parts[1:] {
			if strings.TrimSpace(o) == "media=cdrom" {
				cdrom = true
			}
		}
		if cdrom {
			continue
		}
		d := GuestDisk{Bus: k}
		if strings.HasPrefix(first, "/dev/") {
			d.Device = first
		} else {
			d.Volume = first
		}
		disks = append(disks, d)
	}
	return disks, pci
}

var keySplit = regexp.MustCompile(`^(\D+)(\d*)$`)

// keyLess orders config keys by prefix, then by number: scsi2 before scsi10,
// and for a container rootfs before mp0, mp1.
func keyLess(a, b string) bool {
	pa, na := splitKey(a)
	pb, nb := splitKey(b)
	if pa != pb {
		if pa == "rootfs" || pb == "rootfs" {
			return pa == "rootfs"
		}
		return pa < pb
	}
	return na < nb
}

func splitKey(k string) (string, int) {
	m := keySplit.FindStringSubmatch(k)
	if m == nil {
		return k, 0
	}
	n, _ := strconv.Atoi(m[2])
	return m[1], n
}

// guestDisksJSON is the attribute object of a guest's KeyGuestDisks item.
func guestDisksJSON(typ, node string, vmid int, disks []GuestDisk, pci []string) json.RawMessage {
	if disks == nil {
		disks = []GuestDisk{}
	}
	b, err := json.Marshal(GuestDisks{VMID: vmid, Type: typ, PVENode: node, Disks: disks, HostPCI: pci})
	if err != nil {
		return nil
	}
	return b
}
