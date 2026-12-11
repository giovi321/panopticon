package demo

import (
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/disks"
	"github.com/giovi321/panopticon/internal/state"
)

func TestDemoDisksScore(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	st := state.New(func() time.Time { return now }, 5*time.Minute)
	feedDisks(st, now)
	rows := disks.Collect(st, "")
	if len(rows) != len(demoDisks) {
		t.Fatalf("%d rows for %d disks", len(rows), len(demoDisks))
	}
	got := map[string]int{}
	for _, r := range rows {
		got[r.ID] = r.Score
	}
	// failing HDD, HDD with a few bad sectors, healthy HDD, SSD with some wear, SSD without self-test items
	want := map[string]int{"disk-wx12d2349901": 10, "disk-zr5h3k04": 68, "disk-wx12d2345678": 100, "disk-50026b7685e0f2a1": 100, "disk-nv2250a0001": 100}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s scores %d, want %d", id, got[id], w)
		}
	}
	if rows[0].Score != 10 || rows[0].Name != "Disk sdb" || rows[0].HostName != "kestrel" {
		t.Errorf("worst first: %+v", rows[0])
	}
}
