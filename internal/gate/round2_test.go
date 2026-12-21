package gate

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

// answerAll makes the fake router answer every event with the decision.
func (g *rig) answerAll(decision string) {
	g.run.fn = func(n int, c call) (ai.Answer, string, error) {
		m := map[int64]string{}
		for _, id := range c.ids() {
			m[id] = decision
		}
		return say(m), "runner", nil
	}
}

// hangFirst makes the first request block until release is closed.
func (g *rig) hangFirst(decision string) (started, release chan struct{}) {
	started, release = make(chan struct{}), make(chan struct{})
	g.run.fn = func(n int, c call) (ai.Answer, string, error) {
		if n == 1 {
			close(started)
			<-release
		}
		m := map[int64]string{}
		for _, id := range c.ids() {
			m[id] = decision
		}
		return say(m), "runner", nil
	}
	return
}

func TestFollowRowWaitsWhileAnotherRowOfTheIssueIsGated(t *testing.T) {
	for _, tc := range []struct {
		worse, wantStatus, wantReason string
	}{
		{"hold", channels.StatusHeld, "recovery of a held issue"},
		{"notify", channels.StatusPending, "follows the page of the issue"},
	} {
		t.Run(tc.worse, func(t *testing.T) {
			g := newRig(t)
			rule := g.rule(engine.TypeThreshold)
			i1, e1 := g.issue(rule)
			g.gate(i1, e1, engine.EvRaised, false, "tg")
			g.answerAll("hold")
			g.advance(30 * time.Second)
			g.svc.Step(context.Background())
			// The issue was held; a worse is gated, then the recovery.
			w := g.event(i1, engine.EvWorse)
			g.gate(i1, w, engine.EvWorse, false, "tg")
			rec := g.event(i1, engine.EvRecovered)
			g.gate(i1, rec, engine.EvRecovered, false, "tg")
			g.answerAll(tc.worse)
			g.advance(29 * time.Second)
			g.svc.Step(context.Background())
			if st := g.statusOf(i1, rec, "tg"); st != channels.StatusGated {
				t.Fatalf("recovery is %s one tick before the worse is decided, want gated", st)
			}
			g.advance(1 * time.Second)
			for g.svc.Step(context.Background()) {
			}
			d := g.decisionOf(rec)
			if st := g.statusOf(i1, rec, "tg"); st != tc.wantStatus || d.Reason != tc.wantReason {
				t.Errorf("recovery %s %+v, want %s %q", st, d, tc.wantStatus, tc.wantReason)
			}
		})
	}
}

func TestPauseNotifiesWaitingRowsWithoutAI(t *testing.T) {
	g := newRig(t)
	rule := g.rule(engine.TypeThreshold)
	i1, e1 := g.issue(rule)
	i2, e2 := g.issue(rule)
	g.gate(i1, e1, engine.EvRaised, false, "tg")
	// The second issue was held earlier; its recovery waits during the pause.
	g.gate(i2, e2, engine.EvRaised, false, "tg")
	g.answerAll("hold")
	g.advance(30 * time.Second)
	g.svc.Step(context.Background())
	if st := g.statusOf(i2, e2, "tg"); st != channels.StatusHeld {
		t.Fatalf("setup: %s", st)
	}
	i3, e3 := g.issue(rule)
	g.gate(i3, e3, engine.EvRaised, false, "tg")
	rec := g.event(i2, engine.EvRecovered)
	g.gate(i2, rec, engine.EvRecovered, false, "tg")
	before := g.run.count()
	g.cfg.PausedUntil = g.now.Add(10 * time.Minute)
	for g.svc.Step(context.Background()) {
	}
	if g.run.count() != before {
		t.Errorf("the AI was asked during a pause")
	}
	d := g.decisionOf(e3)
	if st := g.statusOf(i3, e3, "tg"); st != channels.StatusPending || d.Source != channels.GateSourcePaused || d.Decision != channels.GateNotify {
		t.Errorf("waiting row %s %+v, want pending, source paused", st, d)
	}
	if st := g.statusOf(i2, rec, "tg"); st != channels.StatusHeld {
		t.Errorf("recovery of a held issue is %s during a pause, want held (337)", st)
	}
}

