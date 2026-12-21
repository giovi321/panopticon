package gate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/store"
)

// call is one request the fake router saw.
type call struct {
	at  time.Time
	req ai.Request
	ctx context.Context
}

func (c call) ids() []int64 { return c.req.Fields["events"].([]int64) }

// fakeRun is a Runner that records its calls and answers with fn.
type fakeRun struct {
	mu    sync.Mutex
	calls []call
	now   func() time.Time
	fn    func(n int, c call) (ai.Answer, string, error)
}

func (f *fakeRun) Run(ctx context.Context, task string, req ai.Request) (ai.Answer, string, error) {
	f.mu.Lock()
	c := call{at: f.now(), req: req, ctx: ctx}
	f.calls = append(f.calls, c)
	n := len(f.calls)
	f.mu.Unlock()
	return f.fn(n, c)
}

func (f *fakeRun) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.calls) }

// say builds an answer text: id -> decision, with the reason "because <id>".
func say(m map[int64]string) ai.Answer {
	var items []map[string]any
	for id, d := range m {
		items = append(items, map[string]any{"event": id, "decision": d, "reason": fmt.Sprintf("because %d", id), "confidence": "high"})
	}
	b, _ := json.Marshal(items)
	cost := 0.04
	return ai.Answer{Status: ai.StatusOK, Text: string(b), Model: "test-model", CostUSD: &cost}
}

type rig struct {
	t     *testing.T
	st    *store.Store
	now   time.Time
	run   *fakeRun
	svc   *Service
	cfg   Config
	notes []string
	// pending sequence for event ids is the store's
}

func newRig(t *testing.T) *rig {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "g.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	g := &rig{t: t, st: st, now: t0, cfg: testConfig()}
	g.run = &fakeRun{now: func() time.Time { return g.now }, fn: func(n int, c call) (ai.Answer, string, error) {
		m := map[int64]string{}
		for _, id := range c.ids() {
			m[id] = "notify"
		}
		return say(m), "runner", nil
	}}
	g.svc = &Service{Store: st, Router: g.run, Config: func() Config { return g.cfg }, Now: func() time.Time { return g.now },
		Notes: func(issue int64, text string) error {
			g.notes = append(g.notes, fmt.Sprintf("%d:%s", issue, text))
			return nil
		}}
	return g
}

func (g *rig) advance(d time.Duration) { g.now = g.now.Add(d) }

func (g *rig) rule(typ string) int64 {
	g.t.Helper()
	r, err := g.st.InsertRule(engine.Rule{Name: "rule " + typ, Type: typ, Raise: "value < 0", Severity: "warning", Enabled: true})
	if err != nil {
		g.t.Fatal(err)
	}
	return r.ID
}

var fpSeq int

// issue stores an open issue with its raised event and returns both ids.
func (g *rig) issue(rule int64) (int64, int64) {
	g.t.Helper()
	fpSeq++
	p, err := g.st.InsertIssue(engine.Issue{Fingerprint: fmt.Sprintf("fp-%d", fpSeq), Node: "node-a", Root: "node-a", Title: "disk-0001 review failed",
		State: engine.StateOpen, Severity: "warning", RuleID: rule, Opened: g.now},
		engine.Event{At: g.now, Kind: engine.EvRaised, Who: "core", Text: "review failed"})
	if err != nil {
		g.t.Fatal(err)
	}
	return p.ID, g.lastEvent(p.ID)
}

func (g *rig) lastEvent(issue int64) int64 {
	evs, err := g.st.EventsOf(issue, 1<<62)
	if err != nil || len(evs) == 0 {
		g.t.Fatalf("events %v %v", evs, err)
	}
	return evs[len(evs)-1].ID
}

// event adds an event of kind to the issue and returns its id.
func (g *rig) event(issue int64, kind string) int64 {
	g.t.Helper()
	if err := g.st.AddEvent(issue, engine.Event{At: g.now, Kind: kind, Who: "core", Text: kind + " text"}); err != nil {
		g.t.Fatal(err)
	}
	return g.lastEvent(issue)
}

