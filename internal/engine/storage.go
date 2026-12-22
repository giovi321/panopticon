package engine

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/disks"
	"github.com/giovi321/panopticon/internal/state"
)

// StorageRulesKey is the meta key that records the storage rules as seeded.
const StorageRulesKey = "rules_seeded_storage"

// StorageRules are the default rules on the items internal/disklayout
// derives from the storage payload. They are seeded once per database, also
// into a database seeded before they existed, without touching other rules;
// a deleted one is not recreated. They carry no kind filter: agent nodes
// may be a host, a vm or a container.
func StorageRules() []Rule {
	rule := func(name, key, raise string) Rule {
		return Rule{Name: name, Type: TypeThreshold, Selector: Selector{Node: "*", Key: key},
			Raise: raise, RaiseFor: "0s", Clear: "[VALUE] == 0", ClearFor: "0s",
			Severity: SevWarning, Enabled: true}
	}
	return []Rule{
		rule("ZFS device errors", "disk-*/zfs_device_errors", "[VALUE] > 0"),
		rule("md member faulty", "disk-*/md_member_faulty", "[VALUE] == 1"),
		rule("Array member left", "*/array_member_left", "[VALUE] == 1"),
	}
}

// storageLeaves are the item keys' last elements whose title attribute names
// the issue. It is a superset of the list in internal/disklayout/items.go: the
// disklayout leaves, which disklayout writes, plus the agent's kernel leaves,
// which it does not (that list decides what disklayout retires). Keep the
// disklayout part in step.
var storageLeaves = []string{"/zfs_device_errors", "/md_member_faulty", "/array_member_left",
	"/ata_link_errors_recent", "/ata_disabled_recent"}

// storageTitle names the host and the item's own title attribute, for
// example "host1 Disk sdd: 12 ZFS errors (tank mirror-0)". ok is false for
// any other item and for one without a title.
func storageTitle(n state.Node, it state.Item) (string, bool) {
	match := false
	for _, l := range storageLeaves {
		if strings.HasSuffix(it.Key, l) {
			match = true
			break
		}
	}
	if !match || len(it.Attributes) == 0 {
		return "", false
	}
	var a struct {
		Title string `json:"title"`
	}
	if json.Unmarshal(it.Attributes, &a) != nil || strings.TrimSpace(a.Title) == "" {
		return "", false
	}
	name := n.Name
	if name == "" {
		name = n.ID
	}
	return name + " " + a.Title, true
}

// AcknowledgedAt is the latest time the owner acknowledged an active
// issue on node and item key; zero when there is none or it has not been
// acknowledged.
func (e *Engine) AcknowledgedAt(node, key string) time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	var at time.Time
	for _, p := range e.active {
		if p.Node == node && p.ItemKey == key && p.AcknowledgedAt.After(at) {
			at = p.AcknowledgedAt
		}
	}
	return at
}

// diskTitle names the disk of a disk item (component disk-*) serial first in
// an issue title: "host1 Disk SER0001 (sda) SMART verdict at 3". The device
// name alone can pass to the replacement after a swap; the serial cannot. A
// disk the state does not list, or one without a serial, keeps the title.
func diskTitle(st *state.State, n state.Node, it state.Item, title string) string {
	comp, _, ok := strings.Cut(it.Key, "/")
	if !ok || !strings.HasPrefix(comp, disks.ComponentPrefix) {
		return title
	}
	row, ok := disks.Find(st, n.ID, comp)
	if !ok {
		return title
	}
	return disks.SerialFirst(title, row)
}
