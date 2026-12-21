package gate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

// bsRig is the worker rig with the backstops on the same store and clock.
type bsRig struct {
	*rig
	bs      *Backstops
	notices *fakeNotices
}

// fakeNotices records the notices the backstops queue.
type fakeNotices struct {
	sent []sentNotice
	err  error
}

type sentNotice struct {
	to                           []string
	kind, title, body, ref, data string
}

func (f *fakeNotices) GateNotice(to []string, kind, title, body, ref, data string) error {
	if f.err != nil {
		return f.err
	}
	f.sent = append(f.sent, sentNotice{to: to, kind: kind, title: title, body: body, ref: ref, data: data})
	return nil
}

func backstopConfig() Config {
	c := testConfig()
	c.LateAt, c.LateCriticalEvery = "07:30", time.Hour
	c.MaxHold, c.MaxHoldCritical = 72*time.Hour, 12*time.Hour
	c.HoldAlarmPerHour = 10
	c.SummaryDay, c.SummaryAt, c.SummarySendEmpty = 15, "09:00", true
	c.PublicURL = "https://panopticon.example.org"
	return c
}

func newBackstops(t *testing.T) *bsRig {
	t.Helper()
	g := newRig(t)
	g.cfg = backstopConfig()
	b := &bsRig{rig: g, notices: &fakeNotices{}}
	b.bs = b.restart()
	return b
}

// restart is a fresh Backstops on the same store, as after a process
// restart: nothing is kept but the store.
func (b *bsRig) restart() *Backstops {
	return &Backstops{Svc: b.svc, Store: b.st, Notices: b.notices, Config: func() Config { return b.cfg }, Now: func() time.Time { return b.now }}
}

func (b *bsRig) tick() { b.bs.Tick(context.Background()) }

func (b *bsRig) at(t time.Time) { b.now = t }

// held stores an open issue of severity sev with its raised event gated on
// the channels and held by the gate, and returns the issue, the event and
// the hold decision.
func (b *bsRig) held(sev string, chans ...string) (issue, ev, hold int64) {
	b.t.Helper()
	rule := b.rule(engine.TypeThreshold)
	fpSeq++
	p, err := b.st.InsertIssue(engine.Issue{Fingerprint: fmt.Sprintf("fp-%d", fpSeq), Node: "node-a", Root: "node-a", Title: "disk-0001 review failed",
		State: engine.StateOpen, Severity: sev, RuleID: rule, Opened: b.now},
		engine.Event{At: b.now, Kind: engine.EvRaised, Who: "core", Text: "review failed"})
	if err != nil {
		b.t.Fatal(err)
	}
	issue, ev = p.ID, b.lastEvent(p.ID)
	hold = b.decide(issue, ev, rule, channels.GateHold, chans...)
	return issue, ev, hold
}

// decide gates the event on the channels and stores the decision.
func (b *bsRig) decide(issue, ev, rule int64, decision string, chans ...string) int64 {
	b.t.Helper()
	rows := b.gate(issue, ev, engine.EvRaised, false, chans...)
	var ids []int64
	for _, c := range chans {
		ids = append(ids, rows[c])
	}
	status := channels.StatusHeld
	if decision == channels.GateNotify {
		status = channels.StatusPending
	}
	if _, err := b.st.DecideGated(ids, channels.NewGateDecision{EventID: ev, IssueID: issue, RuleID: rule, Channels: chans,
		Decision: decision, Reason: "sibling noise", Source: channels.GateSourceAI}, status, b.now); err != nil {
		b.t.Fatal(err)
	}
	return b.decisionOf(ev).ID
}

// lateAnswer makes the fake router answer every decision id of a request
// with verdicts[id], or hold_ok when absent.
func (b *bsRig) lateAnswer(verdicts map[int64]string) {
	b.run.fn = func(n int, c call) (ai.Answer, string, error) {
		var items []map[string]any
		for _, id := range c.ids() {
			v := verdicts[id]
			if v == "" {
				v = LateHoldOK
			}
			items = append(items, map[string]any{"event": id, "decision": v, "reason": fmt.Sprintf("late %d", id)})
		}
		for id, v := range verdicts {
			if !contains(c.ids(), id) {
				items = append(items, map[string]any{"event": id, "decision": v, "reason": "not asked"})
			}
		}
		raw, _ := json.Marshal(items)
		cost := 0.02
		return ai.Answer{Status: ai.StatusOK, Text: string(raw), Model: "test-model", CostUSD: &cost}, "runner", nil
	}
}

