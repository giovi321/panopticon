package mcpwrite

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/bindings"
	"github.com/giovi321/panopticon/internal/triage"
)

func (t *Toolset) bindingTools() []triage.Tool {
	if t.Bindings == nil {
		return nil
	}
	node := str("Map node id, for example nextcloud")
	ref := str("Entity reference <provider>:<id>, for example agent:orion, unit:marlin/nextcloud.service, docker:marlin.mosquitto, probe:mqtt/tcp or integration:<instance>/<ext>; list_binding_entities finds them")
	return []triage.Tool{
		{
			Name:        "list_node_bindings",
			Description: "A map node's bindings (the entities its state follows, with their state and whether they are missing) and the suggestions waiting for a decision.",
			Properties:  map[string]any{"node": node}, Required: []string{"node"},
			Run: t.listBindings,
		},
		{
			Name:        "list_binding_entities",
			Description: "The entities a map node can be bound to, grouped by provider (agent hosts, systemd units, host items, Docker, probes, integration objects), filtered by text.",
			Properties: map[string]any{
				"q":     str("Text the label, group, kind or id contains, ignoring case"),
				"limit": intProp("Most entities per provider, default 20", 1, 500),
			},
			Run: t.listEntities,
		},
		{
			Name: "bind_node", Write: true, Idempotent: true,
			Description: "Bind a map node to one more entity; its other bindings stay. The entity must exist now; at most 32 per node; a node cannot follow itself. An integration object leaves the integration's discovery inbox.",
			Properties:  map[string]any{"node": node, "ref": ref}, Required: []string{"node", "ref"},
			Run: t.bind,
		},
		{
			Name: "unbind_node", Write: true, Destructive: true, Idempotent: true,
			Description: "Destructive: remove one binding from a map node, which then stops following that entity. An integration object goes back to its instance's discovery inbox.",
			Properties:  map[string]any{"node": node, "ref": ref}, Required: []string{"node", "ref"},
			Run: t.unbind,
		},
	}
}

type bindingView struct {
	Ref     string `json:"ref"`
	Label   string `json:"label"`
	Kind    string `json:"kind"`
	State   string `json:"state"`
	Detail  string `json:"detail,omitempty"`
	Missing bool   `json:"missing,omitempty"`
	Stored  string `json:"stored"`
}

func (t *Toolset) nodeAnswer(node string, list []bindings.Binding) (string, error) {
	out := []bindingView{}
	for _, b := range list {
		out = append(out, bindingView{Ref: b.Ref, Label: b.Label, Kind: b.Kind, State: b.State, Detail: b.Detail, Missing: b.Missing, Stored: b.Stored})
	}
	type sug struct {
		Ref    string `json:"ref"`
		Label  string `json:"label"`
		Reason string `json:"reason"`
	}
	sugs := []sug{}
	for _, s := range t.Bindings.Suggestions(node) {
		sugs = append(sugs, sug{Ref: s.Ref, Label: s.Label, Reason: s.Reason})
	}
	return asJSON(map[string]any{"node": node, "bindings": out, "suggestions": sugs})
}

type nodeRef struct {
	Node string `json:"node"`
	Ref  string `json:"ref"`
}

func (t *Toolset) listBindings(_ context.Context, in json.RawMessage) (string, error) {
	var a nodeRef
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if a.Node == "" {
		return "", errors.New("node is required")
	}
	list, err := t.Bindings.Bindings(a.Node)
	if err != nil {
		return "", err
	}
	return t.nodeAnswer(a.Node, list)
}

func (t *Toolset) listEntities(_ context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Q     string `json:"q"`
		Limit int    `json:"limit"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if len(a.Q) > 200 {
		return "", errors.New("q: at most 200 characters")
	}
	if a.Limit == 0 {
		a.Limit = 20
	}
	if a.Limit < 1 || a.Limit > 500 {
		return "", errors.New("limit: 1 to 500")
	}
	return asJSON(map[string]any{"groups": t.Bindings.Entities(a.Q, a.Limit)})
}

func (t *Toolset) refsOf(node string) ([]string, error) {
	list, err := t.Bindings.Bindings(node)
	if err != nil {
		return nil, err
	}
	refs := make([]string, 0, len(list))
	for _, b := range list {
		refs = append(refs, b.Ref)
	}
	return refs, nil
}

func (t *Toolset) bind(ctx context.Context, in json.RawMessage) (string, error) {
	var a nodeRef
	if err := decode(in, &a); err != nil {
		return "", err
	}
	a.Ref = strings.TrimSpace(a.Ref)
	if a.Node == "" || a.Ref == "" {
		return "", errors.New("node and ref are required")
	}
	refs, err := t.refsOf(a.Node)
	if err != nil {
		return "", err
	}
	for _, r := range refs {
		if r == a.Ref {
			list, err := t.Bindings.Bindings(a.Node)
			if err != nil {
				return "", err
			}
			return t.nodeAnswer(a.Node, list)
		}
	}
	list, err := t.Bindings.Set(a.Node, append(refs, a.Ref), actor.From(ctx))
	if err != nil {
		return "", err
	}
	return t.nodeAnswer(a.Node, list)
}

func (t *Toolset) unbind(ctx context.Context, in json.RawMessage) (string, error) {
	var a nodeRef
	if err := decode(in, &a); err != nil {
		return "", err
	}
	a.Ref = strings.TrimSpace(a.Ref)
	if a.Node == "" || a.Ref == "" {
		return "", errors.New("node and ref are required")
	}
	refs, err := t.refsOf(a.Node)
	if err != nil {
		return "", err
	}
	keep := make([]string, 0, len(refs))
	found := false
	for _, r := range refs {
		if r == a.Ref {
			found = true
			continue
		}
		keep = append(keep, r)
	}
	if !found {
		return "", errors.New("node " + a.Node + " is not bound to " + a.Ref)
	}
	list, err := t.Bindings.Set(a.Node, keep, actor.From(ctx))
	if err != nil {
		return "", err
	}
	return t.nodeAnswer(a.Node, list)
}
