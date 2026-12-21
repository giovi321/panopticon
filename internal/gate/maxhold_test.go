package gate

import (
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

// noLate keeps the late review out of the way of the max-hold tests.
func (b *bsRig) noLate() {
	b.cfg.LateCriticalEvery = 0
	b.setMeta(MetaLateLast, b.now.Add(1000*time.Hour))
}

func TestMaxHoldPagesAt72h(t *testing.T) {
	b := newBackstops(t)
	start := b.now
	b.noLate()
	issue, ev, hold := b.held(engine.SevWarning, "tg", "hook")
	// A later worse held in the same stretch is released with it.
	b.advance(time.Hour)
	ev2 := b.event(issue, engine.EvWorse)
	b.decide(issue, ev2, b.decisionOf(ev).RuleID, channels.GateHold, "tg")

	b.at(start.Add(72*time.Hour - time.Second))
	b.tick()
	if st := b.statusOf(issue, ev, "tg"); st != channels.StatusHeld {
		t.Fatalf("row is %s one second before 72 h, want held", st)
	}
	b.at(start.Add(72 * time.Hour))
	b.tick()
	// One page per channel: the newer worse on tg, the raise on hook (its
	// only row there); the raise on tg is superseded by the worse.
	for _, c := range []struct {
		ev   int64
		ch   string
		want string
	}{{ev, "tg", channels.StatusSuperseded}, {ev, "hook", channels.StatusPending}, {ev2, "tg", channels.StatusPending}} {
		if st := b.statusOf(issue, c.ev, c.ch); st != c.want {
			t.Errorf("event %d on %s is %s at 72 h, want %s", c.ev, c.ch, st, c.want)
		}
	}
	var rel []channels.GateDecision
	for _, d := range b.decisions(issue) {
		if d.Source == channels.GateSourceMaxHold {
			rel = append(rel, d)
		}
	}
	if len(rel) != 2 {
		t.Fatalf("max-hold decisions %+v, want one per hold", rel)
	}
	for _, d := range rel {
		if d.Decision != channels.GateNotify || !strings.HasPrefix(d.Reason, "held 72 h and still open") {
			t.Errorf("release %+v, want notify with the max-hold reason", d)
		}
	}
	if rel[1].Supersedes != hold {
		t.Errorf("first release supersedes %d, want the first hold %d", rel[1].Supersedes, hold)
	}
	if b.run.count() != 0 {
		t.Errorf("the max hold asked the AI %d times", b.run.count())
	}
}

func TestCriticalMaxHold12h(t *testing.T) {
	b := newBackstops(t)
	start := b.now
	b.noLate()
	ci, ce, _ := b.held(engine.SevCritical, "tg")
	wi, we, _ := b.held(engine.SevWarning, "tg")

	b.at(start.Add(12*time.Hour - time.Second))
	b.tick()
	if st := b.statusOf(ci, ce, "tg"); st != channels.StatusHeld {
		t.Fatalf("critical row is %s before 12 h, want held", st)
	}
	b.at(start.Add(12 * time.Hour))
	b.tick()
	if st := b.statusOf(ci, ce, "tg"); st != channels.StatusPending {
		t.Errorf("critical row is %s at 12 h, want pending", st)
	}
	if d := b.decisions(ci)[0]; d.Reason != "held 12 h and still open" {
		t.Errorf("reason %q", d.Reason)
	}
	if st := b.statusOf(wi, we, "tg"); st != channels.StatusHeld {
		t.Errorf("warning row is %s at 12 h, want held", st)
	}
}

func TestMaxHoldSkipsResolved(t *testing.T) {
	b := newBackstops(t)
	start := b.now
	b.noLate()
	issue, ev, _ := b.held(engine.SevWarning, "tg")
	p, _, err := b.st.Issue(issue)
	if err != nil {
		t.Fatal(err)
	}
	p.State, p.Resolved = engine.StateResolved, b.now
	if err := b.st.UpdateIssue(p); err != nil {
		t.Fatal(err)
	}
	b.at(start.Add(100 * time.Hour))
	b.tick()
	if st := b.statusOf(issue, ev, "tg"); st != channels.StatusHeld {
		t.Errorf("row of a resolved issue is %s, want held", st)
	}
	if n := len(b.decisions(issue)); n != 1 {
		t.Errorf("%d decisions, want only the hold", n)
	}
}

func TestMaxHoldOncePerIssue(t *testing.T) {
	b := newBackstops(t)
	start := b.now
	b.noLate()
	issue, _, _ := b.held(engine.SevWarning, "tg")
	b.at(start.Add(72 * time.Hour))
	b.tick()
	b.at(start.Add(73 * time.Hour))
	b.tick()
	b.bs = b.restart()
	b.at(start.Add(74 * time.Hour))
	b.tick()
	n := 0
	for _, d := range b.decisions(issue) {
		if d.Source == channels.GateSourceMaxHold {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d max-hold pages, want 1", n)
	}
}

// The max hold pages during a pause and with the gate switched off: it only
// adds pages and needs no AI.
func TestMaxHoldPagesWhilePausedOrOff(t *testing.T) {
	for _, name := range []string{"paused", "off"} {
		t.Run(name, func(t *testing.T) {
			b := newBackstops(t)
			start := b.now
			b.noLate()
			issue, ev, _ := b.held(engine.SevWarning, "tg")
			if name == "paused" {
				b.cfg.PausedUntil = start.Add(100 * time.Hour)
			} else {
				b.cfg.Enabled = false
			}
			b.at(start.Add(72 * time.Hour))
			b.tick()
			if st := b.statusOf(issue, ev, "tg"); st != channels.StatusPending {
				t.Errorf("row is %s, want pending", st)
			}
		})
	}
}

// An issue of a rule whose gate mode is never is the owner's choice: neither
// the maximum hold nor the late review touches it.
func TestBackstopsLeaveRuleNeverHolds(t *testing.T) {
	b := newBackstops(t)
	start := b.now
	b.cfg.LateCriticalEvery = 0
	b.lateAnswer(nil)
	r, err := b.st.InsertRule(engine.Rule{Name: "never rule", Type: engine.TypeThreshold, Raise: "value < 0", Severity: "warning", Enabled: true, Gate: engine.GateNever})
	if err != nil {
		t.Fatal(err)
	}
	rule := r.ID
	issue, ev := b.issue(rule)
	rows := b.gate(issue, ev, engine.EvRaised, false, "tg")
	if _, err := b.st.DecideGated([]int64{rows["tg"]}, channels.NewGateDecision{EventID: ev, IssueID: issue, RuleID: rule, Channels: []string{"tg"},
		Decision: channels.GateHold, Reason: "rule gate mode is never", Source: channels.GateSourceRule}, channels.StatusHeld, b.now); err != nil {
		t.Fatal(err)
	}
	b.at(start.Add(100 * time.Hour))
	b.tick()
	if st := b.statusOf(issue, ev, "tg"); st != channels.StatusHeld {
		t.Errorf("row is %s, want held", st)
	}
	if b.run.count() != 0 {
		t.Errorf("the late review asked about a never hold")
	}
}
