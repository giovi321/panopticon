package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/triage"
)

// SmartSource is what the SMART tools read: the stored self-tests and
// reviews. Nothing here changes anything.
type SmartSource interface {
	SmartTests(store.SmartTestFilter) ([]store.SmartTest, error)
	LatestReview(component string) (store.SmartReview, bool, error)
}

const (
	defaultSmartTests = 20
	maxSmartTests     = 100
)

type smartTools struct{ src SmartSource }

func (t smartTools) Tools() []triage.Tool {
	str := func(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
	return []triage.Tool{
		{
			Name:        "list_smart_tests",
			Description: "List the SMART self-tests of one disk (component, for example disk-abc123) or of a host (node), newest first: type (long or short), result (passed, failed, aborted, timeout, skipped, error), detail, start and end time, power-on hours. The raw smartctl output is not included. Read only.",
			Properties: map[string]any{
				"node":      str("Node id, as list_issues or get_map gives it"),
				"component": str("Disk component, as get_items gives it"),
				"limit":     map[string]any{"type": "integer", "description": "How many tests, default 20, at most 100"},
			},
			Run: t.listTests,
		},
		{
			Name:        "get_smart_review",
			Description: "The latest SMART review of a disk (component, for example disk-abc123): state, verdict (healthy, watch, replace_soon, replace_now), confidence, summary, reasons, array risk and actions. Read only.",
			Properties:  map[string]any{"component": str("Disk component, as get_items gives it")},
			Required:    []string{"component"},
			Run:         t.getReview,
		},
	}
}

func (t smartTools) Find(name string) (triage.Tool, bool) {
	for _, x := range t.Tools() {
		if x.Name == name {
			return x, true
		}
	}
	return triage.Tool{}, false
}

func decodeArgs(input json.RawMessage, v any) error {
	if len(input) == 0 || string(input) == "null" {
		input = json.RawMessage("{}")
	}
	dec := json.NewDecoder(strings.NewReader(string(input)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("input: %v", err)
	}
	return nil
}

type smartTestOut struct {
	ID           int64     `json:"id"`
	Node         string    `json:"node"`
	Component    string    `json:"component"`
	Device       string    `json:"device,omitempty"`
	Type         string    `json:"type"`
	Result       string    `json:"result"`
	Detail       string    `json:"detail,omitempty"`
	StartedAt    time.Time `json:"startedAt,omitzero"`
	EndedAt      time.Time `json:"endedAt,omitzero"`
	PowerOnHours int64     `json:"powerOnHours"`
}

func (t smartTools) listTests(_ context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Node      string `json:"node"`
		Component string `json:"component"`
		Limit     int    `json:"limit"`
	}
	if err := decodeArgs(in, &a); err != nil {
		return "", err
	}
	if a.Node == "" && a.Component == "" {
		return "", fmt.Errorf("pass node or component")
	}
	if a.Limit <= 0 {
		a.Limit = defaultSmartTests
	}
	a.Limit = min(a.Limit, maxSmartTests)
	tests, err := t.src.SmartTests(store.SmartTestFilter{Node: a.Node, Component: a.Component, Limit: a.Limit})
	if err != nil {
		return "", err
	}
	out := make([]smartTestOut, 0, len(tests))
	for _, x := range tests {
		out = append(out, smartTestOut{ID: x.ID, Node: x.Node, Component: x.Component, Device: x.Device, Type: x.Type,
			Result: x.Result, Detail: x.Detail, StartedAt: x.StartedAt, EndedAt: x.EndedAt, PowerOnHours: x.PowerOnHours})
	}
	b, err := json.MarshalIndent(out, "", " ")
	return string(b), err
}

type smartReviewOut struct {
	ID         int64           `json:"id"`
	Component  string          `json:"component"`
	Trigger    string          `json:"trigger"`
	State      string          `json:"state"`
	Verdict    string          `json:"verdict,omitempty"`
	Confidence string          `json:"confidence,omitempty"`
	Summary    string          `json:"summary,omitempty"`
	Reasons    json.RawMessage `json:"reasons,omitempty"`
	ArrayRisk  string          `json:"arrayRisk,omitempty"`
	Actions    json.RawMessage `json:"actions,omitempty"`
	CreatedAt  time.Time       `json:"createdAt,omitzero"`
	FinishedAt time.Time       `json:"finishedAt,omitzero"`
}

func (t smartTools) getReview(_ context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Component string `json:"component"`
	}
	if err := decodeArgs(in, &a); err != nil {
		return "", err
	}
	if a.Component == "" {
		return "", fmt.Errorf("pass component")
	}
	r, ok, err := t.src.LatestReview(a.Component)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("no review of %q", a.Component)
	}
	b, err := json.MarshalIndent(smartReviewOut{ID: r.ID, Component: r.Component, Trigger: r.Trigger, State: r.State,
		Verdict: r.Verdict, Confidence: r.Confidence, Summary: r.Summary, Reasons: r.Reasons, ArrayRisk: r.ArrayRisk,
		Actions: r.Actions, CreatedAt: r.CreatedAt, FinishedAt: r.FinishedAt}, "", " ")
	return string(b), err
}