// gate writes gated rows for the event on the channels, due at the config's
// timeout (the availability one for an availability rule).
func (g *rig) gate(issue, ev int64, kind string, avail bool, chans ...string) map[string]int64 {
	g.t.Helper()
	to := g.cfg.Timeout
	if avail {
		to = g.cfg.AvailTimeout
	}
	var ds []channels.NewDelivery
	for _, c := range chans {
		ds = append(ds, channels.NewDelivery{IssueID: issue, EventID: ev, Channel: c, Kind: kind, Status: channels.StatusGated, GateUntil: g.now.Add(to)})
	}
	if err := g.st.CommitDispatch(ev, ds, nil, nil, nil, g.now); err != nil {
		g.t.Fatal(err)
	}
	rows, err := g.st.Deliveries(issue)
	if err != nil {
		g.t.Fatal(err)
	}
	out := map[string]int64{}
	for _, r := range rows {
		if r.EventID == ev {
			out[r.Channel] = r.ID
		}
	}
	return out
}

func (g *rig) statusOf(issue, ev int64, ch string) string {
	g.t.Helper()
	rows, err := g.st.Deliveries(issue)
	if err != nil {
		g.t.Fatal(err)
	}
	for _, r := range rows {
		if r.EventID == ev && r.Channel == ch {
			return r.Status
		}
	}
	g.t.Fatalf("no delivery of event %d on %s", ev, ch)
	return ""
}

func (g *rig) decisions(issue int64) []channels.GateDecision {
	g.t.Helper()
	ds, err := g.st.GateDecisions(channels.GateFilter{IssueID: issue})
	if err != nil {
		g.t.Fatal(err)
	}
	return ds
}

func (g *rig) decisionOf(ev int64) channels.GateDecision {
	g.t.Helper()
	ds, err := g.st.GateDecisions(channels.GateFilter{})
	if err != nil {
		g.t.Fatal(err)
	}
	for _, d := range ds {
		if d.EventID == ev {
			return d
		}
	}
	g.t.Fatalf("no decision for event %d", ev)
	return channels.GateDecision{}
}

func TestBatchWaitsForWindow(t *testing.T) {
	g := newRig(t)
	rule := g.rule(engine.TypeThreshold)
	i1, e1 := g.issue(rule)
	i2, e2 := g.issue(rule)
	g.gate(i1, e1, engine.EvRaised, false, "tg")
	g.advance(10 * time.Second)
	g.gate(i2, e2, engine.EvRaised, false, "tg")

	g.advance(19 * time.Second) // t0+29s: the oldest has waited 29 s
	if g.svc.Step(context.Background()) || g.run.count() != 0 {
		t.Fatalf("a request was sent one tick before the window: %d calls", g.run.count())
	}
	g.advance(1 * time.Second) // t0+30s
	if !g.svc.Step(context.Background()) {
		t.Fatal("no step at the window")
	}
	if g.run.count() != 1 {
		t.Fatalf("%d requests, want 1", g.run.count())
	}
	if ids := g.run.calls[0].ids(); len(ids) != 2 || ids[0] != e1 || ids[1] != e2 {
		t.Errorf("request ids %v, want %d and %d", ids, e1, e2)
	}
	if got := g.run.calls[0].req.Deadline; got != 90*time.Second {
		t.Errorf("runner deadline %s, want 90s", got)
	}
	if st := g.statusOf(i1, e1, "tg"); st != channels.StatusPending {
		t.Errorf("event 1 is %s, want pending", st)
	}
}

func TestAvailabilityGoesAtOnce(t *testing.T) {
	g := newRig(t)
	av := g.rule(engine.TypeAvailability)
	th := g.rule(engine.TypeThreshold)
	i1, e1 := g.issue(av)
	i2, e2 := g.issue(th)
	g.gate(i1, e1, engine.EvRaised, true, "tg")
	g.gate(i2, e2, engine.EvRaised, false, "tg")
	if !g.svc.Step(context.Background()) {
		t.Fatal("availability event waited")
	}
	if g.run.count() != 1 {
		t.Fatalf("%d requests", g.run.count())
	}
	c := g.run.calls[0]
	if ids := c.ids(); len(ids) != 1 || ids[0] != e1 {
		t.Errorf("the availability request carries %v, want only %d", ids, e1)
	}
	if c.req.Deadline >= 60*time.Second || c.req.Deadline < MinRunner {
		t.Errorf("availability deadline %s, want under 60s and at least %s", c.req.Deadline, MinRunner)
	}
	if dl, ok := c.ctx.Deadline(); !ok || time.Until(dl) > 55*time.Second {
		t.Errorf("request context ends %v away, want within 55s", time.Until(dl))
	}
	if st := g.statusOf(i2, e2, "tg"); st != channels.StatusGated {
		t.Errorf("the threshold event is %s, want gated until its window", st)
	}
}

