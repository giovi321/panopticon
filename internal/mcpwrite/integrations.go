package mcpwrite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/triage"
)

func (t *Toolset) integrationTools() []triage.Tool {
	if t.Integrations == nil {
		return nil
	}
	id := map[string]any{"type": "string", "description": "Integration instance id, as list_integrations gives it"}
	return []triage.Tool{
		{
			Name: "decide_integration_objects", Write: true, Idempotent: true,
			Description: "Decide objects in an integration's inbox (POST /api/integrations/{id}/bindings): accept binds the object to the node Panopticon proposed, map binds it to a node you name, ignore never proposes it again, reset puts it back in the inbox. " +
				"The decisions take effect at the instance's next report of each object. get_integration_inbox lists the objects. 1 to 1000 decisions.",
			Properties: map[string]any{
				"id": id,
				"decisions": map[string]any{"type": "array", "minItems": 1, "maxItems": integrations.MaxDecisions, "items": map[string]any{
					"type": "object", "additionalProperties": false, "required": []string{"ext", "action"},
					"properties": map[string]any{
						"ext":    map[string]any{"type": "string", "description": "The object's id in the source, as get_integration_inbox gives it"},
						"action": map[string]any{"type": "string", "enum": []string{"accept", "map", "ignore", "reset"}},
						"node":   map[string]any{"type": "string", "description": "Node id to bind to; required for map"},
					},
				}},
			},
			Required: []string{"id", "decisions"},
			Run:      t.decideObjects,
		},
		{
			Name: "reload_integration", Write: true, Idempotent: true,
			Description: "Restart an integration instance with its stored configuration, so it polls again at once. Nothing in the configuration changes.",
			Properties:  map[string]any{"id": id}, Required: []string{"id"},
			Run: t.reloadIntegration,
		},
		{
			Name: "test_integration", Write: true, Idempotent: true,
			Description: "Test the connection of a saved integration instance and report what answered. Rate limited to one test every 5 seconds per caller. Nothing is stored.",
			Properties:  map[string]any{"id": id}, Required: []string{"id"},
			Run: t.testIntegration,
		},
	}
}

func idOf(in json.RawMessage) (string, error) {
	var a struct {
		ID string `json:"id"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if strings.TrimSpace(a.ID) == "" {
		return "", errors.New("id is required")
	}
	return a.ID, nil
}

func (t *Toolset) decideObjects(ctx context.Context, in json.RawMessage) (string, error) {
	var a struct {
		ID        string                  `json:"id"`
		Decisions []integrations.Decision `json:"decisions"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if strings.TrimSpace(a.ID) == "" {
		return "", errors.New("id is required")
	}
	if len(a.Decisions) == 0 || len(a.Decisions) > integrations.MaxDecisions {
		return "", fmt.Errorf("decisions: 1 to %d", integrations.MaxDecisions)
	}
	list, err := t.Integrations.Decide(a.ID, a.Decisions, actor.From(ctx))
	if err != nil {
		return "", err
	}
	return asJSON(list)
}

func (t *Toolset) reloadIntegration(ctx context.Context, in json.RawMessage) (string, error) {
	id, err := idOf(in)
	if err != nil {
		return "", err
	}
	v, err := t.Integrations.Reload(id, actor.From(ctx))
	if err != nil {
		return "", err
	}
	// The view carries the config; the answer is the status only.
	return asJSON(map[string]any{"id": v.ID, "name": v.Name, "enabled": v.Enabled, "status": v.Health.Status, "detail": triage.StripSecrets(v.Health.Detail)})
}

func (t *Toolset) testIntegration(ctx context.Context, in json.RawMessage) (string, error) {
	id, err := idOf(in)
	if err != nil {
		return "", err
	}
	res, err := t.Integrations.TestSaved(ctx, id, "mcp:"+actor.From(ctx))
	if err != nil {
		return "", err
	}
	res.Summary = triage.StripSecrets(res.Summary)
	return asJSON(res)
}
