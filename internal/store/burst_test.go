package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/engine"
)

// burstIssue stores an open issue of a rule on a node with one event of kind
// and returns the issue id and the event id.
func burstIssue(t *testing.T, s *Store, fp, node string, ruleID int64, kind string) (int64, int64) {
	t.Helper()
	p, err := s.InsertIssue(engine.Issue{Fingerprint: fp, Node: node, Root: node, Title: "title " + fp, State: engine.StateOpen,
		Severity: "warning", RuleID: ruleID, Opened: gateT0},
		engine.Event{At: gateT0, Kind: kind, Who: "core", Text: "r"})
	if err != nil {
		t.Fatal(err)
	}
	evs, err := s.EventsOf(p.ID, 1<<62)
	if err != nil || len(evs) == 0 {
		t.Fatalf("events %v %v", evs, err)
	}
	return p.ID, evs[len(evs)-1].ID
}

// burstRow queues one pending delivery of an event and returns its id; a
// non-empty source gives it a gate decision of that source.
func burstRow(t *testing.T, s *Store, iss, ev int64, channel, kind, source string) int64 {
	t.Helper()
	var gs []channels.NewGateDecision
	if source != "" {
		gs = []channels.NewGateDecision{{EventID: ev, IssueID: iss, Channels: []string{channel}, Decision: channels.GateNotify, Source: source}}
	}
	if err := s.CommitDispatch(ev, []channels.NewDelivery{{IssueID: iss, EventID: ev, Channel: channel, Kind: kind}}, nil, nil, gs, gateT0); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := s.db.QueryRow(`SELECT id FROM deliveries WHERE event_id = ? AND channel = ?`, ev, channel).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func sentAt(t *testing.T, s *Store, id int64, at time.Time) {
	t.Helper()
	if err := s.RecordAttempt(id, at, "", channels.StatusSent, time.Time{}); err != nil {
		t.Fatal(err)
	}
}

func TestMigration0038(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.db")
	s := openAt(t, path, 37)
	t.Cleanup(func() { s.db.Close() })
	iss, ev := burstIssue(t, s, "fp", "node-a", 7, engine.EvRaised)
	mustExec(t, s.db, `INSERT INTO deliveries (issue_id, event_id, channel, kind, status, created_ms, next_ms) VALUES (?, ?, 'tg', 'raised', 'sent', 1, 1)`, iss, ev)
	if err := s.migrateTo(0); err != nil {
		t.Fatal(err)
	}
	for _, col := range []string{"covered_by", "covered_notice"} {
		if n := countRows(t, s, `SELECT count(*) FROM pragma_table_info('deliveries') WHERE name = ?`, col); n != 1 {
			t.Errorf("column deliveries.%s missing", col)
		}
	}
	for _, ix := range []string{"deliveries_sent_done", "deliveries_waiting"} {
		if n := countRows(t, s, `SELECT count(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, ix); n != 1 {
			t.Errorf("index %s missing", ix)
		}
	}
	var by, notice int64
	var st string
	if err := s.db.QueryRow(`SELECT status, covered_by, covered_notice FROM deliveries`).Scan(&st, &by, &notice); err != nil || st != "sent" || by != 0 || notice != 0 {
		t.Errorf("old row: %s %d %d %v", st, by, notice, err)
	}
}

func TestBurstSentCountsPair(t *testing.T) {
	s := openTemp(t)
	kinds := config.GateKinds
	since := gateT0.Add(-15 * time.Minute)
	in := gateT0.Add(-time.Minute)

	// Counted: a raise of rule 7 on node-a sent on tg inside the window.
	a, ae := burstIssue(t, s, "a", "node-a", 7, engine.EvRaised)
	sentAt(t, s, burstRow(t, s, a, ae, "tg", engine.EvRaised, channels.GateSourceAI), in)
	// Its worse counts with it: the cap counts issues.
	if err := s.AddEvent(a, engine.Event{At: gateT0, Kind: engine.EvWorse, Who: "core", Text: "w"}); err != nil {
		t.Fatal(err)
	}
	aevs, _ := s.EventsOf(a, 1<<62)
	sentAt(t, s, burstRow(t, s, a, aevs[len(aevs)-1].ID, "tg", engine.EvWorse, ""), in)
	// Not counted: a follow kind, another rule, another node, another
	// channel, before the window, still pending, and an owner's release.
	b, be := burstIssue(t, s, "b", "node-a", 7, engine.EvRecovered)
	sentAt(t, s, burstRow(t, s, b, be, "tg", engine.EvRecovered, ""), in)
	c, ce := burstIssue(t, s, "c", "node-a", 8, engine.EvRaised)
	sentAt(t, s, burstRow(t, s, c, ce, "tg", engine.EvRaised, ""), in)
	d, de := burstIssue(t, s, "d", "node-b", 7, engine.EvRaised)
	sentAt(t, s, burstRow(t, s, d, de, "tg", engine.EvRaised, ""), in)
	e, ee := burstIssue(t, s, "e", "node-a", 7, engine.EvRaised)
	sentAt(t, s, burstRow(t, s, e, ee, "wh", engine.EvRaised, ""), in)
	f, fe := burstIssue(t, s, "f", "node-a", 7, engine.EvRaised)
	sentAt(t, s, burstRow(t, s, f, fe, "tg", engine.EvRaised, ""), since)
	g, ge := burstIssue(t, s, "g", "node-a", 7, engine.EvRaised)
	burstRow(t, s, g, ge, "tg", engine.EvRaised, "")
	h, he := burstIssue(t, s, "h", "node-a", 7, engine.EvRaised)
	sentAt(t, s, burstRow(t, s, h, he, "tg", engine.EvRaised, channels.GateSourceReleased), in)

	n, oldest, err := s.BurstSent("tg", 7, "node-a", kinds, since)
	if err != nil || n != 1 || !oldest.Equal(in) {
		t.Fatalf("BurstSent = %d %s %v, want 1 at %s", n, oldest, err, in)
	}
	if n, _, err := s.BurstSent("wh", 7, "node-a", kinds, since); err != nil || n != 1 {
		t.Errorf("wh: %d %v, want 1", n, err)
	}

	// Siblings: the pending raise of the pair, not the page's own issue.
	lines, total, err := s.BurstSiblings("tg", 7, "node-a", kinds, 0, 10)
	if err != nil || total != 1 || len(lines) != 1 || lines[0].IssueID != g || lines[0].Ref != engine.LocalRef(g) || lines[0].Title != "title g" ||
		lines[0].State != engine.StateOpen {
		t.Fatalf("siblings %+v %d %v", lines, total, err)
	}
	if _, total, _ := s.BurstSiblings("tg", 7, "node-a", kinds, lines[0].DeliveryID, 10); total != 0 {
		t.Errorf("the page itself is listed: %d", total)
	}

	// Paged and covered per issue.
	if paged, covered, err := s.IssuePagedOn("tg", a, kinds); err != nil || !paged || covered {
		t.Errorf("a: paged %v covered %v %v", paged, covered, err)
	}
	gid := lines[0].DeliveryID
	if ok, err := s.SetDeliveryStatus(gid, channels.StatusPending, channels.StatusCapped, 0, gateT0); err != nil || !ok {
		t.Fatalf("capped: %v %v", ok, err)
	}
	if ok, err := s.SetDeliveryStatus(gid, channels.StatusPending, channels.StatusCovered, 0, gateT0); err != nil || ok {
		t.Errorf("a second move from pending: %v %v, want false", ok, err)
	}
	if st, _, _, _ := deliveryRow(t, s, gid); st != channels.StatusCapped {
		t.Errorf("status %s", st)
	}
	if paged, covered, err := s.IssuePagedOn("tg", g, kinds); err != nil || paged || !covered {
		t.Errorf("g: paged %v covered %v %v", paged, covered, err)
	}
}

func TestCoverDeliveriesOnlyPending(t *testing.T) {
	s := openTemp(t)
	a, ae := burstIssue(t, s, "a", "node-a", 7, engine.EvRaised)
	b, be := burstIssue(t, s, "b", "node-a", 7, engine.EvRaised)
	ra := burstRow(t, s, a, ae, "tg", engine.EvRaised, "")
	rb := burstRow(t, s, b, be, "tg", engine.EvRaised, "")
	sentAt(t, s, rb, gateT0)
	if err := s.CoverDeliveries([]int64{ra, rb}, 99, gateT0.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	var by, done int64
	var st string
	if err := s.db.QueryRow(`SELECT status, covered_by, done_ms FROM deliveries WHERE id = ?`, ra).Scan(&st, &by, &done); err != nil ||
		st != channels.StatusCovered || by != 99 || done != gateT0.Add(time.Second).UnixMilli() {
		t.Errorf("covered row: %s %d %d %v", st, by, done, err)
	}
	if st, _, _, _ := deliveryRow(t, s, rb); st != channels.StatusSent {
		t.Errorf("a sent row was covered: %s", st)
	}
}

func TestFlushBurstOneTransaction(t *testing.T) {
	s := openTemp(t)
	a, ae := burstIssue(t, s, "a", "node-a", 7, engine.EvRaised)
	b, be := burstIssue(t, s, "b", "node-a", 7, engine.EvRaised)
	ra := burstRow(t, s, a, ae, "tg", engine.EvRaised, "")
	rb := burstRow(t, s, b, be, "tg", engine.EvRaised, "")
	for _, id := range []int64{ra, rb} {
		if ok, err := s.SetDeliveryStatus(id, channels.StatusPending, channels.StatusCapped, 0, gateT0); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
	gs, err := s.DueBursts()
	if err != nil || len(gs) != 1 || gs[0].Channel != "tg" || gs[0].RuleID != 7 || gs[0].Node != "node-a" || len(gs[0].Rows) != 2 ||
		gs[0].Rows[0].DeliveryID != ra || gs[0].Rows[1].DeliveryID != rb {
		t.Fatalf("due bursts %+v %v", gs, err)
	}
	n := channels.NewNotice{Channel: "tg", Kind: channels.KindBurstSummary, Title: "t", Body: "b", Ref: "burst:tg:7:node-a:2"}
	if err := s.FlushBurst([]int64{ra, rb}, n, gateT0); err != nil {
		t.Fatal(err)
	}
	// A second flush under the same ref stores nothing new.
	if err := s.FlushBurst([]int64{ra, rb}, n, gateT0); err != nil {
		t.Fatal(err)
	}
	ns, err := s.Notices()
	if err != nil || len(ns) != 1 || ns[0].Kind != channels.KindBurstSummary {
		t.Fatalf("notices %+v %v", ns, err)
	}
	for _, id := range []int64{ra, rb} {
		var st string
		var notice int64
		if err := s.db.QueryRow(`SELECT status, covered_notice FROM deliveries WHERE id = ?`, id).Scan(&st, &notice); err != nil ||
			st != channels.StatusCovered || notice != ns[0].ID {
			t.Errorf("row %d: %s %d %v, want covered by notice %d", id, st, notice, err, ns[0].ID)
		}
	}
	if gs, err := s.DueBursts(); err != nil || len(gs) != 0 {
		t.Errorf("due bursts after the flush: %+v %v", gs, err)
	}
	out, err := s.ChannelOutbox("tg", 0)
	if err != nil || out.Counts.Covered != 2 || out.Counts.Capped != 0 {
		t.Errorf("counts %+v %v", out.Counts, err)
	}
}

func TestDueIgnoresCappedRows(t *testing.T) {
	s := openTemp(t)
	iss, ev := burstIssue(t, s, "a", "node-a", 7, engine.EvRaised)
	first := burstRow(t, s, iss, ev, "tg", engine.EvRaised, "")
	if ok, err := s.SetDeliveryStatus(first, channels.StatusPending, channels.StatusCapped, 0, gateT0); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := s.AddEvent(iss, engine.Event{At: gateT0, Kind: engine.EvWorse, Who: "core", Text: "w"}); err != nil {
		t.Fatal(err)
	}
	evs, _ := s.EventsOf(iss, 1<<62)
	worse := burstRow(t, s, iss, evs[len(evs)-1].ID, "tg", engine.EvWorse, channels.GateSourceAI)
	due, err := s.Due("tg", gateT0, 10)
	if err != nil || len(due) != 1 || due[0].ID != worse {
		t.Fatalf("due %+v %v, want the worse row behind the capped one", due, err)
	}
	if d := due[0]; d.RuleID != 7 || d.Node != "node-a" || d.GateSource != channels.GateSourceAI {
		t.Errorf("due row %+v, want rule 7 on node-a from the AI", d)
	}
	out, err := s.ChannelOutbox("tg", 0)
	if err != nil || out.Counts.Capped != 1 || out.Counts.Pending != 1 {
		t.Errorf("counts %+v %v", out.Counts, err)
	}
}

func TestBurstSiblingsSkipPagedIssues(t *testing.T) {
	s := openTemp(t)
	kinds := config.GateKinds
	a, ae := burstIssue(t, s, "a", "node-a", 7, engine.EvRaised)
	sentAt(t, s, burstRow(t, s, a, ae, "tg", engine.EvRaised, ""), gateT0)
	if err := s.AddEvent(a, engine.Event{At: gateT0, Kind: engine.EvWorse, Who: "core", Text: "w"}); err != nil {
		t.Fatal(err)
	}
	aevs, _ := s.EventsOf(a, 1<<62)
	burstRow(t, s, a, aevs[len(aevs)-1].ID, "tg", engine.EvWorse, "")
	b, be := burstIssue(t, s, "b", "node-a", 7, engine.EvRaised)
	rb := burstRow(t, s, b, be, "tg", engine.EvRaised, "")
	c, ce := burstIssue(t, s, "c", "node-a", 7, engine.EvRaised)
	burstRow(t, s, c, ce, "tg", engine.EvRaised, "")
	lines, total, err := s.BurstSiblings("tg", 7, "node-a", kinds, rb, 10)
	if err != nil || total != 1 || len(lines) != 1 || lines[0].IssueID != c {
		t.Errorf("siblings %+v %d %v, want only the unpaged issue c", lines, total, err)
	}
}