// failTarget and okTarget stand in for the runner and the API target.
type target struct {
	id  string
	ans ai.Answer
	err error
}

func (f *target) ID() string          { return f.id }
func (f *target) Type() string        { return ai.TypeAnthropic }
func (f *target) AnswersInCall() bool { return true }
func (f *target) Run(context.Context, ai.Request) (ai.Answer, error) {
	return f.ans, f.err
}

func TestRunnerFailsThenAPIAnswers(t *testing.T) {
	g := newRig(t)
	rule := g.rule(engine.TypeThreshold)
	i1, e1 := g.issue(rule)
	g.gate(i1, e1, engine.EvRaised, false, "tg")

	router := ai.NewRouter(nil)
	runner := &target{id: "runner", err: &ai.StatusError{Status: ai.StatusRefused}}
	api := &target{id: "api", ans: say(map[int64]string{e1: "hold"})}
	router.Set(ai.Routing{
		Targets: []ai.Entry{{Target: runner, Cfg: ai.TargetConfig{ID: "runner", Enabled: true}}, {Target: api, Cfg: ai.TargetConfig{ID: "api", Enabled: true}}},
		Tasks:   map[string][]string{ai.TaskNotifyGate: {"runner", "api"}},
	})
	g.svc.Router = router
	g.advance(30 * time.Second)
	if !g.svc.Step(context.Background()) {
		t.Fatal("no step")
	}
	d := g.decisionOf(e1)
	if d.Target != "api" || d.Decision != channels.GateHold || d.Source != channels.GateSourceAI || d.Model != "test-model" || d.CostUSD != 0.04 {
		t.Errorf("decision %+v", d)
	}
	if st := g.statusOf(i1, e1, "tg"); st != channels.StatusHeld {
		t.Errorf("row is %s, want held", st)
	}
}

func TestBothFailPagesAtTimeout(t *testing.T) {
	// Every target fails: the rows are notified at once, fail-open.
	g := newRig(t)
	rule := g.rule(engine.TypeThreshold)
	i1, e1 := g.issue(rule)
	g.gate(i1, e1, engine.EvRaised, false, "tg")
	router := ai.NewRouter(nil)
	a := &target{id: "a", err: errors.New("session refused")}
	b := &target{id: "b", err: errors.New("overloaded")}
	router.Set(ai.Routing{Targets: []ai.Entry{{Target: a, Cfg: ai.TargetConfig{ID: "a", Enabled: true}}, {Target: b, Cfg: ai.TargetConfig{ID: "b", Enabled: true}}},
		Tasks: map[string][]string{ai.TaskNotifyGate: {"a", "b"}}})
	g.svc.Router = router
	g.advance(30 * time.Second)
	g.svc.Step(context.Background())
	d := g.decisionOf(e1)
	if d.Decision != channels.GateNotify || d.Source != channels.GateSourceFailOpen || !strings.Contains(d.Reason, "overloaded") || d.RunID == "" {
		t.Errorf("decision %+v", d)
	}
	if st := g.statusOf(i1, e1, "tg"); st != channels.StatusPending {
		t.Errorf("row is %s, want pending", st)
	}
	if len(g.notes) != 0 {
		t.Errorf("a notify added thread events: %v", g.notes)
	}
}

