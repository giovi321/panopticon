package gate

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

func utc(y int, m time.Month, d, h, min, s int) time.Time {
	return time.Date(y, m, d, h, min, s, 0, time.UTC)
}

// summaryRig has no late review and no alarm in the way, and the last
// summary sent on 15 Nov at 09:00; holds made at the start are a day old at
// the next summary, inside the maximum hold.
func summaryRig(t *testing.T) *bsRig {
	b := newBackstops(t)
	b.at(utc(2026, 12, 14, 9, 0, 0))
	b.noLate()
	b.cfg.HoldAlarmPerHour = 1000
	b.setMeta(MetaSummaryLast, utc(2026, 11, 15, 9, 0, 0))
	return b
}

func TestSummaryDueOn15thAt0900(t *testing.T) {
	b := summaryRig(t)
	b.cfg.SummaryChannels = []string{"tg"}
	_, _, hold := b.held(engine.SevWarning, "tg")
	b.at(utc(2026, 12, 15, 8, 59, 59))
	b.tick()
	if len(b.notices.sent) != 0 {
		t.Fatalf("summary one second before 09:00: %+v", b.notices.sent)
	}
	b.at(utc(2026, 12, 15, 9, 0, 0))
	b.tick()
	if len(b.notices.sent) != 1 {
		t.Fatalf("%d notices at 09:00 on the 15th, want 1", len(b.notices.sent))
	}
	n := b.notices.sent[0]
	if n.kind != channels.KindGateSummary || n.ref != fmt.Sprintf("gate:%d", b.now.UnixMilli()) || len(n.to) != 1 || n.to[0] != "tg" {
		t.Errorf("notice %+v", n)
	}
	if want := "Gate summary, 15 Nov to 15 Dec: 1 held, 1 still open, 0 paged, 0 fail-open"; n.title != want {
		t.Errorf("title %q, want %q", n.title, want)
	}
	var data channels.GateNoticeData
	if err := json.Unmarshal([]byte(n.data), &data); err != nil || len(data.Holds) != 1 || data.Holds[0].Decision != hold || data.Holds[0].Ref != engine.LocalRef(data.Holds[0].Issue) {
		t.Errorf("data %s (%v), want the open hold %d", n.data, err, hold)
	}
	if !strings.Contains(n.body, "Full list: https://panopticon.example.org/#/gate?since=2026-11-15") {
		t.Errorf("no link in:\n%s", n.body)
	}
}

func TestSummaryOnLastDayForDay31InFebruary(t *testing.T) {
	b := newBackstops(t)
	b.noLate()
	b.cfg.SummaryDay = 31
	b.setMeta(MetaSummaryLast, utc(2027, 1, 31, 9, 0, 0))
	b.at(utc(2027, 2, 28, 8, 59, 59))
	b.tick()
	if len(b.notices.sent) != 0 {
		t.Fatalf("summary before 09:00 on 28 Feb: %+v", b.notices.sent)
	}
	b.at(utc(2027, 2, 28, 9, 0, 0))
	b.tick()
	if len(b.notices.sent) != 1 || b.notices.sent[0].ref != fmt.Sprintf("gate:%d", b.now.UnixMilli()) {
		t.Fatalf("notices %+v, want the summary on 28 Feb", b.notices.sent)
	}
	// March has 31 days: the next one is on the 31st.
	b.at(utc(2027, 3, 30, 9, 0, 0))
	b.tick()
	b.at(utc(2027, 3, 31, 9, 0, 0))
	b.tick()
	if len(b.notices.sent) != 2 || b.notices.sent[1].ref != fmt.Sprintf("gate:%d", b.now.UnixMilli()) {
		t.Errorf("notices %+v, want the next one on 31 Mar", b.notices.sent)
	}
}

func TestSummaryOncePerPeriodAfterRestart(t *testing.T) {
	b := summaryRig(t)
	// The first try cannot be queued: it is tried again, also after a
	// restart, and sent once.
	b.notices.err = errTest
	b.at(utc(2026, 12, 15, 9, 0, 0))
	b.tick()
	b.notices.err = nil
	b.bs = b.restart()
	b.at(utc(2026, 12, 15, 9, 0, 30))
	b.tick()
	if len(b.notices.sent) != 1 {
		t.Fatalf("%d notices, want 1", len(b.notices.sent))
	}
	b.bs = b.restart()
	for _, at := range []time.Time{utc(2026, 12, 15, 9, 1, 0), utc(2027, 1, 15, 8, 59, 59)} {
		b.at(at)
		b.tick()
	}
	if len(b.notices.sent) != 1 {
		t.Fatalf("%d notices within the period, want 1", len(b.notices.sent))
	}
	b.at(utc(2027, 1, 15, 9, 0, 0))
	b.tick()
	if len(b.notices.sent) != 2 || !strings.HasPrefix(b.notices.sent[1].title, "Gate: nothing held since 15 Dec") {
		t.Errorf("notices %+v, want the January summary", b.notices.sent)
	}
}

