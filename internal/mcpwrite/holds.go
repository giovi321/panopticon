package mcpwrite

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/triage"
)

func (t *Toolset) holdTools() []triage.Tool {
	if t.Engine == nil {
		return nil
	}
	node := map[string]any{"type": "string", "description": "Map node id, from get_map"}
	props := map[string]any{
		"node": node,
		"note": map[string]any{"type": "string", "description": "Why the node is on hold, at most 500 characters"},
	}
	for k, v := range untilProps {
		props[k] = v
	}
	return []triage.Tool{
		{
			Name: "list_holds", Description: "List the active node holds: node, end, note, who set it and through which path.",
			Properties: map[string]any{},
			Run:        t.listHolds,
		},
		{
			Name: "set_node_hold", Write: true, Idempotent: true,
			Description: "Hold a map node until a time: its issues stay open and listed, but the paging channels (Telegram, webhook) get none of the events a maintenance window would hold (raises, recoveries and other alert events) until the hold ends, including issues that open during the hold. " +
				"When the hold ends at its time and issues are still open, one notice lists them. Setting a hold on a held node replaces its end and note. The end must be in the future and at most 366 days ahead.",
			Properties: props, Required: []string{"node"},
			Run: t.setNodeHold,
		},
		{
			Name: "end_node_hold", Write: true, Idempotent: true,
			Description: "End a node's hold now; no notice is sent.",
			Properties:  map[string]any{"node": node}, Required: []string{"node"},
			Run: t.endNodeHold,
		},
	}
}

func (t *Toolset) listHolds(ctx context.Context, in json.RawMessage) (string, error) {
	hs := t.Engine.Holds()
	if hs == nil {
		hs = []engine.Hold{}
	}
	return asJSON(hs)
}

func (t *Toolset) setNodeHold(ctx context.Context, in json.RawMessage) (string, error) {
	var a struct {
		untilArgs
		Node string `json:"node"`
		Note string `json:"note"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	a.Node = strings.TrimSpace(a.Node)
	if a.Node == "" {
		return "", errors.New("node is required")
	}
	until, err := a.resolve(t.now())
	if err != nil {
		return "", err
	}
	who := actor.From(ctx)
	source := engine.HoldSourceMCP
	if who == triage.ActorName {
		source = engine.HoldSourceTriage
	}
	h, err := t.Engine.SetHold(a.Node, until, a.Note, who, source)
	if err != nil {
		return "", err
	}
	return asJSON(h)
}

func (t *Toolset) endNodeHold(ctx context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Node string `json:"node"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	a.Node = strings.TrimSpace(a.Node)
	if a.Node == "" {
		return "", errors.New("node is required")
	}
	if err := t.Engine.EndHold(a.Node, actor.From(ctx)); err != nil {
		return "", err
	}
	return asJSON(map[string]any{"node": a.Node, "ended": true})
}