func contains(ids []int64, id int64) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

func (b *bsRig) setMeta(key string, t time.Time) {
	b.t.Helper()
	if err := b.st.SetMeta(key, fmt.Sprint(t.UnixMilli())); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bsRig) feedback(decision int64) []channels.GateFeedback {
	b.t.Helper()
	fs, err := b.st.GateFeedbackOf(decision)
	if err != nil {
		b.t.Fatal(err)
	}
	return fs
}

func localZone(t *testing.T) *time.Location {
	t.Helper()
	return time.FixedZone("UTC+1", 3600)
}

func TestLateReviewRunsAt0730Local(t *testing.T) {
	b := newBackstops(t)
	loc := localZone(t)
	b.cfg.Zone = loc
	b.cfg.LateCriticalEvery = 0
	b.at(time.Date(2026, 12, 20, 22, 0, 0, 0, loc))
	_, _, hold := b.held(engine.SevWarning, "tg")
	b.setMeta(MetaLateLast, time.Date(2026, 12, 20, 7, 30, 0, 0, loc))
	b.lateAnswer(nil)

	b.at(time.Date(2026, 12, 21, 7, 29, 59, 0, loc)) // 06:29:59 UTC
	b.tick()
	if b.run.count() != 0 {
		t.Fatalf("%d requests one second before 07:30 local, want 0", b.run.count())
	}
	b.at(time.Date(2026, 12, 21, 7, 30, 0, 0, loc))
	b.tick()
	if b.run.count() != 1 {
		t.Fatalf("%d requests at 07:30 local, want 1", b.run.count())
	}
	c := b.run.calls[0]
	if c.req.Fields["mode"] != "late_review" {
		t.Errorf("mode %v, want late_review", c.req.Fields["mode"])
	}
	if ids := c.ids(); len(ids) != 1 || ids[0] != hold {
		t.Errorf("ids %v, want the hold decision %d", ids, hold)
	}
	if !strings.Contains(c.req.Fields["bundle"].(string), fmt.Sprintf("## Decision %d", hold)) {
		t.Errorf("bundle has no section for decision %d", hold)
	}
	fs := b.feedback(hold)
	if len(fs) != 1 || fs[0].Verdict != channels.VerdictOKHold || fs[0].Origin != channels.FeedbackAIReview {
		t.Errorf("feedback %+v, want one ok_hold from ai_review", fs)
	}
	// A late review that pages nothing still spends a run of the day.
	if n, err := b.st.GateRunsToday(UTCDay(b.now)); err != nil || n != 1 {
		t.Errorf("runs today %d (%v), want 1", n, err)
	}
}

func TestLateReviewOncePerDayAfterRestart(t *testing.T) {
	b := newBackstops(t)
	b.cfg.LateCriticalEvery = 0
	b.at(time.Date(2026, 12, 20, 22, 0, 0, 0, time.UTC))
	b.held(engine.SevWarning, "tg")
	b.setMeta(MetaLateLast, time.Date(2026, 12, 20, 7, 30, 0, 0, time.UTC))
	b.lateAnswer(nil)

	b.at(time.Date(2026, 12, 21, 7, 30, 0, 0, time.UTC))
	b.tick()
	if b.run.count() != 1 {
		t.Fatalf("%d requests at 07:30, want 1", b.run.count())
	}
	b.bs = b.restart()
	for _, at := range []time.Time{time.Date(2026, 12, 21, 7, 31, 0, 0, time.UTC), time.Date(2026, 12, 21, 23, 59, 0, 0, time.UTC)} {
		b.at(at)
		b.tick()
	}
	if b.run.count() != 1 {
		t.Fatalf("%d requests after a restart on the same day, want 1", b.run.count())
	}
	b.at(time.Date(2026, 12, 22, 7, 30, 0, 0, time.UTC))
	b.tick()
	if b.run.count() != 2 {
		t.Fatalf("%d requests on the next day at 07:30, want 2", b.run.count())
	}

	// A run that did not finish is not marked: after a restart it runs again.
	b.run.fn = func(int, call) (ai.Answer, string, error) { return ai.Answer{}, "", errors.New("runner down") }
	b.at(time.Date(2026, 12, 23, 7, 30, 0, 0, time.UTC))
	b.tick()
	if b.run.count() != 3 {
		t.Fatalf("%d requests, want 3", b.run.count())
	}
	b.lateAnswer(nil)
	b.bs = b.restart()
	b.at(time.Date(2026, 12, 23, 7, 31, 0, 0, time.UTC))
	b.tick()
	if b.run.count() != 4 {
		t.Fatalf("%d requests after a restart following a failed run, want 4", b.run.count())
	}
}

