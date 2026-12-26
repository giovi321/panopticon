// Package checks is what the Checks screen reads and does: it stores the
// results of the probe checks, answers uptime, response time and beat strips
// from them, and runs a check once on demand.
package checks

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/probe"
	"github.com/giovi321/panopticon/internal/store"
)

// ResultStore is where check results, state changes and pauses are kept.
type ResultStore interface {
	AppendCheckResults([]store.CheckResult, []store.CheckChange) error
	RecentCheckResults(n int) (map[string][]store.CheckResult, error)
	CheckResults(node, check string, from, to time.Time, limit int) ([]store.CheckResult, error)
	CheckRollups(node, check string, from, to time.Time) ([]store.CheckRollup, error)
	CheckChanges(node, check string, before time.Time, limit int) ([]store.CheckChange, error)
	PutCheckPause(store.CheckPause) error
	DeleteCheckPause(node, check string) (bool, error)
	CheckPauses() ([]store.CheckPause, error)
}

const (
	defaultBuffer = 4096
	stripBeats    = 60
)

// Writer takes the results from the scheduler and stores them once a second,
// so a slow disk never delays a probe. It keeps the newest results of every
// check in memory for the beat strips.
type Writer struct {
	st    ResultStore
	quiet func(node string, at time.Time) bool
	log   *slog.Logger
	limit int

	mu      sync.Mutex
	pending []probe.Beat
	recent  map[string][]store.CheckResult // by node/check, oldest first
	dropped int64

	logged int64 // drops already logged; flush only
}

// NewWriter returns a Writer. quiet says whether a maintenance window or a
// node hold covers a node at a time; nil means never. buffer is how many
// results may wait for the store, 0 for 4096.
func NewWriter(st ResultStore, quiet func(node string, at time.Time) bool, log *slog.Logger, buffer int) *Writer {
	if buffer <= 0 {
		buffer = defaultBuffer
	}
	recent, err := st.RecentCheckResults(stripBeats)
	if err != nil {
		log.Error("read recent check results", "err", err)
	}
	if recent == nil {
		recent = map[string][]store.CheckResult{}
	}
	return &Writer{st: st, quiet: quiet, log: log, limit: buffer, recent: recent}
}

// Record queues one result. It never waits for the store: with a full buffer
// the oldest result is dropped.
func (w *Writer) Record(b probe.Beat) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.pending) >= w.limit {
		w.pending = w.pending[1:]
		w.dropped++
	}
	w.pending = append(w.pending, b)
}

// Run stores the queued results every second and once more when ctx ends.
func (w *Writer) Run(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			w.flush()
			return
		case <-t.C:
			w.flush()
		}
	}
}

// Recent returns the newest 60 results of a check, named node/id, oldest
// first.
func (w *Writer) Recent(ref string) []store.CheckResult {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.recent[ref])
}

// Dropped is how many results were dropped because the buffer was full.
func (w *Writer) Dropped() int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.dropped
}

func (w *Writer) flush() {
	w.mu.Lock()
	batch, dropped := w.pending, w.dropped
	w.pending = nil
	w.mu.Unlock()
	if dropped > w.logged {
		w.log.Warn("check results dropped, the store is too slow", "dropped", dropped-w.logged)
		w.logged = dropped
	}
	if len(batch) == 0 {
		return
	}
	results := make([]store.CheckResult, 0, len(batch))
	var changes []store.CheckChange
	for _, b := range batch {
		at := b.At.UTC().Truncate(time.Second)
		results = append(results, store.CheckResult{
			Node: b.Node, Check: b.ID, At: at, OK: b.Result.OK,
			LatencyMS: millis(b.Result.Latency), Err: b.Result.Err,
			Quiet: w.quiet != nil && w.quiet(b.Node, b.At),
		})
		if b.Before != b.After {
			changes = append(changes, store.CheckChange{Node: b.Node, Check: b.ID, At: at, State: b.After, Err: b.Result.Err})
		}
	}
	w.mu.Lock()
	for _, r := range results {
		ref := r.Node + "/" + r.Check
		rs := w.recent[ref]
		// The store replaces a result of the same second; so does the cache.
		if n := len(rs); n > 0 && rs[n-1].At.Equal(r.At) {
			rs = rs[:n-1]
		}
		rs = append(rs, r)
		if len(rs) > stripBeats {
			rs = rs[len(rs)-stripBeats:]
		}
		w.recent[ref] = rs
	}
	w.mu.Unlock()
	if err := w.st.AppendCheckResults(results, changes); err != nil {
		w.log.Error("save check results", "err", err, "lost", len(results))
	}
}

func millis(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
