package checks

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/probe"
	"github.com/giovi321/panopticon/internal/store"
)

var t0 = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

// spyStore records the writes. With block set, the first append waits for it.
type spyStore struct {
	ResultStore
	block   chan struct{}
	entered chan struct{}
	seed    map[string][]store.CheckResult

	mu      sync.Mutex
	appends int
	results []store.CheckResult
	changes []store.CheckChange
}

func (s *spyStore) AppendCheckResults(rs []store.CheckResult, cs []store.CheckChange) error {
	s.mu.Lock()
	s.appends++
	first := s.appends == 1
	s.mu.Unlock()
	if first && s.block != nil {
		if s.entered != nil {
			close(s.entered)
		}
		<-s.block
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.results = append(s.results, rs...)
	s.changes = append(s.changes, cs...)
	return nil
}

func (s *spyStore) RecentCheckResults(int) (map[string][]store.CheckResult, error) {
	return s.seed, nil
}

func beatAt(i int) probe.Beat {
	return probe.Beat{Node: "host1", ID: "web", At: t0.Add(time.Duration(i) * time.Second),
		Result: probe.Result{OK: true, Latency: 12 * time.Millisecond}, Before: "up", After: "up"}
}

func testLog() *slog.Logger { return slog.New(slog.DiscardHandler) }

// blocked starts a writer whose first append hangs until the returned func.
func blocked(t *testing.T, buffer int) (*Writer, *spyStore, func()) {
	t.Helper()
	st := &spyStore{block: make(chan struct{}), entered: make(chan struct{})}
	w := NewWriter(st, nil, testLog(), buffer)
	w.Record(beatAt(0))
	done := make(chan struct{})
	go func() { defer close(done); w.flush() }()
	<-st.entered
	return w, st, func() { close(st.block); <-done }
}

func TestWriterRecordNeverBlocks(t *testing.T) {
	w, _, release := blocked(t, 0)
	defer release()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 1; i <= 10000; i++ {
			w.Record(beatAt(i))
		}
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Record blocked on a slow store")
	}
}

func TestWriterDropsOldestWhenFull(t *testing.T) {
	w, st, release := blocked(t, 4)
	for i := 1; i <= 6; i++ {
		w.Record(beatAt(i))
	}
	release()
	w.flush()
	got := st.results[1:] // the first is the one the store hung on
	if len(got) != 4 || !got[0].At.Equal(beatAt(3).At) || !got[3].At.Equal(beatAt(6).At) {
		t.Errorf("stored %+v, want beats 3 to 6", got)
	}
	if w.Dropped() != 2 {
		t.Errorf("dropped %d, want 2", w.Dropped())
	}
}

func TestWriterFlushWritesChangeOnStateFlip(t *testing.T) {
	st := &spyStore{}
	w := NewWriter(st, nil, testLog(), 0)
	w.Record(beatAt(0))
	b := beatAt(1)
	b.Result = probe.Result{Err: "timeout", Latency: 1500 * time.Microsecond}
	b.After = "down"
	w.Record(b)
	w.flush()
	want := store.CheckChange{Node: "host1", Check: "web", At: b.At, State: "down", Err: "timeout"}
	if len(st.changes) != 1 || st.changes[0] != want {
		t.Errorf("changes %+v, want %+v", st.changes, want)
	}
	r := store.CheckResult{Node: "host1", Check: "web", At: b.At, LatencyMS: 1.5, Err: "timeout"}
	if len(st.results) != 2 || st.results[1] != r {
		t.Errorf("results %+v, want the second %+v", st.results, r)
	}
}

func TestWriterMarksQuiet(t *testing.T) {
	st := &spyStore{}
	w := NewWriter(st, func(n string, _ time.Time) bool { return n == "host1" }, testLog(), 0)
	w.Record(beatAt(0))
	other := beatAt(0)
	other.Node = "host2"
	w.Record(other)
	w.flush()
	if len(st.results) != 2 || !st.results[0].Quiet || st.results[1].Quiet {
		t.Errorf("results %+v, want only host1 quiet", st.results)
	}
	if got := w.Recent("host1/web"); len(got) != 1 || !got[0].Quiet {
		t.Errorf("recent %+v", got)
	}
}

func TestWriterRecentSeededAndCapped(t *testing.T) {
	var seed []store.CheckResult
	for i := range 58 {
		seed = append(seed, store.CheckResult{Node: "host1", Check: "web", At: beatAt(i).At, OK: true})
	}
	w := NewWriter(&spyStore{seed: map[string][]store.CheckResult{"host1/web": seed}}, nil, testLog(), 0)
	if got := w.Recent("host1/web"); len(got) != 58 {
		t.Fatalf("seeded %d, want 58", len(got))
	}
	for i := 58; i < 63; i++ {
		w.Record(beatAt(i))
	}
	w.flush()
	got := w.Recent("host1/web")
	if len(got) != 60 || !got[0].At.Equal(beatAt(3).At) || !got[59].At.Equal(beatAt(62).At) {
		t.Errorf("recent: %d results", len(got))
	}
}

func TestWriterRunFlushesAtEnd(t *testing.T) {
	st := &spyStore{}
	w := NewWriter(st, nil, testLog(), 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w.Record(beatAt(0))
	w.Run(ctx)
	if len(st.results) != 1 {
		t.Errorf("stored %d results, want 1", len(st.results))
	}
}
