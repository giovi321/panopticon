package mcpwrite

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/triage"
)

// SmartOps is what the SMART write tools call; *api.Server implements it,
// the same code POST /api/smart/hosts/{node}/run and POST /api/smart/reviews
// run.
type SmartOps interface {
	RunSmartTest(node string, disks []string, typ string) (topic string, err error)
	QueueSmartReview(component, by string) (int64, error)
}

func (t *Toolset) smartTools() []triage.Tool {
	if t.Smart == nil {
		return nil
	}
	return []triage.Tool{
		{
			Name: "run_smart_test", Write: true,
			Description: "Start SMART self-tests on a host: the command goes to the host's agent over MQTT. Without disks, the agent tests every disk it knows; type is short or long (the agent's default when left out). A long test can take hours. " +
				"The answer says where the command went, not how the test ends: list_smart_tests shows the results later.",
			Properties: map[string]any{
				"node":  map[string]any{"type": "string", "description": "Host node id, as get_map gives it"},
				"disks": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Disk components (disk-abc123) or device names on that host; all when left out"},
				"type":  map[string]any{"type": "string", "enum": []string{"short", "long"}, "description": "Self-test type"},
			},
			Required: []string{"node"},
			Run:      t.runSmartTest,
		},
		{
			Name: "queue_smart_review", Write: true,
			Description: "Queue a SMART review of one disk now: the AI review of its attributes and test history, as Review now does in the web UI. get_smart_review shows the verdict once it is done.",
			Properties:  map[string]any{"component": map[string]any{"type": "string", "description": "Disk component, for example disk-abc123, as list_disks gives it"}},
			Required:    []string{"component"},
			Run:         t.queueSmartReview,
		},
	}
}

func (t *Toolset) runSmartTest(_ context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Node  string   `json:"node"`
		Disks []string `json:"disks"`
		Type  string   `json:"type"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if strings.TrimSpace(a.Node) == "" {
		return "", errors.New("node is required")
	}
	topic, err := t.Smart.RunSmartTest(a.Node, a.Disks, a.Type)
	if err != nil {
		return "", err
	}
	return asJSON(map[string]any{"node": a.Node, "command": "smart-test-run", "topic": topic})
}

func (t *Toolset) queueSmartReview(ctx context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Component string `json:"component"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	id, err := t.Smart.QueueSmartReview(a.Component, actor.From(ctx))
	if err != nil {
		return "", err
	}
	return asJSON(map[string]any{"id": id, "component": a.Component})
}
