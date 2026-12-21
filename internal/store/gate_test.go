package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

var gateT0 = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

// gateIssue stores an open issue of rule ruleID with its raised event and
// returns the issue id and the event id.
func gateIssue(t *testing.T, s *Store, fp string, ruleID int64) (int64, int64) {
	t.Helper()
	p, err := s.InsertIssue(engine.Issue{Fingerprint: fp, Node: "node-a", Root: "node-a", Title: "x", State: engine.StateOpen,
		Severity: "warning", RuleID: ruleID, Opened: gateT0},
		engine.Event{At: gateT0, Kind: engine.EvRaised, Who: "core", Text: "r"})
	if err != nil {
		t.Fatal(err)
	}
	evs, err := s.EventsOf(p.ID, 1<<62)
	if err != nil || len(evs) == 0 {
		t.Fatalf("events %v %v", evs, err)
	}
	return p.ID, evs[len(evs)-1].ID
}

func deliveryRow(t *testing.T, s *Store, id int64) (status string, next, until, decision int64) {
	t.Helper()
	if err := s.db.QueryRow(`SELECT status, next_ms, gate_until_ms, gate_decision_id FROM deliveries WHERE id = ?`, id).
		Scan(&status, &next, &until, &decision); err != nil {
		t.Fatal(err)
	}
	return
}

func deliveryIDs(t *testing.T, s *Store, issueID int64) map[string]int64 {
	t.Helper()
	rs, err := s.Deliveries(issueID)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int64{}
	for _, r := range rs {
		out[r.Channel] = r.ID
	}
	return out
}

func gatedRows(t *testing.T, s *Store, issueID, eventID int64, until time.Time, chans ...string) map[string]int64 {
	t.Helper()
	var ds []channels.NewDelivery
	for _, c := range chans {
		ds = append(ds, channels.NewDelivery{IssueID: issueID, EventID: eventID, Channel: c, Kind: engine.EvRaised,
			Status: channels.StatusGated, GateUntil: until})
	}
	if err := s.CommitDispatch(eventID, ds, nil, nil, nil, gateT0); err != nil {
		t.Fatal(err)
	}
	return deliveryIDs(t, s, issueID)
}

