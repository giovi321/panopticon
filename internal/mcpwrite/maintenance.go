package mcpwrite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/maint"
	"github.com/giovi321/panopticon/internal/triage"
)

// refuseTriage fails a tool the triage agent may not call: it reads alert
// text from outside, so it must not silence paging or delete map entries.
func refuseTriage(ctx context.Context, what string) error {
	if actor.From(ctx) == triage.ActorName {
		return fmt.Errorf("triage does not %s", what)
	}
	return nil
}

func (t *Toolset) maintenanceTools() []triage.Tool {
	if t.Maint == nil {
		return nil
	}
	str := func(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
	props := func(withID bool) map[string]any {
		p := map[string]any{
			"scope":    str("What the window covers: all, node:<glob> (for example node:host1 or node:web-*), kind:<kind> or tag:<tag>; default all"),
			"from":     str("Start, RFC 3339 with a zone; default now"),
			"until":    str("End, RFC 3339 with a zone. Give until or duration, not both"),
			"duration": str("Length from the start, such as 90m or 2h. Give until or duration, not both"),
			"reason":   str("Why, shown in the notices"),
		}
		if withID {
			p["id"] = map[string]any{"type": "integer", "description": "Window id, from list_maintenance_windows"}
		}
		return p
	}
	return []triage.Tool{
		{
			Name: "create_maintenance_window", Write: true,
			Description: "Open a maintenance window: for its scope and time, the paging channels (Telegram, webhook) get none of the alert events, as the Maintenance screen does. Refused for the triage agent. " +
				"The window starts at from (default now) and ends at until or after duration.",
			Properties: props(false),
			Run:        t.createMaintenance,
		},
		{
			Name: "update_maintenance_window", Write: true, Idempotent: true,
			Description: "Change a maintenance window: give only the fields to change. Refused for the triage agent.",
			Properties:  props(true), Required: []string{"id"},
			Run: t.updateMaintenance,
		},
		{
			Name: "end_maintenance_window", Write: true, Idempotent: true,
			Description: "End a maintenance window now (what End now does in the web UI, DELETE /api/maintenance/{id}); the window stays in the list as ended. Refused for the triage agent.",
			Properties:  map[string]any{"id": map[string]any{"type": "integer", "description": "Window id, from list_maintenance_windows"}}, Required: []string{"id"},
			Run: t.endMaintenance,
		},
	}
}

// maintFields are the window fields a call gives; a field left out stays
// nil, so an update changes only what was passed.
type maintFields struct {
	Scope    *string `json:"scope"`
	From     *string `json:"from"`
	Until    *string `json:"until"`
	Duration *string `json:"duration"`
	Reason   *string `json:"reason"`
}

func (a maintFields) input() maint.Input {
	return maint.Input{Scope: a.Scope, From: a.From, Until: a.Until, Duration: a.Duration, Reason: a.Reason}
}

func (t *Toolset) createMaintenance(ctx context.Context, in json.RawMessage) (string, error) {
	if err := refuseTriage(ctx, "open maintenance windows"); err != nil {
		return "", err
	}
	var a maintFields
	if err := decode(in, &a); err != nil {
		return "", err
	}
	w, err := t.Maint.Create(a.input(), actor.From(ctx))
	if err != nil {
		return "", err
	}
	return asJSON(w)
}

func (t *Toolset) updateMaintenance(ctx context.Context, in json.RawMessage) (string, error) {
	if err := refuseTriage(ctx, "change maintenance windows"); err != nil {
		return "", err
	}
	var a struct {
		maintFields
		ID int64 `json:"id"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if a.ID <= 0 {
		return "", errors.New("id must be a positive number")
	}
	w, err := t.Maint.Patch(a.ID, a.input())
	if err != nil {
		return "", err
	}
	return asJSON(w)
}

func (t *Toolset) endMaintenance(ctx context.Context, in json.RawMessage) (string, error) {
	if err := refuseTriage(ctx, "end maintenance windows"); err != nil {
		return "", err
	}
	var a idArgs
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if a.ID <= 0 {
		return "", errors.New("id must be a positive number")
	}
	w, err := t.Maint.End(a.ID)
	if err != nil {
		return "", err
	}
	return asJSON(w)
}
