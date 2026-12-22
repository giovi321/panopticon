package store

import (
	"testing"
	"time"
)

func TestDiskRetirementsRoundTrip(t *testing.T) {
	s := openTemp(t)
	at := time.Date(2026, 12, 20, 9, 30, 0, 0, time.UTC)
	id, err := s.PutDiskRetirement(DiskRetirement{Node: "host1", Component: "disk-ser0001", Serial: "SER0001", Device: "sda", Model: "M1",
		RetiredAt: at, RetiredBy: "alex", ReplacedBy: "disk-ser0002", ReplacedBySerial: "SER0002", ReplacedByDevice: "sda", Note: "swapped", LastSeen: at.Add(-time.Hour)})
	if err != nil || id == 0 {
		t.Fatalf("%d %v", id, err)
	}
	if _, err := s.PutDiskRetirement(DiskRetirement{Node: "host2", Component: "disk-ser0009", Serial: "SER0009", Device: "sdb", RetiredAt: at.Add(time.Hour), RetiredBy: "alex"}); err != nil {
		t.Fatal(err)
	}
	all, err := s.DiskRetirements("")
	if err != nil || len(all) != 2 || all[0].Node != "host2" {
		t.Fatalf("all %+v %v", all, err)
	}
	mine, err := s.DiskRetirements("host1")
	if err != nil || len(mine) != 1 {
		t.Fatalf("host1 %+v %v", mine, err)
	}
	r := mine[0]
	if r.ID != id || r.Serial != "SER0001" || r.Device != "sda" || r.Model != "M1" || !r.RetiredAt.Equal(at) || r.RetiredBy != "alex" ||
		r.ReplacedBy != "disk-ser0002" || r.ReplacedBySerial != "SER0002" || r.ReplacedByDevice != "sda" || r.Note != "swapped" || !r.ReturnedAt.IsZero() || !r.LastSeen.Equal(at.Add(-time.Hour)) {
		t.Fatalf("row %+v", r)
	}
	active, err := s.ActiveDiskRetirements()
	if err != nil || len(active) != 2 || active[0].ID != id {
		t.Fatalf("active %+v %v", active, err)
	}
	back := at.Add(48 * time.Hour)
	if err := s.MarkDiskReturned(id, back); err != nil {
		t.Fatal(err)
	}
	// A second mark keeps the first time.
	if err := s.MarkDiskReturned(id, back.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	active, _ = s.ActiveDiskRetirements()
	if len(active) != 1 || active[0].Node != "host2" {
		t.Fatalf("active after return %+v", active)
	}
	mine, _ = s.DiskRetirements("host1")
	if !mine[0].ReturnedAt.Equal(back) {
		t.Fatalf("returned at %v", mine[0].ReturnedAt)
	}
}
