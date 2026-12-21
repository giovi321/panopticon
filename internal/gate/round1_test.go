package gate

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/topo"
)

func TestAvailabilityNotBlockedByHangingThresholdRequest(t *testing.T) {
	g := newRig(t)
	th := g.rule(engine.TypeThreshold)
	av := g.rule(engine.TypeAvailability)
	i1, e1 := g.issue(th)
	g.gate(i1, e1, engine.EvRaised, false, "tg")
	g.advance(30 * time.Second)
	i2, e2 := g.issue(av)
	g.gate(i2, e2, engine.EvRaised, true, "tg")

	started := make(chan struct{})
	release := make(chan struct{})
	g.run.fn = func(n int, c call) (ai.Answer, string, error) {
		if n == 1 {
			close(started)
			<-release // the threshold request hangs
		}
		m := map[int64]string{}
		for _, id := range c.ids() {
			m[id] = "notify"
		}
		return say(m), "runner", nil
	}
	// The threshold batch is claimed first and hangs in its request; the
	// availability row is due at once and must not wait behind it.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		g.svc.stepClass(context.Background(), classOther)
	}()
	<-started
	if !g.svc.stepClass(context.Background(), classAvail) {
		t.Fatal("the availability batch did not run while the threshold request hung")
	}
	if g.run.count() != 2 {
		t.Errorf("%d requests, want 2", g.run.count())
	}
	if st := g.statusOf(i2, e2, "tg"); st != channels.StatusPending {
		t.Errorf("availability row is %s", st)
	}
	close(release)
	wg.Wait()
	if st := g.statusOf(i1, e1, "tg"); st != channels.StatusPending {
		t.Errorf("threshold row is %s", st)
	}
}

func TestConcurrentStepsSendOneRequest(t *testing.T) {
	g := newRig(t)
	rule := g.rule(engine.TypeThreshold)
	i1, e1 := g.issue(rule)
	g.gate(i1, e1, engine.EvRaised, false, "tg")
	g.advance(30 * time.Second)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); g.svc.Step(context.Background()) }()
	}
	wg.Wait()
	if g.run.count() != 1 {
		t.Errorf("%d requests for one batch, want 1", g.run.count())
	}
}

// blocking is a target that waits for its context.
type blocking struct{ id string }

func (b *blocking) ID() string          { return b.id }
func (b *blocking) Type() string        { return ai.TypeAnthropic }
func (b *blocking) AnswersInCall() bool { return true }
func (b *blocking) Run(ctx context.Context, _ ai.Request) (ai.Answer, error) {
	<-ctx.Done()
	return ai.Answer{}, ctx.Err()
}

func TestRealRouterTimeoutReadsAsTimeout(t *testing.T) {
	g := newRig(t)
	rule := g.rule(engine.TypeThreshold)
	i1, e1 := g.issue(rule)
	g.gate(i1, e1, engine.EvRaised, false, "tg")
	router := ai.NewRouter(nil)
	router.Set(ai.Routing{Targets: []ai.Entry{{Target: &blocking{id: "slow"}, Cfg: ai.TargetConfig{ID: "slow", Enabled: true, Timeout: 5 * time.Minute}}},
		Tasks: map[string][]string{ai.TaskNotifyGate: {"slow"}}})
	g.svc.Router = router
	g.svc.withTimeout = func(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
		return context.WithTimeout(ctx, 50*time.Millisecond)
	}
	g.advance(30 * time.Second)
	g.svc.Step(context.Background())
	d := g.decisionOf(e1)
	if d.Decision != channels.GateNotify || d.Source != channels.GateSourceFailOpen || !strings.Contains(d.Reason, "did not answer within") ||
		strings.Contains(d.Reason, "stopping") || strings.Contains(d.Reason, "5m0s") {
		t.Errorf("decision %+v", d)
	}
	if d.RunID == "" {
		t.Errorf("a request that timed out has no run id")
	}
}

