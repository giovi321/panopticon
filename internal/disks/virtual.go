package disks

import (
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

// virtualModel matches the model of a hypervisor or cloud block device.
// Keep it identical to VIRTUAL_MODEL in web/src/lib/storage.ts.
var virtualModel = regexp.MustCompile(`(?i)^(qemu|vbox|vmware|virtualbox|virtio|msft virtual|virtual disk|red hat virtio|xen\b|google persistentdisk|persistentdisk|amazon elastic block)`)

// virtioDevice matches the device name of a paravirtual disk.
var virtioDevice = regexp.MustCompile(`^x?vd[a-z]+$`)

// IsVirtualModel reports whether a disk model is a hypervisor or cloud block
// device: QEMU, VirtualBox, VMware, virtio, Hyper-V, Xen, Google
// PersistentDisk or Amazon Elastic Block Store.
func IsVirtualModel(model string) bool {
	return virtualModel.MatchString(strings.TrimSpace(model))
}

// IsVirtualDisk reports whether a disk is virtual: its model is a virtual
// one, or its device is a vd* or xvd* name with no serial and no model that
// names real hardware. A disk passed through from the hypervisor keeps its
// own model and serial, so it stays physical. Device is the name as the
// agent gives it ("sda" or "Disk sda").
func IsVirtualDisk(model, device, serial string) bool {
	if IsVirtualModel(model) {
		return true
	}
	if strings.TrimSpace(serial) != "" || strings.TrimSpace(model) != "" {
		return false
	}
	return virtioDevice.MatchString(Device(device))
}

// virtualLeaves reports whether the disk with these items is virtual.
func virtualLeaves(n state.Node, comp string, leaves map[string]state.Item) bool {
	return IsVirtualDisk(text(leaves, LeafModel), diskName(n, comp, leaves), text(leaves, LeafSerial))
}

// VirtualRow is one virtual disk of a host, as GET /api/disks lists it. It
// has no score, temperature, verdict or test fields: nothing about a
// virtual disk is monitored.
type VirtualRow struct {
	ID        string `json:"id"`
	Host      string `json:"host"`
	HostName  string `json:"hostName"`
	HostState string `json:"hostState"`
	// Holds and Chains are filled by the API from the host's storage layout.
	Holds         string    `json:"holds,omitempty"`
	Chains        []Chain   `json:"chains,omitempty"`
	Name          string    `json:"name"`
	Model         string    `json:"model"`
	Serial        string    `json:"serial"`
	SSD           bool      `json:"ssd"`
	CapacityBytes *float64  `json:"capacityBytes"`
	Seen          time.Time `json:"seen,omitzero"`
	// Virtual is always true.
	Virtual bool `json:"virtual"`
}

// CollectVirtual lists the virtual disks of every host (or of the host id
// given), by host and name. Collect leaves them out.
func CollectVirtual(st *state.State, host string) []VirtualRow {
	var out []VirtualRow
	for k, leaves := range groupDisks(st, host) {
		node, comp, _ := strings.Cut(k, "\x00")
		if !IsPhysical(comp, leaves) {
			continue
		}
		n, ok := st.Node(node)
		if !ok || !virtualLeaves(n, comp, leaves) {
			continue
		}
		r := VirtualRow{
			ID: comp, Host: n.ID, HostName: n.Name, HostState: st.NodeState(n),
			Name: diskName(n, comp, leaves), Model: text(leaves, LeafModel), Serial: text(leaves, LeafSerial),
			SSD: !Inputs(leaves).IsHDD(), CapacityBytes: num(leaves, LeafCapacity), Virtual: true,
		}
		if r.HostName == "" {
			r.HostName = n.ID
		}
		for _, it := range leaves {
			if it.Seen.After(r.Seen) {
				r.Seen = it.Seen
			}
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.HostName != b.HostName {
			return strings.ToLower(a.HostName) < strings.ToLower(b.HostName)
		}
		return a.Name < b.Name
	})
	return out
}
