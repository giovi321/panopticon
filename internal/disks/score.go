// Package disks scores the health of physical disks from the SMART items
// server-status-go publishes (component disk-<serial slug>), writes the
// score as a derived item and lists the disks for the Disks dashboard card.
// The formula is in DECISIONS (2026-12-09, disk health score).
package disks

import (
	"fmt"
	"sort"
	"strings"
)

// Reason is one thing that lowered a score: a label and the points it took
// off (a negative number).
type Reason struct {
	Label  string `json:"label"`
	Points int    `json:"points"`
}

// Disk holds what the score reads. A nil number means the agent does not
// report that value for the disk (a SATA disk has no media errors, an HDD
// no wear), and a missing value never costs points.
type Disk struct {
	// Failed is true when smartctl's overall status failed (the agent's
	// disk_health binary sensor).
	Failed       *bool
	Temperature  *float64
	Reallocated  *float64
	Pending      *float64
	OfflineUncor *float64
	CRCErrors    *float64
	MediaErrors  *float64
	// PercentUsed is the SSD wear (NVMe percentage used); AvailableSpare is
	// the NVMe spare in percent.
	PercentUsed    *float64
	AvailableSpare *float64
	// Rotation is "SSD" or "<n> rpm", as disk_rotation. Empty reads as SSD.
	Rotation string
	// SelfTest is the status of the latest self-test: passed, failed,
	// aborted, in progress or none; empty when the agent does not report
	// self-tests (agents before 1.4.0). SelfTestAgeHours is the power-on
	// hours since that test.
	SelfTest         string
	SelfTestAgeHours *float64
}

// IsHDD reports a spinning disk: its rotation names a speed.
func (d Disk) IsHDD() bool {
	r := strings.ToLower(strings.TrimSpace(d.Rotation))
	return r != "" && r != "ssd" && strings.ContainsAny(r, "0123456789")
}

// Limits of the score.
const (
	// FailedCap is the highest score of a disk whose overall SMART status
	// failed; FailedTestCap that of a disk whose latest self-test failed.
	FailedCap     = 5
	FailedTestCap = 10
	// StaleTestHours is the age past which a self-test no longer counts as
	// recent: 30 days.
	StaleTestHours = 720
	// StaleTestPoints is what a missing or old self-test costs.
	StaleTestPoints = 5
)

// tier is a penalty that starts at a value: the last tier with At <= value
// applies.
type tier struct {
	At     float64
	Points int
}

func tiered(v float64, ts []tier) int {
	p := 0
	for _, t := range ts {
		if v >= t.At {
			p = t.Points
		}
	}
	return p
}

var (
	reallocatedTiers = []tier{{1, 5}, {5, 10}, {20, 20}, {100, 30}}
	mediaTiers       = []tier{{1, 20}, {10, 40}}
	crcTiers         = []tier{{1, 3}, {10, 6}, {100, 10}}
	wearTiers        = []tier{{50, 10}, {80, 25}, {90, 40}, {100, 50}}
	ssdTempTiers     = []tier{{70, 5}, {75, 15}, {80, 30}}
	hddTempTiers     = []tier{{45, 5}, {50, 15}, {55, 30}}
)

// sectorPenalty is 20 for the first bad sector and 2 for each further one,
// at most 45: a pending or uncorrectable sector is the sign of a dying disk.
func sectorPenalty(n float64) int {
	if n < 1 {
		return 0
	}
	p := 20 + 2*int(n-1)
	if p > 45 {
		p = 45
	}
	return p
}

// spareTiers apply to a spare that falls: the lowest threshold passed wins.
func sparePenalty(v float64) int {
	switch {
	case v < 10:
		return 40
	case v < 20:
		return 25
	case v < 50:
		return 10
	}
	return 0
}

func count(v float64) string { return fmt.Sprintf("%d", int64(v)) }

// Score rates a disk from 0 (failing) to 100 (nothing found) and says what
// lowered it, worst first. It starts at 100 and takes off:
//
//   - pending sectors and offline uncorrectable sectors: 20 for the first,
//     2 for each further one, at most 45 each
//   - reallocated sectors: 1 to 4: 5, 5 to 19: 10, 20 to 99: 20, 100 or more: 30
//   - media errors: 1 to 9: 20, 10 or more: 40
//   - CRC errors: 1 to 9: 3, 10 to 99: 6, 100 or more: 10
//   - wear (percentage used): 50 to 79: 10, 80 to 89: 25, 90 to 99: 40, 100 or more: 50
//   - available spare: below 50: 10, below 20: 25, below 10: 40
//   - temperature, SSD: 70 to 74: 5, 75 to 79: 15, 80 or more: 30;
//     HDD (rotation names a speed): 45 to 49: 5, 50 to 54: 15, 55 or more: 30
//   - latest self-test older than 720 power-on hours (30 days), or the agent
//     reports "none": 5. No self-test data at all costs nothing
//
// A failed overall SMART status caps the score at 5, a failed self-test at
// 10; the cap is listed as a reason with the points it took off. The score
// never goes below 0.
func Score(d Disk) (int, []Reason) {
	var rs []Reason
	add := func(label string, points int) {
		if points > 0 {
			rs = append(rs, Reason{Label: label, Points: -points})
		}
	}
	if d.Pending != nil {
		add(count(*d.Pending)+" pending sectors", sectorPenalty(*d.Pending))
	}
	if d.OfflineUncor != nil {
		add(count(*d.OfflineUncor)+" offline uncorrectable sectors", sectorPenalty(*d.OfflineUncor))
	}
	if d.Reallocated != nil {
		add(count(*d.Reallocated)+" reallocated sectors", tiered(*d.Reallocated, reallocatedTiers))
	}
	if d.MediaErrors != nil {
		add(count(*d.MediaErrors)+" media errors", tiered(*d.MediaErrors, mediaTiers))
	}
	if d.CRCErrors != nil {
		add(count(*d.CRCErrors)+" CRC errors", tiered(*d.CRCErrors, crcTiers))
	}
	if d.PercentUsed != nil {
		add(count(*d.PercentUsed)+" % of the rated writes used", tiered(*d.PercentUsed, wearTiers))
	}
	if d.AvailableSpare != nil {
		add(count(*d.AvailableSpare)+" % spare left", sparePenalty(*d.AvailableSpare))
	}
	if d.Temperature != nil {
		tiers := ssdTempTiers
		if d.IsHDD() {
			tiers = hddTempTiers
		}
		add(count(*d.Temperature)+" °C", tiered(*d.Temperature, tiers))
	}
	st := strings.ToLower(strings.TrimSpace(d.SelfTest))
	switch {
	case st == "":
	case st == "none":
		add("never self-tested", StaleTestPoints)
	case st != "in progress" && d.SelfTestAgeHours != nil && *d.SelfTestAgeHours > StaleTestHours:
		add(fmt.Sprintf("last self-test %d days ago", int64(*d.SelfTestAgeHours/24)), StaleTestPoints)
	}

	sort.SliceStable(rs, func(i, j int) bool { return rs[i].Points < rs[j].Points })
	total := 0
	for _, r := range rs {
		total += r.Points
	}
	score := 100 + total
	if score < 0 {
		score = 0
	}
	cap := func(limit int, label string) {
		took := 0
		if score > limit {
			took = limit - score
			score = limit
		}
		rs = append([]Reason{{Label: label, Points: took}}, rs...)
	}
	if st == "failed" {
		cap(FailedTestCap, "self-test failed")
	}
	if d.Failed != nil && *d.Failed {
		cap(FailedCap, "SMART overall status failed")
	}
	return score, rs
}
