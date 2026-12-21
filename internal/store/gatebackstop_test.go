package store

import (
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
)

func TestGateFeedbackSince(t *testing.T) {
	s := openTemp(t)
	iss, ev := gateIssue(t, s, "fp", 9)
	var ids []int64
	for _, at := range []time.Time{gateT0.Add(-time.Hour), gateT0, gateT0.Add(time.Hour)} {
		gs := []channels.NewGateDecision{{EventID: ev, IssueID: iss, RuleID: 9, Decision: channels.GateHold, Source: channels.GateSourceAI, Reason: "r"}}
		if err := s.CommitDispatch(ev, nil, nil, nil, gs, at); err != nil {
			t.Fatal(err)
		}
		all, err := s.GateDecisions(channels.GateFilter{IssueID: iss, Limit: 1})
		if err != nil || len(all) == 0 {
			t.Fatal(err)
		}
		ids = append(ids, all[0].ID)
		if _, err := s.AddGateFeedback(channels.NewGateFeedback{DecisionID: all[0].ID, Verdict: channels.VerdictMissed, Origin: channels.FeedbackOwner}, at); err != nil {
			t.Fatal(err)
		}
	}
	fs, err := s.GateFeedbackSince(gateT0)
	if err != nil || len(fs) != 2 || fs[0].DecisionID != ids[1] || fs[1].DecisionID != ids[2] {
		t.Errorf("feedback since %v (%v), want decisions %v oldest first", fs, err, ids[1:])
	}
}

func TestTaskSpend(t *testing.T) {
	s := openTemp(t)
	for _, x := range []struct {
		day, target, task string
		usd               float64
	}{
		{"2026-11-14", "runner", "notify-gate", 5},
		{"2026-11-15", "runner", "notify-gate", 1},
		{"2026-11-20", "api", "notify-gate", 0.25},
		{"2026-11-20", "api", "triage", 9},
		{"2026-12-15", "runner", "notify-gate", 7},
	} {
		if err := s.AddSpend(x.day, x.target, x.task, x.usd, 0, 0); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.TaskSpend("notify-gate", "2026-11-15", "2026-12-15")
	if err != nil || got != 1.25 {
		t.Errorf("spend %v (%v), want 1.25", got, err)
	}
}
