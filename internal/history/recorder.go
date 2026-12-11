// Package history keeps Panopticon's own rolling history of item values and
// reads history back for "test against last 7 days": from Home Assistant's
// recorder first, from the own history as the fallback (DECISIONS
// 2026-12-07).
package history

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

// Defaults of the history config.
const (
	DefaultRetention   = 7 * 24 * time.Hour
	DefaultSampleEvery = 5 * time.Minute
	DefaultPruneEvery  = time.Hour
)

// Writer is what the recorder needs from the store.
type Writer interface {
	AppendHistory([]store.HistoryRow) error
	PruneHistory(before time.Time) (int64, error)
}

// Recorder writes item values to the own history: every value change, and
// an unchanged value at most once per SampleEvery, so a value that holds
// still costs one row per SampleEvery and the gap between two rows of a
// reporting item never exceeds SampleEvery plus its reporting interval.
//
// Record is called with the items the state marked dirty, from the
// goroutine that already saves them every few seconds, so ingest never
// waits for it.
type Recorder struct {
	w           Writer
	now         func() time.Time
	after       func(time.Duration) <-chan time.Time
	retention   time.Duration
	sampleEvery time.Duration
	pruneEvery  time.Duration
	log         *slog.Logger

	mu   sync.Mutex
	last map[string]written

	// onPrune, when set, is told the result of each prune (tests).
	onPrune func(n int64, err error)
}

type written struct {
	at   time.Time // time of the last row written
	num  *float64  // value of that row
	seen time.Time // last observation looked at
}

// RecorderOptions configure a Recorder. Zero values take the defaults.
type RecorderOptions struct {
	Retention   time.Duration
	SampleEvery time.Duration
	PruneEvery  time.Duration
	Now         func() time.Time
	// After waits for d; default time.After. Tests pass a fake.
	After func(time.Duration) <-chan time.Time
	Log   *slog.Logger
}

func NewRecorder(w Writer, o RecorderOptions) *Recorder {
	if o.Retention <= 0 {
		o.Retention = DefaultRetention
	}
	if o.SampleEvery <= 0 {
		o.SampleEvery = DefaultSampleEvery
	}
	if o.PruneEvery <= 0 {
		o.PruneEvery = DefaultPruneEvery
	}
	if o.Now == nil {
		o.Now = func() time.Time { return time.Now().UTC() }
	}
	if o.After == nil {
		o.After = time.After
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	return &Recorder{w: w, now: o.Now, after: o.After, retention: o.Retention,
		sampleEvery: o.SampleEvery, pruneEvery: o.PruneEvery, log: o.Log, last: map[string]written{}}
}

// SampleEvery is the longest gap between two rows of an item that reports.
func (r *Recorder) SampleEvery() time.Duration { return r.sampleEvery }

// Retention is how long rows are kept.
func (r *Recorder) Retention() time.Duration { return r.retention }

// Rows picks the rows to write for items: a first value, a changed value,
// or an unchanged value SampleEvery after the last row. Items without a
// timed observation since the last call give nothing.
func (r *Recorder) Rows(items []state.Item) []store.HistoryRow {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []store.HistoryRow
	for _, it := range items {
		if it.Seen.IsZero() {
			continue
		}
		l, ok := r.last[it.ID]
		if ok && !it.Seen.After(l.seen) {
			continue
		}
		l.seen = it.Seen
		if !ok || !sameNum(l.num, it.Num) || it.Seen.Sub(l.at) >= r.sampleEvery {
			var num *float64
			if it.Num != nil {
				v := *it.Num
				num = &v
			}
			l.at, l.num = it.Seen, num
			out = append(out, store.HistoryRow{Item: it.ID, At: it.Seen, Num: num})
		}
		r.last[it.ID] = l
	}
	return out
}

// Record writes the rows Rows picks, in one transaction.
func (r *Recorder) Record(items []state.Item) error {
	rows := r.Rows(items)
	if len(rows) == 0 {
		return nil
	}
	return r.w.AppendHistory(rows)
}

func sameNum(a, b *float64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// Prune deletes rows older than the retention.
func (r *Recorder) Prune() (int64, error) {
	n, err := r.w.PruneHistory(r.now().Add(-r.retention))
	if err != nil {
		r.log.Error("prune history", "err", err)
	} else if n > 0 {
		r.log.Info("history pruned", "rows", n)
	}
	if r.onPrune != nil {
		r.onPrune(n, err)
	}
	return n, err
}

// Run prunes at start and then every PruneEvery until ctx ends.
func (r *Recorder) Run(ctx context.Context) {
	for {
		r.Prune()
		select {
		case <-ctx.Done():
			return
		case <-r.after(r.pruneEvery):
		}
	}
}
