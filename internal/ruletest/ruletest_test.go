package ruletest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/history"
	"github.com/giovi321/panopticon/internal/state"
)

var (
	to   = time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	from = to.Add(-7 * 24 * time.Hour)
)

type fakeFetch map[string]history.Series

func (f fakeFetch) Configured() []string { return []string{history.SourceHA, history.SourceOwn} }

func (f fakeFetch) Fetch(_ context.Context, items []history.ItemRef, _, _ time.Time, only string) ([]history.Series, []string) {
	out := make([]history.Series, len(items))
	for i, ref := range items {
		id := ref.ID
		s, ok := f[id]
		if !ok {
			s = history.Series{Source: history.SourceNone, Note: "nothing"}
		}
		s.Item = id
		out[i] = s
	}
	return out, nil
}

func p(at time.Time, v float64) history.Point { return history.Point{At: at, Num: &v} }

func liveState(keys ...string) *state.State {
	st := state.New(func() time.Time { return to }, 5*time.Minute)
	st.Load([]state.Node{{ID: "orion", Name: "ORION", Kind: "host"}, {ID: "quail", Name: "QUAIL", Kind: "host"}}, nil)
	for _, k := range keys {
		node, key := "orion", k
		if len(k) > 3 && k[:3] == "03:" {
			node, key = "quail", k[3:]
		}
		v := 42.0
		st.Load(nil, []state.Item{{ID: state.ItemID(node, key), Node: node, Key: key, Name: key, Unit: "%",
			Kind: state.KindNumber, Source: "server-status", Value: "42", Num: &v, Seen: to}})
	}
	return st
}

var disk = engine.Rule{Name: "Disk usage", Type: engine.TypeThreshold, Selector: engine.Selector{Node: "*", Key: "fs_usage/*"},
	Raise: "[VALUE] > 90", RaiseFor: "5m", Clear: "[VALUE] < 85", ClearFor: "5m", Worse: "[VALUE] > 95", WorseFor: "10m",
	Severity: engine.SevWarning}

