package api_test

import (
	"context"
	"testing"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/channels"
)

// ReleaseHolds pages held events without storing a verdict: the release
// decision has source released, the rows go out at once, and no feedback is
// written.
func TestReleaseHoldsWithoutVerdict(t *testing.T) {
	g := newGateFix(t)
	iss, del, hold := g.held(t, "a", "review tooling failure")
	n, err := g.srv.ReleaseHolds(context.Background(), []int64{hold})
	if err != nil || n != 1 {
		t.Fatalf("released %d %v", n, err)
	}
	rs, _ := g.db.Deliveries(iss)
	if len(rs) != 1 || rs[0].ID != del || rs[0].Status != channels.StatusPending {
		t.Fatalf("delivery after release: %+v", rs)
	}
	ds, _ := g.db.GateDecisions(channels.GateFilter{IssueID: iss, Limit: 1})
	if len(ds) != 1 || ds[0].Source != channels.GateSourceReleased || ds[0].Reason != "(released by you)" || ds[0].Supersedes != hold {
		t.Fatalf("release decision: %+v", ds)
	}
	if fbs, _ := g.db.GateFeedbackOf(hold); len(fbs) != 0 {
		t.Errorf("feedback stored: %+v", fbs)
	}
	if n, err := g.o.DeliverDue(context.Background(), "page"); err != nil || n != 1 {
		t.Fatalf("deliver: %d %v", n, err)
	}
	// With an actor in the context the reason names it.
	iss2, _, hold2 := g.held(t, "b", "r")
	if n, err := g.srv.ReleaseHolds(actor.With(context.Background(), "telegram:7001"), []int64{hold2}); err != nil || n != 1 {
		t.Fatalf("release with actor %d %v", n, err)
	}
	if ds, _ := g.db.GateDecisions(channels.GateFilter{IssueID: iss2, Limit: 1}); len(ds) != 1 || ds[0].Reason != "(released by telegram:7001)" {
		t.Errorf("release decision with actor: %+v", ds)
	}
	// Nothing left to release: 0, no error.
	if n, err := g.srv.ReleaseHolds(context.Background(), []int64{hold}); err != nil || n != 0 {
		t.Errorf("second release %d %v", n, err)
	}
	if n, err := (&api.Server{}).ReleaseHolds(context.Background(), []int64{hold}); err == nil || n != 0 {
		t.Errorf("without a gate store: %d %v", n, err)
	}
}
