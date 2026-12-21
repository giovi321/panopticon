package main

import (
	"testing"

	"github.com/giovi321/panopticon/internal/disks"
	"github.com/giovi321/panopticon/internal/state"
)

// A partner's sector counters are read from its own disk items; other items
// and items without a number are left out.
func TestSectorCounters(t *testing.T) {
	n := func(v float64) *float64 { return &v }
	got := sectorCounters([]state.Item{
		{Key: "disk-ser0002/" + disks.LeafPending, Num: n(0)},
		{Key: "disk-ser0002/" + disks.LeafReallocated, Num: n(3)},
		{Key: "disk-ser0002/" + disks.LeafOfflineUncor, Num: nil},
		{Key: "disk-ser0002/" + disks.LeafTemperature, Num: n(40)},
		{Key: "cpu/" + disks.LeafPending, Num: n(9)},
	})
	c := got["disk-ser0002"]
	if c[disks.LeafPending] == nil || *c[disks.LeafPending] != 0 || c[disks.LeafReallocated] == nil || *c[disks.LeafReallocated] != 3 {
		t.Fatalf("counters %v", c)
	}
	if c[disks.LeafOfflineUncor] != nil || c[disks.LeafTemperature] != nil || got["cpu"] != nil {
		t.Fatalf("unexpected values %v", got)
	}
}
