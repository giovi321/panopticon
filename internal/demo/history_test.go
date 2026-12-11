package demo

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

// A demo restarted a day later fills the gap since the first run and keeps
// one value per minute: the two runs never write over each other.
func TestSeedHistoryFillsTheGapOnRestart(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	first := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	if err := SeedHistory(state.New(func() time.Time { return first }, time.Hour), db, first); err != nil {
		t.Fatal(err)
	}
	second := first.Add(24 * time.Hour)
	if err := SeedHistory(state.New(func() time.Time { return second }, time.Hour), db, second); err != nil {
		t.Fatal(err)
	}
	item := state.ItemID("nimbus", "fs_usage/root")
	pts, err := db.History(item, second.Add(-7*24*time.Hour), second)
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) < 1000 {
		t.Fatalf("got %d points, want a week of them", len(pts))
	}
	for i := 1; i < len(pts); i++ {
		a, b := pts[i-1], pts[i]
		if !b.At.After(a.At) {
			t.Fatalf("point %d at %s is not after %s", i, b.At, a.At)
		}
		// The disk only drops at the 02:00 UTC compaction; anywhere else two
		// neighbouring points from the same run differ by a fraction.
		if b.At.UTC().Hour() != 2 && *b.Num-*a.Num < -1 {
			t.Fatalf("value drops from %.1f at %s to %.1f at %s: two runs overlap", *a.Num, a.At, *b.Num, b.At)
		}
	}
	if last := pts[len(pts)-1].At; second.Sub(last) > 5*time.Minute {
		t.Fatalf("newest point %s, want one within 5 min of %s", last, second)
	}
	// The gap since the first run is covered.
	gap, err := db.History(item, first.Add(time.Hour), first.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(gap) < 5 {
		t.Fatalf("got %d points in the gap, want it filled", len(gap))
	}
}