func TestRouterHangsOutboxReleasesAtDeadline(t *testing.T) {
	g := newRig(t)
	rule := g.rule(engine.TypeThreshold)
	i1, e1 := g.issue(rule)
	g.gate(i1, e1, engine.EvRaised, false, "tg")
	until := g.now.Add(150 * time.Second)

	// The router hangs until the request's context ends; the clock of the
	// outbox and the service is shared, so the deadline passes meanwhile.
	g.run.fn = func(n int, c call) (ai.Answer, string, error) {
		g.now = until.Add(-time.Second)
		if released, err := g.st.ReleaseGatedPast(g.now); err != nil || len(released) != 0 {
			t.Errorf("released %v %v one second before the deadline", released, err)
		}
		g.now = until
		if released, err := g.st.ReleaseGatedPast(g.now); err != nil || len(released) != 1 {
			t.Errorf("released %v %v at the deadline", released, err)
		}
		return ai.Answer{}, "", context.DeadlineExceeded
	}
	g.advance(30 * time.Second)
	g.svc.Step(context.Background())

	if st := g.statusOf(i1, e1, "tg"); st != channels.StatusPending {
		t.Errorf("row is %s, want pending", st)
	}
	ds := g.decisions(i1)
	var applied []channels.GateDecision
	for _, d := range ds {
		if d.Applied {
			applied = append(applied, d)
		}
	}
	if len(applied) != 1 || applied[0].Source != channels.GateSourceFailOpen || !strings.Contains(applied[0].Reason, "did not decide within") {
		t.Errorf("applied decisions %+v, want the outbox's single fail-open", applied)
	}
	if len(g.notes) != 0 {
		t.Errorf("thread events %v", g.notes)
	}
}

func TestUnparseableAnswerFailsOpen(t *testing.T) {
	g := newRig(t)
	rule := g.rule(engine.TypeThreshold)
	i1, e1 := g.issue(rule)
	g.gate(i1, e1, engine.EvRaised, false, "tg")
	g.run.fn = func(int, call) (ai.Answer, string, error) {
		return ai.Answer{Status: ai.StatusOK, Text: "I would hold this one, it looks like noise."}, "runner", nil
	}
	g.advance(30 * time.Second)
	g.svc.Step(context.Background())
	d := g.decisionOf(e1)
	if d.Decision != channels.GateNotify || d.Source != channels.GateSourceFailOpen || !strings.Contains(d.Reason, "could not be read") || d.RunID == "" {
		t.Errorf("decision %+v", d)
	}
	if st := g.statusOf(i1, e1, "tg"); st != channels.StatusPending {
		t.Errorf("row is %s", st)
	}
}

func TestMissingEventInAnswerFailsOpenForThatEventOnly(t *testing.T) {
	g := newRig(t)
	rule := g.rule(engine.TypeThreshold)
	i1, e1 := g.issue(rule)
	i2, e2 := g.issue(rule)
	g.gate(i1, e1, engine.EvRaised, false, "tg")
	g.gate(i2, e2, engine.EvRaised, false, "tg")
	g.run.fn = func(int, call) (ai.Answer, string, error) { return say(map[int64]string{e1: "hold"}), "runner", nil }
	g.advance(30 * time.Second)
	g.svc.Step(context.Background())
	if st := g.statusOf(i1, e1, "tg"); st != channels.StatusHeld {
		t.Errorf("event 1 is %s, want held", st)
	}
	d2 := g.decisionOf(e2)
	if st := g.statusOf(i2, e2, "tg"); st != channels.StatusPending || d2.Source != channels.GateSourceFailOpen {
		t.Errorf("event 2 is %s with %+v, want pending fail-open", st, d2)
	}
	// One request: both decisions share its run id.
	if d1 := g.decisionOf(e1); d1.RunID == "" || d1.RunID != d2.RunID {
		t.Errorf("run ids %q and %q, want one shared id", d1.RunID, d2.RunID)
	}
	if n, err := g.st.GateRunsToday(UTCDay(g.now)); err != nil || n != 1 {
		t.Errorf("runs today %d %v, want 1", n, err)
	}
}

