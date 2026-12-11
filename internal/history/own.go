package history

import (
	"context"
	"time"

	"github.com/giovi321/panopticon/internal/store"
)

// Reader is what the own source needs from the store.
type Reader interface {
	History(item string, from, to time.Time) ([]store.HistoryPoint, error)
}

// Own is Panopticon's own rolling history as a source. It covers every item
// it has rows for.
type Own struct {
	R           Reader
	SampleEvery time.Duration
}

func (o *Own) Name() string { return SourceOwn }

func (o *Own) Fetch(ctx context.Context, items []ItemRef, from, to time.Time) (map[string]Series, map[string]string, error) {
	out := map[string]Series{}
	reasons := map[string]string{}
	for _, it := range items {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		pts, err := o.R.History(it.ID, from, to)
		if err != nil {
			return nil, nil, err
		}
		if len(pts) == 0 {
			reasons[it.ID] = "has nothing for this item yet"
			continue
		}
		s := Series{Hold: o.SampleEvery, Points: make([]Point, len(pts))}
		for j, p := range pts {
			s.Points[j] = Point{At: p.At, Num: p.Num}
		}
		out[it.ID] = s
	}
	return out, reasons, nil
}
