package gate

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

// setState writes an issue's state.
func (b *bsRig) setState(issue int64, state string) {
	b.t.Helper()
	p, _, err := b.st.Issue(issue)
	if err != nil {
		b.t.Fatal(err)
	}
	p.State = state
	if state == engine.StateResolved {
		p.Resolved = b.now
	}
	if err := b.st.UpdateIssue(p); err != nil {
		b.t.Fatal(err)
	}
}

// follow holds a later event of the issue as Dispatch does for the
// recovery of a held issue: a hold with source follow.
func (b *bsRig) follow(issue, rule int64, kind string) (ev, hold int64) {
	b.t.Helper()
	ev = b.event(issue, kind)
	rows := b.gate(issue, ev, kind, false, "tg")
	if _, err := b.st.DecideGated([]int64{rows["tg"]}, channels.NewGateDecision{EventID: ev, IssueID: issue, RuleID: rule, Channels: []string{"tg"},
		Decision: channels.GateHold, Reason: "recovery of a held issue", Source: channels.GateSourceFollow}, channels.StatusHeld, b.now); err != nil {
		b.t.Fatal(err)
	}
	return ev, b.decisionOf(ev).ID
}

// I1: the never exemption comes from the rule's mode, whatever event came
// last; a later held better (source follow) does not lift it.
func TestNeverRuleIssueWithBetterIsLeftAlone(t *testing.T) {
	b := newBackstops(t)
	start := b.now
	b.cfg.LateCriticalEvery = 0
	b.lateAnswer(nil)
	r, err := b.st.InsertRule(engine.Rule{Name: "never rule", Type: engine.TypeThreshold, Raise: "value < 0", Severity: "warning", Enabled: true, Gate: engine.GateNever})
	if err != nil {
		t.Fatal(err)
	}
	issue, ev := b.issue(r.ID)
	rows := b.gate(issue, ev, engine.EvRaised, false, "tg")
	if _, err := b.st.DecideGated([]int64{rows["tg"]}, channels.NewGateDecision{EventID: ev, IssueID: issue, RuleID: r.ID, Channels: []string{"tg"},
		Decision: channels.GateHold, Reason: "rule gate mode is never", Source: channels.GateSourceRule}, channels.StatusHeld, b.now); err != nil {
		t.Fatal(err)
	}
	b.advance(time.Hour)
	b.follow(issue, r.ID, engine.EvBetter)
	b.at(start.Add(100 * time.Hour))
	b.tick()
	if st := b.statusOf(issue, ev, "tg"); st != channels.StatusHeld {
		t.Errorf("never-rule row is %s at 100 h, want held", st)
	}
	if b.run.count() != 0 {
		t.Errorf("the late review asked about a never-rule issue")
	}
}

// I1: the late review judges the gate's own hold, not the recovery's follow
// hold that came after it.
func TestLateReviewReadsTheAIHoldNotTheFollowHold(t *testing.T) {
	for _, resolved := range []bool{false, true} {
		t.Run(fmt.Sprint("resolved=", resolved), func(t *testing.T) {
			b := newBackstops(t)
			b.cfg.LateCriticalEvery = 0
			b.at(time.Date(2026, 12, 20, 14, 2, 0, 0, time.UTC))
			issue, ev, hold := b.held(engine.SevWarning, "tg")
			b.advance(time.Hour)
			kind := engine.EvBetter
			if resolved {
				kind = engine.EvRecovered
			}
			_, fhold := b.follow(issue, b.decisionOf(ev).RuleID, kind)
			if resolved {
				b.setState(issue, engine.StateResolved)
			}
			b.setMeta(MetaLateLast, time.Date(2026, 12, 20, 7, 30, 0, 0, time.UTC))
			b.lateAnswer(map[int64]string{hold: LatePage})
			b.at(time.Date(2026, 12, 21, 7, 30, 0, 0, time.UTC))
			b.tick()
			if b.run.count() != 1 {
				t.Fatalf("%d requests, want 1", b.run.count())
			}
			if ids := b.run.calls[0].ids(); len(ids) != 1 || ids[0] != hold {
				t.Errorf("asked %v, want the AI hold %d (not the follow hold %d)", ids, hold, fhold)
			}
			if fs := b.feedback(fhold); len(fs) != 0 {
				t.Errorf("verdict stored on the follow hold: %+v", fs)
			}
			if !resolved {
				d := b.decisions(issue)[0]
				if d.Source != channels.GateSourceLateReview || !strings.Contains(d.Reason, "because sibling noise") {
					t.Errorf("newest decision %+v, want a late page naming the AI's reason", d)
				}
			}
		})
	}
}