func TestMaxRunsPerDayFailsOpenWithCap(t *testing.T) {
	g := newRig(t)
	g.cfg.MaxRunsPerDay = 2
	rule := g.rule(engine.TypeThreshold)
	var last, lastIssue int64
	for i := 0; i < 3; i++ {
		iss, ev := g.issue(rule)
		g.gate(iss, ev, engine.EvRaised, false, "tg")
		g.advance(30 * time.Second)
		if !g.svc.Step(context.Background()) {
			t.Fatalf("step %d did nothing", i)
		}
		last, lastIssue = ev, iss
	}
	if g.run.count() != 2 {
		t.Errorf("%d requests, want 2: the third is over the budget", g.run.count())
	}
	d := g.decisionOf(last)
	if d.Source != channels.GateSourceCap || d.Decision != channels.GateNotify || d.RunID != "" {
		t.Errorf("decision %+v, want notify with source cap and no run id", d)
	}
	if st := g.statusOf(lastIssue, last, "tg"); st != channels.StatusPending {
		t.Errorf("row is %s", st)
	}
}

func TestLateDecisionAfterReleaseChangesNothing(t *testing.T) {
	g := newRig(t)
	rule := g.rule(engine.TypeThreshold)
	i1, e1 := g.issue(rule)
	g.gate(i1, e1, engine.EvRaised, false, "tg", "wh")
	g.run.fn = func(n int, c call) (ai.Answer, string, error) {
		// The answer arrives after the outbox released the rows.
		g.now = g.now.Add(121 * time.Second)
		if _, err := g.st.ReleaseGatedPast(g.now); err != nil {
			t.Error(err)
		}
		return say(map[int64]string{e1: "hold"}), "runner", nil
	}
	g.advance(30 * time.Second)
	g.svc.Step(context.Background())
	for _, ch := range []string{"tg", "wh"} {
		if st := g.statusOf(i1, e1, ch); st != channels.StatusPending {
			t.Errorf("%s is %s, want pending (released at the deadline)", ch, st)
		}
	}
	if len(g.notes) != 0 {
		t.Errorf("a late hold added thread events: %v", g.notes)
	}
	var unapplied int
	for _, d := range g.decisions(i1) {
		if d.Decision == channels.GateHold {
			unapplied++
			if d.Applied {
				t.Errorf("the late hold is marked applied: %+v", d)
			}
		}
	}
	if unapplied != 1 {
		t.Errorf("%d hold decisions stored, want 1 unapplied", unapplied)
	}
}

func TestHoldAddsGateHoldThreadEvent(t *testing.T) {
	g := newRig(t)
	rule := g.rule(engine.TypeThreshold)
	i1, e1 := g.issue(rule)
	g.gate(i1, e1, engine.EvRaised, false, "tg", "wh")
	g.run.fn = func(int, call) (ai.Answer, string, error) { return say(map[int64]string{e1: "hold"}), "runner", nil }
	g.advance(30 * time.Second)
	g.svc.Step(context.Background())
	want := fmt.Sprintf("%d:Held: because %d", i1, e1)
	if len(g.notes) != 1 || g.notes[0] != want {
		t.Errorf("notes %v, want one %q (not one per channel)", g.notes, want)
	}
	for _, ch := range []string{"tg", "wh"} {
		if st := g.statusOf(i1, e1, ch); st != channels.StatusHeld {
			t.Errorf("%s is %s", ch, st)
		}
	}
}

func TestSecondWorseWhileHeldPagesWithoutAI(t *testing.T) {
	g := newRig(t)
	rule := g.rule(engine.TypeThreshold)
	i1, e1 := g.issue(rule)
	g.gate(i1, e1, engine.EvRaised, false, "tg")
	g.run.fn = func(n int, c call) (ai.Answer, string, error) {
		m := map[int64]string{}
		for _, id := range c.ids() {
			m[id] = "hold"
		}
		return say(m), "runner", nil
	}
	g.advance(30 * time.Second)
	g.svc.Step(context.Background())

	w1 := g.event(i1, engine.EvWorse)
	g.gate(i1, w1, engine.EvWorse, false, "tg")
	g.advance(30 * time.Second)
	g.svc.Step(context.Background())
	if g.run.count() != 2 {
		t.Fatalf("%d requests, want 2 (raise, first worse)", g.run.count())
	}
	if st := g.statusOf(i1, w1, "tg"); st != channels.StatusHeld {
		t.Errorf("first worse is %s, want held (judged)", st)
	}

	w2 := g.event(i1, engine.EvWorse)
	g.gate(i1, w2, engine.EvWorse, false, "tg")
	if !g.svc.Step(context.Background()) {
		t.Fatal("the second worse waited for the window")
	}
	if g.run.count() != 2 {
		t.Errorf("the second worse asked the AI (%d requests)", g.run.count())
	}
	d := g.decisionOf(w2)
	if d.Decision != channels.GateNotify || d.Reason != "second worse while held" || d.Source != channels.GateSourceFollow {
		t.Errorf("decision %+v", d)
	}
	if st := g.statusOf(i1, w2, "tg"); st != channels.StatusPending {
		t.Errorf("second worse is %s, want pending", st)
	}
}

