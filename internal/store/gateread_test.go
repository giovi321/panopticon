package store

import (
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
)

func TestGateReadIssueLists(t *testing.T) {
	s := openTemp(t)
	// Two openings of one fingerprint, one old; one issue of another rule on
	// the same node; one resolved issue of the rule.
	a, _ := gateIssue(t, s, "fp-1", 3)
	old, err := s.InsertIssue(engine.Issue{Fingerprint: "fp-1", Node: "node-a", Root: "node-a", Title: "old", State: engine.StateResolved,
		Severity: "warning", RuleID: 3, Opened: gateT0.Add(-40 * 24 * time.Hour)}, engine.Event{At: gateT0, Kind: engine.EvRaised, Who: "core", Text: "r"})
	if err != nil {
		t.Fatal(err)
	}
	recent, err := s.InsertIssue(engine.Issue{Fingerprint: "fp-1", Node: "node-a", Root: "node-a", Title: "recent", State: engine.StateResolved,
		Severity: "warning", RuleID: 3, Opened: gateT0.Add(-5 * 24 * time.Hour)}, engine.Event{At: gateT0, Kind: engine.EvRaised, Who: "core", Text: "r"})
	if err != nil {
		t.Fatal(err)
	}
	other, _ := gateIssue(t, s, "fp-2", 9)

	got, err := s.IssuesByFingerprint("fp-1", gateT0.Add(-30*24*time.Hour), a)
	if err != nil || len(got) != 1 || got[0].ID != recent.ID {
		t.Errorf("earlier openings %v %v, want only issue %d (not %d)", got, err, recent.ID, old.ID)
	}
	got, err = s.IssuesOfRuleSince(3, gateT0.Add(-24*time.Hour))
	if err != nil || len(got) != 1 || got[0].ID != a {
		t.Errorf("rule issues %v %v, want the open issue %d only", got, err, a)
	}
	got, err = s.OpenIssuesOnNode("node-a")
	if err != nil || len(got) != 2 {
		t.Errorf("node issues %v %v, want the 2 open ones (%d, %d)", got, err, a, other)
	}
}

func TestCountGateRunPrunesOldDays(t *testing.T) {
	s := openTemp(t)
	for _, d := range []string{"2026-12-01", "2026-12-12", "2026-12-14"} {
		if err := s.CountGateRun(d); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CountGateRun("2026-12-20"); err != nil {
		t.Fatal(err)
	}
	keys, err := s.MetaKeys("gate_runs:")
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 2 {
		t.Errorf("keys %v, want the two within 7 days (12-14 and 12-20)", keys)
	}
	if n, err := s.GateRunsToday("2026-12-20"); err != nil || n != 1 {
		t.Errorf("runs %d %v", n, err)
	}
}