func TestCallRecordsExtraRunAndKeepsRunIDRules(t *testing.T) {
	g := newRig(t)
	cfg := g.cfg
	g.run.fn = func(int, call) (ai.Answer, string, error) { return say(map[int64]string{1: "notify"}), "api", nil }
	req := Request(cfg, "inst", "bundle", []int64{1}, 30*time.Second)
	req.Fields["mode"] = "late_review"
	text, res, err := g.svc.Call(context.Background(), req, true)
	if err != nil || text == "" || res.RunID == "" || res.Target != "api" {
		t.Fatalf("call %q %+v %v", text, res, err)
	}
	if got := g.run.calls[0].req.Fields["mode"]; got != "late_review" {
		t.Errorf("extra field lost: %v", got)
	}
	if n, err := g.st.GateRunsToday(UTCDay(g.now)); err != nil || n != 1 {
		t.Errorf("runs today %d %v, want 1 counted by the call", n, err)
	}
	if exceeded, used, _ := g.svc.Budget(Config{MaxRunsPerDay: 1}, g.now); !exceeded || used != 1 {
		t.Errorf("budget exceeded %v used %d", exceeded, used)
	}
	// A call that counted nothing (Ask) does not add.
	if _, _, err := g.svc.Call(context.Background(), req, false); err != nil {
		t.Fatal(err)
	}
	if n, _ := g.st.GateRunsToday(UTCDay(g.now)); n != 1 {
		t.Errorf("an uncounted call changed the runs: %d", n)
	}
	// No target: no run id, nothing counted.
	g.run.fn = func(int, call) (ai.Answer, string, error) { return ai.Answer{}, "", ai.ErrNoTargets }
	if _, res, err := g.svc.Call(context.Background(), req, true); !errors.Is(err, ai.ErrNoTargets) || res.RunID != "" {
		t.Errorf("no targets: %v %+v", err, res)
	}
	if n, _ := g.st.GateRunsToday(UTCDay(g.now)); n != 1 {
		t.Errorf("a call with no target counted: %d", n)
	}
}

func TestBuildWithHeaderAndAnswerID(t *testing.T) {
	r, batch := siblings(2)
	batch[0].AnswerID = 777
	out, ids, err := BuildWith(r, batch, testConfig(), t0, BuildOpts{Header: "Every id below is a decision id to answer.", Noun: "Decision"})
	if err != nil {
		t.Fatal(err)
	}
	if ids[0] != 777 || !strings.Contains(out, "## Decision 777") || !strings.Contains(out, "decision id to answer") || strings.Contains(out, "event id to answer") {
		t.Errorf("ids %v\n%s", ids, out)
	}
}

func TestNearDeadlineRowFailsOpenAlone(t *testing.T) {
	g := newRig(t)
	rule := g.rule(engine.TypeThreshold)
	i1, e1 := g.issue(rule)
	g.gate(i1, e1, engine.EvRaised, false, "tg")
	g.advance(135 * time.Second) // 15 s left on the first row
	i2, e2 := g.issue(rule)
	g.gate(i2, e2, engine.EvRaised, false, "tg")
	g.cfg.BatchWindow = time.Second
	g.advance(2 * time.Second)
	g.svc.Step(context.Background())
	if g.run.count() != 1 {
		t.Fatalf("%d requests, want 1 for the fresh row", g.run.count())
	}
	if ids := g.run.calls[0].ids(); len(ids) != 1 || ids[0] != e2 {
		t.Errorf("request ids %v, want only %d", ids, e2)
	}
	if d := g.decisionOf(e1); d.Source != channels.GateSourceFailOpen || d.RunID != "" {
		t.Errorf("near-deadline row %+v", d)
	}
	if d := g.decisionOf(e2); d.Source != channels.GateSourceAI {
		t.Errorf("fresh row %+v", d)
	}
}

func TestFailOpenAfterRequestKeepsTargetAndCost(t *testing.T) {
	g := newRig(t)
	rule := g.rule(engine.TypeThreshold)
	i1, e1 := g.issue(rule)
	g.gate(i1, e1, engine.EvRaised, false, "tg")
	g.run.fn = func(int, call) (ai.Answer, string, error) {
		cost := 0.07
		return ai.Answer{Status: ai.StatusOK, Text: "no idea", Model: "m1", CostUSD: &cost}, "api", nil
	}
	g.advance(30 * time.Second)
	g.svc.Step(context.Background())
	d := g.decisionOf(e1)
	if d.Target != "api" || d.Model != "m1" || d.CostUSD != 0.07 || d.Source != channels.GateSourceFailOpen {
		t.Errorf("decision %+v", d)
	}
}

func TestTwoWorsesInOneBatchSecondPages(t *testing.T) {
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
	w2 := g.event(i1, engine.EvWorse)
	g.gate(i1, w2, engine.EvWorse, false, "tg")
	// First worse of the stretch is judged; hmm: the raise held it already, no
	// worse judged yet, so w1 goes to the AI and w2 pages.
	g.advance(30 * time.Second)
	g.svc.Step(context.Background())
	if ids := g.run.calls[len(g.run.calls)-1].ids(); len(ids) != 1 || ids[0] != w1 {
		t.Errorf("last request %v, want only %d", ids, w1)
	}
	if d := g.decisionOf(w2); d.Decision != channels.GateNotify || d.Reason != "second worse while held" || d.Source != channels.GateSourceFollow {
		t.Errorf("w2 %+v", d)
	}
}

