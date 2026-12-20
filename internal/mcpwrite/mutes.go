package mcpwrite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/maint"
	"github.com/giovi321/panopticon/internal/triage"
)

func (t *Toolset) muteTools() []triage.Tool {
	if t.Engine == nil {
		return nil
	}
	ruleID := map[string]any{"type": "integer", "description": "Rule id, from list_rules"}
	issueRef := map[string]any{"type": "string", "description": triage.IssueRefDoc}
	with := func(base map[string]any) map[string]any {
		for k, v := range untilProps {
			base[k] = v
		}
		return base
	}
	var out []triage.Tool
	if t.Rules != nil {
		out = append(out,
			triage.Tool{
				Name: "mute_rule", Write: true, Idempotent: true,
				Description: "Mute a rule until a time: it keeps evaluating and opening issues, but the paging channels (Telegram, webhook) get none of its events until the mute ends, when each gets one notice per issue of the rule still open. " +
					"The end must be in the future and at most 366 days ahead. mutedBy is the name of the caller.",
				Properties: with(map[string]any{"id": ruleID}), Required: []string{"id"},
				Run: t.muteRule,
			},
			triage.Tool{
				Name: "unmute_rule", Write: true, Idempotent: true,
				Description: "Lift a rule's mute now; the paging channels get their notice for the issues of the rule still open.",
				Properties:  map[string]any{"id": ruleID}, Required: []string{"id"},
				Run: t.unmuteRule,
			})
	}
	out = append(out,
		triage.Tool{
			Name: "snooze_issue", Write: true, Idempotent: true,
			Description: "Snooze one issue until a time (the same decision as Snooze in the web UI); it reopens when the time passes. The end must be in the future; the triage actor is limited to 30 days.",
			Properties:  with(map[string]any{"issue": issueRef}), Required: []string{"issue"},
			Run: t.snooze,
		},
		triage.Tool{
			Name: "unsnooze_issue", Write: true, Idempotent: true,
			Description: "End an issue's snooze (or ignore) now; it is open again.",
			Properties:  map[string]any{"issue": issueRef}, Required: []string{"issue"},
			Run: t.unsnooze,
		})
	return out
}

func (t *Toolset) muteRule(ctx context.Context, in json.RawMessage) (string, error) {
	if err := refuseTriage(ctx, "mute rules"); err != nil {
		return "", err
	}
	var a struct {
		untilArgs
		ID int64 `json:"id"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if a.ID <= 0 {
		return "", errors.New("id must be a positive number")
	}
	until, err := a.resolve(t.now())
	if err != nil {
		return "", err
	}
	patch, _ := json.Marshal(map[string]any{"mutedUntil": until.UTC().Format(time.RFC3339)})
	r, err := t.Rules.Patch(a.ID, patch, actor.From(ctx))
	if err != nil {
		return "", err
	}
	return muteAnswer(r)
}

func (t *Toolset) unmuteRule(ctx context.Context, in json.RawMessage) (string, error) {
	var a idArgs
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if a.ID <= 0 {
		return "", errors.New("id must be a positive number")
	}
	r, err := t.Rules.Patch(a.ID, json.RawMessage(`{"mutedUntil": null}`), actor.From(ctx))
	if err != nil {
		return "", err
	}
	return muteAnswer(r)
}

func muteAnswer(r engine.Rule) (string, error) {
	return asJSON(map[string]any{"id": r.ID, "name": r.Name, "mutedUntil": r.MutedUntil, "mutedBy": r.MutedBy})
}

func (t *Toolset) decide(ctx context.Context, id int64, kind string, until time.Time) (string, error) {
	if id <= 0 {
		return "", errors.New("id must be a positive number")
	}
	p, err := t.Engine.Decide(id, kind, until, actor.From(ctx))
	if err != nil {
		return "", err
	}
	if t.AfterDecision != nil {
		t.AfterDecision(id)
	}
	return asJSON(map[string]any{"id": p.ID, "ref": p.Ref, "title": p.Title, "state": p.State, "snoozedUntil": nilZero(p.SnoozedUntil)})
}

func nilZero(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}

func (t *Toolset) snooze(ctx context.Context, in json.RawMessage) (string, error) {
	var a struct {
		untilArgs
		Issue json.RawMessage `json:"issue"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	id, err := triage.ResolveIssueArg(t.Engine, a.Issue)
	if err != nil {
		return "", err
	}
	now := t.now()
	until, err := a.resolve(now)
	if err != nil {
		return "", err
	}
	if actor.IsTriage(actor.From(ctx)) && until.After(now.Add(maint.MaxLength)) {
		return "", fmt.Errorf("triage does not snooze for more than %d days", int(maint.MaxLength/(24*time.Hour)))
	}
	return t.decide(ctx, id, "snooze", until)
}

func (t *Toolset) unsnooze(ctx context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Issue json.RawMessage `json:"issue"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	id, err := triage.ResolveIssueArg(t.Engine, a.Issue)
	if err != nil {
		return "", err
	}
	return t.decide(ctx, id, "unsnooze", time.Time{})
}
