package mcpwrite

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/giovi321/panopticon/internal/topo"
	"github.com/giovi321/panopticon/internal/triage"
)

func (t *Toolset) mapEditTools() []triage.Tool {
	if t.Map == nil || t.State == nil {
		return nil
	}
	str := func(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
	nodeProps := func(withID bool) map[string]any {
		p := map[string]any{
			"name":    str("Display name, at most 128 characters"),
			"kind":    str("Node kind: one of " + strings.Join(topo.Kinds, ", ")),
			"doc":     str("Vault doc path relative to the vault, for example ops-notes/HOST1.md"),
			"tags":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Tags"},
			"address": str("Address or URL shown on the node"),
			"x":       map[string]any{"type": "number", "description": "Map position x"},
			"y":       map[string]any{"type": "number", "description": "Map position y"},
		}
		if withID {
			p["id"] = str("Node id, from get_map")
		} else {
			p["id"] = str("New node id, lowercase letters, digits and - (for example host1); empty derives it from the name")
		}
		return p
	}
	linkProps := map[string]any{
		"from":          str("Node id that depends on the other"),
		"to":            str("Node id it depends on"),
		"type":          str("Link type: runs_on, powered_by, network_via, feeds or watches"),
		"failurePasses": map[string]any{"type": "boolean", "description": "Whether a failure of to passes on to from; the type's default when left out"},
		"note":          str("Free text"),
	}
	linkID := map[string]any{"type": "integer", "description": "Link id, from get_map"}
	patchLinkProps := map[string]any{"id": linkID}
	for k, v := range linkProps {
		patchLinkProps[k] = v
	}
	return []triage.Tool{
		{
			Name: "create_map_node", Write: true,
			Description: "Add a manual node to the map (the same as Add node in the web UI). Required: name and kind.",
			Properties:  nodeProps(false), Required: []string{"name", "kind"},
			Run: t.createMapNode,
		},
		{
			Name: "update_map_node", Write: true, Idempotent: true,
			Description: "Change fields of a map node: give id and only the fields to change.",
			Properties:  nodeProps(true), Required: []string{"id"},
			Run: t.updateMapNode,
		},
		{
			Name: "delete_map_node", Write: true, Destructive: true, Idempotent: true,
			Description: "Destructive: delete a manual map node with its links and bindings. Refused for the triage agent.",
			Properties:  map[string]any{"id": str("Node id, from get_map")}, Required: []string{"id"},
			Run: t.deleteMapNode,
		},
		{
			Name: "create_map_link", Write: true,
			Description: "Add a dependency link between two nodes. Required: from, to and type.",
			Properties:  linkProps, Required: []string{"from", "to", "type"},
			Run: t.createMapLink,
		},
		{
			Name: "update_map_link", Write: true, Idempotent: true,
			Description: "Change fields of a map link: give id and only the fields to change.",
			Properties:  patchLinkProps, Required: []string{"id"},
			Run: t.updateMapLink,
		},
		{
			Name: "delete_map_link", Write: true, Destructive: true, Idempotent: true,
			Description: "Destructive: delete a manual map link. Refused for the triage agent.",
			Properties:  map[string]any{"id": linkID}, Required: []string{"id"},
			Run: t.deleteMapLink,
		},
	}
}

// mapNodeAnswer is the node as the map shows it after a change.
func (t *Toolset) mapNodeAnswer(id string) (string, error) {
	n, ok := t.State.Node(id)
	if !ok {
		return asJSON(map[string]any{"id": id})
	}
	return asJSON(map[string]any{"node": n, "state": t.State.NodeState(n)})
}

func (t *Toolset) createMapNode(_ context.Context, in json.RawMessage) (string, error) {
	var a topo.NodeInput
	if err := decode(in, &a); err != nil {
		return "", err
	}
	n, err := t.Map.CreateNode(a)
	if err != nil {
		return "", err
	}
	return t.mapNodeAnswer(n.ID)
}

// fieldsOf reads a call's arguments as a JSON object of fields, takes the
// key id out and returns it, as the PATCH endpoints take their fields.
func fieldsOf(in json.RawMessage) (map[string]json.RawMessage, json.RawMessage, error) {
	var f map[string]json.RawMessage
	if len(bytes.TrimSpace(in)) == 0 || string(in) == "null" {
		return nil, nil, errors.New("id is required")
	}
	if err := json.Unmarshal(in, &f); err != nil || f == nil {
		return nil, nil, errors.New("input: a JSON object is required")
	}
	id, ok := f["id"]
	if !ok {
		return nil, nil, errors.New("id is required")
	}
	delete(f, "id")
	return f, id, nil
}

func (t *Toolset) updateMapNode(_ context.Context, in json.RawMessage) (string, error) {
	f, raw, err := fieldsOf(in)
	if err != nil {
		return "", err
	}
	var id string
	if json.Unmarshal(raw, &id) != nil || strings.TrimSpace(id) == "" {
		return "", errors.New("id must be a node id string")
	}
	n, err := t.Map.PatchNode(id, f)
	if err != nil {
		return "", err
	}
	return t.mapNodeAnswer(n.ID)
}

func (t *Toolset) deleteMapNode(ctx context.Context, in json.RawMessage) (string, error) {
	if err := refuseTriage(ctx, "delete map nodes"); err != nil {
		return "", err
	}
	var a struct {
		ID string `json:"id"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if strings.TrimSpace(a.ID) == "" {
		return "", errors.New("id is required")
	}
	if err := t.Map.DeleteNode(a.ID); err != nil {
		return "", err
	}
	if t.Bindings != nil {
		t.Bindings.Forget(a.ID)
	}
	return asJSON(map[string]any{"id": a.ID, "deleted": true})
}

func (t *Toolset) createMapLink(_ context.Context, in json.RawMessage) (string, error) {
	var a topo.LinkInput
	if err := decode(in, &a); err != nil {
		return "", err
	}
	l, err := t.Map.CreateLink(a)
	if err != nil {
		return "", err
	}
	return asJSON(l)
}

func linkIDOf(raw json.RawMessage) (int64, error) {
	var id int64
	if json.Unmarshal(raw, &id) != nil || id <= 0 {
		return 0, errors.New("id must be a positive number")
	}
	return id, nil
}

func (t *Toolset) updateMapLink(_ context.Context, in json.RawMessage) (string, error) {
	f, raw, err := fieldsOf(in)
	if err != nil {
		return "", err
	}
	id, err := linkIDOf(raw)
	if err != nil {
		return "", err
	}
	l, err := t.Map.PatchLink(id, f)
	if err != nil {
		return "", err
	}
	return asJSON(l)
}

func (t *Toolset) deleteMapLink(ctx context.Context, in json.RawMessage) (string, error) {
	if err := refuseTriage(ctx, "delete map links"); err != nil {
		return "", err
	}
	var a idArgs
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if a.ID <= 0 {
		return "", errors.New("id must be a positive number")
	}
	if err := t.Map.DeleteLink(a.ID); err != nil {
		return "", err
	}
	return asJSON(map[string]any{"id": a.ID, "deleted": true})
}
