package disks

import (
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

// Item leaves the agent publishes per disk, under the component
// disk-<serial slug>: the item key is "<component>/<leaf>".
const (
	LeafHealth        = "disk_health" // binary sensor, true means failed
	LeafTemperature   = "disk_temperature"
	LeafPowerOnHours  = "disk_power_on_hours"
	LeafReallocated   = "disk_reallocated_sectors"
	LeafPending       = "disk_pending_sectors"
	LeafOfflineUncor  = "disk_offline_uncorrectable"
	LeafCRCErrors     = "disk_crc_errors"
	LeafPercentUsed   = "disk_percentage_used"
	LeafAvailSpare    = "disk_available_spare"
	LeafMediaErrors   = "disk_media_errors"
	LeafModel         = "disk_model"
	LeafSerial        = "disk_serial"
	LeafCapacity      = "disk_capacity"
	LeafRotation      = "disk_rotation"
	LeafSelfTest      = "disk_self_test_status"
	LeafSelfTestType  = "disk_self_test_type"
	LeafSelfTestHours = "disk_self_test_power_on_hours"
	LeafSelfTestAge   = "disk_self_test_age_hours"

	// LeafScore is the item this package writes.
	LeafScore = "disk_health_score"

	// ComponentPrefix starts the component of every disk.
	ComponentPrefix = "disk-"

	// Source is the source of the derived score item.
	Source = "disks"
)

// ScoreKey is the item key of a disk's score, for example
// disk-wd1234/disk_health_score.
func ScoreKey(component string) string { return component + "/" + LeafScore }

// SelfTest is the latest self-test of a disk, as the agent reports it.
type SelfTest struct {
	Status string `json:"status"`
	Type   string `json:"type,omitempty"`
	// AgeHours is the power-on hours since the test; PowerOnHours is the
	// disk's power-on hours when it ran.
	AgeHours     *float64 `json:"ageHours"`
	PowerOnHours *float64 `json:"powerOnHours"`
}

// Row is one physical disk of a host, as GET /api/disks lists it.
type Row struct {
	// ID is the component, disk-<serial slug>; unique on its host.
	ID        string `json:"id"`
	Host      string `json:"host"`
	HostName  string `json:"hostName"`
	HostState string `json:"hostState"`
	// Holds says what the disk is used for, from the host's storage layout;
	// the API fills it, Collect leaves it empty.
	Holds string `json:"holds,omitempty"`
	// Chains is the same as structure: every array or pool, layer and mount
	// chain the disk is part of. The API fills it.
	Chains []Chain `json:"chains,omitempty"`
	// Name is the agent's name for the disk ("Disk sda", or the name set
	// in its config); Model, Serial and Rotation come from the diagnostic
	// items.
	Name     string `json:"name"`
	Model    string `json:"model"`
	Serial   string `json:"serial"`
	Rotation string `json:"rotation"`
	// SSD is true for a disk without a rotation speed.
	SSD         bool     `json:"ssd"`
	Score       int      `json:"score"`
	Reasons     []Reason `json:"reasons"`
	Failed      *bool    `json:"failed"`
	Temperature *float64 `json:"temperature"`
	// PowerOnHours is the disk's power-on time in hours.
	PowerOnHours *float64 `json:"powerOnHours"`
	// WearPercent is the SSD's percentage used; Spare its available spare.
	WearPercent   *float64  `json:"wearPercent"`
	Spare         *float64  `json:"spare"`
	CapacityBytes *float64  `json:"capacityBytes"`
	SelfTest      *SelfTest `json:"selfTest"`
	// Seen is the newest time any item of the disk arrived; zero when
	// only retained values are known.
	Seen time.Time `json:"seen,omitzero"`
	// ScoreItem is the key of the derived score item on the host node.
	ScoreItem string `json:"scoreItem"`
}

// virtualDevice matches the component of a virtual block device that older
// agents published as a disk: disk-nbd0, disk-loop3, disk-zram0, disk-dm-0.
var virtualDevice = regexp.MustCompile(`^(nbd|loop|zram|ram|sr|md|dm[-_]?)\d+$`)

// evidenceLeaves are the items that only a SMART answer produces. A disk
// component with none of them is not a physical disk (the agent also
// publishes the rotation for every device it finds).
var evidenceLeaves = []string{
	LeafHealth, LeafModel, LeafTemperature, LeafPowerOnHours, LeafReallocated, LeafPending,
	LeafOfflineUncor, LeafCRCErrors, LeafPercentUsed, LeafAvailSpare, LeafMediaErrors,
}

// IsPhysical reports whether a disk component with these items is a
// physical disk: not a virtual device by name, and with SMART evidence.
func IsPhysical(comp string, leaves map[string]state.Item) bool {
	if virtualDevice.MatchString(strings.TrimPrefix(comp, ComponentPrefix)) {
		return false
	}
	for _, l := range evidenceLeaves {
		if it, ok := leaves[l]; ok && (it.Num != nil || strings.TrimSpace(it.Value) != "") {
			return true
		}
	}
	return false
}

// split reads a disk item's key into component and leaf.
func split(key string) (component, leaf string, ok bool) {
	component, leaf, ok = strings.Cut(key, "/")
	if !ok || !strings.HasPrefix(component, ComponentPrefix) || leaf == "" || strings.Contains(leaf, "/") {
		return "", "", false
	}
	return component, leaf, true
}

// Collect lists the physical disks of every host (or of the host id given),
// worst score first, then by host and name. Virtual disks (see
// IsVirtualDisk) are left out: they are not scored, tested or reviewed;
// CollectVirtual lists them. Items the agent has not sent a value
// for are left out of the score; the score item this package writes is not
// read.
func Collect(st *state.State, host string) []Row {
	var out []Row
	for k, leaves := range groupDisks(st, host) {
		node, comp, _ := strings.Cut(k, "\x00")
		if !IsPhysical(comp, leaves) {
			continue
		}
		n, ok := st.Node(node)
		if !ok || virtualLeaves(n, comp, leaves) {
			continue
		}
		out = append(out, build(st, n, comp, leaves))
	}
	sortRows(out)
	return out
}

// groupDisks groups the disk items (without the score) by node and component.
func groupDisks(st *state.State, host string) map[string]map[string]state.Item {
	byDisk := map[string]map[string]state.Item{} // node + "\x00" + component
	for _, it := range st.Items(host) {
		c, leaf, ok := split(it.Key)
		if !ok || leaf == LeafScore {
			continue
		}
		k := it.Node + "\x00" + c
		if byDisk[k] == nil {
			byDisk[k] = map[string]state.Item{}
		}
		byDisk[k][leaf] = it
	}
	return byDisk
}

func sortRows(out []Row) {
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Score != b.Score {
			return a.Score < b.Score
		}
		if a.HostName != b.HostName {
			return strings.ToLower(a.HostName) < strings.ToLower(b.HostName)
		}
		return a.Name < b.Name
	})
}