// I2: a snoozed or ignored held issue is not paged by the maximum hold nor
// read by the late review; once the snooze ends, the cap pages at once.
func TestBackstopsSkipSnoozedAndIgnored(t *testing.T) {
	b := newBackstops(t)
	start := b.now
	b.cfg.LateCriticalEvery = 0
	b.lateAnswer(nil)
	si, se, _ := b.held(engine.SevWarning, "tg")
	ii, ie, _ := b.held(engine.SevWarning, "tg")
	b.at(start.Add(10 * time.Hour))
	b.setState(si, engine.StateSnoozed)
	b.setState(ii, engine.StateIgnored)
	b.at(start.Add(72 * time.Hour))
	b.tick()
	for _, c := range []struct{ issue, ev int64 }{{si, se}, {ii, ie}} {
		if st := b.statusOf(c.issue, c.ev, "tg"); st != channels.StatusHeld {
			t.Errorf("issue %d row is %s at 72 h, want held", c.issue, st)
		}
	}
	if b.run.count() != 0 {
		t.Errorf("the late review asked about snoozed or ignored issues: %d requests", b.run.count())
	}
	b.at(start.Add(80 * time.Hour))
	b.setState(si, engine.StateOpen)
	b.setMeta(MetaLateLast, b.now.Add(1000*time.Hour))
	b.tick()
	if st := b.statusOf(si, se, "tg"); st != channels.StatusPending {
		t.Errorf("row is %s after the snooze ended, want pending", st)
	}
}

// I3: a run with more open holds than one request takes is split; the
// newest hold is reviewed at the next 07:30.
func TestLateReviewSplitsLargeRuns(t *testing.T) {
	b := newBackstops(t)
	b.cfg.LateCriticalEvery = 0
	b.cfg.MaxBundleBytes = 400000
	b.at(time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC))
	var holds []int64
	for i := 0; i < 45; i++ {
		_, _, h := b.held(engine.SevWarning, "tg")
		holds = append(holds, h)
		b.advance(time.Minute)
	}
	b.setMeta(MetaLateLast, time.Date(2026, 12, 20, 7, 30, 0, 0, time.UTC))
	b.lateAnswer(nil)
	b.at(time.Date(2026, 12, 21, 7, 30, 0, 0, time.UTC))
	b.tick()
	if b.run.count() != 1 {
		t.Fatalf("%d requests in the first tick, want 1 (one request per tick)", b.run.count())
	}
	b.at(time.Date(2026, 12, 21, 7, 30, 30, 0, time.UTC))
	b.tick()
	if b.run.count() != 2 {
		t.Fatalf("%d requests for 45 holds after two ticks, want 2", b.run.count())
	}
	b.at(time.Date(2026, 12, 21, 7, 31, 0, 0, time.UTC))
	b.tick()
	if b.run.count() != 2 {
		t.Fatalf("%d requests after the run finished, want 2", b.run.count())
	}
	if ids := b.run.calls[0].ids(); len(ids) != lateMaxItems || ids[0] != holds[44] {
		t.Errorf("first request %d ids starting %v, want %d starting with the newest hold %d", len(ids), ids[:1], lateMaxItems, holds[44])
	}
	for _, h := range holds {
		if fs := b.feedback(h); len(fs) != 1 {
			t.Errorf("hold %d has %d verdicts, want 1", h, len(fs))
		}
	}
}

// I3: a chunk that failed is tried again without asking again about the
// chunks that were answered.
func TestLateReviewRetryKeepsAnsweredChunks(t *testing.T) {
	b := newBackstops(t)
	b.cfg.LateCriticalEvery = 0
	b.cfg.MaxBundleBytes = 400000
	b.at(time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC))
	for i := 0; i < 45; i++ {
		b.held(engine.SevWarning, "tg")
	}
	b.setMeta(MetaLateLast, time.Date(2026, 12, 20, 7, 30, 0, 0, time.UTC))
	b.lateAnswer(nil)
	ok := b.run.fn
	b.run.fn = func(n int, c call) (ai.Answer, string, error) {
		if n == 2 {
			return ai.Answer{}, "", errTest
		}
		return ok(n, c)
	}
	b.at(time.Date(2026, 12, 21, 7, 30, 0, 0, time.UTC))
	b.tick() // first 40: answered
	b.at(time.Date(2026, 12, 21, 7, 30, 30, 0, time.UTC))
	b.tick() // last 5: the request fails
	b.at(time.Date(2026, 12, 21, 7, 40, 29, 0, time.UTC))
	b.tick()
	if b.run.count() != 2 {
		t.Fatalf("%d requests before the retry is due, want 2", b.run.count())
	}
	b.at(time.Date(2026, 12, 21, 7, 40, 30, 0, time.UTC))
	b.tick()
	if b.run.count() != 3 || len(b.run.calls[2].ids()) != 5 {
		t.Fatalf("%d requests, the retry asked %d ids, want 3 requests and 5 ids", b.run.count(), len(b.run.calls[len(b.run.calls)-1].ids()))
	}
	b.at(time.Date(2026, 12, 21, 7, 50, 0, 0, time.UTC))
	b.tick()
	if b.run.count() != 3 {
		t.Errorf("%d requests after the run finished, want 3", b.run.count())
	}
}