func TestMigration0037AddsGateTables(t *testing.T) {
	s := openTemp(t)
	for _, tb := range []string{"gate_decisions", "gate_feedback", "telegram_actions"} {
		if n := countRows(t, s, `SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, tb); n != 1 {
			t.Errorf("table %s missing", tb)
		}
	}
	for _, c := range []struct{ table, col string }{
		{"deliveries", "gate_until_ms"}, {"deliveries", "gate_decision_id"}, {"rules", "gate"}, {"notices", "data"}, {"gate_decisions", "run_id"},
	} {
		if n := countRows(t, s, `SELECT count(*) FROM pragma_table_info(?) WHERE name = ?`, c.table, c.col); n != 1 {
			t.Errorf("column %s.%s missing", c.table, c.col)
		}
	}
	mustExec(t, s.db, `INSERT INTO rules (name, type, raise_cond, severity) VALUES ('r', 'threshold', 'value > 1', 'warning')`)
	var gate string
	if err := s.db.QueryRow(`SELECT gate FROM rules WHERE name = 'r'`).Scan(&gate); err != nil || gate != "ai" {
		t.Errorf("rules.gate default %q %v, want ai", gate, err)
	}
}

func TestMigration0037KeepsExistingRules(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.db")
	s := openAt(t, path, 36)
	t.Cleanup(func() { s.db.Close() })
	mustExec(t, s.db, `INSERT INTO rules (name, type, raise_cond, severity) VALUES ('old', 'threshold', 'value > 1', 'warning')`)
	if err := s.migrateTo(0); err != nil {
		t.Fatal(err)
	}
	var gate string
	if err := s.db.QueryRow(`SELECT gate FROM rules WHERE name = 'old'`).Scan(&gate); err != nil || gate != "ai" {
		t.Errorf("old rule gate %q %v, want ai", gate, err)
	}
}

func TestCommitDispatchStoresGatedRows(t *testing.T) {
	s := openTemp(t)
	iss, ev := gateIssue(t, s, "fp", 0)
	until := gateT0.Add(150 * time.Second)
	ds := []channels.NewDelivery{
		{IssueID: iss, EventID: ev, Channel: "tg", Kind: engine.EvRaised, Status: channels.StatusGated, GateUntil: until},
		{IssueID: iss, EventID: ev, Channel: "mq", Kind: engine.EvRaised},
	}
	if err := s.CommitDispatch(ev, ds, nil, nil, nil, gateT0); err != nil {
		t.Fatal(err)
	}
	ids := deliveryIDs(t, s, iss)
	if st, _, u, _ := deliveryRow(t, s, ids["tg"]); st != channels.StatusGated || u != until.UnixMilli() {
		t.Errorf("tg: %s until %d, want gated %d", st, u, until.UnixMilli())
	}
	if st, _, u, _ := deliveryRow(t, s, ids["mq"]); st != channels.StatusPending || u != 0 {
		t.Errorf("mq: %s until %d, want pending 0", st, u)
	}
}

func TestCommitDispatchStoresRuleDecisions(t *testing.T) {
	s := openTemp(t)
	iss, ev := gateIssue(t, s, "fp", 7)
	ds := []channels.NewDelivery{
		{IssueID: iss, EventID: ev, Channel: "tg", Kind: engine.EvRaised, Status: channels.StatusHeld},
		{IssueID: iss, EventID: ev, Channel: "wh", Kind: engine.EvRaised, Status: channels.StatusHeld},
		{IssueID: iss, EventID: ev, Channel: "mq", Kind: engine.EvRaised},
	}
	gs := []channels.NewGateDecision{{EventID: ev, IssueID: iss, RuleID: 7, Channels: []string{"tg", "wh"},
		Decision: channels.GateHold, Reason: "rule gate set to never", Source: channels.GateSourceRule}}
	if err := s.CommitDispatch(ev, ds, nil, nil, gs, gateT0); err != nil {
		t.Fatal(err)
	}
	all, err := s.GateDecisions(channels.GateFilter{IssueID: iss})
	if err != nil || len(all) != 1 {
		t.Fatalf("decisions %v %v", all, err)
	}
	d := all[0]
	if d.Source != channels.GateSourceRule || d.Decision != channels.GateHold || len(d.Channels) != 2 || !d.Created.Equal(gateT0) {
		t.Errorf("decision %+v", d)
	}
	ids := deliveryIDs(t, s, iss)
	for _, c := range []string{"tg", "wh"} {
		if st, _, _, dec := deliveryRow(t, s, ids[c]); st != channels.StatusHeld || dec != d.ID {
			t.Errorf("%s: %s decision %d, want held %d", c, st, dec, d.ID)
		}
	}
	if _, _, _, dec := deliveryRow(t, s, ids["mq"]); dec != 0 {
		t.Errorf("mq carries decision %d", dec)
	}
}

func TestGatedDueListsWaitingRows(t *testing.T) {
	s := openTemp(t)
	iss, ev := gateIssue(t, s, "fp", 3)
	until := gateT0.Add(150 * time.Second)
	ids := gatedRows(t, s, iss, ev, until, "tg")
	got, err := s.GatedDue(gateT0.Add(time.Second), 10)
	if err != nil || len(got) != 1 {
		t.Fatalf("due %v %v", got, err)
	}
	g := got[0]
	if g.ID != ids["tg"] || g.IssueID != iss || g.EventID != ev || g.RuleID != 3 || g.Node != "node-a" || g.Severity != "warning" ||
		!g.Created.Equal(gateT0) || !g.GateUntil.Equal(until) || g.Kind != engine.EvRaised {
		t.Errorf("row %+v", g)
	}
	// Past its deadline the row belongs to the timeout release, not the worker.
	if got, _ := s.GatedDue(until, 10); len(got) != 0 {
		t.Errorf("past deadline still listed: %v", got)
	}
}

func TestDecideGatedIsConditional(t *testing.T) {
	s := openTemp(t)
	iss, ev := gateIssue(t, s, "fp", 0)
	until := gateT0.Add(150 * time.Second)
	ids := gatedRows(t, s, iss, ev, until, "tg")
	if _, err := s.ReleaseGatedPast(until); err != nil {
		t.Fatal(err)
	}
	d := channels.NewGateDecision{EventID: ev, IssueID: iss, Channels: []string{"tg"}, Decision: channels.GateHold, Reason: "late", Source: channels.GateSourceAI, RunID: "r1"}
	n, err := s.DecideGated([]int64{ids["tg"]}, d, channels.StatusHeld, until.Add(time.Second))
	if err != nil || n != 0 {
		t.Fatalf("applied %d %v, want 0", n, err)
	}
	if st, _, _, _ := deliveryRow(t, s, ids["tg"]); st != channels.StatusPending {
		t.Errorf("status %s, want pending", st)
	}
	ai, err := s.GateDecisions(channels.GateFilter{IssueID: iss, Source: channels.GateSourceAI})
	if err != nil || len(ai) != 1 {
		t.Errorf("ai decision not stored: %v %v", ai, err)
	}
}

func TestDecideGatedMovesRows(t *testing.T) {
	s := openTemp(t)
	iss, ev := gateIssue(t, s, "fp", 0)
	ids := gatedRows(t, s, iss, ev, gateT0.Add(150*time.Second), "tg", "wh")
	now := gateT0.Add(40 * time.Second)
	d := channels.NewGateDecision{EventID: ev, IssueID: iss, Channels: []string{"tg", "wh"}, Decision: channels.GateNotify, Reason: "real", Source: channels.GateSourceAI}
	n, err := s.DecideGated([]int64{ids["tg"], ids["wh"]}, d, channels.StatusPending, now)
	if err != nil || n != 2 {
		t.Fatalf("applied %d %v, want 2", n, err)
	}
	for _, c := range []string{"tg", "wh"} {
		st, next, _, dec := deliveryRow(t, s, ids[c])
		if st != channels.StatusPending || next != now.UnixMilli() || dec == 0 {
			t.Errorf("%s: %s next %d decision %d", c, st, next, dec)
		}
	}
	if _, err := s.DecideGated([]int64{ids["tg"]}, d, "sent", now); err == nil {
		t.Error("status sent accepted")
	}
}

func TestReleaseGatedPastFailOpen(t *testing.T) {
	s := openTemp(t)
	iss, ev := gateIssue(t, s, "fp", 5)
	until := gateT0.Add(150 * time.Second)
	ids := gatedRows(t, s, iss, ev, until, "tg", "wh")
	got, err := s.ReleaseGatedPast(until.Add(-time.Millisecond))
	if err != nil || len(got) != 0 {
		t.Fatalf("before the deadline: %v %v", got, err)
	}
	got, err = s.ReleaseGatedPast(until)
	if err != nil || len(got) != 2 {
		t.Fatalf("at the deadline: %v %v", got, err)
	}
	for _, c := range []string{"tg", "wh"} {
		st, next, _, dec := deliveryRow(t, s, ids[c])
		if st != channels.StatusPending || next != until.UnixMilli() || dec == 0 {
			t.Errorf("%s: %s next %d decision %d", c, st, next, dec)
		}
	}
	ds, err := s.GateDecisions(channels.GateFilter{IssueID: iss})
	if err != nil || len(ds) != 1 {
		t.Fatalf("decisions %v %v, want one per event", ds, err)
	}
	d := ds[0]
	if d.Source != channels.GateSourceFailOpen || d.Decision != channels.GateNotify || d.RuleID != 5 || len(d.Channels) != 2 ||
		d.Reason != "gate did not decide within 2m30s" {
		t.Errorf("decision %+v", d)
	}
	if got, _ := s.ReleaseGatedPast(until.Add(time.Hour)); len(got) != 0 {
		t.Errorf("released twice: %v", got)
	}
}

func TestReleaseHeldOnlyHeld(t *testing.T) {
	s := openTemp(t)
	iss, ev := gateIssue(t, s, "fp", 0)
	ids := gatedRows(t, s, iss, ev, gateT0.Add(150*time.Second), "tg", "wh")
	hold := channels.NewGateDecision{EventID: ev, IssueID: iss, Channels: []string{"tg"}, Decision: channels.GateHold, Reason: "noise", Source: channels.GateSourceAI}
	if n, err := s.DecideGated([]int64{ids["tg"]}, hold, channels.StatusHeld, gateT0.Add(30*time.Second)); err != nil || n != 1 {
		t.Fatalf("hold %d %v", n, err)
	}
	_, _, _, holdID := deliveryRow(t, s, ids["tg"])
	now := gateT0.Add(time.Hour)
	rel := channels.NewGateDecision{EventID: ev, IssueID: iss, Channels: []string{"tg"}, Decision: channels.GateNotify, Reason: "late page", Source: channels.GateSourceLateReview}
	// wh is still gated: only the held row moves.
	n, err := s.ReleaseHeld([]int64{ids["tg"], ids["wh"]}, rel, now)
	if err != nil || n != 1 {
		t.Fatalf("released %d %v, want 1", n, err)
	}
	st, next, _, dec := deliveryRow(t, s, ids["tg"])
	if st != channels.StatusPending || next != now.UnixMilli() || dec == holdID {
		t.Errorf("tg: %s next %d decision %d", st, next, dec)
	}
	if st, _, _, _ := deliveryRow(t, s, ids["wh"]); st != channels.StatusGated {
		t.Errorf("wh: %s, want gated", st)
	}
	d, ok, err := s.GateDecision(dec)
	if err != nil || !ok || d.Supersedes != holdID || d.Source != channels.GateSourceLateReview {
		t.Errorf("release decision %+v %v %v, supersedes want %d", d, ok, err, holdID)
	}
	if n, err := s.ReleaseHeld([]int64{ids["tg"]}, rel, now); err != nil || n != 0 {
		t.Errorf("second release %d %v", n, err)
	}
}

func TestIssueGateStateFirstAndLast(t *testing.T) {
	s := openTemp(t)
	iss, ev := gateIssue(t, s, "fp", 0)
	if _, _, ok, err := s.IssueGateState(iss); ok || err != nil {
		t.Fatalf("no decisions: ok %v %v", ok, err)
	}
	ids := gatedRows(t, s, iss, ev, gateT0.Add(150*time.Second), "tg")
	hold := channels.NewGateDecision{EventID: ev, IssueID: iss, Channels: []string{"tg"}, Decision: channels.GateHold, Reason: "noise", Source: channels.GateSourceAI}
	if _, err := s.DecideGated([]int64{ids["tg"]}, hold, channels.StatusHeld, gateT0.Add(30*time.Second)); err != nil {
		t.Fatal(err)
	}
	rel := channels.NewGateDecision{EventID: ev, IssueID: iss, Channels: []string{"tg"}, Decision: channels.GateNotify, Source: channels.GateSourceMaxHold}
	if _, err := s.ReleaseHeld([]int64{ids["tg"]}, rel, gateT0.Add(72*time.Hour)); err != nil {
		t.Fatal(err)
	}
	first, last, ok, err := s.IssueGateState(iss)
	if err != nil || !ok || first.Decision != channels.GateHold || last.Source != channels.GateSourceMaxHold {
		t.Errorf("first %+v last %+v ok %v %v", first, last, ok, err)
	}
}

func TestGateDecisionsFilters(t *testing.T) {
	s := openTemp(t)
	a, evA := gateIssue(t, s, "fa", 1)
	b, evB := gateIssue(t, s, "fb", 2)
	mk := func(iss, ev, rule int64, dec string, at time.Time) {
		gs := []channels.NewGateDecision{{EventID: ev, IssueID: iss, RuleID: rule, Decision: dec, Source: channels.GateSourceRule}}
		if err := s.CommitDispatch(ev, nil, nil, nil, gs, at); err != nil {
			t.Fatal(err)
		}
	}
	mk(a, evA, 1, channels.GateHold, gateT0)
	mk(b, evB, 2, channels.GateNotify, gateT0.Add(time.Hour))
	if got, _ := s.GateDecisions(channels.GateFilter{RuleID: 2}); len(got) != 1 || got[0].IssueID != b {
		t.Errorf("rule filter %v", got)
	}
	if got, _ := s.GateDecisions(channels.GateFilter{Decision: channels.GateHold}); len(got) != 1 || got[0].IssueID != a {
		t.Errorf("decision filter %v", got)
	}
	if got, _ := s.GateDecisions(channels.GateFilter{Since: gateT0.Add(time.Minute)}); len(got) != 1 || got[0].IssueID != b {
		t.Errorf("since filter %v", got)
	}
	if got, _ := s.GateDecisions(channels.GateFilter{}); len(got) != 2 || got[0].IssueID != b {
		t.Errorf("newest first %v", got)
	}
	if got, _ := s.GateDecisions(channels.GateFilter{Open: true}); len(got) != 1 || got[0].IssueID != a {
		t.Errorf("open %v", got)
	}
	mustExec(t, s.db, `UPDATE issues SET state = 'resolved' WHERE id = ?`, a)
	if got, _ := s.GateDecisions(channels.GateFilter{Open: true}); len(got) != 0 {
		t.Errorf("open lists a resolved issue: %v", got)
	}
}

func TestGateFeedbackExamplesOrder(t *testing.T) {
	s := openTemp(t)
	iss, ev := gateIssue(t, s, "fp", 9)
	dec := func(source, decision string, at time.Time) int64 {
		gs := []channels.NewGateDecision{{EventID: ev, IssueID: iss, RuleID: 9, Decision: decision, Source: source, Reason: source}}
		if err := s.CommitDispatch(ev, nil, nil, nil, gs, at); err != nil {
			t.Fatal(err)
		}
		all, err := s.GateDecisions(channels.GateFilter{IssueID: iss, Limit: 1})
		if err != nil || len(all) == 0 {
			t.Fatal(err)
		}
		return all[0].ID
	}
	fb := func(id int64, verdict, origin string, at time.Time) {
		if _, err := s.AddGateFeedback(channels.NewGateFeedback{DecisionID: id, Verdict: verdict, Origin: origin, Via: "ui"}, at); err != nil {
			t.Fatal(err)
		}
	}
	d1 := dec(channels.GateSourceAI, channels.GateHold, gateT0)
	d2 := dec(channels.GateSourceAI, channels.GateNotify, gateT0.Add(time.Hour))
	d3 := dec(channels.GateSourceLateReview, channels.GateNotify, gateT0.Add(2*time.Hour))
	d4 := dec(channels.GateSourceAI, channels.GateHold, gateT0.Add(3*time.Hour))
	fb(d1, channels.VerdictOKHold, channels.FeedbackAIReview, gateT0.Add(5*time.Hour))
	fb(d2, channels.VerdictUseful, channels.FeedbackOwner, gateT0.Add(4*time.Hour))
	fb(d4, channels.VerdictMissed, channels.FeedbackOwner, gateT0.Add(6*time.Hour))
	fb(d3, channels.VerdictNoise, channels.FeedbackOwner, gateT0.Add(time.Hour))
	got, err := s.GateFeedbackExamples(9, 10)
	if err != nil {
		t.Fatal(err)
	}
	var order []int64
	for _, e := range got {
		order = append(order, e.Decision.ID)
	}
	want := []int64{d3, d4, d2, d1}
	if len(order) != len(want) {
		t.Fatalf("order %v, want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("order %v, want %v", order, want)
		}
	}
	if got, _ := s.GateFeedbackExamples(9, 2); len(got) != 2 {
		t.Errorf("limit: %d", len(got))
	}
	if got, _ := s.GateFeedbackExamples(8, 10); len(got) != 0 {
		t.Errorf("other rule: %d", len(got))
	}
	if fs, err := s.GateFeedbackOf(d4); err != nil || len(fs) != 1 || fs[0].Verdict != channels.VerdictMissed {
		t.Errorf("feedback of d4: %v %v", fs, err)
	}
}

func TestHeldOpenAndHoldsSince(t *testing.T) {
	s := openTemp(t)
	a, evA := gateIssue(t, s, "fa", 1)
	b, evB := gateIssue(t, s, "fb", 1)
	put := func(iss, ev int64, d string, at time.Time) {
		gs := []channels.NewGateDecision{{EventID: ev, IssueID: iss, RuleID: 1, Decision: d, Source: channels.GateSourceAI}}
		if err := s.CommitDispatch(ev, nil, nil, nil, gs, at); err != nil {
			t.Fatal(err)
		}
	}
	put(a, evA, channels.GateHold, gateT0)
	put(a, evA, channels.GateHold, gateT0.Add(time.Hour))
	put(b, evB, channels.GateHold, gateT0)
	put(b, evB, channels.GateNotify, gateT0.Add(time.Hour))
	held, err := s.HeldOpen(gateT0.Add(2 * time.Hour))
	if err != nil || len(held) != 1 {
		t.Fatalf("held %v %v", held, err)
	}
	h := held[0]
	if h.IssueID != a || !h.FirstHoldAt.Equal(gateT0) || !h.Last.Created.Equal(gateT0.Add(time.Hour)) || h.State != engine.StateOpen {
		t.Errorf("held %+v", h)
	}
	if n, err := s.HoldsSince(gateT0.Add(time.Minute)); err != nil || n != 1 {
		t.Errorf("holds since %d %v, want 1", n, err)
	}
	mustExec(t, s.db, `UPDATE issues SET state = 'resolved' WHERE id = ?`, a)
	if held, _ := s.HeldOpen(gateT0.Add(2 * time.Hour)); len(held) != 0 {
		t.Errorf("resolved issue listed: %v", held)
	}
}

func TestGateRunsTodayCountsTaskRuns(t *testing.T) {
	s := openTemp(t)
	iss, ev := gateIssue(t, s, "fp", 0)
	day := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	put := func(run string, at time.Time) {
		gs := []channels.NewGateDecision{{EventID: ev, IssueID: iss, Decision: channels.GateNotify, Source: channels.GateSourceAI, RunID: run}}
		if err := s.CommitDispatch(ev, nil, nil, nil, gs, at); err != nil {
			t.Fatal(err)
		}
	}
	put("r1", day.Add(time.Hour))
	put("r1", day.Add(time.Hour)) // a second event of the same request
	put("r2", day.Add(23*time.Hour+59*time.Minute))
	put("", day.Add(2*time.Hour))         // no request made
	put("r3", day.Add(-time.Millisecond)) // the day before
	put("r4", day.Add(24*time.Hour))      // the day after
	// Spend rows of the task do not count: a run tried on two targets is one request.
	if err := s.AddSpend("2026-12-20", "t1", "notify-gate", 0.1, 1, 1); err != nil {
		t.Fatal(err)
	}
	if n, err := s.GateRunsToday("2026-12-20"); err != nil || n != 2 {
		t.Errorf("runs %d %v, want 2", n, err)
	}
	if _, err := s.GateRunsToday("20.12.2026"); err == nil {
		t.Error("bad day accepted")
	}
}

func TestMintActionReusesTokenOnRetry(t *testing.T) {
	s := openTemp(t)
	a := channels.TelegramAction{Action: channels.ActionAck, Channel: "tg", IssueID: 4, DeliveryID: 11,
		Created: gateT0, Expires: gateT0.Add(168 * time.Hour)}
	tok, err := s.MintAction(a)
	if err != nil || len(tok) < 20 {
		t.Fatalf("token %q %v", tok, err)
	}
	again, err := s.MintAction(a)
	if err != nil || again != tok {
		t.Errorf("retry minted %q, want %q (%v)", again, tok, err)
	}
	b := a
	b.Action = channels.ActionSnooze
	other, err := s.MintAction(b)
	if err != nil || other == tok {
		t.Errorf("other action got %q %v", other, err)
	}
	// An expired row on the same key is replaced by a fresh token.
	c := a
	c.Created, c.Expires = gateT0.Add(200*time.Hour), gateT0.Add(400*time.Hour)
	fresh, err := s.MintAction(c)
	if err != nil || fresh == tok {
		t.Errorf("expired row reused: %q %v", fresh, err)
	}
	if _, res, _ := s.UseAction(tok, c.Created, "1"); res != channels.UseUnknown {
		t.Errorf("old token %s, want unknown", res)
	}
}

func TestUseActionResults(t *testing.T) {
	s := openTemp(t)
	exp := gateT0.Add(time.Hour)
	one, err := s.MintAction(channels.TelegramAction{Action: channels.ActionPageMe, Channel: "tg", DecisionID: 3, NoticeID: 8, OneShot: true, Created: gateT0, Expires: exp})
	if err != nil {
		t.Fatal(err)
	}
	rep, err := s.MintAction(channels.TelegramAction{Action: channels.ActionAck, Channel: "tg", DeliveryID: 5, IssueID: 2, Created: gateT0, Expires: exp})
	if err != nil {
		t.Fatal(err)
	}
	if _, res, err := s.UseAction("nope", gateT0, "1"); err != nil || res != channels.UseUnknown {
		t.Errorf("unknown: %s %v", res, err)
	}
	a, res, err := s.UseAction(one, gateT0.Add(time.Minute), "42")
	if err != nil || res != channels.UseOK || a.DecisionID != 3 || a.Action != channels.ActionPageMe {
		t.Errorf("first one-shot: %s %+v %v", res, a, err)
	}
	if a, res, _ := s.UseAction(one, gateT0.Add(2*time.Minute), "42"); res != channels.UseUsed || a.UsedBy != "42" {
		t.Errorf("second one-shot: %s %+v", res, a)
	}
	for i := 0; i < 2; i++ {
		if _, res, _ := s.UseAction(rep, gateT0.Add(time.Minute), "42"); res != channels.UseOK {
			t.Errorf("repeatable press %d: %s", i, res)
		}
	}
	if _, res, _ := s.UseAction(rep, exp.Add(-time.Millisecond), "42"); res != channels.UseOK {
		t.Errorf("just before expiry: %s", res)
	}
	if _, res, _ := s.UseAction(rep, exp, "42"); res != channels.UseExpired {
		t.Errorf("at expiry: %s", res)
	}
}

func TestNoticeDataRoundTrips(t *testing.T) {
	s := openTemp(t)
	n := channels.NewNotice{Channel: "tg", Kind: "maintenance_summary", Title: "t", Body: "b", Ref: "x", Data: `{"decisions":[1,2]}`}
	if err := s.InsertNotices([]channels.NewNotice{n}, gateT0); err != nil {
		t.Fatal(err)
	}
	due, err := s.DueNotices("tg", gateT0, 10)
	if err != nil || len(due) != 1 || due[0].Data != n.Data {
		t.Errorf("due %+v %v", due, err)
	}
}

func TestRuleGateRoundTripsStore(t *testing.T) {
	s := openTemp(t)
	r, err := gateRuleNormalized(engine.GateAlways)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s.InsertRule(r)
	if err != nil {
		t.Fatal(err)
	}
	read := func() engine.Rule {
		rs, err := s.ListRules()
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range rs {
			if x.ID == saved.ID {
				return x
			}
		}
		t.Fatalf("rule %d not found", saved.ID)
		return engine.Rule{}
	}
	if got := read().Gate; got != engine.GateAlways {
		t.Errorf("after insert %q", got)
	}
	saved.Gate = engine.GateNever
	if err := s.UpdateRule(saved); err != nil {
		t.Fatal(err)
	}
	if got := read().Gate; got != engine.GateNever {
		t.Errorf("after update %q", got)
	}
	// A rule built in code without a gate mode is stored as ai.
	plain := saved
	plain.Name, plain.Gate = "plain", ""
	p, err := s.InsertRule(plain)
	if err != nil {
		t.Fatal(err)
	}
	var g string
	if err := s.db.QueryRow(`SELECT gate FROM rules WHERE id = ?`, p.ID).Scan(&g); err != nil || g != engine.GateAI {
		t.Errorf("empty gate stored as %q %v", g, err)
	}
}

func gateRuleNormalized(gate string) (engine.Rule, error) {
	return engine.Rule{Name: "disk", Selector: engine.Selector{Key: "fs_usage/*"}, Raise: "[VALUE] > 90", Clear: "[VALUE] < 85", Gate: gate}.Normalize()
}

func TestEventsTail(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	iss, _ := gateIssue(t, s, "tail", 1)
	other, _ := gateIssue(t, s, "tail-other", 1)
	for i := 0; i < 4; i++ {
		if err := s.AddEvent(iss, engine.Event{At: gateT0, Kind: engine.EvComment, Who: "core", Text: string(rune('a' + i))}); err != nil {
			t.Fatal(err)
		}
	}
	all, _ := s.EventsOf(iss, 1<<62)
	got, err := s.EventsTail(iss, 2)
	if err != nil || len(got) != 2 || got[0].ID != all[len(all)-2].ID || got[1].ID != all[len(all)-1].ID {
		t.Errorf("tail %v %v, want the last two of %d oldest first", got, err, len(all))
	}
	if got, _ := s.EventsTail(iss, 100); len(got) != len(all) {
		t.Errorf("tail of 100 returned %d of %d", len(got), len(all))
	}
	if got, _ := s.EventsTail(other, 2); len(got) != 1 || got[0].IssueID != other {
		t.Errorf("other issue's tail %v", got)
	}
	if got, _ := s.EventsTail(iss, 0); len(got) != 0 {
		t.Errorf("tail of 0 returned %v", got)
	}
}
