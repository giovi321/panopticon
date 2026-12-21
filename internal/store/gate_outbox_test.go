package store

import (
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

func TestIssueGatedUntilLatestWaitingRow(t *testing.T) {
	s := openTemp(t)
	iss, ev := gateIssue(t, s, "fp", 0)
	if u, err := s.IssueGatedUntil(iss); err != nil || !u.IsZero() {
		t.Fatalf("no gated row: %v %v", u, err)
	}
	until := gateT0.Add(150 * time.Second)
	ids := gatedRows(t, s, iss, ev, until, "tg", "hook")
	if u, err := s.IssueGatedUntil(iss); err != nil || !u.Equal(until) {
		t.Fatalf("until %v %v, want %v", u, err, until)
	}
	// Rows that left gated do not count.
	if _, err := s.DecideGated([]int64{ids["tg"], ids["hook"]}, channels.NewGateDecision{EventID: ev, IssueID: iss,
		Decision: channels.GateNotify, Source: channels.GateSourceAI}, channels.StatusPending, gateT0); err != nil {
		t.Fatal(err)
	}
	if u, err := s.IssueGatedUntil(iss); err != nil || !u.IsZero() {
		t.Fatalf("after the decision: %v %v", u, err)
	}
}

// raiseAndWorse stores a raised delivery with status raised and a later
// pending worse of the same issue on tg. It returns the issue, the raised
// event and both delivery ids.
func raiseAndWorse(t *testing.T, s *Store, raised string) (int64, int64, int64, int64) {
	t.Helper()
	iss, ev := gateIssue(t, s, "fp", 0)
	raise := channels.NewDelivery{IssueID: iss, EventID: ev, Channel: "tg", Kind: engine.EvRaised, Status: raised, GateUntil: gateT0.Add(150 * time.Second)}
	var gs []channels.NewGateDecision
	if raised == channels.StatusHeld {
		gs = append(gs, channels.NewGateDecision{EventID: ev, IssueID: iss, Channels: []string{"tg"}, Decision: channels.GateHold, Source: channels.GateSourceRule})
	}
	if err := s.CommitDispatch(ev, []channels.NewDelivery{raise}, nil, nil, gs, gateT0); err != nil {
		t.Fatal(err)
	}
	if err := s.AddEvent(iss, engine.Event{At: gateT0, Kind: engine.EvWorse, Who: "core", Text: "w"}); err != nil {
		t.Fatal(err)
	}
	evs, _ := s.EventsOf(iss, 1<<62)
	worse := evs[len(evs)-1].ID
	if err := s.CommitDispatch(worse, []channels.NewDelivery{{IssueID: iss, EventID: worse, Channel: "tg", Kind: engine.EvWorse}}, nil, nil, nil, gateT0); err != nil {
		t.Fatal(err)
	}
	rs, _ := s.Deliveries(iss)
	return iss, ev, rs[0].ID, rs[1].ID
}

func dueIDs(t *testing.T, s *Store, at time.Time) []int64 {
	t.Helper()
	due, err := s.Due("tg", at, 10)
	if err != nil {
		t.Fatal(err)
	}
	var out []int64
	for _, p := range due {
		out = append(out, p.ID)
	}
	return out
}

// Review focus 2: a worse cannot be sent before the gated raise of the same
// issue on the same channel.
func TestWorseWaitsForGatedRaise(t *testing.T) {
	s := openTemp(t)
	iss, ev, raise, _ := raiseAndWorse(t, s, channels.StatusGated)
	if got := dueIDs(t, s, gateT0.Add(time.Minute)); len(got) != 0 {
		t.Fatalf("due %v while the raise is gated", got)
	}
	if _, err := s.DecideGated([]int64{raise}, channels.NewGateDecision{EventID: ev, IssueID: iss, Decision: channels.GateNotify,
		Source: channels.GateSourceAI}, channels.StatusPending, gateT0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := dueIDs(t, s, gateT0.Add(time.Minute)); len(got) != 1 || got[0] != raise {
		t.Fatalf("due %v, want the raise %d first", got, raise)
	}
}

func TestHeldRaiseDoesNotBlockWorse(t *testing.T) {
	s := openTemp(t)
	_, _, _, worse := raiseAndWorse(t, s, channels.StatusHeld)
	if got := dueIDs(t, s, gateT0); len(got) != 1 || got[0] != worse {
		t.Fatalf("due %v, want the worse %d", got, worse)
	}
}

func TestGateCounts(t *testing.T) {
	s := openTemp(t)
	if c, err := s.GateCounts(gateT0); err != nil || c != (channels.GateCounts{}) {
		t.Fatalf("empty: %+v %v", c, err)
	}
	raiseAndWorse(t, s, channels.StatusHeld)
	iss, ev := gateIssue(t, s, "fp2", 0)
	gatedRows(t, s, iss, ev, gateT0.Add(150*time.Second), "tg", "hook")
	c, err := s.GateCounts(gateT0)
	if err != nil || c != (channels.GateCounts{Gated: 2, HeldOpen: 1}) {
		t.Fatalf("counts %+v %v", c, err)
	}
	if _, err := s.ReleaseGatedPast(gateT0.Add(150 * time.Second)); err != nil {
		t.Fatal(err)
	}
	c, _ = s.GateCounts(gateT0.Add(150 * time.Second))
	if c != (channels.GateCounts{FailOpen: 1, HeldOpen: 1}) {
		t.Fatalf("after the release %+v", c)
	}
	// The budget fail-open counts too.
	iss3, ev3 := gateIssue(t, s, "fp3", 0)
	ids := gatedRows(t, s, iss3, ev3, gateT0.Add(time.Hour), "tg")
	if _, err := s.DecideGated([]int64{ids["tg"]}, channels.NewGateDecision{EventID: ev3, IssueID: iss3, Decision: channels.GateNotify,
		Source: channels.GateSourceCap}, channels.StatusPending, gateT0); err != nil {
		t.Fatal(err)
	}
	if c, _ = s.GateCounts(gateT0); c.FailOpen != 2 {
		t.Fatalf("fail-open with the cap %+v", c)
	}
}
