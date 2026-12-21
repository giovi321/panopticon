package api

import (
	"context"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/channels"
)

// ReleaseHolds pages every event still held by one of the decisions,
// without a verdict: a release decision with source released per hold, as a
// missed verdict releases, and the outbox is woken. A Telegram "Page me"
// stores missed on the hold it lists and releases the issue's other open
// holds this way. It returns how many deliveries moved.
func (s *Server) ReleaseHolds(ctx context.Context, decisionIDs []int64) (int, error) {
	if err := s.gateReady(); err != nil {
		return 0, err
	}
	if len(decisionIDs) == 0 {
		return 0, nil
	}
	// The reason names who released, when the context says.
	reason := gateReleaseReason
	if who := actor.From(ctx); who != actor.Unknown {
		reason = "(released by " + who + ")"
	}
	rel := channels.NewGateDecision{Decision: channels.GateNotify, Reason: reason, Source: channels.GateSourceReleased}
	n, err := s.Gate.ReleaseHeldOf(decisionIDs, rel, s.gateNow())
	if err != nil {
		return 0, err
	}
	if n > 0 && s.Outbox != nil {
		s.Outbox.Wake()
	}
	return n, nil
}