func TestSummaryHeartbeatWhenEmpty(t *testing.T) {
	b := summaryRig(t)
	b.at(utc(2026, 12, 15, 9, 0, 0))
	b.tick()
	if len(b.notices.sent) != 1 {
		t.Fatalf("%d notices, want the heartbeat", len(b.notices.sent))
	}
	n := b.notices.sent[0]
	if n.title != "Gate: nothing held since 15 Nov" {
		t.Errorf("title %q", n.title)
	}
	var data channels.GateNoticeData
	if err := json.Unmarshal([]byte(n.data), &data); err != nil || len(data.Holds) != 0 {
		t.Errorf("data %s (%v), want no holds", n.data, err)
	}
	// With send_empty off nothing is sent, and the period still counts as
	// done.
	b2 := summaryRig(t)
	b2.cfg.SummarySendEmpty = false
	b2.at(utc(2026, 12, 15, 9, 0, 0))
	b2.tick()
	if len(b2.notices.sent) != 0 {
		t.Errorf("empty summary sent with send_empty off: %+v", b2.notices.sent)
	}
	if last, _ := b2.bs.metaTime(MetaSummaryLast); !last.Equal(b2.now) {
		t.Errorf("period not marked done: %v", last)
	}
	// A gate that is off and decided nothing sends no heartbeat.
	b3 := summaryRig(t)
	b3.cfg.Enabled = false
	b3.at(utc(2026, 12, 15, 9, 0, 0))
	b3.tick()
	if len(b3.notices.sent) != 0 {
		t.Errorf("heartbeat sent with the gate off: %+v", b3.notices.sent)
	}
}

func TestSummaryCutKeepsStillOpenFirst(t *testing.T) {
	b := summaryRig(t)
	for i := 0; i < 60; i++ {
		b.held(engine.SevWarning, "tg")
		b.advance(time.Minute)
	}
	b.at(utc(2026, 12, 15, 9, 0, 0))
	b.tick()
	if len(b.notices.sent) != 1 {
		t.Fatalf("%d notices, want 1", len(b.notices.sent))
	}
	n := b.notices.sent[0]
	t.Logf("%d characters:\n%s\n%s", len(n.title)+len(n.body), n.title, n.body)
	if len(n.title)+len(n.body) > SummaryMaxChars {
		t.Errorf("summary is %d characters, over %d", len(n.title)+len(n.body), SummaryMaxChars)
	}
	open := strings.Index(n.body, "Still open (held):")
	groups := strings.Index(n.body, "By host and rule:")
	if open != 0 || groups < 0 {
		t.Fatalf("still open is not first (%d, %d):\n%s", open, groups, n.body)
	}
	head := n.body[:groups]
	if !strings.Contains(head, "... and ") || strings.Count(head, "\n- ") < 10 {
		t.Errorf("still open section cut badly:\n%s", head)
	}
	if strings.Count(head, "\n- ") <= strings.Count(n.body[groups:], "\n- ") {
		t.Errorf("by host and rule kept more lines than still open:\n%s", n.body)
	}
	var data channels.GateNoticeData
	if err := json.Unmarshal([]byte(n.data), &data); err != nil || len(data.Holds) != strings.Count(head, "\n- ")-1 {
		t.Errorf("data lists %d holds, want the %d listed lines", len(data.Holds), strings.Count(head, "\n- ")-1)
	}
	if !strings.Contains(n.body, "Full list:") {
		t.Error("the link was cut")
	}
}

func TestSummaryListsLateReviewMiss(t *testing.T) {
	b := summaryRig(t)
	if err := b.bs.recordLateMiss(utc(2026, 12, 1, 7, 30, 0)); err != nil {
		t.Fatal(err)
	}
	if err := b.bs.recordLateMiss(utc(2026, 11, 1, 7, 30, 0)); err != nil { // before the period
		t.Fatal(err)
	}
	b.at(utc(2026, 12, 15, 9, 0, 0))
	b.tick()
	if len(b.notices.sent) != 1 || !strings.Contains(b.notices.sent[0].body, "1 missed run") {
		t.Fatalf("no late review miss in %+v", b.notices.sent)
	}
}