func TestFollowRowSettledAfterRaiseDecided(t *testing.T) {
	for _, tc := range []struct {
		raise, wantRecovery, wantReason string
	}{
		{"hold", channels.StatusHeld, "recovery of a held issue"},
		{"notify", channels.StatusPending, "follows the page of the issue"},
	} {
		t.Run(tc.raise, func(t *testing.T) {
			g := newRig(t)
			rule := g.rule(engine.TypeThreshold)
			i1, e1 := g.issue(rule)
			g.gate(i1, e1, engine.EvRaised, false, "tg")
			g.advance(5 * time.Second)
			rec := g.event(i1, engine.EvRecovered)
			g.gate(i1, rec, engine.EvRecovered, false, "tg")
			g.run.fn = func(int, call) (ai.Answer, string, error) { return say(map[int64]string{e1: tc.raise}), "runner", nil }

			// Before the window nothing is decided, and the recovery waits.
			g.advance(24 * time.Second)
			if g.svc.Step(context.Background()) {
				t.Fatal("a step before the window decided something")
			}
			g.advance(1 * time.Second)
			if !g.svc.Step(context.Background()) {
				t.Fatal("no step at the window")
			}
			if g.run.count() != 1 {
				t.Fatalf("%d requests, want 1 (the recovery is not judged)", g.run.count())
			}
			if st := g.statusOf(i1, rec, "tg"); st != channels.StatusGated {
				t.Fatalf("recovery is %s right after the raise, want gated until the next step", st)
			}
			if !g.svc.Step(context.Background()) {
				t.Fatal("the recovery was not settled")
			}
			if g.run.count() != 1 {
				t.Errorf("the recovery asked the AI")
			}
			d := g.decisionOf(rec)
			if st := g.statusOf(i1, rec, "tg"); st != tc.wantRecovery || d.Reason != tc.wantReason || d.Source != channels.GateSourceFollow {
				t.Errorf("recovery %s with %+v, want %s %q", st, d, tc.wantRecovery, tc.wantReason)
			}
		})
	}
}

func TestRecoveryWithoutEarlierDecisionIsReleasedAtOnce(t *testing.T) {
	g := newRig(t)
	rule := g.rule(engine.TypeThreshold)
	i1, _ := g.issue(rule)
	rec := g.event(i1, engine.EvRecovered)
	g.gate(i1, rec, engine.EvRecovered, false, "tg")
	if !g.svc.Step(context.Background()) {
		t.Fatal("no step")
	}
	if g.run.count() != 0 {
		t.Errorf("asked the AI")
	}
	if st := g.statusOf(i1, rec, "tg"); st != channels.StatusPending {
		t.Errorf("recovery is %s, want pending", st)
	}
}

