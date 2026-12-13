package triage

import (
	"context"
	"errors"
	"fmt"

	"github.com/giovi321/panopticon/internal/ai"
)

// AsAITarget lets the router run a triage target that has no counterpart in
// package ai (the webhook and the MQTT target, which post the context bundle
// as data). id and typ are the target's id and ai type. A target that is
// accepted and answers later reports it with ai.ErrDeferred.
func AsAITarget(id, typ string, t Target) ai.Target { return &aiAdapter{id: id, typ: typ, inner: t} }

type aiAdapter struct {
	id, typ string
	inner   Target
}

func (a *aiAdapter) ID() string   { return a.id }
func (a *aiAdapter) Type() string { return a.typ }

// AnswersInCall is false: a webhook may answer later, and an MQTT target
// waits for a reply on a topic.
func (a *aiAdapter) AnswersInCall() bool { return false }

func (a *aiAdapter) Run(ctx context.Context, req ai.Request) (ai.Answer, error) {
	b, _ := req.Data.(*Bundle)
	if b == nil {
		return ai.Answer{Status: ai.StatusFailed}, fmt.Errorf("%s: the request has no context bundle", a.id)
	}
	q, _ := req.Fields["question"].(string)
	ans, err := a.inner.Run(ctx, Request{Session: req.Session, Bundle: b, Question: q})
	out := ai.Answer{Status: ai.StatusOK, Text: ans.Text, Session: ans.Session, Runner: a.typ, TokensIn: ans.Tokens}
	if ans.CostUSD > 0 {
		c := ans.CostUSD
		out.CostUSD = &c
	}
	if err != nil {
		out.Status = ai.StatusFailed
		if errors.Is(err, ErrDeferred) {
			return out, ai.ErrDeferred
		}
	}
	return out, err
}
