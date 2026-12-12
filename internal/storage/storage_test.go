package storage

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

// fakeClock moves only when a test advances it. After registers a timer that
// fires when the clock passes it.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []timer
}

type timer struct {
	at time.Time
	ch chan time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan time.Time, 1)
	c.timers = append(c.timers, timer{c.now.Add(d), ch})
	return ch
}

func (c *fakeClock) pending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.timers)
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	rest := c.timers[:0]
	for _, t := range c.timers {
		if !t.at.After(c.now) {
			t.ch <- c.now
		} else {
			rest = append(rest, t)
		}
	}
	c.timers = rest
}

func (c *fakeClock) clock() Clock { return Clock{Now: c.Now, After: c.After} }

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 500; i++ {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

func openStore(t *testing.T) (*store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, dir
}

func TestRunWaitsForTheTimeThenSnapshotsAndPrunes(t *testing.T) {
	s, dir := openStore(t)
	if err := s.Save([]state.Node{{ID: "orion", Name: "ORION"}}, nil); err != nil {
		t.Fatal(err)
	}
	snaps := filepath.Join(dir, "snapshots")
	if err := os.MkdirAll(snaps, 0o750); err != nil {
		t.Fatal(err)
	}
	// Older snapshots of this feature, a stray file, and a leftover temp file.
	for _, n := range []string{"panopticon-2026-12-01.db", "panopticon-2026-12-02.db", "panopticon-2026-12-03.db", "notes.txt", "panopticon-2026-12-04.db.tmp"} {
		if err := os.WriteFile(filepath.Join(snaps, n), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	zone := time.FixedZone("CET", 3600)
	fc := &fakeClock{now: time.Date(2026, 12, 7, 20, 0, 0, 0, zone)}
	k, err := New(s, Options{Dir: snaps, Keep: 2, At: "03:30", Zone: zone, Clock: fc.clock(), Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { k.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()

	waitFor(t, "timer", func() bool { return fc.pending() == 1 })
	fc.advance(7 * time.Hour) // 03:00 next day: still before the run time
	time.Sleep(50 * time.Millisecond)
	if len(names(t, snaps)) != 5 {
		t.Fatalf("ran before its time: %v", names(t, snaps))
	}
	if at, err := k.Last(); !at.IsZero() || err != nil {
		t.Fatalf("last before run: %v %v", at, err)
	}
	fc.advance(31 * time.Minute) // 03:31

	waitFor(t, "snapshot", func() bool { at, _ := k.Last(); return !at.IsZero() })
	want := []string{"notes.txt", "panopticon-2026-12-03.db", "panopticon-2026-12-08.db"}
	got := names(t, snaps)
	if len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("files %v, want %v", got, want)
	}
	if at, err := k.Last(); err != nil || !at.Equal(fc.Now()) {
		t.Fatalf("last %v %v", at, err)
	}
	c, err := store.Open(filepath.Join(snaps, "panopticon-2026-12-08.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	n, _, err := c.Load()
	if err != nil || len(n) != 1 || n[0].ID != "orion" {
		t.Fatalf("snapshot content %+v %v", n, err)
	}
	// It schedules the next day.
	waitFor(t, "next timer", func() bool { return fc.pending() == 1 })
}

type fakeDB struct {
	snapErr error
	purges  []time.Time
}

func (f *fakeDB) Snapshot(dest string) error {
	if f.snapErr != nil {
		return f.snapErr
	}
	return os.WriteFile(dest, []byte("db"), 0o600)
}

func (f *fakeDB) PurgeResolved(c time.Time) (store.Purged, error) {
	f.purges = append(f.purges, c)
	return store.Purged{}, nil
}

func TestRetentionCutoffAndFailedSnapshot(t *testing.T) {
	dir := t.TempDir()
	f := &fakeDB{snapErr: errors.New("disk full")}
	fc := &fakeClock{now: time.Date(2026, 12, 7, 3, 30, 0, 0, time.UTC)}
	k, err := New(f, Options{Dir: dir, Keep: 7, At: "03:30", ResolvedDays: 400, Clock: fc.clock(), Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	k.RunOnce()
	at, lerr := k.Last()
	if !at.IsZero() || lerr == nil {
		t.Fatalf("after failure: %v %v", at, lerr)
	}
	if len(f.purges) != 1 || !f.purges[0].Equal(time.Date(2025, 11, 2, 3, 30, 0, 0, time.UTC)) {
		t.Fatalf("retention still runs after a failed snapshot, cutoff %v", f.purges)
	}
	if len(names(t, dir)) != 0 {
		t.Fatalf("failed snapshot left files: %v", names(t, dir))
	}
	f.snapErr = nil
	k.RunOnce()
	if at, lerr := k.Last(); at.IsZero() || lerr != nil {
		t.Fatalf("after success: %v %v", at, lerr)
	}
}

func TestZeroDisables(t *testing.T) {
	dir := t.TempDir()
	f := &fakeDB{}
	k, err := New(f, Options{Dir: dir, Keep: 0, At: "03:30", ResolvedDays: 0, Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	k.RunOnce()
	if len(names(t, dir)) != 0 || len(f.purges) != 0 {
		t.Fatal("zero values must switch both off")
	}
}

func TestNext(t *testing.T) {
	zone := time.FixedZone("CET", 3600)
	k, _ := New(&fakeDB{}, Options{Keep: 1, At: "03:30", Zone: zone})
	for _, c := range []struct{ now, want time.Time }{
		{time.Date(2026, 12, 7, 2, 0, 0, 0, zone), time.Date(2026, 12, 7, 3, 30, 0, 0, zone)},
		{time.Date(2026, 12, 7, 3, 30, 0, 0, zone), time.Date(2026, 12, 8, 3, 30, 0, 0, zone)},
		{time.Date(2026, 12, 7, 23, 0, 0, 0, time.UTC), time.Date(2026, 12, 8, 3, 30, 0, 0, zone)},
	} {
		if got := k.Next(c.now); !got.Equal(c.want) {
			t.Errorf("Next(%v) = %v, want %v", c.now, got, c.want)
		}
	}
	if _, err := New(&fakeDB{}, Options{At: "7:5"}); err == nil {
		t.Error("accepted a bad time")
	}
}

// blockDB holds each Snapshot until released and counts how many run at once.
type blockDB struct {
	fakeDB
	mu      sync.Mutex
	running int
	max     int
	entered chan struct{}
	release chan struct{}
}

func (b *blockDB) Snapshot(dest string) error {
	b.mu.Lock()
	b.running++
	if b.running > b.max {
		b.max = b.running
	}
	b.mu.Unlock()
	b.entered <- struct{}{}
	<-b.release
	b.mu.Lock()
	b.running--
	b.mu.Unlock()
	return os.WriteFile(dest, []byte("db"), 0o600)
}

// Two snapshots started together do not write the same temp file at once.
func TestConcurrentSnapshotsDoNotOverlap(t *testing.T) {
	dir := t.TempDir()
	b := &blockDB{entered: make(chan struct{}, 2), release: make(chan struct{}, 2)}
	fc := &fakeClock{now: time.Date(2026, 12, 7, 3, 30, 0, 0, time.UTC)}
	k, err := New(b, Options{Dir: dir, Keep: 7, At: "03:30", Clock: fc.clock(), Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := k.SnapshotNow(); err != nil {
				t.Error(err)
			}
		}()
	}
	<-b.entered
	time.Sleep(100 * time.Millisecond) // the second call has had its chance to enter
	b.release <- struct{}{}
	b.release <- struct{}{}
	wg.Wait()
	if b.max != 1 {
		t.Errorf("%d snapshots ran at once", b.max)
	}
	if got := names(t, dir); len(got) != 1 || got[0] != "panopticon-2026-12-07.db" {
		t.Errorf("files %v", got)
	}
}

// The name SnapshotNow returns is the file the snapshot wrote, even when the
// clock crosses midnight meanwhile.
func TestSnapshotNowNameFromOneClockRead(t *testing.T) {
	dir := t.TempDir()
	reads := 0
	clock := Clock{
		Now: func() time.Time {
			reads++
			if reads == 1 {
				return time.Date(2026, 12, 7, 23, 59, 59, 0, time.UTC)
			}
			return time.Date(2026, 12, 8, 0, 0, 1, 0, time.UTC)
		},
		After: time.After,
	}
	k, err := New(&fakeDB{}, Options{Dir: dir, Keep: 7, At: "03:30", Clock: clock, Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	name, err := k.SnapshotNow()
	if err != nil {
		t.Fatal(err)
	}
	if got := names(t, dir); len(got) != 1 || got[0] != name {
		t.Errorf("returned %q, wrote %v", name, got)
	}
}