func TestOpensAndClosesWithHysteresis(t *testing.T) {
	t1 := from.Add(time.Hour)
	ff := fakeFetch{"orion/fs_usage/root": {Source: history.SourceHA, Ref: "sensor.fs", Points: []history.Point{
		p(from.Add(-time.Hour), 80),
		p(t1, 93),
		p(t1.Add(30*time.Minute), 97), // worse for 10m from here
		p(t1.Add(time.Hour), 87),      // inside the band: stays open
		p(t1.Add(3*time.Hour), 80),    // clears 5m later
		p(t1.Add(4*time.Hour), 91),    // only 3 minutes: no second raise
		p(t1.Add(4*time.Hour+3*time.Minute), 70),
	}}}
	tr := &Tester{State: liveState("fs_usage/root", "memory_used"), Fetch: ff, StaleAfter: 5 * time.Minute}
	res, err := tr.Run(context.Background(), disk, from, to, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Matched != 1 || len(res.Items) != 1 || res.Sources[history.SourceHA] != 1 {
		t.Fatalf("items %+v sources %v", res.Items, res.Sources)
	}
	if len(res.Issues) != 1 {
		t.Fatalf("issues %+v", res.Issues)
	}
	pr := res.Issues[0]
	if !pr.Opened.Equal(t1.Add(5 * time.Minute)) {
		t.Fatalf("opened %s, want %s", pr.Opened, t1.Add(5*time.Minute))
	}
	if *pr.OpenedValue != 93 {
		t.Fatalf("opened value %v", *pr.OpenedValue)
	}
	if want := t1.Add(40 * time.Minute); !pr.Worse.Equal(want) || *pr.WorseValue != 97 {
		t.Fatalf("worse %s %v, want %s 97", pr.Worse, pr.WorseValue, want)
	}
	if want := t1.Add(3*time.Hour + 5*time.Minute); !pr.Closed.Equal(want) || *pr.ClosedValue != 80 {
		t.Fatalf("closed %s %v, want %s 80", pr.Closed, pr.ClosedValue, want)
	}
	if pr.Severity != engine.SevCritical {
		t.Fatalf("severity %s after worse", pr.Severity)
	}
	it := res.Items[0]
	if !it.From.Equal(from) || !it.To.Equal(to) || it.Samples != 6 || len(it.Buckets) != buckets {
		t.Fatalf("item span %s..%s samples %d buckets %d", it.From, it.To, it.Samples, len(it.Buckets))
	}
}

func TestOwnHistoryStalenessStopsARaise(t *testing.T) {
	// One own-history row at 95, then silence: the item counts as reporting
	// for the sample interval, then goes stale after stale_after, before
	// the 15 minutes the rule needs.
	r := disk
	r.RaiseFor, r.Worse, r.WorseFor = "15m", "", ""
	at := from.Add(time.Hour)
	own := fakeFetch{"orion/fs_usage/root": {Source: history.SourceOwn, Hold: 5 * time.Minute, Points: []history.Point{p(at, 95)}}}
	res, err := (&Tester{State: liveState("fs_usage/root"), Fetch: own, StaleAfter: 5 * time.Minute}).Run(context.Background(), r, from, to, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Issues) != 0 {
		t.Fatalf("a stale item raised: %+v", res.Issues)
	}
	if !res.Items[0].To.Equal(at.Add(5 * time.Minute)) {
		t.Fatalf("covered to %s", res.Items[0].To)
	}

	// The same value from Home Assistant holds until it changes, so it
	// raises after the 15 minutes.
	ha := fakeFetch{"orion/fs_usage/root": {Source: history.SourceHA, Points: []history.Point{p(at, 95)}}}
	res, err = (&Tester{State: liveState("fs_usage/root"), Fetch: ha, StaleAfter: 5 * time.Minute}).Run(context.Background(), r, from, to, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Issues) != 1 || !res.Issues[0].Opened.Equal(at.Add(15*time.Minute)) || !res.Issues[0].Closed.IsZero() {
		t.Fatalf("issues %+v", res.Issues)
	}
}

func TestOwnHistoryKeepsAReportingItemFresh(t *testing.T) {
	// An unchanged value sampled every 5 minutes stays fresh between rows.
	r := disk
	r.RaiseFor, r.Worse, r.WorseFor = "30m", "", ""
	start := from.Add(time.Hour)
	var pts []history.Point
	for m := 0; m <= 60; m += 5 {
		pts = append(pts, p(start.Add(time.Duration(m)*time.Minute), 92))
	}
	pts = append(pts, p(start.Add(65*time.Minute), 60))
	own := fakeFetch{"orion/fs_usage/root": {Source: history.SourceOwn, Hold: 5 * time.Minute, Points: pts}}
	res, err := (&Tester{State: liveState("fs_usage/root"), Fetch: own, StaleAfter: 5 * time.Minute}).Run(context.Background(), r, from, to, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Issues) != 1 || !res.Issues[0].Opened.Equal(start.Add(30*time.Minute)) ||
		!res.Issues[0].Closed.Equal(start.Add(70*time.Minute)) {
		t.Fatalf("issues %+v", res.Issues)
	}
}

func TestSeveralItemsAndNoHistory(t *testing.T) {
	ff := fakeFetch{"quail/fs_usage/root": {Source: history.SourceOwn, Hold: time.Hour, Points: []history.Point{p(from, 50)}}}
	res, err := (&Tester{State: liveState("fs_usage/root", "03:fs_usage/root"), Fetch: ff}).Run(context.Background(), disk, from, to, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Matched != 2 || res.Sources[history.SourceOwn] != 1 || res.Sources[history.SourceNone] != 1 {
		t.Fatalf("sources %v", res.Sources)
	}
	if res.Items[0].Note == "" || !res.Items[0].From.IsZero() {
		t.Fatalf("item without history: %+v", res.Items[0])
	}
}

func TestLimitsAndUnsupported(t *testing.T) {
	tr := &Tester{State: liveState("fs_usage/root", "fs_usage/home", "fs_usage/var"), Fetch: fakeFetch{}, MaxItems: 2}
	res, err := tr.Run(context.Background(), disk, from, to, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Matched != 3 || len(res.Items) != 2 || len(res.Notes) != 1 {
		t.Fatalf("matched %d items %d notes %v", res.Matched, len(res.Items), res.Notes)
	}
	_, err = tr.Run(context.Background(), engine.Rule{Name: "Host unreachable", Type: engine.TypeAvailability}, from, to, "")
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("availability rule: %v", err)
	}
	_, err = tr.Run(context.Background(), engine.Rule{Name: "x", Selector: engine.Selector{Key: "a"}, Raise: "nonsense", Clear: "[VALUE] < 1"}, from, to, "")
	if !errors.Is(err, engine.ErrInvalid) {
		t.Fatalf("invalid rule: %v", err)
	}
	_, err = tr.Run(context.Background(), disk, from, to, "openobserve")
	if !errors.Is(err, engine.ErrInvalid) {
		t.Fatalf("unconfigured source: %v", err)
	}
}

func TestSelectorKindsAndTagsLimitTheReplay(t *testing.T) {
	st := liveState("fs_usage/root", "03:fs_usage/root")
	st.Load([]state.Node{
		{ID: "orion", Name: "ORION", Kind: "host", Tags: []string{"prod"}},
		{ID: "quail", Name: "QUAIL", Kind: "vm", Tags: []string{"prod", "db"}},
	}, nil)
	run := func(sel engine.Selector) int {
		t.Helper()
		r := disk
		r.Selector = sel
		res, err := (&Tester{State: st, Fetch: fakeFetch{}, StaleAfter: 5 * time.Minute}).Run(context.Background(), r, from, to, "")
		if err != nil {
			t.Fatal(err)
		}
		return res.Matched
	}
	base := engine.Selector{Node: "*", Key: "fs_usage/*"}
	if n := run(base); n != 2 {
		t.Fatalf("no kinds: %d", n)
	}
	if n := run(engine.Selector{Node: "*", Key: base.Key, Kinds: []string{"vm"}}); n != 1 {
		t.Fatalf("vm only: %d", n)
	}
	if n := run(engine.Selector{Node: "*", Key: base.Key, Kinds: []string{"host", "vm"}}); n != 2 {
		t.Fatalf("host and vm: %d", n)
	}
	if n := run(engine.Selector{Node: "*", Key: base.Key, Kinds: []string{"host", "vm"}, Tags: []string{"prod", "db"}}); n != 1 {
		t.Fatalf("all tags: %d", n)
	}
}
