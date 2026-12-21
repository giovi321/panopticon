package api_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

// heldAgain holds a further event of the issue on "page" and returns its
// delivery and hold.
func (g *gateFix) heldAgain(t *testing.T, iss int64, kind string) (int64, int64) {
	t.Helper()
	if err := g.db.AddEvent(iss, engine.Event{At: g.now, Kind: kind, Who: "core", Text: kind}); err != nil {
		t.Fatal(err)
	}
	evs, err := g.db.EventsOf(iss, 1<<62)
	if err != nil {
		t.Fatal(err)
	}
	ev := evs[len(evs)-1].ID
	del := g.gated(t, iss, ev)
	return del, g.decide(t, iss, ev, del, channels.GateHold, "held "+kind, channels.GateSourceAI)
}

// missed on a hold a release already ended stores the verdict and releases
// nothing: the issue's newer open holds stay held.
func TestMissedOnReleasedHoldLeavesNewerHolds(t *testing.T) {
	g := newGateFix(t)
	iss, _, h1 := g.held(t, "old", "first stretch")
	rel := channels.NewGateDecision{Decision: channels.GateNotify, Source: channels.GateSourceMaxHold, Reason: "held 72 h and still open"}
	if n, err := g.db.ReleaseHeldOf([]int64{h1}, rel, g.now); err != nil || n != 1 {
		t.Fatalf("first release %d %v", n, err)
	}
	g.now = g.now.Add(time.Hour)
	del2, h2 := g.heldAgain(t, iss, engine.EvWorse)

	w := g.do("POST", "/api/gate/decisions/"+itoa(h1)+"/feedback", `{"verdict":"missed"}`)
	g.want(w, 200)
	var res struct{ Released int }
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.Released != 0 {
		t.Fatalf("result %s %v; want released 0", w.Body.String(), err)
	}
	st := ""
	rs, _ := g.db.Deliveries(iss)
	for _, r := range rs {
		if r.ID == del2 {
			st = r.Status
		}
	}
	if st != channels.StatusHeld {
		t.Errorf("newer row %s, want held", st)
	}
	open, _ := g.db.GateDecisions(channels.GateFilter{IssueID: iss, Open: true})
	if len(open) != 1 || open[0].ID != h2 {
		t.Errorf("open holds %+v, want the newer hold", open)
	}
}

// noise and useful are refused on a release that paged nothing: every row it
// settled was superseded by a newer page.
func TestPageVerdictOnSupersededReleaseIs400(t *testing.T) {
	g := newGateFix(t)
	iss, d1, h1 := g.held(t, "s", "raise")
	d2, h2 := g.heldAgain(t, iss, engine.EvReminder)
	rel := channels.NewGateDecision{Decision: channels.GateNotify, Source: channels.GateSourceMaxHold, Reason: "held 72 h and still open"}
	if n, err := g.db.ReleaseHeldOf([]int64{h1, h2}, rel, g.now); err != nil || n != 2 {
		t.Fatalf("release %d %v", n, err)
	}
	decOf := func(del int64) int64 {
		rs, _ := g.db.Deliveries(iss)
		for _, r := range rs {
			if r.ID == del {
				return r.GateDecisionID
			}
		}
		return 0
	}
	old, page := decOf(d1), decOf(d2)
	for _, v := range []string{"noise", "useful"} {
		w := g.do("POST", "/api/gate/decisions/"+itoa(old)+"/feedback", `{"verdict":"`+v+`"}`)
		if w.Code != 400 || !strings.Contains(w.Body.String(), "sent nothing") {
			t.Errorf("%s on the superseded release: %d %s; want 400", v, w.Code, w.Body.String())
		}
	}
	g.want(g.do("POST", "/api/gate/decisions/"+itoa(page)+"/feedback", `{"verdict":"useful"}`), 200)
}
