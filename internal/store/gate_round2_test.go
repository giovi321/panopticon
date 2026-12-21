package store

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

// twoHolds stores an issue held on its raised event and then on a worse
// event, both on tg, and returns the delivery ids and hold ids per event.
func twoHolds(t *testing.T, s *Store) (iss int64, evs [2]int64, dels [2]int64, holds [2]int64) {
	t.Helper()
	iss, evs[0] = gateIssue(t, s, "fp", 0)
	if err := s.AddEvent(iss, engine.Event{At: gateT0.Add(time.Minute), Kind: engine.EvWorse, Who: "core", Text: "w"}); err != nil {
		t.Fatal(err)
	}
	all, err := s.EventsOf(iss, 1<<62)
	if err != nil || len(all) < 2 {
		t.Fatalf("events %v %v", all, err)
	}
	evs[1] = all[len(all)-1].ID
	until := gateT0.Add(time.Hour)
	for i, ev := range evs {
		kind := engine.EvRaised
		if i == 1 {
			kind = engine.EvWorse
		}
		if err := s.CommitDispatch(ev, []channels.NewDelivery{{IssueID: iss, EventID: ev, Channel: "tg", Kind: kind,
			Status: channels.StatusGated, GateUntil: until}}, nil, nil, nil, gateT0); err != nil {
			t.Fatal(err)
		}
		rs, _ := s.Deliveries(iss)
		dels[i] = rs[len(rs)-1].ID
		h := channels.NewGateDecision{EventID: ev, IssueID: iss, Channels: []string{"tg"}, Decision: channels.GateHold, Source: channels.GateSourceAI}
		if n, err := s.DecideGated([]int64{dels[i]}, h, channels.StatusHeld, gateT0.Add(time.Duration(i+1)*time.Minute)); err != nil || n != 1 {
			t.Fatalf("hold %d: %d %v", i, n, err)
		}
		_, _, _, holds[i] = deliveryRow(t, s, dels[i])
	}
	return
}

func checkTwoReleased(t *testing.T, s *Store, evs, dels, holds [2]int64) {
	t.Helper()
	// The newer row pages; the older one on the same channel is superseded.
	for i, want := range []string{channels.StatusSuperseded, channels.StatusPending} {
		st, _, _, dec := deliveryRow(t, s, dels[i])
		d, ok, _ := s.GateDecision(dec)
		if st != want || !ok || d.EventID != evs[i] || d.Supersedes != holds[i] || d.Source != channels.GateSourceMaxHold ||
			len(d.Channels) != 1 || d.Channels[0] != "tg" {
			t.Errorf("row %d: %s, decision %+v; want %s under a release of event %d superseding %d", i, st, d, want, evs[i], holds[i])
		}
	}
	if open, _ := s.GateDecisions(channels.GateFilter{Open: true}); len(open) != 0 {
		t.Errorf("still open: %+v", open)
	}
	if held, _ := s.HeldOpen(gateT0.Add(2 * time.Hour)); len(held) != 0 {
		t.Errorf("held open: %+v", held)
	}
}

func TestReleaseHeldOfTwoHoldsOnOneIssue(t *testing.T) {
	s := openTemp(t)
	iss, evs, dels, holds := twoHolds(t, s)
	rel := channels.NewGateDecision{EventID: evs[0], IssueID: iss, Decision: channels.GateNotify, Source: channels.GateSourceMaxHold, Reason: "held 72 h and still open"}
	if n, err := s.ReleaseHeldOf(holds[:], rel, gateT0.Add(90*time.Minute)); err != nil || n != 2 {
		t.Fatalf("released %d %v", n, err)
	}
	checkTwoReleased(t, s, evs, dels, holds)
}

func TestReleaseHeldTwoHoldsOnOneIssue(t *testing.T) {
	s := openTemp(t)
	iss, evs, dels, holds := twoHolds(t, s)
	rel := channels.NewGateDecision{EventID: evs[0], IssueID: iss, Decision: channels.GateNotify, Source: channels.GateSourceMaxHold}
	if n, err := s.ReleaseHeld(dels[:], rel, gateT0.Add(90*time.Minute)); err != nil || n != 2 {
		t.Fatalf("released %d %v", n, err)
	}
	checkTwoReleased(t, s, evs, dels, holds)
}

func TestReleaseRefusesNonNotify(t *testing.T) {
	s := openTemp(t)
	iss, ev, holdID, ids := heldEvent(t, s, "fp", "tg")
	bad := channels.NewGateDecision{EventID: ev, IssueID: iss, Decision: channels.GateHold, Source: channels.GateSourceReleased}
	if _, err := s.ReleaseHeld([]int64{ids["tg"]}, bad, gateT0.Add(time.Hour)); err == nil {
		t.Error("ReleaseHeld took a hold")
	}
	if _, err := s.ReleaseHeldOf([]int64{holdID}, bad, gateT0.Add(time.Hour)); err == nil {
		t.Error("ReleaseHeldOf took a hold")
	}
	if st, _, _, _ := deliveryRow(t, s, ids["tg"]); st != channels.StatusHeld {
		t.Errorf("status %s, want held", st)
	}
	if all, _ := s.GateDecisions(channels.GateFilter{IssueID: iss}); len(all) != 1 {
		t.Errorf("decisions %d, want only the hold", len(all))
	}
}

func TestCommitDispatchLogsDowngrade(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	s := openTemp(t)
	iss, ev := gateIssue(t, s, "fp", 0)
	ds := []channels.NewDelivery{
		{IssueID: iss, EventID: ev, Channel: "a", Kind: engine.EvRaised, Status: channels.StatusHeld},
		{IssueID: iss, EventID: ev, Channel: "b", Kind: engine.EvRaised},
	}
	if err := s.CommitDispatch(ev, ds, nil, nil, nil, gateT0); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if strings.Count(out, "level=WARN") != 1 || !strings.Contains(out, "channel=a") || !strings.Contains(out, "status=held") {
		t.Errorf("log %q, want one warning for channel a", out)
	}
}