func TestCappedAndNoTargetFailOpenWithoutRunID(t *testing.T) {
	for name, tc := range map[string]struct {
		err    error
		source string
	}{
		"no target": {ai.ErrNoTargets, channels.GateSourceFailOpen},
		"capped":    {&ai.RunError{Why: []string{"a: daily cap of USD 1.00 reached"}, Capped: true}, channels.GateSourceCap},
	} {
		t.Run(name, func(t *testing.T) {
			g := newRig(t)
			rule := g.rule(engine.TypeThreshold)
			i1, e1 := g.issue(rule)
			g.gate(i1, e1, engine.EvRaised, false, "tg")
			g.run.fn = func(int, call) (ai.Answer, string, error) { return ai.Answer{}, "", tc.err }
			g.advance(30 * time.Second)
			g.svc.Step(context.Background())
			d := g.decisionOf(e1)
			if d.Source != tc.source || d.RunID != "" || d.Decision != channels.GateNotify {
				t.Errorf("decision %+v", d)
			}
			if n, _ := g.st.GateRunsToday(UTCDay(g.now)); n != 0 {
				t.Errorf("runs today %d", n)
			}
		})
	}
}

func TestAvailabilityWindowNonZeroWaits(t *testing.T) {
	g := newRig(t)
	g.cfg.AvailBatchWindow = 10 * time.Second
	av := g.rule(engine.TypeAvailability)
	i1, e1 := g.issue(av)
	g.gate(i1, e1, engine.EvRaised, true, "tg")
	g.advance(9 * time.Second)
	if g.svc.Step(context.Background()) || g.run.count() != 0 {
		t.Fatalf("sent one tick before the availability window")
	}
	g.advance(1 * time.Second)
	if !g.svc.Step(context.Background()) || g.run.count() != 1 {
		t.Fatalf("not sent at the window")
	}
}

func TestMixedBatchContextEndsAtEarliestDeadline(t *testing.T) {
	g := newRig(t)
	rule := g.rule(engine.TypeThreshold)
	i1, e1 := g.issue(rule)
	g.gate(i1, e1, engine.EvRaised, false, "tg") // until t0+150
	g.advance(20 * time.Second)
	i2, e2 := g.issue(rule)
	g.gate(i2, e2, engine.EvRaised, false, "tg") // until t0+170
	var got time.Duration
	g.svc.withTimeout = func(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
		got = d
		return context.WithTimeout(ctx, d)
	}
	g.advance(10 * time.Second) // t0+30
	g.svc.Step(context.Background())
	if want := 150*time.Second - 30*time.Second - ContextMargin; got != want {
		t.Errorf("context %s, want %s (earliest deadline minus margin)", got, want)
	}
}

func TestBudgetResetsOnNextUTCDay(t *testing.T) {
	g := newRig(t)
	g.cfg.MaxRunsPerDay = 1
	g.now = time.Date(2026, 12, 20, 23, 50, 0, 0, time.UTC)
	rule := g.rule(engine.TypeThreshold)
	for i := 0; i < 2; i++ {
		iss, ev := g.issue(rule)
		g.gate(iss, ev, engine.EvRaised, false, "tg")
		g.advance(30 * time.Second)
		g.svc.Step(context.Background())
	}
	if g.run.count() != 1 {
		t.Fatalf("%d requests before midnight, want 1", g.run.count())
	}
	g.now = time.Date(2026, 12, 21, 0, 5, 0, 0, time.UTC)
	iss, ev := g.issue(rule)
	g.gate(iss, ev, engine.EvRaised, false, "tg")
	g.advance(30 * time.Second)
	g.svc.Step(context.Background())
	if g.run.count() != 2 {
		t.Errorf("%d requests after midnight, want 2", g.run.count())
	}
}

func TestParentsOnlyDependencyLinks(t *testing.T) {
	s := &Source{Links: func() []topo.Link {
		return []topo.Link{{From: "a", To: "host", Type: topo.RunsOn}, {From: "a", To: "ups", Type: topo.PoweredBy},
			{From: "a", To: "cam", Type: topo.Watches}, {From: "a", To: "feed", Type: topo.Feeds}, {From: "a", To: "stack", Type: topo.MemberOf}}
	}}
	got := fmt.Sprint(s.Parents("a"))
	if got != "[host ups stack]" {
		t.Errorf("parents %s", got)
	}
}
