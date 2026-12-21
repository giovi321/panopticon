package store

import (
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

// heldStretch stores an issue held on its raised event and on three
// reminders, each event on tg and mail and held by its own hold, and returns
// the issue, the delivery ids per channel (oldest first) and the hold ids.
func heldStretch(t *testing.T, s *Store) (iss int64, dels map[string][]int64, holds []int64) {
	t.Helper()
	iss, raised := gateIssue(t, s, "fp-stretch", 0)
	evs := []int64{raised}
	for i := 1; i <= 3; i++ {
		if err := s.AddEvent(iss, engine.Event{At: gateT0.Add(time.Duration(i) * 24 * time.Hour), Kind: engine.EvReminder, Who: "core", Text: "still"}); err != nil {
			t.Fatal(err)
		}
		all, err := s.EventsOf(iss, 1<<62)
		if err != nil {
			t.Fatal(err)
		}
		evs = append(evs, all[len(all)-1].ID)
	}
	dels = map[string][]int64{}
	for i, ev := range evs {
		at := gateT0.Add(time.Duration(i) * 24 * time.Hour)
		kind := engine.EvReminder
		if i == 0 {
			kind = engine.EvRaised
		}
		var nds []channels.NewDelivery
		for _, ch := range []string{"tg", "mail"} {
			nds = append(nds, channels.NewDelivery{IssueID: iss, EventID: ev, Channel: ch, Kind: kind, Status: channels.StatusGated, GateUntil: at.Add(time.Hour)})
		}
		if err := s.CommitDispatch(ev, nds, nil, nil, nil, at); err != nil {
			t.Fatal(err)
		}
		rs, _ := s.Deliveries(iss)
		var ids []int64
		for _, r := range rs[len(rs)-2:] {
			dels[r.Channel] = append(dels[r.Channel], r.ID)
			ids = append(ids, r.ID)
		}
		h := channels.NewGateDecision{EventID: ev, IssueID: iss, Channels: []string{"tg", "mail"}, Decision: channels.GateHold, Source: channels.GateSourceAI, Reason: "flapping"}
		if n, err := s.DecideGated(ids, h, channels.StatusHeld, at.Add(time.Minute)); err != nil || n != 2 {
			t.Fatalf("hold %d: %d %v", i, n, err)
		}
		_, _, _, hold := deliveryRow(t, s, ids[0])
		holds = append(holds, hold)
	}
	return iss, dels, holds
}

// A release of a held stretch pages once per channel: the newest held row
// goes pending under the release, the older rows are superseded (not sent,
// no longer held), and no hold of the stretch stays open.
func TestReleaseOfStretchPagesOncePerChannel(t *testing.T) {
	s := openTemp(t)
	iss, dels, holds := heldStretch(t, s)
	now := gateT0.Add(72 * time.Hour)
	rel := channels.NewGateDecision{Decision: channels.GateNotify, Source: channels.GateSourceMaxHold, Reason: "held 72 h and still open"}
	n, err := s.ReleaseHeldOf(holds, rel, now)
	if err != nil || n != 8 {
		t.Fatalf("released %d %v; want 8 rows settled", n, err)
	}
	for ch, ids := range dels {
		for i, id := range ids {
			st, next, _, dec := deliveryRow(t, s, id)
			d, ok, _ := s.GateDecision(dec)
			if !ok || d.Decision != channels.GateNotify || d.Source != channels.GateSourceMaxHold || d.Supersedes != holds[i] {
				t.Errorf("%s row %d: decision %+v; want the max-hold release of hold %d", ch, i, d, holds[i])
			}
			want := channels.StatusSuperseded
			if i == len(ids)-1 {
				want = channels.StatusPending
				if next != ms(now) {
					t.Errorf("%s newest row due %d; want now", ch, next)
				}
				if !strings.Contains(d.Reason, "(covers 4 held events)") {
					t.Errorf("%s page reason %q; want the count of held events it covers", ch, d.Reason)
				}
			}
			if st != want {
				t.Errorf("%s row %d: %s; want %s", ch, i, st, want)
			}
		}
	}
	if open, _ := s.GateDecisions(channels.GateFilter{Open: true}); len(open) != 0 {
		t.Errorf("still open: %+v", open)
	}
	if held, _ := s.HeldOpen(now); len(held) != 0 {
		t.Errorf("held open: %+v", held)
	}
	for _, ch := range []string{"tg", "mail"} {
		due, err := s.Due(ch, now, 50)
		if err != nil || len(due) != 1 || due[0].ID != dels[ch][3] {
			t.Errorf("%s due %+v %v; want only the newest row", ch, due, err)
		}
		ob, err := s.ChannelOutbox(ch, 0)
		if err != nil || ob.Counts.Pending != 1 || ob.Counts.Superseded != 3 || ob.Counts.Held != 0 {
			t.Errorf("%s counts %+v %v; want 1 pending, 3 superseded, 0 held", ch, ob.Counts, err)
		}
	}
	// A second release finds nothing held.
	if n, err := s.ReleaseHeldOf(holds, rel, now.Add(time.Minute)); err != nil || n != 0 {
		t.Errorf("second release %d %v; want 0", n, err)
	}
	_ = iss
}

// A release of one held event alone has nothing to cover: its reason is
// kept as given.
func TestReleaseOfOneEventKeepsReason(t *testing.T) {
	s := openTemp(t)
	_, dels, holds := heldStretch(t, s)
	rel := channels.NewGateDecision{Decision: channels.GateNotify, Source: channels.GateSourceMaxHold, Reason: "held 72 h and still open"}
	if n, err := s.ReleaseHeldOf(holds[:1], rel, gateT0.Add(72*time.Hour)); err != nil || n != 2 {
		t.Fatalf("released %d %v", n, err)
	}
	st, _, _, dec := deliveryRow(t, s, dels["tg"][0])
	d, _, _ := s.GateDecision(dec)
	if st != channels.StatusPending || d.Reason != "held 72 h and still open" {
		t.Errorf("row %s, reason %q; want pending with the reason as given", st, d.Reason)
	}
}

// holdEvent adds an event of kind to the issue (none for raised: the issue's
// raise), gates it on the channels and holds it, and returns the delivery
// ids per channel and the hold.
func holdEvent(t *testing.T, s *Store, iss int64, kind string, at time.Time, chans ...string) (map[string]int64, int64) {
	t.Helper()
	if kind != engine.EvRaised {
		if err := s.AddEvent(iss, engine.Event{At: at, Kind: kind, Who: "core", Text: kind}); err != nil {
			t.Fatal(err)
		}
	}
	all, err := s.EventsOf(iss, 1<<62)
	if err != nil {
		t.Fatal(err)
	}
	ev := all[len(all)-1].ID
	var nds []channels.NewDelivery
	for _, ch := range chans {
		nds = append(nds, channels.NewDelivery{IssueID: iss, EventID: ev, Channel: ch, Kind: kind, Status: channels.StatusGated, GateUntil: at.Add(time.Hour)})
	}
	if err := s.CommitDispatch(ev, nds, nil, nil, nil, at); err != nil {
		t.Fatal(err)
	}
	rs, _ := s.Deliveries(iss)
	ids := map[string]int64{}
	var list []int64
	for _, r := range rs[len(rs)-len(chans):] {
		ids[r.Channel] = r.ID
		list = append(list, r.ID)
	}
	h := channels.NewGateDecision{EventID: ev, IssueID: iss, Channels: chans, Decision: channels.GateHold, Source: channels.GateSourceAI, Reason: "held " + kind}
	if n, err := s.DecideGated(list, h, channels.StatusHeld, at.Add(time.Minute)); err != nil || n != len(chans) {
		t.Fatalf("hold %s: %d %v", kind, n, err)
	}
	_, _, _, hold := deliveryRow(t, s, list[0])
	return ids, hold
}

func statusOf(t *testing.T, s *Store, id int64) string {
	t.Helper()
	st, _, _, _ := deliveryRow(t, s, id)
	return st
}

// The page is the newest released row of a judged kind: a held better after
// a held worse leaves the worse to page, not the recovery.
func TestReleasePagesNewestJudgedKind(t *testing.T) {
	s := openTemp(t)
	iss, _ := gateIssue(t, s, "fp-judged", 0)
	raise, h1 := holdEvent(t, s, iss, engine.EvRaised, gateT0, "tg")
	worse, h2 := holdEvent(t, s, iss, engine.EvWorse, gateT0.Add(time.Hour), "tg")
	better, h3 := holdEvent(t, s, iss, engine.EvBetter, gateT0.Add(2*time.Hour), "tg")
	rel := channels.NewGateDecision{Decision: channels.GateNotify, Source: channels.GateSourceMaxHold, Reason: "held 72 h and still open"}
	if n, err := s.ReleaseHeldOf([]int64{h1, h2, h3}, rel, gateT0.Add(72*time.Hour)); err != nil || n != 3 {
		t.Fatalf("released %d %v", n, err)
	}
	for name, c := range map[string]struct {
		id   int64
		want string
	}{"raised": {raise["tg"], channels.StatusSuperseded}, "worse": {worse["tg"], channels.StatusPending}, "better": {better["tg"], channels.StatusSuperseded}} {
		if st := statusOf(t, s, c.id); st != c.want {
			t.Errorf("%s row %s, want %s", name, st, c.want)
		}
	}
}

// A release of follow kinds only pages the newest of them.
func TestReleaseOfFollowKindsOnlyPagesNewest(t *testing.T) {
	s := openTemp(t)
	iss, _ := gateIssue(t, s, "fp-follow", 0)
	b1, h1 := holdEvent(t, s, iss, engine.EvBetter, gateT0, "tg")
	b2, h2 := holdEvent(t, s, iss, engine.EvBetter, gateT0.Add(time.Hour), "tg")
	rel := channels.NewGateDecision{Decision: channels.GateNotify, Source: channels.GateSourceReleased, Reason: "(released by you)"}
	if n, err := s.ReleaseHeldOf([]int64{h1, h2}, rel, gateT0.Add(2*time.Hour)); err != nil || n != 2 {
		t.Fatalf("released %d %v", n, err)
	}
	if a, b := statusOf(t, s, b1["tg"]), statusOf(t, s, b2["tg"]); a != channels.StatusSuperseded || b != channels.StatusPending {
		t.Errorf("rows %s, %s; want superseded, pending", a, b)
	}
}

// The count is per channel: a channel that held only the raise pages it
// without a count, while the channel that held four events says so.
func TestReleaseCountIsPerChannel(t *testing.T) {
	s := openTemp(t)
	iss, _ := gateIssue(t, s, "fp-count", 0)
	raise, h0 := holdEvent(t, s, iss, engine.EvRaised, gateT0, "tg", "mail")
	holds := []int64{h0}
	var last map[string]int64
	for i := 1; i <= 3; i++ {
		var h int64
		last, h = holdEvent(t, s, iss, engine.EvReminder, gateT0.Add(time.Duration(i)*24*time.Hour), "tg")
		holds = append(holds, h)
	}
	rel := channels.NewGateDecision{Decision: channels.GateNotify, Source: channels.GateSourceMaxHold, Reason: "held 72 h and still open"}
	if n, err := s.ReleaseHeldOf(holds, rel, gateT0.Add(80*time.Hour)); err != nil || n != 5 {
		t.Fatalf("released %d %v", n, err)
	}
	reason := func(id int64) (string, string) {
		st, _, _, dec := deliveryRow(t, s, id)
		d, _, _ := s.GateDecision(dec)
		return st, d.Reason
	}
	if st, r := reason(raise["mail"]); st != channels.StatusPending || r != "held 72 h and still open" {
		t.Errorf("mail raise %s %q; want pending without a count", st, r)
	}
	if st, r := reason(last["tg"]); st != channels.StatusPending || r != "held 72 h and still open (covers 4 held events)" {
		t.Errorf("tg reminder %s %q; want pending covering 4", st, r)
	}
}

// DecisionSentNothing is true for a release whose rows were all superseded,
// false for one that paged and for a decision with no row.
func TestDecisionSentNothing(t *testing.T) {
	s := openTemp(t)
	_, dels, holds := heldStretch(t, s)
	rel := channels.NewGateDecision{Decision: channels.GateNotify, Source: channels.GateSourceMaxHold}
	if _, err := s.ReleaseHeldOf(holds, rel, gateT0.Add(72*time.Hour)); err != nil {
		t.Fatal(err)
	}
	_, _, _, oldRel := deliveryRow(t, s, dels["tg"][0])
	_, _, _, pageRel := deliveryRow(t, s, dels["tg"][3])
	for id, want := range map[int64]bool{oldRel: true, pageRel: false, 99999: false} {
		if got, err := s.DecisionSentNothing(id); err != nil || got != want {
			t.Errorf("decision %d: %v %v; want %v", id, got, err, want)
		}
	}
}
