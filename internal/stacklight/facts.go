package stacklight

import (
	"time"

	"github.com/giovi321/panopticon/internal/engine"
)

// FromIssue reads the tower facts of an engine issue from its events
// and its acknowledgement. maintenance says whether a window holds paging
// for the issue's node now.
//
// The issue counts as unseen while its last raise or worsening is newer
// than AcknowledgedAt. A decision waits while the agent's last answer has
// no decision by the owner after it; that answer is unseen while it is
// newer than AcknowledgedAt.
func FromIssue(p engine.Issue, maintenance bool) IssueFacts {
	alarm := p.Opened
	var answer time.Time
	answered := -1
	for i, e := range p.Events {
		switch e.Kind {
		case engine.EvWorse, engine.EvRaised:
			if e.At.After(alarm) {
				alarm = e.At
			}
		case engine.EvAgentNote:
			answer, answered = e.At, i
		}
	}
	decided := false
	if answered >= 0 {
		for _, e := range p.Events[answered+1:] {
			if e.Who == "me" {
				decided = true
			}
		}
	}
	triage := engine.TriageStateOf(p.Events)
	f := IssueFacts{
		ID: p.ID, Ref: p.Ref, Title: p.Title, Node: p.Node, Severity: p.Severity, State: p.State,
		Unseen:        p.AcknowledgedAt.Before(alarm),
		Informational: p.Informational,
		Held:          !p.HeldUntil.IsZero(),
		Thinking:      triage == engine.TriageThinking,
		Maintenance:   maintenance && p.State != engine.StateResolved,
	}
	if p.Node == "" {
		f.Node = p.Root
	}
	f.DecisionWaiting = answered >= 0 && !decided && triage == engine.TriageAnswered && p.State == engine.StateOpen
	f.AnswerUnseen = f.DecisionWaiting && p.AcknowledgedAt.Before(answer)
	return f
}