func TestSecondWorseCountsWorseInFlight(t *testing.T) {
	g := newRig(t)
	rule := g.rule(engine.TypeThreshold)
	i1, e1 := g.issue(rule)
	g.gate(i1, e1, engine.EvRaised, false, "tg")
	g.answerAll("hold")
	g.advance(30 * time.Second)
	g.svc.Step(context.Background())
	w1 := g.event(i1, engine.EvWorse)
	g.gate(i1, w1, engine.EvWorse, false, "tg")
	g.advance(30 * time.Second)
	started, release := g.hangFirst("hold")
	g.run.mu.Lock()
	g.run.calls = nil // the hanging request is the first of this part
	g.run.mu.Unlock()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); g.svc.stepClass(context.Background(), classOther) }()
	<-started
	w2 := g.event(i1, engine.EvWorse)
	g.gate(i1, w2, engine.EvWorse, false, "tg")
	g.svc.stepClass(context.Background(), classOther)
	d := g.decisionOf(w2)
	if d.Decision != channels.GateNotify || d.Reason != "second worse while held" {
		t.Errorf("w2 %+v, want a page without the AI", d)
	}
	if g.run.count() != 1 {
		t.Errorf("%d requests, want 1 (the hanging one)", g.run.count())
	}
	close(release)
	wg.Wait()
}

func TestNewRowsJoinNextRequestWhileClassInFlight(t *testing.T) {
	g := newRig(t)
	rule := g.rule(engine.TypeThreshold)
	i1, e1 := g.issue(rule)
	g.gate(i1, e1, engine.EvRaised, false, "tg")
	g.advance(30 * time.Second)
	started, release := g.hangFirst("notify")
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); g.svc.stepClass(context.Background(), classOther) }()
	<-started
	i2, e2 := g.issue(rule)
	g.gate(i2, e2, engine.EvRaised, false, "tg")
	g.advance(31 * time.Second) // its own window has passed, the first request still hangs
	if g.svc.stepClass(context.Background(), classOther) || g.run.count() != 1 {
		t.Fatalf("a second request started while the class had one in flight (%d)", g.run.count())
	}
	close(release)
	wg.Wait()
	if !g.svc.stepClass(context.Background(), classOther) || g.run.count() != 2 {
		t.Fatalf("the waiting row did not go in the next request (%d)", g.run.count())
	}
	if ids := g.run.calls[1].ids(); len(ids) != 1 || ids[0] != e2 {
		t.Errorf("second request %v", ids)
	}
}

func TestAvailabilityRowNearDeadlineDoesNotWaitForInFlight(t *testing.T) {
	g := newRig(t)
	av := g.rule(engine.TypeAvailability)
	i1, e1 := g.issue(av)
	g.gate(i1, e1, engine.EvRaised, true, "tg") // until +60, request ends by +55
	started, release := g.hangFirst("notify")
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); g.svc.stepClass(context.Background(), classAvail) }()
	<-started
	g.advance(5 * time.Second)
	i2, e2 := g.issue(av)
	g.gate(i2, e2, engine.EvRaised, true, "tg") // until +65: waiting for +55 leaves 10 s
	if !g.svc.stepClass(context.Background(), classAvail) || g.run.count() != 2 {
		t.Errorf("the availability row waited behind the in-flight request (%d requests)", g.run.count())
	}
	close(release)
	wg.Wait()
}

func TestInFlightRequestsCountAgainstTheDailyBudget(t *testing.T) {
	g := newRig(t)
	g.cfg.MaxRunsPerDay = 1
	th := g.rule(engine.TypeThreshold)
	av := g.rule(engine.TypeAvailability)
	i1, e1 := g.issue(th)
	g.gate(i1, e1, engine.EvRaised, false, "tg")
	g.advance(30 * time.Second)
	started, release := g.hangFirst("notify")
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); g.svc.stepClass(context.Background(), classOther) }()
	<-started
	i2, e2 := g.issue(av)
	g.gate(i2, e2, engine.EvRaised, true, "tg")
	g.svc.stepClass(context.Background(), classAvail)
	if g.run.count() != 1 {
		t.Errorf("%d requests: the budget of 1 was passed by a request while another was in flight", g.run.count())
	}
	if d := g.decisionOf(e2); d.Source != channels.GateSourceCap {
		t.Errorf("decision %+v, want source cap", d)
	}
	close(release)
	wg.Wait()
}