func TestSummaryContents(t *testing.T) {
	b := summaryRig(t)
	rule := b.rule(engine.TypeThreshold)
	// One held then paged late, one notified, one fail-open, one held still
	// open, owner feedback, and USD spent.
	_, e1, h1 := b.held(engine.SevWarning, "tg")
	if _, err := b.st.ReleaseHeldOf([]int64{h1}, channels.NewGateDecision{Decision: channels.GateNotify, Source: channels.GateSourceLateReview, Reason: "late"}, b.now); err != nil {
		t.Fatal(err)
	}
	late := b.decisionOf(e1)
	if _, err := b.st.AddGateFeedback(channels.NewGateFeedback{DecisionID: late.ID, Verdict: channels.VerdictNoise, Origin: channels.FeedbackOwner}, b.now); err != nil {
		t.Fatal(err)
	}
	ni, ne := b.issue(rule)
	b.decide(ni, ne, rule, channels.GateNotify, "tg")
	fi, fe := b.issue(rule)
	rows := b.gate(fi, fe, engine.EvRaised, false, "tg")
	if _, err := b.st.DecideGated([]int64{rows["tg"]}, channels.NewGateDecision{EventID: fe, IssueID: fi, RuleID: rule, Channels: []string{"tg"},
		Decision: channels.GateNotify, Reason: "no target", Source: channels.GateSourceFailOpen, Target: "runner-a"}, channels.StatusPending, b.now); err != nil {
		t.Fatal(err)
	}
	i2, _, h2 := b.held(engine.SevWarning, "tg")
	if _, err := b.st.AddGateFeedback(channels.NewGateFeedback{DecisionID: h2, Verdict: channels.VerdictOKHold, Origin: channels.FeedbackOwner}, b.now); err != nil {
		t.Fatal(err)
	}
	if _, err := b.st.AddGateFeedback(channels.NewGateFeedback{DecisionID: h2, Verdict: channels.VerdictOKHold, Origin: channels.FeedbackAIReview}, b.now); err != nil {
		t.Fatal(err)
	}
	if err := b.st.AddSpend("2026-11-20", "runner-a", "notify-gate", 1.4, 0, 0); err != nil {
		t.Fatal(err)
	}
	b.at(utc(2026, 12, 15, 9, 0, 0))
	b.tick()
	if len(b.notices.sent) != 1 {
		t.Fatalf("%d notices, want 1", len(b.notices.sent))
	}
	n := b.notices.sent[0]
	t.Logf("%s\n%s", n.title, n.body)
	if want := "Gate summary, 15 Nov to 15 Dec: 2 held, 1 still open, 3 paged, 1 fail-open"; n.title != want {
		t.Errorf("title %q, want %q", n.title, want)
	}
	for _, want := range []string{
		"Still open (held):\n- " + engine.LocalRef(i2) + " disk-0001 review failed (held ",
		"By host and rule:\n- node-a / rule threshold: 1 held",
		"Feedback: 1 fine to hold, 1 noise",
		"Late review: 1 late page (1 marked noise), 1 hold confirmed, 0 missed runs",
		"Gate health: ",
		"1 fail-open",
		"USD 1.40",
	} {
		if !strings.Contains(n.body, want) {
			t.Errorf("summary lacks %q:\n%s", want, n.body)
		}
	}
	if strings.Contains(n.body, "Suggestions") {
		t.Error("the suggestions section is phase 3 and must be left out")
	}
}

// On the first start nothing is sent: the first period begins at the latest
// due time and ends at the next one.
func TestSummaryFirstStartWaitsForTheNextDueTime(t *testing.T) {
	b := newBackstops(t)
	b.noLate()
	b.at(utc(2026, 12, 21, 10, 0, 0))
	b.tick()
	if len(b.notices.sent) != 0 {
		t.Fatalf("summary on the first start: %+v", b.notices.sent)
	}
	b.at(utc(2027, 1, 15, 9, 0, 0))
	b.tick()
	if len(b.notices.sent) != 1 || !strings.HasSuffix(b.notices.sent[0].title, "since 15 Dec") {
		t.Errorf("notices %+v, want one for 15 Dec to 15 Jan", b.notices.sent)
	}
}
