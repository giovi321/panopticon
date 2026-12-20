// Package disklayout reads the storage topology payload the agent publishes
// on panopticon/storage and builds the disk layout from it.
package disklayout

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Source is the item source of everything derived from the payload.
const Source = "disklayout"

// Caps on what Parse keeps: twice the agent's own limits, so a misbehaving
// publisher cannot grow memory.
const (
	maxDevices    = 2000
	maxZFSDevices = 1000
	maxMounts     = 1000
	// Real names and device fields are short, an id is at most "zfs:" and
	// a 255-byte dataset name plus a child, and a Linux path is at most 4096
	// bytes. A device or mount whose id or target is longer is dropped,
	// other fields are cut.
	maxFieldLen = 256
	maxIDLen    = 512
	maxPathLen  = 4096
)

// Payload is the agent's storage payload. A nil list means "not read",
// an empty one "read, none".
type Payload struct {
	V          int         `json:"v"`
	At         time.Time   `json:"at"`
	Complete   bool        `json:"complete"`
	Error      string      `json:"error,omitempty"`
	Missing    []string    `json:"missing,omitempty"`
	Omitted    int         `json:"omitted,omitempty"`
	Devices    []Device    `json:"devices"`
	ZFSDevices []ZFSDevice `json:"zfs_devices"`
	Mounts     []Mount     `json:"mounts"`
}

// Device mirrors the agent's StorageDevice.
type Device struct {
	ID         string    `json:"id"`
	Name       string    `json:"name,omitempty"`
	Type       string    `json:"type"`
	Parents    []string  `json:"parents,omitempty"`
	Size       int64     `json:"size,omitempty"`
	FSType     string    `json:"fstype,omitempty"`
	UUID       string    `json:"uuid,omitempty"`
	Label      string    `json:"label,omitempty"`
	PartLabel  string    `json:"partlabel,omitempty"`
	Model      string    `json:"model,omitempty"`
	Serial     string    `json:"serial,omitempty"`
	WWN        string    `json:"wwn,omitempty"`
	Rota       *bool     `json:"rota,omitempty"`
	Tran       string    `json:"tran,omitempty"`
	RO         bool      `json:"ro,omitempty"`
	Component  string    `json:"component,omitempty"`
	KName      string    `json:"kname,omitempty"`
	Vdev       string    `json:"vdev,omitempty"`
	Mountpoint string    `json:"mountpoint,omitempty"`
	MD         *MD       `json:"md,omitempty"`
	ZFS        *ZFSState `json:"zfs,omitempty"`
}

// MD mirrors StorageMD.
type MD struct {
	Level    string     `json:"level,omitempty"`
	State    string     `json:"state"`
	Degraded bool       `json:"degraded"`
	Members  []MDMember `json:"members"`
}

// MDMember mirrors StorageMDMember.
type MDMember struct {
	ID   string `json:"id"`
	Slot int    `json:"slot"`
	Role string `json:"role"`
}

// ZFSState mirrors StorageZFS.
type ZFSState struct {
	State string `json:"state"`
}

// ZFSDevice mirrors StorageZFSDevice.
type ZFSDevice struct {
	Vdev  string `json:"vdev"`
	ID    string `json:"id,omitempty"`
	Path  string `json:"path"`
	State string `json:"state"`
	Role  string `json:"role,omitempty"`
	Read  int64  `json:"read"`
	Write int64  `json:"write"`
	Cksum int64  `json:"cksum"`
}

// Mount mirrors StorageMount.
type Mount struct {
	Target string `json:"target"`
	Device string `json:"device,omitempty"`
	Source string `json:"source,omitempty"`
	FSType string `json:"fstype"`
	Root   string `json:"root,omitempty"`
	RO     bool   `json:"ro"`
}

// Parse decodes a payload. It fails on bad JSON and on a version other
// than 1, caps the list sizes and string lengths and drops devices without
// an id.
func Parse(b []byte) (Payload, error) {
	var p Payload
	if err := json.Unmarshal(b, &p); err != nil {
		return Payload{}, fmt.Errorf("disklayout: %w", err)
	}
	if p.V < 1 || p.V > 1 {
		return Payload{}, fmt.Errorf("disklayout: unsupported payload version %d", p.V)
	}
	if p.Devices != nil {
		kept := make([]Device, 0, min(len(p.Devices), maxDevices))
		for _, d := range p.Devices {
			if d.ID == "" || len(d.ID) > maxIDLen {
				continue
			}
			if len(kept) == maxDevices {
				break
			}
			kept = append(kept, d.capped())
		}
		p.Devices = kept
	}
	if len(p.ZFSDevices) > maxZFSDevices {
		p.ZFSDevices = p.ZFSDevices[:maxZFSDevices]
	}
	for i := range p.ZFSDevices {
		z := &p.ZFSDevices[i]
		capStrings(maxIDLen, &z.Vdev, &z.ID)
		capStrings(maxFieldLen, &z.State, &z.Role)
		capStrings(maxPathLen, &z.Path)
	}
	if p.Mounts != nil {
		kept := make([]Mount, 0, min(len(p.Mounts), maxMounts))
		for _, m := range p.Mounts {
			if len(m.Target) > maxPathLen {
				continue
			}
			if len(kept) == maxMounts {
				break
			}
			capStrings(maxIDLen, &m.Device)
			capStrings(maxFieldLen, &m.FSType)
			capStrings(maxPathLen, &m.Source, &m.Root)
			kept = append(kept, m)
		}
		p.Mounts = kept
	}
	return p, nil
}

