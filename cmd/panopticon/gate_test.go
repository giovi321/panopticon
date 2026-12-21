package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/store"
)

// countRunner answers notify for every event it is asked about.
type countRunner struct {
	mu    sync.Mutex
	reqs  []ai.Request
	calls atomic.Int32
}

func (c *countRunner) Run(_ context.Context, _ string, req ai.Request) (ai.Answer, string, error) {
	c.mu.Lock()
	c.reqs = append(c.reqs, req)
	c.mu.Unlock()
	c.calls.Add(1)
	var items []map[string]any
	for _, id := range req.Fields["events"].([]int64) {
		items = append(items, map[string]any{"event": id, "decision": "notify", "reason": "test"})
	}
	b, _ := json.Marshal(items)
	return ai.Answer{Status: ai.StatusOK, Text: string(b)}, "runner", nil
}

func (c *countRunner) model() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reqs[len(c.reqs)-1].Model
}

// TestStartGateFollowsSettings switches the gate on and changes the model in
// the live settings while the worker runs: the next step reads them, with no
// restart; the outbox's own gate switch follows the same save. A row waiting while the gate is off is sent at once. Dispatch writing a gated row and poking the worker is tested in
// internal/channels (TestGatedDispatchPokesAndWorkerDecides).
func TestStartGateFollowsSettings(t *testing.T) {
	live, _ := liveFrom(t, "")
	db, err := store.Open(filepath.Join(t.TempDir(), "g.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	var clock atomic.Int64
	clock.Store(t0.UnixNano())
	now := func() time.Time { return time.Unix(0, clock.Load()).UTC() }

	p, err := db.InsertIssue(engine.Issue{Fingerprint: "fp", Node: "node-a", Root: "node-a", Title: "t", State: engine.StateOpen, Severity: "warning", Opened: t0},
		engine.Event{At: t0, Kind: engine.EvRaised, Who: "core", Text: "r"})
	if err != nil {
		t.Fatal(err)
	}
	evs, err := db.EventsOf(p.ID, 1<<62)
	if err != nil || len(evs) == 0 {
		t.Fatal(evs, err)
	}
	ev := evs[len(evs)-1].ID
	until := t0.Add(live.Get().Config.Gate.Timeout.Duration)
	if err := db.CommitDispatch(ev, []channels.NewDelivery{{IssueID: p.ID, EventID: ev, Channel: "tg", Kind: engine.EvRaised,
		Status: channels.StatusGated, GateUntil: until}}, nil, nil, nil, t0); err != nil {
		t.Fatal(err)
	}

	runner := &countRunner{}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ob, err := channels.New(db, nil, "", channels.Backoff{Base: time.Second, Max: time.Minute, MaxAttempts: 3}, now, quietLog)
	if err != nil {
		t.Fatal(err)
	}
	followGate(ctx, live, ob)
	svc := startGate(ctx, live, db, runner, nil, ob, nil, nil, now, quietLog)

	// The gate is off: the waiting row is sent at once, nothing is asked.
	clock.Store(t0.Add(time.Minute).UnixNano())
	svc.Poke()
	guard(t, "the row to be released while the gate is off", func() bool {
		svc.Step(ctx)
		rows, err := db.Deliveries(p.ID)
		return err == nil && len(rows) == 1 && rows[0].Status == channels.StatusPending
	})
	if runner.calls.Load() != 0 {
		t.Fatalf("the gate asked the AI while gate.enabled is off")
	}

	// The gate on first (the worker also runs on its own ticks, and with the
	// gate off it would release a new row), then a new gated row: the worker
	// asks, with the model from the live settings.
	save(t, live, "ai-tasks", map[string]string{"gate.enabled": "true", "ai.tasks.notify-gate.model": `"haiku"`})
	// The same save reaches the outbox (what Dispatch gates on) and the worker.
	guard(t, "the outbox to see gate.enabled", func() bool { return ob.Gate().Enabled })
	if err := db.AddEvent(p.ID, engine.Event{At: now(), Kind: engine.EvWorse, Who: "core", Text: "w"}); err != nil {
		t.Fatal(err)
	}
	evs, _ = db.EventsOf(p.ID, 1<<62)
	ev2 := evs[len(evs)-1].ID
	if err := db.CommitDispatch(ev2, []channels.NewDelivery{{IssueID: p.ID, EventID: ev2, Channel: "tg", Kind: engine.EvWorse,
		Status: channels.StatusGated, GateUntil: now().Add(live.Get().Config.Gate.Timeout.Duration)}}, nil, nil, nil, now()); err != nil {
		t.Fatal(err)
	}
	clock.Store(now().Add(time.Minute).UnixNano())
	svc.Poke()
	// Step is safe beside the running worker; stepping here makes the test
	// independent of the worker's poll.
	guard(t, "a request after gate.enabled turned on", func() bool { svc.Step(ctx); return runner.calls.Load() >= 1 })
	if m := runner.model(); m != "haiku" {
		t.Errorf("request model %q, want haiku from the live settings", m)
	}
	guard(t, "the second row to be notified", func() bool {
		rows, err := db.Deliveries(p.ID)
		return err == nil && len(rows) == 2 && rows[1].Status == channels.StatusPending
	})
}

// guard polls cond until it holds. The bound is only a hang guard: the test
// passes as soon as the condition does, however loaded the machine is.
func guard(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("hang guard: %s never happened", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// lateRunner answers hold_ok for every decision of a late review.
type lateRunner struct {
	late atomic.Int32
}

func (l *lateRunner) Run(_ context.Context, _ string, req ai.Request) (ai.Answer, string, error) {
	if req.Fields["mode"] == "late_review" {
		l.late.Add(1)
	}
	var items []map[string]any
	for _, id := range req.Fields["events"].([]int64) {
		items = append(items, map[string]any{"event": id, "decision": "hold_ok", "reason": "test"})
	}
	b, _ := json.Marshal(items)
	return ai.Answer{Status: ai.StatusOK, Text: string(b)}, "runner", nil
}

// TestStartGateRunsBackstops: the backstops start with the worker and run
// their first tick at once; with no late review on record the daily one is
// due, and it asks about the open hold.
func TestStartGateRunsBackstops(t *testing.T) {
	live, _ := liveFrom(t, "")
	db, err := store.Open(filepath.Join(t.TempDir(), "g.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	now := func() time.Time { return t0 }
	p, err := db.InsertIssue(engine.Issue{Fingerprint: "fp", Node: "node-a", Root: "node-a", Title: "t", State: engine.StateOpen, Severity: "warning", Opened: t0},
		engine.Event{At: t0, Kind: engine.EvRaised, Who: "core", Text: "r"})
	if err != nil {
		t.Fatal(err)
	}
	evs, err := db.EventsOf(p.ID, 1<<62)
	if err != nil || len(evs) == 0 {
		t.Fatal(evs, err)
	}
	ev := evs[len(evs)-1].ID
	if err := db.CommitDispatch(ev, []channels.NewDelivery{{IssueID: p.ID, EventID: ev, Channel: "tg", Kind: engine.EvRaised,
		Status: channels.StatusGated, GateUntil: t0.Add(time.Minute)}}, nil, nil, nil, t0); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Deliveries(p.ID)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	if _, err := db.DecideGated([]int64{rows[0].ID}, channels.NewGateDecision{EventID: ev, IssueID: p.ID, Channels: []string{"tg"},
		Decision: channels.GateHold, Reason: "noise", Source: channels.GateSourceAI}, channels.StatusHeld, t0); err != nil {
		t.Fatal(err)
	}
	runner := &lateRunner{}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	startGate(ctx, live, db, runner, nil, nil, nil, nil, now, quietLog)
	guard(t, "a late review request", func() bool { return runner.late.Load() >= 1 })
	guard(t, "the late review's verdict", func() bool {
		fs, err := db.GateFeedbackOf(func() int64 { d, _, _, _ := db.IssueGateState(p.ID); return d.ID }())
		return err == nil && len(fs) == 1 && fs[0].Verdict == channels.VerdictOKHold
	})
}
