package store

import (
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

func TestFloodCountHourAndKinds(t *testing.T) {
	s := openTemp(t)
	from, to := gateT0, gateT0.Add(time.Hour)
	in := gateT0.Add(10 * time.Minute)

	// Counted: a raise and a recovery of an issue never paged on its own sent
	// on tg inside the hour, a release of the gate that is not the owner's,
	// and a burst follow-up created in the hour.
	a, ae := burstIssue(t, s, "a", "node-a", 7, engine.EvRaised)
	sentAt(t, s, burstRow(t, s, a, ae, "tg", engine.EvRaised, ""), in)
	b, be := burstIssue(t, s, "b", "node-b", 7, engine.EvRecovered)
	sentAt(t, s, burstRow(t, s, b, be, "tg", engine.EvRecovered, ""), in)
	c, ce := burstIssue(t, s, "c", "node-c", 7, engine.EvRaised)
	sentAt(t, s, burstRow(t, s, c, ce, "tg", engine.EvRaised, channels.GateSourceFailOpen), in)
	if err := s.InsertNotices([]channels.NewNotice{
		{Channel: "tg", Kind: channels.KindBurstSummary, Title: "t", Body: "b", Ref: "burst:1"},
		// Not counted: another notice kind, and a burst follow-up of another
		// channel.
		{Channel: "tg", Kind: channels.KindDigest, Title: "t", Body: "b", Ref: "digest:1"},
		{Channel: "wh", Kind: channels.KindBurstSummary, Title: "t", Body: "b", Ref: "burst:2"},
	}, in); err != nil {
		t.Fatal(err)
	}
	// Not counted: a decision, a comment, another channel, before and at the end of the hour, still pending.
	d, de := burstIssue(t, s, "d", "node-d", 7, engine.EvDecision)
	sentAt(t, s, burstRow(t, s, d, de, "tg", engine.EvDecision, ""), in)
	e, ee := burstIssue(t, s, "e", "node-e", 7, engine.EvComment)
	sentAt(t, s, burstRow(t, s, e, ee, "tg", engine.EvComment, ""), in)
	f, fe := burstIssue(t, s, "f", "node-f", 7, engine.EvRaised)
	sentAt(t, s, burstRow(t, s, f, fe, "tg", engine.EvRaised, channels.GateSourceReleased), in)
	g, ge := burstIssue(t, s, "g", "node-g", 7, engine.EvRaised)
	sentAt(t, s, burstRow(t, s, g, ge, "wh", engine.EvRaised, ""), in)
	h, he := burstIssue(t, s, "h", "node-h", 7, engine.EvRaised)
	sentAt(t, s, burstRow(t, s, h, he, "tg", engine.EvRaised, ""), from.Add(-time.Millisecond))
	i, ie := burstIssue(t, s, "i", "node-i", 7, engine.EvRaised)
	sentAt(t, s, burstRow(t, s, i, ie, "tg", engine.EvRaised, ""), to)
	j, je := burstIssue(t, s, "j", "node-j", 7, engine.EvRaised)
	burstRow(t, s, j, je, "tg", engine.EvRaised, "")

	// Not counted: the recovery of an issue whose raise was sent on tg on its
	// own (decision 379).
	ar := insertEvent(t, s, a, engine.EvRecovered)
	sentAt(t, s, burstRow(t, s, a, ar, "tg", engine.EvRecovered, ""), in)

	// Counted since decision 380: the owner's release f.
	if n, err := s.FloodCount("tg", from, to); err != nil || n != 5 {
		t.Errorf("FloodCount tg = %d %v, want 5", n, err)
	}
	if n, err := s.FloodCount("wh", from, to); err != nil || n != 2 {
		t.Errorf("FloodCount wh = %d %v, want 2", n, err)
	}
}

func TestPagedAlone(t *testing.T) {
	s := openTemp(t)
	in := gateT0.Add(10 * time.Minute)
	// a: raise sent on tg. b: raise flooded, then listed in a flood summary.
	// c: raise covered by another page. d: worse sent after a capped raise.
	// e: recovery sent, no page of a judged kind.
	a, ae := burstIssue(t, s, "a", "node-a", 7, engine.EvRaised)
	sentAt(t, s, burstRow(t, s, a, ae, "tg", engine.EvRaised, ""), in)
	b, be := burstIssue(t, s, "b", "node-b", 7, engine.EvRaised)
	bid := burstRow(t, s, b, be, "tg", engine.EvRaised, "")
	if _, err := s.FloodRow(bid, gateT0.Add(time.Hour), in); err != nil {
		t.Fatal(err)
	}
	if err := s.FlushFlood([]int64{bid}, channels.NewNotice{Channel: "tg", Kind: channels.KindFloodSummary, Title: "t", Body: "b", Ref: "fs:1"}, in); err != nil {
		t.Fatal(err)
	}
	c, ce := burstIssue(t, s, "c", "node-c", 7, engine.EvRaised)
	if err := s.CoverDeliveries([]int64{burstRow(t, s, c, ce, "tg", engine.EvRaised, "")}, 1, in); err != nil {
		t.Fatal(err)
	}
	d, de := burstIssue(t, s, "d", "node-d", 7, engine.EvRaised)
	if _, err := s.SetDeliveryStatus(burstRow(t, s, d, de, "tg", engine.EvRaised, ""), channels.StatusPending, channels.StatusCapped, 0, in); err != nil {
		t.Fatal(err)
	}
	dw := insertEvent(t, s, d, engine.EvWorse)
	sentAt(t, s, burstRow(t, s, d, dw, "tg", engine.EvWorse, ""), in)
	e, ee := burstIssue(t, s, "e", "node-e", 7, engine.EvRecovered)
	sentAt(t, s, burstRow(t, s, e, ee, "tg", engine.EvRecovered, ""), in)

	for _, tc := range []struct {
		ch    string
		issue int64
		want  bool
	}{{"tg", a, true}, {"wh", a, false}, {"tg", b, false}, {"tg", c, false}, {"tg", d, true}, {"tg", e, false}} {
		if got, err := s.PagedAlone(tc.ch, tc.issue); err != nil || got != tc.want {
			t.Errorf("PagedAlone(%s, %d) = %v %v, want %v", tc.ch, tc.issue, got, err, tc.want)
		}
	}
}

func TestFlushFloodOneTransaction(t *testing.T) {
	s := openTemp(t)
	end := gateT0.Add(time.Hour)
	a, ae := burstIssue(t, s, "a", "node-a", 7, engine.EvRaised)
	b, be := burstIssue(t, s, "b", "node-b", 7, engine.EvRaised)
	c, ce := burstIssue(t, s, "c", "node-c", 7, engine.EvRaised)
	ra := burstRow(t, s, a, ae, "tg", engine.EvRaised, "")
	rb := burstRow(t, s, b, be, "tg", engine.EvRaised, "")
	rc := burstRow(t, s, c, ce, "tg", engine.EvRaised, "")
	// A capped row goes flooded too (the burst follow-up under a flood).
	if ok, err := s.SetDeliveryStatus(rb, channels.StatusPending, channels.StatusCapped, 0, gateT0); err != nil || !ok {
		t.Fatal(ok, err)
	}
	for _, id := range []int64{ra, rb} {
		if ok, err := s.FloodRow(id, end, gateT0); err != nil || !ok {
			t.Fatalf("flood %d: %v %v", id, ok, err)
		}
	}
	sentAt(t, s, rc, gateT0)
	if ok, err := s.FloodRow(rc, end, gateT0); err != nil || ok {
		t.Errorf("a sent row was flooded: %v %v", ok, err)
	}
	out, err := s.ChannelOutbox("tg", 0)
	if err != nil || out.Counts.Flooded != 2 {
		t.Errorf("counts %+v %v", out.Counts, err)
	}
	// Flooded rows do not block the issue's later rows.
	if err := s.AddEvent(a, engine.Event{At: gateT0, Kind: engine.EvWorse, Who: "core", Text: "w"}); err != nil {
		t.Fatal(err)
	}
	evs, _ := s.EventsOf(a, 1<<62)
	worse := burstRow(t, s, a, evs[len(evs)-1].ID, "tg", engine.EvWorse, "")
	if due, err := s.Due("tg", gateT0, 10); err != nil || len(due) != 1 || due[0].ID != worse {
		t.Errorf("due %+v %v, want the worse behind the flooded raise", due, err)
	}

	// Not due one tick before the hour end.
	if gs, err := s.DueFloods(end.Add(-time.Millisecond)); err != nil || len(gs) != 0 {
		t.Fatalf("due floods before the end %+v %v", gs, err)
	}
	gs, err := s.DueFloods(end)
	if err != nil || len(gs) != 1 || gs[0].Channel != "tg" || !gs[0].HourEnd.Equal(end) || len(gs[0].Rows) != 2 {
		t.Fatalf("due floods %+v %v", gs, err)
	}
	if l := gs[0].Rows[0]; l.DeliveryID != ra || l.IssueID != a || l.Ref != engine.LocalRef(a) || l.Title != "title a" ||
		l.State != engine.StateOpen || l.Severity != "warning" || l.Node != "node-a" {
		t.Errorf("line %+v", l)
	}
	n := channels.NewNotice{Channel: "tg", Kind: channels.KindFloodSummary, Title: "t", Body: "b", Ref: "flood-summary:tg:1"}
	if err := s.FlushFlood([]int64{ra, rb}, n, end); err != nil {
		t.Fatal(err)
	}
	if err := s.FlushFlood([]int64{ra, rb}, n, end); err != nil {
		t.Fatal(err)
	}
	ns, err := s.Notices()
	if err != nil || len(ns) != 1 || ns[0].Kind != channels.KindFloodSummary {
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
	if gs, err := s.DueFloods(end.Add(time.Hour)); err != nil || len(gs) != 0 {
		t.Errorf("due floods after the flush: %+v %v", gs, err)
	}
}

func TestDueFloodsGroupsByChannelAndHour(t *testing.T) {
	s := openTemp(t)
	h1, h2 := gateT0.Add(time.Hour), gateT0.Add(2*time.Hour)
	for i, x := range []struct {
		ch  string
		end time.Time
	}{{"tg", h1}, {"wh", h1}, {"tg", h2}, {"tg", h1}} {
		fp := string(rune('a' + i))
		iss, ev := burstIssue(t, s, fp, "node-"+fp, 7, engine.EvRaised)
		if ok, err := s.FloodRow(burstRow(t, s, iss, ev, x.ch, engine.EvRaised, ""), x.end, gateT0); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
	gs, err := s.DueFloods(h2)
	if err != nil || len(gs) != 3 {
		t.Fatalf("groups %+v %v", gs, err)
	}
	if gs[0].Channel != "tg" || !gs[0].HourEnd.Equal(h1) || len(gs[0].Rows) != 2 ||
		gs[1].Channel != "tg" || !gs[1].HourEnd.Equal(h2) || len(gs[1].Rows) != 1 ||
		gs[2].Channel != "wh" || len(gs[2].Rows) != 1 {
		t.Errorf("groups %+v", gs)
	}
}

// insertEvent adds an event of kind to an issue and returns its id.
func insertEvent(t *testing.T, s *Store, issueID int64, kind string) int64 {
	t.Helper()
	if err := s.AddEvent(issueID, engine.Event{At: gateT0, Kind: kind, Who: "core", Text: kind}); err != nil {
		t.Fatal(err)
	}
	evs, err := s.EventsOf(issueID, 1<<62)
	if err != nil || len(evs) == 0 {
		t.Fatalf("events %v %v", evs, err)
	}
	return evs[len(evs)-1].ID
}
