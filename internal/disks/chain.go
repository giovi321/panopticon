package disks

import (
	"fmt"
	"strings"
)

// Chain is one thing a drive holds: the array or pool it is part of, the
// encryption and LVM layers above it, and where the top of it is mounted.
// A drive in two arrays has two chains; a drive or partition mounted
// directly has one chain with no array.
type Chain struct {
	// Array is the array or pool name ("md0", "tank"); empty for a bare
	// disk or partition. Level is the md level or the zfs vdev ("raid1",
	// "mirror-0").
	Array string `json:"array,omitempty"`
	Level string `json:"level,omitempty"`
	// Component is the array's or pool's item component ("raid-md0",
	// "pool-tank"), the key the Storage view opens a stack by.
	Component string `json:"component,omitempty"`
	// Layers are the words between the array and the mount, bottom up:
	// "encrypted", "lvm vg1-root".
	Layers []string `json:"layers,omitempty"`
	Mounts []string `json:"mounts"`
	// MountUsage is the usage of each mounted filesystem that has a figure:
	// a mount with an ambiguous slug or without an fs_usage item is left out.
	MountUsage []MountUsage `json:"mountUsage,omitempty"`
	// Usage is the one figure of the chain: the pool's capacity for a pool,
	// else the usage of its largest mount. Nil when nothing has a figure.
	Usage *MountUsage `json:"usage,omitempty"`
	// StateLevel is the level of the array's own state row (degraded,
	// failed); empty when healthy.
	StateLevel string `json:"stateLevel,omitempty"`
	// Passed names the guest a disk is passed through to.
	Passed string `json:"passed,omitempty"`
}

// MountUsage is the usage of one filesystem, or of a pool (Mount is then
// empty). FreeBytes and TotalBytes are nil when the total is unknown.
type MountUsage struct {
	Mount      string  `json:"mount,omitempty"`
	UsedPct    float64 `json:"usedPct"`
	TotalBytes *int64  `json:"totalBytes,omitempty"`
	FreeBytes  *int64  `json:"freeBytes,omitempty"`
}

// SetTotal sets the total and the free space implied by UsedPct.
func (u *MountUsage) SetTotal(total int64) {
	free := int64(float64(total) * (100 - u.UsedPct) / 100)
	if free < 0 {
		free = 0
	}
	u.TotalBytes, u.FreeBytes = &total, &free
}

// Text is the chain as one phrase: "md0 raid1 /media/vm". Layers are left
// out; the chips show them.
func (c Chain) Text() string {
	var parts []string
	if c.Passed != "" {
		return "passed through to " + c.Passed
	}
	if c.Array != "" {
		parts = append(parts, c.Array)
	}
	if c.Level != "" {
		parts = append(parts, c.Level)
	}
	switch {
	case len(c.Mounts) == 0:
		parts = append(parts, "not mounted")
	case len(c.Mounts) > 2:
		parts = append(parts, fmt.Sprintf("%d mounts", len(c.Mounts)))
	default:
		parts = append(parts, strings.Join(c.Mounts, " "))
	}
	return strings.Join(parts, " ")
}

// ChainsText joins the chains of one drive.
func ChainsText(cs []Chain) string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.Text()
	}
	return strings.Join(out, ", ")
}

