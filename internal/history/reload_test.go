package history

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

type namedSource struct{ name string }

func (n namedSource) Name() string { return n.name }
func (n namedSource) Fetch(context.Context, []ItemRef, time.Time, time.Time) (map[string]Series, map[string]string, error) {
	return nil, nil, nil
}

// The fetcher's sources are replaced as a whole while requests read them.
func TestFetcherSetSources(t *testing.T) {
	f := &Fetcher{Sources: []Source{namedSource{SourceOwn}}}
	if got := f.Configured(); len(got) != 1 || got[0] != SourceOwn {
		t.Fatalf("start: %v", got)
	}
	f.SetSources([]Source{namedSource{SourceHA}, namedSource{SourceOwn}})
	if got := f.Configured(); len(got) != 2 || got[0] != SourceHA || !f.Has(SourceHA) {
		t.Fatalf("after: %v", got)
	}
	f.SetSources(nil)
	if len(f.Configured()) != 0 || f.Has(SourceOwn) {
		t.Fatal("not emptied")
	}
}

func TestFetcherSetSourcesWhileFetching(t *testing.T) {
	f := &Fetcher{}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			f.SetSources([]Source{namedSource{SourceOwn}})
			f.SetSources([]Source{namedSource{SourceHA}, namedSource{SourceOwn}})
		}
	}()
	for i := 0; i < 500; i++ {
		f.Fetch(context.Background(), []ItemRef{{ID: "a/b"}}, time.Time{}, time.Time{}, "")
		f.Configured()
	}
	wg.Wait()
}

// New sampling and retention values apply to the next rows; 0 retention
// switches recording off and back on.
func TestRecorderSetLimits(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	w := &fakeWriter{}
	r := NewRecorder(w, RecorderOptions{Retention: time.Hour, SampleEvery: time.Hour, Now: func() time.Time { return now }})
	one := 1.0
	item := func(at time.Time) []state.Item {
		return []state.Item{{ID: "a/b", Num: &one, Seen: at}}
	}
	if rows := r.Rows(item(now)); len(rows) != 1 {
		t.Fatalf("first value: %d rows", len(rows))
	}
	if rows := r.Rows(item(now.Add(10 * time.Minute))); len(rows) != 0 {
		t.Fatalf("unchanged inside the sample interval: %d rows", len(rows))
	}
	r.SetLimits(time.Hour, 5*time.Minute)
	if rows := r.Rows(item(now.Add(20 * time.Minute))); len(rows) != 1 {
		t.Fatalf("unchanged past the new sample interval: %d rows", len(rows))
	}
	if r.SampleEvery() != 5*time.Minute || r.Retention() != time.Hour {
		t.Errorf("limits %v %v", r.SampleEvery(), r.Retention())
	}
	r.SetLimits(0, 5*time.Minute)
	if rows := r.Rows(item(now.Add(40 * time.Minute))); len(rows) != 0 {
		t.Fatalf("recording is off: %d rows", len(rows))
	}
	if n, err := r.Prune(); err != nil || n != 0 || len(w.pruned) != 0 {
		t.Fatalf("prune while off: %d %v %v", n, err, w.pruned)
	}
	r.SetLimits(2*time.Hour, 5*time.Minute)
	if rows := r.Rows(item(now.Add(60 * time.Minute))); len(rows) != 1 {
		t.Fatalf("recording is back on: %d rows", len(rows))
	}
	if _, err := r.Prune(); err != nil || len(w.pruned) != 1 || !w.pruned[0].Equal(now.Add(-2*time.Hour)) {
		t.Fatalf("prune cutoff %v %v", w.pruned, err)
	}
}

type fakeWriter struct {
	mu     sync.Mutex
	pruned []time.Time
}

func (f *fakeWriter) AppendHistory([]store.HistoryRow) error { return nil }
func (f *fakeWriter) PruneHistory(before time.Time) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pruned = append(f.pruned, before)
	return 0, nil
}
