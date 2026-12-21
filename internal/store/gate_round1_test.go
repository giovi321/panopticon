package store

import (
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

// A hold that arrives after the deadline, before the outbox tick released
// the row, moves nothing: the next release pages the event.
func TestDecideGatedHoldPastDeadlineMovesNothing(t *testing.T) {
	s := openTemp(t)
	iss, ev := gateIssue(t, s, "fp", 0)
	until := gateT0.Add(150 * time.Second)
	ids := gatedRows(t, s, iss, ev, until, "tg")
	hold := channels.NewGateDecision{EventID: ev, IssueID: iss, Channels: []string{"tg"}, Decision: channels.GateHold, Source: channels.GateSourceAI}
	if n, err := s.DecideGated([]int64{ids["tg"]}, hold, channels.StatusHeld, until.Add(-time.Millisecond)); err != nil || n != 1 {
		t.Fatalf("hold before the deadline %d %v, want 1", n, err)
	}
	// Second row: a hold exactly at the deadline is too late.
	iss2, ev2 := gateIssue(t, s, "fp2", 0)
	ids2 := gatedRows(t, s, iss2, ev2, until, "tg")
	hold2 := hold
	hold2.EventID, hold2.IssueID = ev2, iss2
	n, err := s.DecideGated([]int64{ids2["tg"]}, hold2, channels.StatusHeld, until)
	if err != nil || n != 0 {
		t.Fatalf("hold at the deadline applied %d %v, want 0", n, err)
	}
	if st, _, _, _ := deliveryRow(t, s, ids2["tg"]); st != channels.StatusGated {
		t.Fatalf("status %s, want gated", st)
	}
	if got, err := s.ReleaseGatedPast(until); err != nil || len(got) != 1 || got[0] != ids2["tg"] {
		t.Fatalf("release %v %v", got, err)
	}
	if st, _, _, _ := deliveryRow(t, s, ids["tg"]); st != channels.StatusHeld {
		t.Errorf("hold one millisecond before the deadline: %s, want held", st)
	}
	// A notify at the deadline still applies: it pages, as the release would.
	iss3, ev3 := gateIssue(t, s, "fp3", 0)
	ids3 := gatedRows(t, s, iss3, ev3, until, "tg")
	note := channels.NewGateDecision{EventID: ev3, IssueID: iss3, Channels: []string{"tg"}, Decision: channels.GateNotify, Source: channels.GateSourceAI}
	if n, err := s.DecideGated([]int64{ids3["tg"]}, note, channels.StatusPending, until); err != nil || n != 1 {
		t.Errorf("notify at the deadline %d %v", n, err)
	}
}

// The timeout release pages, then the AI's late hold is stored unapplied:
// the issue is not held open, the hold is not counted, not listed open and
// not the issue's newest state.
func TestLateHoldAfterReleaseIsNotState(t *testing.T) {
	s := openTemp(t)
	iss, ev := gateIssue(t, s, "fp", 0)
	until := gateT0.Add(150 * time.Second)
	ids := gatedRows(t, s, iss, ev, until, "tg")
	if _, err := s.ReleaseGatedPast(until); err != nil {
		t.Fatal(err)
	}
	hold := channels.NewGateDecision{EventID: ev, IssueID: iss, Channels: []string{"tg"}, Decision: channels.GateHold, Source: channels.GateSourceAI, RunID: "r1"}
	if n, err := s.DecideGated([]int64{ids["tg"]}, hold, channels.StatusHeld, until.Add(time.Second)); err != nil || n != 0 {
		t.Fatalf("late hold %d %v", n, err)
	}
	all, _ := s.GateDecisions(channels.GateFilter{IssueID: iss})
	if len(all) != 2 || all[0].Applied || !all[1].Applied {
		t.Fatalf("decisions %+v, want the late hold stored unapplied", all)
	}
	if held, err := s.HeldOpen(until.Add(time.Hour)); err != nil || len(held) != 0 {
		t.Errorf("held open %v %v", held, err)
	}
	if n, err := s.HoldsSince(gateT0); err != nil || n != 0 {
		t.Errorf("holds since %d %v", n, err)
	}
	if got, _ := s.GateDecisions(channels.GateFilter{Open: true}); len(got) != 0 {
		t.Errorf("open %v", got)
	}
	_, last, ok, err := s.IssueGateState(iss)
	if err != nil || !ok || last.Source != channels.GateSourceFailOpen {
		t.Errorf("last %+v %v %v, want the fail-open release", last, ok, err)
	}
	// The run still counts against the budget.
	if n, _ := s.GateRunsToday("2026-12-20"); n != 1 {
		t.Errorf("runs %d, want 1", n)
	}
}

func heldEvent(t *testing.T, s *Store, fp string, chans ...string) (iss, ev, holdID int64, ids map[string]int64) {
	t.Helper()
	iss, ev = gateIssue(t, s, fp, 0)
	ids = gatedRows(t, s, iss, ev, gateT0.Add(150*time.Second), chans...)
	var list []int64
	for _, c := range chans {
		list = append(list, ids[c])
	}
	hold := channels.NewGateDecision{EventID: ev, IssueID: iss, Channels: chans, Decision: channels.GateHold, Source: channels.GateSourceAI}
	if n, err := s.DecideGated(list, hold, channels.StatusHeld, gateT0.Add(30*time.Second)); err != nil || n != len(chans) {
		t.Fatalf("hold %d %v", n, err)
	}
	_, _, _, holdID = deliveryRow(t, s, ids[chans[0]])
	return
}

func TestSecondReleaseStoresNothing(t *testing.T) {
	s := openTemp(t)
	iss, ev, _, ids := heldEvent(t, s, "fp", "tg")
	rel := channels.NewGateDecision{EventID: ev, IssueID: iss, Channels: []string{"tg"}, Decision: channels.GateNotify, Source: channels.GateSourceReleased}
	if n, err := s.ReleaseHeld([]int64{ids["tg"]}, rel, gateT0.Add(time.Hour)); err != nil || n != 1 {
		t.Fatalf("first %d %v", n, err)
	}
	if n, err := s.ReleaseHeld([]int64{ids["tg"]}, rel, gateT0.Add(2*time.Hour)); err != nil || n != 0 {
		t.Fatalf("second %d %v", n, err)
	}
	if all, _ := s.GateDecisions(channels.GateFilter{IssueID: iss, Source: channels.GateSourceReleased}); len(all) != 1 {
		t.Errorf("release decisions %d, want 1", len(all))
	}
}

func TestReleaseHeldOfDecision(t *testing.T) {
	s := openTemp(t)
	iss, ev, holdID, ids := heldEvent(t, s, "fp", "tg", "wh")
	_, _, _, otherIDs := heldEvent(t, s, "fp2", "tg")
	now := gateT0.Add(time.Hour)
	rel := channels.NewGateDecision{EventID: ev, IssueID: iss, Channels: []string{"tg", "wh"}, Decision: channels.GateNotify, Source: channels.GateSourceMaxHold}
	n, err := s.ReleaseHeldOf([]int64{holdID}, rel, now)
	if err != nil || n != 2 {
		t.Fatalf("released %d %v, want 2", n, err)
	}
	for _, c := range []string{"tg", "wh"} {
		st, next, _, dec := deliveryRow(t, s, ids[c])
		if st != channels.StatusPending || next != now.UnixMilli() || dec == holdID {
			t.Errorf("%s: %s next %d decision %d", c, st, next, dec)
		}
		d, ok, _ := s.GateDecision(dec)
		if !ok || d.Supersedes != holdID || !d.Applied {
			t.Errorf("%s: release decision %+v", c, d)
		}
	}
	if st, _, _, _ := deliveryRow(t, s, otherIDs["tg"]); st != channels.StatusHeld {
		t.Errorf("other issue's row %s, want held", st)
	}
	if n, err := s.ReleaseHeldOf([]int64{holdID}, rel, now); err != nil || n != 0 {
		t.Errorf("again %d %v", n, err)
	}
}

func TestDecideGatedChecksInput(t *testing.T) {
	s := openTemp(t)
	iss, ev := gateIssue(t, s, "fp", 0)
	ids := gatedRows(t, s, iss, ev, gateT0.Add(150*time.Second), "tg")
	_, ev2 := gateIssue(t, s, "fp2", 0)
	notify := channels.NewGateDecision{EventID: ev, IssueID: iss, Decision: channels.GateNotify, Source: channels.GateSourceAI}
	hold := notify
	hold.Decision = channels.GateHold
	if _, err := s.DecideGated([]int64{ids["tg"]}, notify, channels.StatusHeld, gateT0); err == nil {
		t.Error("notify with held accepted")
	}
	if _, err := s.DecideGated([]int64{ids["tg"]}, hold, channels.StatusPending, gateT0); err == nil {
		t.Error("hold with pending accepted")
	}
	wrong := hold
	wrong.EventID = ev2
	if _, err := s.DecideGated([]int64{ids["tg"]}, wrong, channels.StatusHeld, gateT0); err == nil {
		t.Error("a delivery of another event accepted")
	}
	if st, _, _, _ := deliveryRow(t, s, ids["tg"]); st != channels.StatusGated {
		t.Errorf("status %s after refused calls", st)
	}
	if all, _ := s.GateDecisions(channels.GateFilter{IssueID: iss}); len(all) != 0 {
		t.Errorf("refused calls stored %d decisions", len(all))
	}
}

// Bad dispatch input fails open: such a row is stored pending.
func TestCommitDispatchFailsOpenOnBadStatus(t *testing.T) {
	s := openTemp(t)
	iss, ev := gateIssue(t, s, "fp", 0)
	ds := []channels.NewDelivery{
		{IssueID: iss, EventID: ev, Channel: "a", Kind: engine.EvRaised, Status: "sent"},
		{IssueID: iss, EventID: ev, Channel: "b", Kind: engine.EvRaised, Status: channels.StatusGated},
		{IssueID: iss, EventID: ev, Channel: "c", Kind: engine.EvRaised, Status: channels.StatusHeld},
	}
	if err := s.CommitDispatch(ev, ds, nil, nil, nil, gateT0); err != nil {
		t.Fatal(err)
	}
	ids := deliveryIDs(t, s, iss)
	for _, c := range []string{"a", "b", "c"} {
		if st, next, _, _ := deliveryRow(t, s, ids[c]); st != channels.StatusPending || next != gateT0.UnixMilli() {
			t.Errorf("%s: %s, want pending", c, st)
		}
	}
}

func TestGatedDueDefaultLimitAndRuleType(t *testing.T) {
	s := openTemp(t)
	r, err := s.InsertRule(engine.Rule{Name: "down", Type: engine.TypeAvailability, Severity: engine.SevCritical, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	iss, ev := gateIssue(t, s, "fp", r.ID)
	gatedRows(t, s, iss, ev, gateT0.Add(time.Minute), "tg")
	got, err := s.GatedDue(gateT0, 0)
	if err != nil || len(got) != 1 || got[0].RuleType != engine.TypeAvailability {
		t.Errorf("due %+v %v", got, err)
	}
}

// FirstHold is the first hold since the issue's last page: a release
// followed by a new hold starts a new held stretch.
func TestHeldOpenFirstHoldSinceLastPage(t *testing.T) {
	s := openTemp(t)
	iss, ev, _, ids := heldEvent(t, s, "fp", "tg")
	rel := channels.NewGateDecision{EventID: ev, IssueID: iss, Channels: []string{"tg"}, Decision: channels.GateNotify, Source: channels.GateSourceLateReview}
	if _, err := s.ReleaseHeld([]int64{ids["tg"]}, rel, gateT0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	worse := channels.NewGateDecision{EventID: ev + 1000, IssueID: iss, Decision: channels.GateHold, Source: channels.GateSourceRule}
	if err := s.CommitDispatch(ev, nil, nil, nil, []channels.NewGateDecision{worse}, gateT0.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	held, err := s.HeldOpen(gateT0.Add(3 * time.Hour))
	if err != nil || len(held) != 1 {
		t.Fatalf("held %v %v", held, err)
	}
	if !held[0].FirstHoldAt.Equal(gateT0.Add(2 * time.Hour)) {
		t.Errorf("first hold at %v, want the hold after the release", held[0].FirstHoldAt)
	}
}

func TestGateDecisionsBeforeID(t *testing.T) {
	s := openTemp(t)
	iss, ev := gateIssue(t, s, "fp", 0)
	for i := 0; i < 3; i++ {
		gs := []channels.NewGateDecision{{EventID: ev, IssueID: iss, Decision: channels.GateNotify, Source: channels.GateSourceRule}}
		if err := s.CommitDispatch(ev, nil, nil, nil, gs, gateT0); err != nil {
			t.Fatal(err)
		}
	}
	all, _ := s.GateDecisions(channels.GateFilter{})
	page, err := s.GateDecisions(channels.GateFilter{BeforeID: all[0].ID, Limit: 1})
	if err != nil || len(page) != 1 || page[0].ID != all[1].ID {
		t.Errorf("page %v %v", page, err)
	}
}

// A used one-shot button keeps its token: the retried send carries a button
// that answers "used".
func TestMintActionKeepsUsedOneShot(t *testing.T) {
	s := openTemp(t)
	a := channels.TelegramAction{Action: channels.ActionPageMe, Channel: "tg", DecisionID: 3, NoticeID: 8, OneShot: true,
		Created: gateT0, Expires: gateT0.Add(30 * 24 * time.Hour), Token: "chosen-by-caller"}
	tok, err := s.MintAction(a)
	if err != nil || tok == "chosen-by-caller" || len(tok) != 22 {
		t.Fatalf("token %q %v, want a generated one", tok, err)
	}
	if _, res, _ := s.UseAction(tok, gateT0.Add(time.Minute), "42"); res != channels.UseOK {
		t.Fatalf("first press %s", res)
	}
	a.Created = gateT0.Add(2 * time.Minute)
	again, err := s.MintAction(a)
	if err != nil || again != tok {
		t.Errorf("retry minted %q, want the used token %q", again, tok)
	}
	if _, res, _ := s.UseAction(again, gateT0.Add(3*time.Minute), "42"); res != channels.UseUsed {
		t.Errorf("press on the retried button %s, want used", res)
	}
}
