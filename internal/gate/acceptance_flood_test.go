package gate_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

// A fail-open storm: 30 issues of one rule on 30 nodes raise inside one
// clock hour while both gate targets fail, with the flood guard at its
// default (10 pages per paging channel per hour). Telegram gets exactly 10
// pages, one trip notice when the 11th would have gone, and one summary at
// the hour's end naming the other 20. MQTT and the vault get all 30.
func TestAcceptanceFailOpenStormFlood(t *testing.T) {
	// 10:00 UTC is 11:00 in the zone: the clock hour ends at 11:00 UTC.
	start := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	hourEnd := start.Add(time.Hour)
	r := newReplay(t, start)
	run, api := r.failTargets()
	limit := *r.cfg.Gate.Flood.MaxPerHour
	if limit != 10 {
		t.Fatalf("flood guard default %d, want 10", limit)
	}
	if _, err := r.eng.CreateRule(engine.Rule{Name: "CPU temperature high", Type: engine.TypeThreshold,
		Selector: engine.Selector{Node: "*", Key: "cpu_temp_1", Kinds: []string{"host"}},
		Raise:    "[VALUE] > 90", RaiseFor: "0s", Clear: "[VALUE] < 80", ClearFor: "0s",
		Severity: engine.SevWarning, Track: engine.TrackAlways, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	const n = 30
	node := func(i int) string { return fmt.Sprintf("node-%02d", i) }
	raisedAt := map[int]time.Time{}
	for i := 1; i <= n; i++ {
		r.runTo(start.Add(time.Duration(i) * time.Minute))
		r.observe(node(i), "cpu_temp_1", "CPU temperature", "C", "95", nil)
		r.work()
		raisedAt[i] = r.now
	}
	r.settle()
	if run.calls == 0 || api.calls == 0 {
		t.Fatalf("targets were not asked: runner %d, API %d", run.calls, api.calls)
	}

	paged := map[string]bool{}
	for _, d := range r.tg.all() {
		if d.Kind == engine.EvRaised {
			paged[d.Issue.Node] = true
		}
	}
	if got := r.tg.count(engine.EvRaised); got != limit {
		t.Fatalf("tg got %d raised pages, want %d", got, limit)
	}
	for i := 1; i <= limit; i++ {
		if !paged[node(i)] {
			t.Errorf("%s was not paged", node(i))
		}
	}
	// The trip notice goes when the 11th page would have gone: after its
	// raise and before the 12th raise.
	all := r.tg.all()
	trips := 0
	for i, d := range all {
		if d.Kind != channels.KindFloodTripped {
			continue
		}
		trips++
		at := r.tg.at[i]
		if at.Before(raisedAt[limit+1]) || !at.Before(raisedAt[limit+2]) {
			t.Errorf("trip notice at %s, want between %s and %s", at.Format(time.RFC3339), raisedAt[limit+1].Format(time.RFC3339),
				raisedAt[limit+2].Format(time.RFC3339))
		}
		if d.Issue.Title != "Flood guard: more than 10 pages this hour" || d.Event.Text != "The rest come as one summary at 12:00." {
			t.Errorf("trip notice %q: %q", d.Issue.Title, d.Event.Text)
		}
	}
	if trips != 1 {
		t.Errorf("tg got %d trip notices, want one", trips)
	}

	// One tick before the hour's end no summary; at it one.
	r.runTo(hourEnd.Add(-tick))
	if c := r.tg.count(channels.KindFloodSummary); c != 0 {
		t.Fatalf("a summary %s before the hour end", r.now.Format(time.RFC3339))
	}
	r.runTo(hourEnd)
	var sums []channels.Delivery
	for _, d := range r.tg.all() {
		if d.Kind == channels.KindFloodSummary {
			sums = append(sums, d)
		}
	}
	if len(sums) != 1 {
		t.Fatalf("tg got %d summaries at the hour end, want one", len(sums))
	}
	if want := fmt.Sprintf("%d alerts held by the flood guard", n-limit); sums[0].Issue.Title != want {
		t.Errorf("summary title %q, want %q", sums[0].Issue.Title, want)
	}
	lines := strings.Split(sums[0].Event.Text, "\n")
	if len(lines) != n-limit {
		t.Fatalf("summary has %d lines, want %d: %q", len(lines), n-limit, sums[0].Event.Text)
	}
	for k, l := range lines {
		if want := "WARNING " + node(limit+1+k) + " "; !strings.HasPrefix(l, want) || !strings.HasSuffix(l, "(open)") {
			t.Errorf("summary line %d %q, want %q...(open)", k, l, want)
		}
	}
	r.runTo(hourEnd.Add(time.Hour))
	if got := r.tg.count(engine.EvRaised); got != limit {
		t.Errorf("tg got %d raised pages after the summary, want %d", got, limit)
	}
	if got := r.mq.count(engine.EvRaised); got != n {
		t.Errorf("mq got %d raises, want all %d", got, n)
	}
	if got := r.vault.count(channels.KindTracked); got != n {
		t.Errorf("the vault got %d notes, want all %d", got, n)
	}
}

// The same storm, then all 30 issues recover inside the same clock hour: the
// 10 issues that paged send their recovery at once, the 20 the guard held are
// in the hour's summary as resolved, and the recoveries trip nothing more.
func TestAcceptanceFloodWaveOfRecoveries(t *testing.T) {
	start := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	hourEnd := start.Add(time.Hour)
	r := newReplay(t, start)
	r.failTargets()
	limit := *r.cfg.Gate.Flood.MaxPerHour
	if _, err := r.eng.CreateRule(engine.Rule{Name: "CPU temperature high", Type: engine.TypeThreshold,
		Selector: engine.Selector{Node: "*", Key: "cpu_temp_1", Kinds: []string{"host"}},
		Raise:    "[VALUE] > 90", RaiseFor: "0s", Clear: "[VALUE] < 80", ClearFor: "0s",
		Severity: engine.SevWarning, Track: engine.TrackAlways, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	const n = 30
	node := func(i int) string { return fmt.Sprintf("node-%02d", i) }
	for i := 1; i <= n; i++ {
		r.runTo(start.Add(time.Duration(i) * time.Minute))
		r.observe(node(i), "cpu_temp_1", "CPU temperature", "C", "95", nil)
		r.work()
	}
	r.settle()
	if got := r.tg.count(engine.EvRaised); got != limit {
		t.Fatalf("tg got %d raised pages, want %d", got, limit)
	}
	for i := 1; i <= n; i++ {
		r.runTo(start.Add(30*time.Minute + time.Duration(i)*50*time.Second))
		r.observe(node(i), "cpu_temp_1", "CPU temperature", "C", "70", nil)
		r.work()
	}
	r.settle()
	if !r.now.Before(hourEnd) {
		t.Fatalf("recoveries ran past the hour: %s", r.now.Format(time.RFC3339))
	}
	recovered := map[string]bool{}
	for _, d := range r.tg.all() {
		if d.Kind == engine.EvRecovered {
			recovered[d.Issue.Node] = true
		}
	}
	if got := r.tg.count(engine.EvRecovered); got != limit || len(recovered) != limit {
		t.Fatalf("tg got %d recovery pages, want %d", got, limit)
	}
	for i := 1; i <= limit; i++ {
		if !recovered[node(i)] {
			t.Errorf("%s paged and recovered without a recovery page", node(i))
		}
	}
	if got := r.tg.count(channels.KindFloodTripped); got != 1 {
		t.Errorf("tg got %d trip notices, want one", got)
	}
	r.runTo(hourEnd)
	var sums []channels.Delivery
	for _, d := range r.tg.all() {
		if d.Kind == channels.KindFloodSummary {
			sums = append(sums, d)
		}
	}
	if len(sums) != 1 {
		t.Fatalf("tg got %d summaries, want one", len(sums))
	}
	lines := strings.Split(sums[0].Event.Text, "\n")
	if len(lines) != n-limit {
		t.Fatalf("summary has %d lines, want %d: %q", len(lines), n-limit, sums[0].Event.Text)
	}
	for k, l := range lines {
		if want := "WARNING " + node(limit+1+k) + " "; !strings.HasPrefix(l, want) || !strings.HasSuffix(l, "(resolved)") {
			t.Errorf("summary line %d %q, want %q...(resolved)", k, l, want)
		}
	}
	r.runTo(hourEnd.Add(time.Hour))
	if got := r.tg.count(engine.EvRecovered); got != limit {
		t.Errorf("tg got %d recovery pages after the summary, want %d", got, limit)
	}
}