func TestReminderFollowsNotifiedAndIsJudgedWhenHeld(t *testing.T) {
	for _, tc := range []struct {
		first     string
		wantCalls int
	}{{"notify", 1}, {"hold", 2}} {
		t.Run(tc.first, func(t *testing.T) {
			g := newRig(t)
			rule := g.rule(engine.TypeThreshold)
			i1, e1 := g.issue(rule)
			g.gate(i1, e1, engine.EvRaised, false, "tg")
			g.run.fn = func(n int, c call) (ai.Answer, string, error) {
				m := map[int64]string{}
				for _, id := range c.ids() {
					m[id] = tc.first
				}
				return say(m), "runner", nil
			}
			g.advance(30 * time.Second)
			g.svc.Step(context.Background())
			r1 := g.event(i1, engine.EvReminder)
			g.gate(i1, r1, engine.EvReminder, false, "tg")
			g.advance(30 * time.Second)
			g.svc.Step(context.Background())
			if g.run.count() != tc.wantCalls {
				t.Errorf("%d requests, want %d", g.run.count(), tc.wantCalls)
			}
			if tc.first == "notify" {
				if d := g.decisionOf(r1); d.Source != channels.GateSourceFollow || d.Decision != channels.GateNotify {
					t.Errorf("reminder decision %+v", d)
				}
			}
		})
	}
}

func TestDisabledGateReleasesWaitingRows(t *testing.T) {
	g := newRig(t)
	rule := g.rule(engine.TypeThreshold)
	i1, e1 := g.issue(rule)
	g.gate(i1, e1, engine.EvRaised, false, "tg")
	g.cfg.Enabled = false
	g.advance(time.Minute)
	g.svc.Step(context.Background())
	if g.run.count() != 0 {
		t.Errorf("a disabled gate asked the AI")
	}
	d := g.decisionOf(e1)
	if st := g.statusOf(i1, e1, "tg"); st != channels.StatusPending || d.Source != channels.GateSourceFailOpen || d.Reason != "gate switched off" {
		t.Errorf("row %s with %+v, want pending, fail-open, gate switched off", st, d)
	}
}

func TestStoppingLeavesRowsGated(t *testing.T) {
	g := newRig(t)
	rule := g.rule(engine.TypeThreshold)
	i1, e1 := g.issue(rule)
	g.gate(i1, e1, engine.EvRaised, false, "tg")
	ctx, cancel := context.WithCancel(context.Background())
	g.run.fn = func(int, call) (ai.Answer, string, error) { cancel(); return ai.Answer{}, "", ctx.Err() }
	g.advance(30 * time.Second)
	if g.svc.Step(ctx) {
		t.Errorf("step reported work while stopping")
	}
	if st := g.statusOf(i1, e1, "tg"); st != channels.StatusGated {
		t.Errorf("row is %s, want gated (the outbox releases it at its deadline)", st)
	}
}

func TestTooLittleTimeLeftFailsOpenWithoutRequest(t *testing.T) {
	g := newRig(t)
	g.cfg.AvailTimeout = 30 * time.Second
	av := g.rule(engine.TypeAvailability)
	i1, e1 := g.issue(av)
	g.gate(i1, e1, engine.EvRaised, true, "tg")
	g.advance(20 * time.Second) // 10 s left
	g.svc.Step(context.Background())
	if g.run.count() != 0 {
		t.Errorf("a request was made with 10 s left")
	}
	if d := g.decisionOf(e1); d.Decision != channels.GateNotify || d.Source != channels.GateSourceFailOpen {
		t.Errorf("decision %+v", d)
	}
}

func TestTimingKeepsRunnerWithinWhatIsLeft(t *testing.T) {
	cfg := testConfig()
	for _, tc := range []struct {
		left       time.Duration
		runner     time.Duration
		ctxLen     time.Duration
		wantOK     bool
		wantRunner time.Duration
	}{
		{150 * time.Second, 0, 145 * time.Second, true, 90 * time.Second},
		{60 * time.Second, 0, 55 * time.Second, true, 40 * time.Second},
		{30 * time.Second, 0, 25 * time.Second, true, MinRunner},
		{20 * time.Second, 0, 15 * time.Second, true, MinRunner},
		{19 * time.Second, 0, 14 * time.Second, false, MinRunner},
	} {
		r, c, ok := Timing(cfg, t0.Add(tc.left), t0)
		if ok != tc.wantOK || r != tc.wantRunner || c != tc.ctxLen {
			t.Errorf("%s left: runner %s ctx %s ok %v, want %s %s %v", tc.left, r, c, ok, tc.wantRunner, tc.ctxLen, tc.wantOK)
		}
	}
}