// M10: an issue that resolved while the request ran gets the verdict only.
func TestLatePageAfterResolveDuringRequest(t *testing.T) {
	b := newBackstops(t)
	b.cfg.LateCriticalEvery = 0
	b.at(time.Date(2026, 12, 20, 22, 0, 0, 0, time.UTC))
	issue, ev, hold := b.held(engine.SevWarning, "tg")
	b.setMeta(MetaLateLast, time.Date(2026, 12, 20, 7, 30, 0, 0, time.UTC))
	b.lateAnswer(map[int64]string{hold: LatePage})
	answer := b.run.fn
	b.run.fn = func(n int, c call) (ai.Answer, string, error) {
		b.setState(issue, engine.StateResolved)
		return answer(n, c)
	}
	b.at(time.Date(2026, 12, 21, 7, 30, 0, 0, time.UTC))
	b.tick()
	if st := b.statusOf(issue, ev, "tg"); st != channels.StatusHeld {
		t.Errorf("row of an issue resolved during the request is %s, want held", st)
	}
	if fs := b.feedback(hold); len(fs) != 1 || fs[0].Verdict != channels.VerdictMissed {
		t.Errorf("feedback %+v, want missed", fs)
	}
}

// M3: recoveries of held issues (follow holds) do not count toward the
// alarm.
func TestAlarmCountsOnlyAIHolds(t *testing.T) {
	b := newBackstops(t)
	b.noLate()
	issue, ev, _ := b.held(engine.SevWarning, "tg")
	rule := b.decisionOf(ev).RuleID
	for i := 0; i < 11; i++ {
		b.follow(issue, rule, engine.EvBetter)
	}
	b.tick()
	if len(b.notices.sent) != 0 {
		t.Errorf("alarm from follow holds: %+v", b.notices.sent)
	}
}

// I5: a late-review "missed" that sent no page is reported in the summary.
func TestSummaryListsLatePagesNotSent(t *testing.T) {
	b := summaryRig(t)
	issue, _, hold := b.held(engine.SevWarning, "tg")
	b.setState(issue, engine.StateResolved)
	if _, err := b.st.AddGateFeedback(channels.NewGateFeedback{DecisionID: hold, Verdict: channels.VerdictMissed, Origin: channels.FeedbackAIReview}, b.now); err != nil {
		t.Fatal(err)
	}
	b.at(utc(2026, 12, 15, 9, 0, 0))
	b.tick()
	if len(b.notices.sent) != 1 {
		t.Fatalf("%d notices", len(b.notices.sent))
	}
	if want := "1 late page not sent (resolved first): " + engine.LocalRef(issue); !strings.Contains(b.notices.sent[0].body, want) {
		t.Errorf("summary lacks %q:\n%s", want, b.notices.sent[0].body)
	}
}

// M5: a summary channel that does not exist is skipped with a warning; the
// summary counts as sent to the others and is not tried again.
func TestSummarySkippedChannelIsNotAFailure(t *testing.T) {
	b := summaryRig(t)
	b.cfg.SummaryChannels = []string{"gone", "tg"}
	b.notices.err = &channels.SkippedChannelsError{IDs: []string{"gone"}}
	b.at(utc(2026, 12, 15, 9, 0, 0))
	b.tick()
	if last, _ := b.bs.metaTime(MetaSummaryLast); !last.Equal(b.now) {
		t.Errorf("period not marked done after a skipped channel: %v", last)
	}
}

// R1-2: a long late review run sends one request per tick, so the maximum
// hold runs between its requests.
func TestMaxHoldRunsBetweenLateReviewRequests(t *testing.T) {
	b := newBackstops(t)
	b.cfg.LateCriticalEvery = 0
	b.cfg.MaxBundleBytes = 400000
	b.at(time.Date(2026, 12, 18, 7, 0, 0, 0, time.UTC))
	ci, ce, _ := b.held(engine.SevCritical, "tg") // past its 12 h cap by the review
	b.at(time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC))
	for i := 0; i < 45; i++ {
		b.held(engine.SevWarning, "tg")
	}
	b.setMeta(MetaLateLast, time.Date(2026, 12, 20, 7, 30, 0, 0, time.UTC))
	b.lateAnswer(nil)
	// The critical issue is snoozed so far: the cap waits for it.
	b.setState(ci, engine.StateSnoozed)
	b.at(time.Date(2026, 12, 21, 7, 30, 0, 0, time.UTC))
	b.tick()
	if b.run.count() != 1 {
		t.Fatalf("%d requests in one tick, want 1", b.run.count())
	}
	// Its snooze ends while the run has a request left: the next tick pages
	// it before the run's next request.
	b.setState(ci, engine.StateOpen)
	answer := b.run.fn
	b.run.fn = func(n int, c call) (ai.Answer, string, error) {
		if st := b.statusOf(ci, ce, "tg"); st != channels.StatusPending {
			t.Errorf("request %d sent before the maximum hold paged (row %s)", n, st)
		}
		return answer(n, c)
	}
	b.at(time.Date(2026, 12, 21, 7, 30, 30, 0, time.UTC))
	b.tick()
	if b.run.count() != 2 {
		t.Errorf("%d requests, want 2", b.run.count())
	}
}
