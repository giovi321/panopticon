package history

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// part is a source that covers a fixed set of items, or fails.
type part struct {
	covers map[string]float64
	err    error
}

func (p part) Name() string { return SourceHA }

func (p part) Fetch(ctx context.Context, items []ItemRef, from, to time.Time) (map[string]Series, map[string]string, error) {
	if p.err != nil {
		return nil, nil, p.err
	}
	out, why := map[string]Series{}, map[string]string{}
	for _, it := range items {
		if v, ok := p.covers[it.ID]; ok {
			out[it.ID] = Series{Ref: "e." + it.ID, Points: []Point{{At: t0, Num: f(v)}}}
		} else {
			why[it.ID] = "has no entity for this item"
		}
	}
	return out, why, nil
}

func TestGroupAsksPartsInOrder(t *testing.T) {
	var parts []Source
	g := &Group{SourceName: SourceHA, Parts: func() []Source { return parts }}
	fe := &Fetcher{Sources: []Source{g, &Own{R: fakeOwn{}, SampleEvery: time.Minute}}}
	if got := fe.Configured(); len(got) != 1 || got[0] != SourceOwn {
		t.Fatalf("an empty group is listed: %v", got)
	}
	parts = []Source{part{err: errors.New("down")}, part{covers: map[string]float64{"a/x": 1}}, part{covers: map[string]float64{"a/x": 2, "a/y": 3}}}
	if got := fe.Configured(); len(got) != 2 || got[0] != SourceHA {
		t.Fatalf("configured %v", got)
	}
	got, notes := fe.Fetch(context.Background(), refs("a/x", "a/y", "a/z"), t0.Add(-time.Hour), t0, "")
	if len(notes) != 0 {
		t.Fatalf("notes %v: one part down is not the group down", notes)
	}
	if *got[0].Points[0].Num != 1 || *got[1].Points[0].Num != 3 || got[0].Source != SourceHA {
		t.Fatalf("first covering part wins: %+v %+v", got[0], got[1])
	}
	if got[2].Source != SourceNone || !strings.Contains(got[2].Note, "has no entity") {
		t.Fatalf("uncovered %+v", got[2])
	}
	parts = []Source{part{err: errors.New("down")}}
	_, notes = fe.Fetch(context.Background(), refs("a/x"), t0.Add(-time.Hour), t0, "")
	if len(notes) != 1 || !strings.Contains(notes[0], "down") {
		t.Fatalf("all parts down: %v", notes)
	}
}

// labelled is a part named by an instance id with a label of its own.
type labelled struct{ part }

func (labelled) Name() string  { return "ha-main" }
func (labelled) Label() string { return "Home (ha-main)" }

func TestLabels(t *testing.T) {
	f := &Fetcher{Sources: []Source{labelled{part{err: errors.New("refused")}}, &Group{SourceName: SourceO2, Parts: func() []Source { return nil }}}}
	if l := f.Labels(); l["ha-main"] != "Home (ha-main)" || l[SourceO2] != "OpenObserve" {
		t.Fatalf("labels %v", l)
	}
	if f.Label("ghost") != "ghost" || f.Label(SourceOwn) != "own history" {
		t.Errorf("fallback labels")
	}
	got, notes := f.Fetch(context.Background(), []ItemRef{{ID: "n/k"}}, t0, t0.Add(time.Hour), "")
	if len(notes) != 1 || !strings.HasPrefix(notes[0], "Home (ha-main) could not be read") || !strings.Contains(got[0].Note, "Home (ha-main)") {
		t.Errorf("notes %v series %+v", notes, got[0])
	}
	_, _ = f.Fetch(context.Background(), nil, t0, t0, "")
	only, _ := f.Fetch(context.Background(), []ItemRef{{ID: "n/k"}}, t0, t0.Add(time.Hour), SourceO2)
	if only[0].Note != "OpenObserve is not configured" {
		t.Errorf("only note %q", only[0].Note)
	}
}