// capped returns d with its strings cut to their caps and parents with an
// over-long id dropped.
func (d Device) capped() Device {
	capStrings(maxFieldLen, &d.Name, &d.Type, &d.FSType, &d.UUID, &d.Label, &d.PartLabel,
		&d.Model, &d.Serial, &d.WWN, &d.Tran, &d.Component, &d.KName)
	capStrings(maxIDLen, &d.Vdev)
	capStrings(maxPathLen, &d.Mountpoint)
	if slices.ContainsFunc(d.Parents, func(s string) bool { return len(s) > maxIDLen }) {
		d.Parents = slices.DeleteFunc(d.Parents, func(s string) bool { return len(s) > maxIDLen })
	}
	if d.MD != nil {
		capStrings(maxFieldLen, &d.MD.Level, &d.MD.State)
		for i := range d.MD.Members {
			capStrings(maxIDLen, &d.MD.Members[i].ID)
			capStrings(maxFieldLen, &d.MD.Members[i].Role)
		}
	}
	if d.ZFS != nil {
		capStrings(maxFieldLen, &d.ZFS.State)
	}
	return d
}

// capStrings cuts each string to at most n bytes, on a rune boundary.
func capStrings(n int, ss ...*string) {
	for _, s := range ss {
		if len(*s) <= n {
			continue
		}
		i := n
		for i > 0 && !utf8.RuneStart((*s)[i]) {
			i--
		}
		*s = (*s)[:i]
	}
}

// Key identifies the content of a payload: the sha256 hex of its JSON with
// At zeroed, so a republish of the same layout has the same key.
func (p Payload) Key() string {
	p.At = time.Time{}
	b, err := json.Marshal(p)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Merge fills the sections an incomplete latest payload lacks from the last
// complete one. Complete, Error and At stay those of latest.
func Merge(latest, lastComplete Payload) Payload {
	if latest.Complete {
		return latest
	}
	out := latest
	if latest.Devices == nil {
		out.Devices = slices.Clone(lastComplete.Devices)
		out.ZFSDevices = slices.Clone(lastComplete.ZFSDevices)
		out.Mounts = slices.Clone(lastComplete.Mounts)
		return out
	}
	if latest.Mounts == nil {
		out.Mounts = slices.Clone(lastComplete.Mounts)
	}
	if slices.Contains(latest.Missing, "md") {
		last := make(map[string]Device, len(lastComplete.Devices))
		for _, d := range lastComplete.Devices {
			last[d.ID] = d
		}
		out.Devices = slices.Clone(latest.Devices)
		for i := range out.Devices {
			d := &out.Devices[i]
			if l, ok := last[d.ID]; ok && d.MD == nil && l.MD != nil {
				d.MD = l.clone().MD
			}
		}
	}
	if slices.Contains(latest.Missing, "zfs") {
		var zfs []Device
		drop := map[string]bool{}
		restored := map[string]bool{}
		for _, d := range lastComplete.Devices {
			if strings.HasPrefix(d.ID, "zfs:") {
				zfs = append(zfs, d.clone())
				restored[d.ID] = true
				if d.KName != "" {
					drop[d.KName] = true
				}
			}
		}
		// Block devices that are really the zvols just restored (zd0 and
		// its partitions) are dropped so each zvol appears once.
		for changed := true; changed; {
			changed = false
			for _, d := range out.Devices {
				if drop[d.ID] {
					continue
				}
				for _, par := range d.Parents {
					if drop[par] {
						drop[d.ID] = true
						changed = true
						break
					}
				}
			}
		}
		kept := make([]Device, 0, len(out.Devices)+len(zfs))
		present := map[string]bool{}
		for _, d := range out.Devices {
			if !drop[d.ID] {
				kept = append(kept, d)
				present[d.ID] = true
			}
		}
		kept = append(kept, zfs...)
		// Last-complete devices that sit on a restored zfs device (zvol
		// partitions) and are not reported now come back with it.
		for changed := true; changed; {
			changed = false
			for _, d := range lastComplete.Devices {
				if present[d.ID] || restored[d.ID] {
					continue
				}
				for _, par := range d.Parents {
					if restored[par] {
						kept = append(kept, d.clone())
						restored[d.ID] = true
						changed = true
						break
					}
				}
			}
		}
		out.Devices = kept
		out.ZFSDevices = slices.Clone(latest.ZFSDevices)
		out.ZFSDevices = append(out.ZFSDevices, lastComplete.ZFSDevices...)
		// A zfs mount names its dataset by source; with the datasets back
		// it points at the restored device and is not a network mount.
		if len(out.Mounts) > 0 {
			if latest.Mounts != nil {
				out.Mounts = slices.Clone(latest.Mounts)
			}
			for i := range out.Mounts {
				m := &out.Mounts[i]
				if m.FSType == "zfs" && m.Device == "" && m.Source != "" && restored["zfs:"+m.Source] {
					m.Device = "zfs:" + m.Source
				}
			}
		}
	}
	return out
}

// clone returns a copy that shares no slice or pointer with d.
func (d Device) clone() Device {
	d.Parents = slices.Clone(d.Parents)
	if d.Rota != nil {
		r := *d.Rota
		d.Rota = &r
	}
	if d.MD != nil {
		m := *d.MD
		m.Members = slices.Clone(m.Members)
		d.MD = &m
	}
	if d.ZFS != nil {
		z := *d.ZFS
		d.ZFS = &z
	}
	return d
}
