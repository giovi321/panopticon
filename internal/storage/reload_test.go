package storage

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// New retention days, keep count and folder apply to the next run, without a
// new Keeper.
func TestSetOptionsAppliesToNextRun(t *testing.T) {
	dir := t.TempDir()
	f := &fakeDB{}
	fc := &fakeClock{now: time.Date(2026, 12, 7, 3, 30, 0, 0, time.UTC)}
	k, err := New(f, Options{Dir: dir, Keep: 7, At: "03:30", ResolvedDays: 400, Clock: fc.clock(), Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	k.RunOnce()
	if err := k.SetOptions(Options{Dir: dir, Keep: 7, At: "03:30", ResolvedDays: 30}); err != nil {
		t.Fatal(err)
	}
	k.RunOnce()
	want := time.Date(2026, 11, 7, 3, 30, 0, 0, time.UTC)
	if len(f.purges) != 2 || !f.purges[1].Equal(want) {
		t.Fatalf("cutoffs %v, want the second at %v", f.purges, want)
	}
	other := filepath.Join(dir, "other")
	if err := k.SetOptions(Options{Dir: other, Keep: 0, At: "03:30", ResolvedDays: 0}); err != nil {
		t.Fatal(err)
	}
	k.RunOnce()
	if len(f.purges) != 2 {
		t.Errorf("retention ran with 0 days: %v", f.purges)
	}
	if _, err := os.Stat(other); err == nil {
		t.Errorf("snapshot folder made with keep 0")
	}
	if err := k.SetOptions(Options{At: "25:00"}); err == nil {
		t.Error("a bad time was accepted")
	}
	if err := k.SetOptions(Options{At: "03:30", Keep: -1}); err == nil {
		t.Error("a negative keep was accepted")
	}
	// A refused change leaves the running options.
	k.RunOnce()
	if len(f.purges) != 2 {
		t.Errorf("options changed by a refused set: %v", f.purges)
	}
}

// A new time of day moves the waiting run: the running loop picks it up.
func TestSetOptionsMovesTheWaitingRun(t *testing.T) {
	dir := t.TempDir()
	f := &fakeDB{}
	fc := &fakeClock{now: time.Date(2026, 12, 7, 3, 0, 0, 0, time.UTC)}
	k, err := New(f, Options{Dir: dir, Keep: 7, At: "03:30", ResolvedDays: 10, Clock: fc.clock(), Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go k.Run(ctx)
	waitFor(t, "first timer", func() bool { return fc.pending() == 1 })
	if err := k.SetOptions(Options{Dir: dir, Keep: 7, At: "03:10", ResolvedDays: 10}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "timer after the change", func() bool { return fc.pending() == 2 })
	fc.advance(11 * time.Minute) // 03:11: past the new time, before the old one
	waitFor(t, "run at the new time", func() bool {
		return len(names(t, dir)) == 1
	})
	next := k.Next(fc.Now())
	if next.Hour() != 3 || next.Minute() != 10 || next.Day() != 8 {
		t.Errorf("next %v", next)
	}
}