func TestCriticalHoldsReviewedHourly(t *testing.T) {
	b := newBackstops(t)
	b.at(time.Date(2026, 12, 21, 10, 5, 0, 0, time.UTC))
	b.setMeta(MetaLateLast, time.Date(2026, 12, 21, 7, 30, 0, 0, time.UTC))
	b.setMeta(MetaLateCriticalLast, time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC))
	_, _, crit := b.held(engine.SevCritical, "tg")
	b.held(engine.SevWarning, "tg")
	b.lateAnswer(nil)

	b.at(time.Date(2026, 12, 21, 10, 59, 59, 0, time.UTC))
	b.tick()
	if b.run.count() != 0 {
		t.Fatalf("%d requests before the 11:00 pass, want 0", b.run.count())
	}
	b.at(time.Date(2026, 12, 21, 11, 0, 0, 0, time.UTC))
	b.tick()
	if b.run.count() != 1 {
		t.Fatalf("%d requests at 11:00, want 1", b.run.count())
	}
	if ids := b.run.calls[0].ids(); len(ids) != 1 || ids[0] != crit {
		t.Errorf("hourly pass asked %v, want only the critical hold %d", ids, crit)
	}
	// Reviewed once, the hold is left to the daily review and the cap.
	b.at(time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC))
	b.tick()
	if b.run.count() != 1 {
		t.Errorf("%d requests at 12:00 with nothing new, want 1", b.run.count())
	}
	// An issue that became critical after its hold is reviewed at the next
	// pass: the severity counts at review time.
	issue, _, hold := b.held(engine.SevWarning, "tg")
	p, _, err := b.st.Issue(issue)
	if err != nil {
		t.Fatal(err)
	}
	p.Severity = engine.SevCritical
	if err := b.st.UpdateIssue(p); err != nil {
		t.Fatal(err)
	}
	b.at(time.Date(2026, 12, 21, 13, 0, 0, 0, time.UTC))
	b.tick()
	if b.run.count() != 2 || !contains(b.run.calls[1].ids(), hold) {
		t.Errorf("the hold of an issue now critical was not reviewed at 13:00: %d requests", b.run.count())
	}
}

func TestLatePageReleasesAndStoresAIReviewFeedback(t *testing.T) {
	b := newBackstops(t)
	b.cfg.LateCriticalEvery = 0
	b.at(time.Date(2026, 12, 20, 14, 2, 0, 0, time.UTC))
	issue, ev, hold := b.held(engine.SevWarning, "tg", "hook")
	b.setMeta(MetaLateLast, time.Date(2026, 12, 20, 7, 30, 0, 0, time.UTC))
	b.lateAnswer(map[int64]string{hold: LatePage})

	b.at(time.Date(2026, 12, 21, 7, 30, 0, 0, time.UTC))
	b.tick()
	for _, ch := range []string{"tg", "hook"} {
		if st := b.statusOf(issue, ev, ch); st != channels.StatusPending {
			t.Errorf("%s row is %s after a late page, want pending", ch, st)
		}
	}
	ds := b.decisions(issue)
	if len(ds) != 2 {
		t.Fatalf("decisions %+v, want the hold and one release", ds)
	}
	rel := ds[0]
	if rel.Decision != channels.GateNotify || rel.Source != channels.GateSourceLateReview || rel.Supersedes != hold {
		t.Errorf("release %+v, want a late_review notify superseding %d", rel, hold)
	}
	if want := "late " + fmt.Sprint(hold); rel.Reason != want {
		t.Errorf("reason %q, want %q", rel.Reason, want)
	}
	fs := b.feedback(hold)
	if len(fs) != 1 || fs[0].Verdict != channels.VerdictMissed || fs[0].Origin != channels.FeedbackAIReview {
		t.Errorf("feedback %+v, want one missed from ai_review", fs)
	}
	if n, _ := b.st.GateRunsToday(UTCDay(b.now)); n != 1 {
		t.Errorf("runs today %d, want 1", n)
	}
	held, err := b.st.HeldOpen(b.now)
	if err != nil || len(held) != 0 {
		t.Errorf("held open %+v (%v), want none", held, err)
	}
}

