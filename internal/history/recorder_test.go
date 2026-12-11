package history

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

var t0 = time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

func openStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "h.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func item(id string, v float64, seen time.Time) state.Item {
	return state.Item{ID: id, Node: "orion", Key: id[len("orion/"):], Num: &v, Seen: seen}
}

func TestRecorderKeepsChangesAndOneSamplePerInterval(t *testing.T) {
	db := openStore(t)
	rec := NewRecorder(db, RecorderOptions{SampleEvery: 5 * time.Minute, Now: func() time.Time { return t0 }})
	id := "orion/fs_usage/root"
	// One observation a minute: 60 for 12 minutes, then 61.
	for m := 0; m <= 14; m++ {
		v := 60.0
		if m >= 12 {
			v = 61
		}
		if err := rec.Record([]state.Item{item(id, v, t0.Add(time.Duration(m)*time.Minute))}); err != nil {
			t.Fatal(err)
		}
	}
	// The same observation again (no newer Seen) and a retained value
	// without a time write nothing.
	if rows := rec.Rows([]state.Item{item(id, 61, t0.Add(14*time.Minute)), {ID: id, Num: nil}}); len(rows) != 0 {
		t.Fatalf("repeated observation wrote %d rows", len(rows))
	}
	pts, err := db.History(id, t0.Add(-time.Hour), t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	var got []int
	for _, p := range pts {
		got = append(got, int(p.At.Sub(t0)/time.Minute))
	}
	// First value at 0, samples at 5 and 10, the change at 12.
	want := []int{0, 5, 10, 12}
	if len(got) != len(want) {
		t.Fatalf("rows at minutes %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("rows at minutes %v, want %v", got, want)
		}
	}
	if *pts[3].Num != 61 {
		t.Fatalf("change stored as %v", *pts[3].Num)
	}
}

func TestRecorderStoresLossOfValue(t *testing.T) {
	db := openStore(t)
	rec := NewRecorder(db, RecorderOptions{})
	id := "orion/temperature/cpu"
	rec.Record([]state.Item{item(id, 40, t0)})
	rec.Record([]state.Item{{ID: id, Seen: t0.Add(time.Minute)}}) // no number any more
	rec.Record([]state.Item{{ID: id, Seen: t0.Add(2 * time.Minute)}})
	pts, _ := db.History(id, t0, t0.Add(time.Hour))
	if len(pts) != 2 || pts[1].Num != nil {
		t.Fatalf("got %+v, want the value then one nil row", pts)
	}
}

// fakeTimer hands Run's waits to the test.
type fakeTimer struct {
	now   time.Time
	waits chan chan time.Time
}

func (f *fakeTimer) after(d time.Duration) <-chan time.Time {
	ch := make(chan time.Time, 1)
	f.waits <- ch
	return ch
}

func TestPruneRunsAgainAfterTheWait(t *testing.T) {
	db := openStore(t)
	ft := &fakeTimer{now: t0, waits: make(chan chan time.Time, 1)}
	clock := make(chan time.Time, 1)
	clock <- t0
	now := func() time.Time { v := <-clock; clock <- v; return v }
	pruned := make(chan int64, 4)
	rec := NewRecorder(db, RecorderOptions{Retention: 7 * 24 * time.Hour, PruneEvery: time.Hour, Now: now, After: ft.after})
	rec.onPrune = func(n int64, err error) {
		if err != nil {
			t.Error(err)
		}
		pruned <- n
	}
	id := "orion/fs_usage/root"
	old, kept := t0.Add(-7*24*time.Hour+30*time.Minute), t0.Add(-24*time.Hour)
	if err := db.AppendHistory([]store.HistoryRow{{Item: id, At: old, Num: f(1)}, {Item: id, At: kept, Num: f(2)}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go rec.Run(ctx)

	// At start the old row is still inside the 7 days.
	if n := <-pruned; n != 0 {
		t.Fatalf("first prune deleted %d rows", n)
	}
	wait := <-ft.waits
	// Advance the clock through the hour's wait: the old row is now past
	// the retention.
	<-clock
	clock <- t0.Add(time.Hour)
	wait <- t0.Add(time.Hour)
	if n := <-pruned; n != 1 {
		t.Fatalf("second prune deleted %d rows, want 1", n)
	}
	pts, _ := db.History(id, t0.Add(-30*24*time.Hour), t0)
	if len(pts) != 1 || !pts[0].At.Equal(kept) {
		t.Fatalf("left %+v", pts)
	}
	<-ft.waits // Run waits again
	cancel()
}

func f(v float64) *float64 { return &v }