func num(m map[string]state.Item, leaf string) *float64 {
	it, ok := m[leaf]
	if !ok || it.Num == nil {
		return nil
	}
	v := *it.Num
	return &v
}

func text(m map[string]state.Item, leaf string) string {
	if it, ok := m[leaf]; ok {
		return strings.TrimSpace(it.Value)
	}
	return ""
}

// leafNames are the item names the agent's discovery gives, to read the
// disk's own name out of "<host> <disk name> <leaf name>".
var leafNames = map[string]string{
	LeafHealth: "Health", LeafTemperature: "Temperature", LeafPowerOnHours: "Power on hours",
	LeafPending: "Pending sectors", LeafReallocated: "Reallocated sectors",
}

func diskName(n state.Node, comp string, leaves map[string]state.Item) string {
	for leaf, suffix := range leafNames {
		it, ok := leaves[leaf]
		if !ok || it.Name == "" || it.Name == it.Key {
			continue
		}
		name, found := strings.CutSuffix(it.Name, " "+suffix)
		if !found {
			continue
		}
		for _, host := range []string{n.Name, n.ID} {
			if host != "" && len(name) > len(host) && strings.EqualFold(name[:len(host)], host) && name[len(host)] == ' ' {
				name = name[len(host)+1:]
				break
			}
		}
		if name != "" {
			return name
		}
	}
	if m := text(leaves, LeafModel); m != "" {
		return m
	}
	return comp
}

// Inputs reads the score's inputs of one disk's items.
func Inputs(leaves map[string]state.Item) Disk {
	d := Disk{
		Temperature: num(leaves, LeafTemperature), Reallocated: num(leaves, LeafReallocated),
		Pending: num(leaves, LeafPending), OfflineUncor: num(leaves, LeafOfflineUncor),
		CRCErrors: num(leaves, LeafCRCErrors), MediaErrors: num(leaves, LeafMediaErrors),
		PercentUsed: num(leaves, LeafPercentUsed), AvailableSpare: num(leaves, LeafAvailSpare),
		Rotation: text(leaves, LeafRotation), SelfTest: text(leaves, LeafSelfTest),
		SelfTestAgeHours: num(leaves, LeafSelfTestAge),
	}
	if v := num(leaves, LeafHealth); v != nil {
		failed := *v != 0
		d.Failed = &failed
	}
	return d
}

func build(st *state.State, n state.Node, comp string, leaves map[string]state.Item) Row {
	d := Inputs(leaves)
	score, reasons := Score(d)
	if reasons == nil {
		reasons = []Reason{}
	}
	r := Row{
		ID: comp, Host: n.ID, HostName: n.Name, HostState: st.NodeState(n),
		Name: diskName(n, comp, leaves), Model: text(leaves, LeafModel), Serial: text(leaves, LeafSerial),
		Rotation: d.Rotation, SSD: !d.IsHDD(), Score: score, Reasons: reasons, Failed: d.Failed,
		Temperature: d.Temperature, PowerOnHours: num(leaves, LeafPowerOnHours),
		WearPercent: d.PercentUsed, Spare: d.AvailableSpare, CapacityBytes: num(leaves, LeafCapacity),
		ScoreItem: ScoreKey(comp),
	}
	if r.HostName == "" {
		r.HostName = n.ID
	}
	if d.SelfTest != "" {
		r.SelfTest = &SelfTest{Status: d.SelfTest, Type: text(leaves, LeafSelfTestType),
			AgeHours: d.SelfTestAgeHours, PowerOnHours: num(leaves, LeafSelfTestHours)}
	}
	for _, it := range leaves {
		if it.Seen.After(r.Seen) {
			r.Seen = it.Seen
		}
	}
	return r
}
