package demo

import (
	"context"
	"strconv"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

// demoDisk is one sample physical disk. Zero numbers are reported as 0 for
// the counters and left out for the wear and self-test fields, as the agent
// leaves out what a disk does not have.
type demoDisk struct {
	host, comp, name, model, serial string
	rotation                        string // "SSD" or "<n> rpm"
	temp, poh                       float64
	pending, realloc, crc           float64
	wear, spare                     float64 // wear < 0: not reported
	capacityGB                      float64
	// selfTest is the latest self-test status; empty means the agent
	// predates self-test items and sends none.
	selfTest   string
	selfAgeHrs float64
	failed     bool
}

// Sample disks: orion has two boot SSDs in an md mirror, six 8 TB HDDs in
// the raidz2 pool tank (one with a few reallocated sectors and checksum
// errors), an NVMe for the pool scratch, and a SATA SSD passed through to
// the marlin VM; kestrel has a healthy and a failing 4 TB HDD; nimbus has
// its NVMe; wren runs an agent that sends no self-test items yet (1.3 and
// older) and no storage layout.
var demoDisks = []demoDisk{
	{host: "orion", comp: "disk-2204e5f0a1c7", name: "Disk sda", model: "CT500MX500SSD1", serial: "2204E5F0A1C7", rotation: "SSD",
		temp: 33, poh: 24100, wear: 6, spare: 100, capacityGB: 500, selfTest: "passed", selfAgeHrs: 160},
	{host: "orion", comp: "disk-2204e5f0a1d3", name: "Disk sdb", model: "CT500MX500SSD1", serial: "2204E5F0A1D3", rotation: "SSD",
		temp: 34, poh: 24090, wear: 6, spare: 100, capacityGB: 500, selfTest: "passed", selfAgeHrs: 160},
	{host: "orion", comp: "disk-zr5h3k01", name: "Disk sdc", model: "ST8000VN004-2M2101", serial: "ZR5H3K01", rotation: "7200 rpm",
		temp: 37, poh: 30200, wear: -1, spare: -1, capacityGB: 8000, selfTest: "passed", selfAgeHrs: 220},
	{host: "orion", comp: "disk-zr5h3k02", name: "Disk sdd", model: "ST8000VN004-2M2101", serial: "ZR5H3K02", rotation: "7200 rpm",
		temp: 38, poh: 30190, wear: -1, spare: -1, capacityGB: 8000, selfTest: "passed", selfAgeHrs: 220},
	{host: "orion", comp: "disk-zr5h3k03", name: "Disk sde", model: "ST8000VN004-2M2101", serial: "ZR5H3K03", rotation: "7200 rpm",
		temp: 40, poh: 30180, wear: -1, spare: -1, capacityGB: 8000, selfTest: "passed", selfAgeHrs: 220},
	{host: "orion", comp: "disk-zr5h3k04", name: "Disk sdf", model: "ST8000VN004-2M2101", serial: "ZR5H3K04", rotation: "7200 rpm",
		temp: 43, poh: 30210, pending: 2, realloc: 8, wear: -1, spare: -1, capacityGB: 8000, selfTest: "passed", selfAgeHrs: 220},
	{host: "orion", comp: "disk-zr5h3k05", name: "Disk sdg", model: "ST8000VN004-2M2101", serial: "ZR5H3K05", rotation: "7200 rpm",
		temp: 39, poh: 30170, wear: -1, spare: -1, capacityGB: 8000, selfTest: "passed", selfAgeHrs: 220},
	{host: "orion", comp: "disk-zr5h3k06", name: "Disk sdh", model: "ST8000VN004-2M2101", serial: "ZR5H3K06", rotation: "7200 rpm",
		temp: 38, poh: 30160, wear: -1, spare: -1, capacityGB: 8000, selfTest: "passed", selfAgeHrs: 220},
	{host: "orion", comp: "disk-s5y2nx0t123456a", name: "Disk sdi", model: "Samsung SSD 870 EVO 1TB", serial: "S5Y2NX0T123456A", rotation: "SSD",
		temp: 35, poh: 11800, wear: 9, spare: 100, capacityGB: 1000, selfTest: "passed", selfAgeHrs: 300},
	{host: "orion", comp: "disk-23144a800123", name: "Disk nvme0n1", model: "WD_BLACK SN850X 1000GB", serial: "23144A800123", rotation: "SSD",
		temp: 46, poh: 9100, wear: 4, spare: 100, capacityGB: 1000, selfTest: "passed", selfAgeHrs: 300},
	{host: "kestrel", comp: "disk-wx12d2345678", name: "Disk sda", model: "WDC WD40EFPX-68C6CN0", serial: "WD-WX12D2345678", rotation: "5400 rpm",
		temp: 33, poh: 17400, wear: -1, spare: -1, capacityGB: 4000, selfTest: "passed", selfAgeHrs: 90},
	{host: "kestrel", comp: "disk-wx12d2349901", name: "Disk sdb", model: "WDC WD40EFPX-68C6CN0", serial: "WD-WX12D2349901", rotation: "5400 rpm",
		temp: 41, poh: 17390, pending: 8, realloc: 312, wear: -1, spare: -1, capacityGB: 4000, selfTest: "failed", selfAgeHrs: 30},
	{host: "nimbus", comp: "disk-50026b7685e0f2a1", name: "Disk nvme0n1", model: "KINGSTON SKC3000S1024G", serial: "50026B7685E0F2A1", rotation: "SSD",
		temp: 44, poh: 8200, wear: 18, spare: 100, capacityGB: 1000, selfTest: "passed", selfAgeHrs: 150},
	// wren runs the agent from before storage layouts: its disk shows as a flat list.
	{host: "wren", comp: "disk-nv2250a0001", name: "Disk nvme0n1", model: "KINGSTON SNV2S250G", serial: "NV2250A0001", rotation: "SSD",
		temp: 52, poh: 5100, wear: 3, spare: 100, capacityGB: 250},
}

func feedDisks(st *state.State, at time.Time) {
	for _, d := range demoDisks {
		num := func(leaf string, v float64, unit string) {
			key := d.comp + "/" + leaf
			st.Observe(state.Observation{Node: d.host, Key: key, Source: "server-status", Raw: strconv.FormatFloat(v, 'f', -1, 64), Kind: state.KindNumber, At: at})
			st.SetItemMeta(d.host, key, "server-status", state.Meta{Name: d.host + " " + d.name + " " + leaf, Unit: unit, Kind: state.KindNumber})
		}
		text := func(leaf, v string) {
			st.Observe(state.Observation{Node: d.host, Key: d.comp + "/" + leaf, Source: "server-status", Raw: v, Kind: state.KindText, At: at})
		}
		st.EnsureNode(d.host, "host", "server-status")
		failed := "false"
		if d.failed {
			failed = "true"
		}
		st.Observe(state.Observation{Node: d.host, Key: d.comp + "/disk_health", Source: "server-status", Raw: failed, Kind: state.KindBool, At: at})
		st.SetItemMeta(d.host, d.comp+"/disk_health", "server-status", state.Meta{Name: d.host + " " + d.name + " Health", Kind: state.KindBool})
		num("disk_temperature", d.temp, "°C")
		num("disk_power_on_hours", d.poh, "h")
		num("disk_pending_sectors", d.pending, "")
		num("disk_reallocated_sectors", d.realloc, "")
		num("disk_crc_errors", d.crc, "")
		num("disk_capacity", d.capacityGB*1e9, "B")
		if d.wear >= 0 {
			num("disk_percentage_used", d.wear, "%")
			num("disk_available_spare", d.spare, "%")
			num("disk_media_errors", 0, "")
		}
		text("disk_model", d.model)
		text("disk_serial", d.serial)
		text("disk_rotation", d.rotation)
		if d.selfTest != "" {
			text("disk_self_test_status", d.selfTest)
			text("disk_self_test_type", "extended")
			num("disk_self_test_power_on_hours", d.poh-d.selfAgeHrs, "h")
			num("disk_self_test_age_hours", d.selfAgeHrs, "h")
		}
	}
}

// RunDisks feeds the sample disks of -demo every 30 s, as agents would, so
// the Disks card has rows and the "Disk health low" rule has scores to
// raise on.
func RunDisks(ctx context.Context, st *state.State, now func() time.Time) {
	feedDisks(st, now())
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			feedDisks(st, now())
		}
	}
}