func TestLateReviewRetriesFor6h(t *testing.T) {
	b := newBackstops(t)
	b.cfg.LateCriticalEvery = 0
	b.at(time.Date(2026, 12, 20, 22, 0, 0, 0, time.UTC))
	b.held(engine.SevWarning, "tg")
	b.setMeta(MetaLateLast, time.Date(2026, 12, 20, 7, 30, 0, 0, time.UTC))
	b.run.fn = func(int, call) (ai.Answer, string, error) {
		return ai.Answer{}, "", &ai.RunError{Why: []string{"runner: down", "api: down"}}
	}

	day := func(h, m, s int) time.Time { return time.Date(2026, 12, 21, h, m, s, 0, time.UTC) }
	steps := []struct {
		at   time.Time
		want int
	}{
		{day(7, 30, 0), 1},
		{day(7, 39, 59), 1}, // retries are spaced
		{day(7, 40, 0), 2},
		{day(13, 29, 59), 3}, // still inside the 6 h
		{day(13, 30, 0), 3},  // 6 h after the due time: a miss, no more tries
		{day(13, 40, 0), 3},
		{day(23, 0, 0), 3},
	}
	for _, s := range steps {
		b.at(s.at)
		b.tick()
		if b.run.count() != s.want {
			t.Fatalf("at %s: %d requests, want %d", s.at.Format("15:04:05"), b.run.count(), s.want)
		}
	}
	misses, err := b.bs.lateMisses()
	if err != nil || len(misses) != 1 || !misses[0].Equal(day(7, 30, 0)) {
		t.Errorf("misses %v (%v), want the 07:30 run", misses, err)
	}
	// The next day runs again.
	b.lateAnswer(nil)
	b.at(time.Date(2026, 12, 22, 7, 30, 0, 0, time.UTC))
	b.tick()
	if b.run.count() != 4 {
		t.Errorf("%d requests the next day, want 4", b.run.count())
	}
}

func TestLateReviewNeverHoldsNotified(t *testing.T) {
	b := newBackstops(t)
	b.cfg.LateCriticalEvery = 0
	b.at(time.Date(2026, 12, 20, 22, 0, 0, 0, time.UTC))
	rule := b.rule(engine.TypeThreshold)
	ni, ne := b.issue(rule)
	notified := b.decide(ni, ne, rule, channels.GateNotify, "tg")
	_, _, hold := b.held(engine.SevWarning, "tg")
	b.setMeta(MetaLateLast, time.Date(2026, 12, 20, 7, 30, 0, 0, time.UTC))
	// The answer names the notified decision too, as hold_ok and late_page.
	b.lateAnswer(map[int64]string{hold: LateHoldOK, notified: LatePage})

	b.at(time.Date(2026, 12, 21, 7, 30, 0, 0, time.UTC))
	b.tick()
	if b.run.count() != 1 {
		t.Fatalf("%d requests, want 1", b.run.count())
	}
	if contains(b.run.calls[0].ids(), notified) {
		t.Errorf("the notified decision %d was sent to the late review", notified)
	}
	if ds := b.decisions(ni); len(ds) != 1 || ds[0].ID != notified {
		t.Errorf("notified issue decisions %+v, want only the notify", ds)
	}
	if st := b.statusOf(ni, ne, "tg"); st != channels.StatusPending {
		t.Errorf("notified row is %s, want pending", st)
	}
	if fs := b.feedback(notified); len(fs) != 0 {
		t.Errorf("feedback on the notified decision: %+v", fs)
	}
	all, err := b.st.GateDecisions(channels.GateFilter{Source: channels.GateSourceLateReview})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range all {
		if d.Decision != channels.GateNotify {
			t.Errorf("late review stored a %s", d.Decision)
		}
	}
}

// The late review runs during a pause: it only adds pages, and holds made
// before the pause still need it.
func TestLateReviewRunsDuringAPause(t *testing.T) {
	b := newBackstops(t)
	b.cfg.LateCriticalEvery = 0
	b.at(time.Date(2026, 12, 20, 22, 0, 0, 0, time.UTC))
	b.held(engine.SevWarning, "tg")
	b.setMeta(MetaLateLast, time.Date(2026, 12, 20, 7, 30, 0, 0, time.UTC))
	b.lateAnswer(nil)
	b.cfg.PausedUntil = time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC)

	b.at(time.Date(2026, 12, 21, 7, 29, 59, 0, time.UTC))
	b.tick()
	if b.run.count() != 0 {
		t.Fatalf("%d requests before 07:30, want 0", b.run.count())
	}
	b.at(time.Date(2026, 12, 21, 7, 30, 0, 0, time.UTC))
	b.tick()
	if b.run.count() != 1 {
		t.Fatalf("%d requests at 07:30 during a pause, want 1", b.run.count())
	}
}

