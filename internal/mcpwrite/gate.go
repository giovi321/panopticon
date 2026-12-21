package mcpwrite

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/giovi321/panopticon/internal/triage"
)

func (t *Toolset) gateTools() []triage.Tool {
	if t.GateFeedback == nil {
		return nil
	}
	return []triage.Tool{{
		Name: "gate_feedback", Write: true,
		Description: "Give the owner's verdict on a notification gate decision (ids from list_gate_decisions). missed: a held event that should have paged; it is released, with the issue's other open holds while it is still open, and the issue pages now, once per channel. " +
			"ok_hold: a held event that was right to hold. noise: a page that should have been held. useful: a page that was right. missed and ok_hold apply to hold decisions, noise and useful to notify decisions that sent a page (not a release whose rows were all superseded). " +
			"The verdicts tune the gate's examples. Refused for the triage agent.",
		Properties: map[string]any{
			"decision": map[string]any{"type": "integer", "minimum": 1, "description": "Gate decision id, from list_gate_decisions"},
			"verdict":  map[string]any{"type": "string", "enum": []string{"missed", "ok_hold", "noise", "useful"}, "description": "The verdict"},
			"note":     map[string]any{"type": "string", "description": "Why, at most 1000 characters; optional"},
		},
		Required: []string{"decision", "verdict"},
		Run:      t.gateFeedback,
	}}
}

func (t *Toolset) gateFeedback(ctx context.Context, in json.RawMessage) (string, error) {
	if err := refuseTriage(ctx, "give gate feedback"); err != nil {
		return "", err
	}
	var a struct {
		Decision int64  `json:"decision"`
		Verdict  string `json:"verdict"`
		Note     string `json:"note"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if a.Decision <= 0 {
		return "", errors.New("decision must be a positive number")
	}
	if a.Verdict == "" {
		return "", errors.New("verdict is required")
	}
	res, err := t.GateFeedback(ctx, a.Decision, a.Verdict, a.Note, "mcp")
	if err != nil {
		return "", err
	}
	return asJSON(res)
}
