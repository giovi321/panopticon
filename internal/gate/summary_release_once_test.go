package gate

import (
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

// A late review that releases a raise and three reminders sends one page:
// the summary counts it once, as paged and as a late page.
func TestSummaryCountsOneReleaseOnce(t *testing.T) {
	b := summaryRig(t)
	issue, ev, h0 := b.held(engine.SevWarning, "tg")
	holds := []int64{h0}
	for i := 0; i < 3; i++ {
		b.advance(time.Hour)
		e := b.event(issue, engine.EvReminder)
		holds = append(holds, b.decide(issue, e, b.decisionOf(ev).RuleID, channels.GateHold, "tg"))
	}
	if n, err := b.st.ReleaseHeldOf(holds, channels.NewGateDecision{Decision: channels.GateNotify, Source: channels.GateSourceLateReview, Reason: "late"}, b.now); err != nil || n != 4 {
		t.Fatalf("released %d %v", n, err)
	}
	b.at(utc(2026, 12, 15, 9, 0, 0))
	b.tick()
	if len(b.notices.sent) != 1 {
		t.Fatalf("%d notices, want 1", len(b.notices.sent))
	}
	n := b.notices.sent[0]
	if !strings.Contains(n.title, "4 held") || !strings.Contains(n.title, ", 1 paged") {
		t.Errorf("title %q, want 4 held and 1 paged", n.title)
	}
	if !strings.Contains(n.body, "Late review: 1 late page,") && !strings.Contains(n.body, "Late review: 1 late page ") {
		t.Errorf("body counts late pages wrong:\n%s", n.body)
	}
	if !strings.Contains(n.body, ", 1 late review,") {
		t.Errorf("health counts the release decisions, not the release:\n%s", n.body)
	}
	if !strings.Contains(n.body, "4 held, 1 paged") {
		t.Errorf("group line wrong:\n%s", n.body)
	}
}