// The daily review also reads holds since the last run on issues that have
// resolved; a late page there stores the verdict and sends nothing.
func TestLateReviewOfResolvedIssueStoresVerdictOnly(t *testing.T) {
	b := newBackstops(t)
	b.cfg.LateCriticalEvery = 0
	b.at(time.Date(2026, 12, 20, 22, 0, 0, 0, time.UTC))
	issue, ev, hold := b.held(engine.SevWarning, "tg")
	p, _, err := b.st.Issue(issue)
	if err != nil {
		t.Fatal(err)
	}
	p.State, p.Resolved = engine.StateResolved, b.now
	if err := b.st.UpdateIssue(p); err != nil {
		t.Fatal(err)
	}
	b.setMeta(MetaLateLast, time.Date(2026, 12, 20, 7, 30, 0, 0, time.UTC))
	b.lateAnswer(map[int64]string{hold: LatePage})

	b.at(time.Date(2026, 12, 21, 7, 30, 0, 0, time.UTC))
	b.tick()
	if b.run.count() != 1 || !contains(b.run.calls[0].ids(), hold) {
		t.Fatalf("the hold of the resolved issue was not reviewed")
	}
	if st := b.statusOf(issue, ev, "tg"); st != channels.StatusHeld {
		t.Errorf("row of a resolved issue is %s, want held", st)
	}
	if fs := b.feedback(hold); len(fs) != 1 || fs[0].Verdict != channels.VerdictMissed {
		t.Errorf("feedback %+v, want missed", fs)
	}
}

func TestParseLate(t *testing.T) {
	text := "Here:\n```json\n[{\"event\": 5, \"decision\": \"LATE_PAGE\", \"reason\": \"still down\"}, {\"event\": 6, \"decision\": \"hold\"}, {\"event\": 7, \"decision\": \"hold_ok\"}, {\"event\": 7, \"decision\": \"hold_ok\"}, {\"event\": 99, \"decision\": \"late_page\"}]\n```"
	got, err := ParseLate(text, []int64{5, 6, 7, 8})
	if err != nil {
		t.Fatal(err)
	}
	if a := got[5]; a.Err != nil || a.Verdict != LatePage || a.Reason != "still down" {
		t.Errorf("5: %+v", a)
	}
	for _, id := range []int64{6, 7, 8} {
		if got[id].Err == nil {
			t.Errorf("%d: want an error, got %+v", id, got[id])
		}
	}
	if _, ok := got[99]; ok {
		t.Error("an id not asked was kept")
	}
	if _, err := ParseLate("no array", []int64{1}); err == nil {
		t.Error("garbage reply read")
	}
}

var errTest = errors.New("test failure")

func itoa(n int64) string { return fmt.Sprint(n) }

// A late page reads "Late page: held at T because R; now: X" once: the
// release stores only the AI's reason, and the page line adds the rest from
// the hold it supersedes.
func TestLatePageLineIsNotRepeated(t *testing.T) {
	b := newBackstops(t)
	b.cfg.LateCriticalEvery = 0
	b.at(time.Date(2026, 12, 20, 14, 2, 0, 0, time.UTC))
	issue, _, hold := b.held(engine.SevWarning, "tg")
	b.setMeta(MetaLateLast, time.Date(2026, 12, 20, 7, 30, 0, 0, time.UTC))
	b.lateAnswer(map[int64]string{hold: LatePage})
	b.at(time.Date(2026, 12, 21, 7, 30, 0, 0, time.UTC))
	b.tick()

	rel := b.decisions(issue)[0]
	if rel.Source != channels.GateSourceLateReview {
		t.Fatalf("newest decision %+v, want the late review release", rel)
	}
	held, ok, err := b.st.GateDecision(rel.Supersedes)
	if err != nil || !ok {
		t.Fatalf("superseded hold: %v %v", ok, err)
	}
	// What the outbox's gateNote hands to the page.
	note := &channels.GateNote{DecisionID: rel.ID, Decision: rel.Decision, Source: rel.Source, Reason: rel.Reason,
		HeldAt: held.Created, HeldReason: held.Reason}
	line := channels.GateLine(note, b.now)
	want := fmt.Sprintf("Late page: held at 20 Dec 14:02 because sibling noise; now: late %d", hold)
	if line != want {
		t.Errorf("page line %q, want %q", line, want)
	}
}
