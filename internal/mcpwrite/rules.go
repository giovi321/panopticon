package mcpwrite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/ruleops"
	"github.com/giovi321/panopticon/internal/triage"
)

// ruleFieldProps describe a rule for a client that writes one. They match
// POST /api/rules (docs/API.md "Rules").
func ruleFieldProps() map[string]any {
	return map[string]any{
		"name":          str("Rule name, required"),
		"type":          map[string]any{"type": "string", "enum": []string{engine.TypeThreshold, engine.TypeAvailability}, "description": "threshold (default) watches an item's value; availability watches the state of the nodes it selects"},
		"selector":      map[string]any{"type": "object", "description": "Which items: {\"node\": glob of node ids (default *), \"key\": glob of item keys (threshold rules, required), \"kinds\": [node kinds, empty is any; availability defaults to host], \"tags\": [node tags, every one required]}"},
		"raise":         str("Threshold rules, required: the condition that raises an issue, for example [VALUE] > 90"),
		"raiseFor":      str("How long the raise condition must hold, a duration such as 5m; 0s raises at once"),
		"clear":         str("Threshold rules, required: the condition that clears it, for example [VALUE] < 85"),
		"clearFor":      str("How long the clear condition must hold, such as 5m"),
		"worse":         str("Optional condition that makes the open issue worse"),
		"worseFor":      str("How long the worse condition must hold; defaults to raiseFor"),
		"staleAfter":    str("Treat the item as stale after this long without a value, such as 15m"),
		"severity":      map[string]any{"type": "string", "enum": []string{engine.SevWarning, engine.SevCritical}, "description": "Default warning; critical for availability rules"},
		"enabled":       map[string]any{"type": "boolean", "description": "Default true on create"},
		"routes":        map[string]any{"type": "object", "description": "Event kind to a list of channel ids, for example {\"raised\": [\"telegram\"]}; left out takes the channel defaults; an unknown channel is refused"},
		"track":         map[string]any{"type": "string", "enum": []string{"always", "lasting", "never"}, "description": "Which issues get a vault issue note; default lasting"},
		"digest":        str("daily HH:MM collects the rule's events for the paging channels into one message a day; empty sends each event"),
		"triage":        map[string]any{"type": "string", "enum": []string{"on_open", "on_request", "off"}, "description": "When the rule's issues go to triage; default on_request"},
		"informational": map[string]any{"type": "boolean", "description": "Issues wait for the owner without being an incident and light no lamp"},
		"gate":          map[string]any{"type": "string", "enum": []string{engine.GateAI, engine.GateAlways, engine.GateNever}, "description": "Notification gate mode while the gate is on: ai (default) lets the gate decide, always pages without it, never holds every paging event"},
	}
}

func (t *Toolset) ruleTools() []triage.Tool {
	if t.Rules == nil || t.Engine == nil {
		return nil
	}
	idProp := map[string]any{"id": map[string]any{"type": "integer", "description": "Rule id, from list_rules"}}
	return []triage.Tool{
		{
			Name:        "list_rules",
			Description: "Every rule, enabled or not: id, name, type, selector, conditions and durations, severity, enabled, routes, track, digest, triage, informational and the mute (mutedUntil, mutedBy).",
			Run:         t.listRules,
		},
		{
			Name: "get_rule", Description: "One rule by id.", Properties: idProp, Required: []string{"id"}, Run: t.getRule,
		},
		{
			Name: "create_rule", Write: true,
			Description: "Create a rule. It goes through the same checks and store as POST /api/rules: a bad condition, duration, severity or an unknown channel is refused with the reason. A new rule is switched on unless enabled is false, and starts evaluating at once. " +
				"Run test_rule first to see what it would have done over the last days. The triage actor may not set gate.",
			Properties: map[string]any{"rule": map[string]any{"type": "object", "properties": ruleFieldProps(), "required": []string{"name"}, "additionalProperties": false, "description": "The rule"}},
			Required:   []string{"rule"},
			Run:        t.createRule,
		},
		{
			Name: "update_rule", Write: true, Idempotent: true,
			Description: "Change a rule: patch holds only the fields to change, with the same checks as PATCH /api/rules/{id}. selector fields not sent stay; routes, when sent, replace the whole object. The triage actor may not set mutedUntil, set enabled to false or change routes, digest or gate.",
			Properties:  map[string]any{"id": idProp["id"], "patch": map[string]any{"type": "object", "properties": ruleFieldProps(), "additionalProperties": false, "description": "The fields to change"}},
			Required:    []string{"id", "patch"},
			Run:         t.updateRule,
		},
		{
			Name: "set_rule_override", Write: true, Destructive: true,
			Description: "Destructive: give one node (or one item on it, with key) its own raise, clear or worse limit or durations for this rule; fields left out stay as the rule. Changes paging on that host. Run check_rule_change first.",
			Properties: map[string]any{
				"id":       idProp["id"],
				"node":     str("Node id"),
				"key":      str("Optional item key: limit only that item on the node"),
				"raise":    str("Raise condition for this node, for example [VALUE] > 95"),
				"raiseFor": str("How long the raise condition must hold, such as 10m"),
				"clear":    str("Clear condition for this node"),
				"clearFor": str("How long the clear condition must hold"),
				"worse":    str("Worse condition for this node"),
				"worseFor": str("How long the worse condition must hold"),
			},
			Required: []string{"id", "node"},
			Run:      t.setRuleOverride,
		},
		{
			Name: "remove_rule_override", Write: true, Destructive: true,
			Description: "Destructive: remove a node's own limit; the node is judged by the rule again.",
			Properties: map[string]any{
				"id":   idProp["id"],
				"node": str("Node id"),
				"key":  str("Optional item key of a keyed limit"),
			},
			Required: []string{"id", "node"},
			Run:      t.removeRuleOverride,
		},
		{
			Name:        "check_rule_change",
			Description: "What a draft change of a rule (every node) or of one node's limit would do now: per matched item the value, the issue and the verdict. Changes nothing.",
			Properties: map[string]any{
				"id":              idProp["id"],
				"rule":            map[string]any{"type": "object", "properties": ruleFieldProps(), "additionalProperties": false, "description": "Draft fields of the rule, for every node; fields left out stay"},
				"override":        map[string]any{"type": "object", "description": "Draft limit of one node: {node, key, raise, raiseFor, clear, clearFor, worse, worseFor}"},
				"removeOverrides": map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "Stored limits the draft leaves out: [{node, key}]"},
				"issue":           str("Issue ref the owner is on, kept out of the summary's other items"),
			},
			Required: []string{"id"},
			Run:      t.checkRuleChange,
		},
		{
			Name: "set_rule_enabled", Write: true, Idempotent: true,
			Description: "Switch a rule on or off. A rule that is off does not evaluate and its open issues close. The triage actor may not switch a rule off.",
			Properties:  map[string]any{"id": idProp["id"], "enabled": map[string]any{"type": "boolean"}},
			Required:    []string{"id", "enabled"},
			Run:         t.setEnabled,
		},
		{
			Name: "delete_rule", Write: true, Destructive: true,
			Description: "Destructive: delete a rule for good; its open issues close. To keep it but stop it, use set_rule_enabled or mute_rule. The triage actor may not delete a rule.",
			Properties:  idProp, Required: []string{"id"},
			Run: t.deleteRule,
		},
		{
			Name: "test_rule",
			Description: "Replay a rule over the last days of history with the real rule engine on a fake clock and say when issues would have opened and closed. Changes nothing. Give id to test a stored rule (rule, when given, is tested in its place), " +
				"or rule alone to test a draft that is not saved. Same as POST /api/rules/{id}/test and POST /api/rules/test.",
			Properties: map[string]any{
				"id":     map[string]any{"type": "integer", "description": "Stored rule id"},
				"rule":   map[string]any{"type": "object", "properties": ruleFieldProps(), "additionalProperties": false, "description": "A rule to test instead of the stored one, or a draft"},
				"days":   intProp("Span of history, 1 to 14, default 7", 1, ruleops.MaxTestDays),
				"source": map[string]any{"type": "string", "enum": []string{"auto", "home_assistant", "openobserve", "own"}, "description": "History source; auto asks the configured ones in order"},
			},
			Run: t.testRule,
		},
	}
}

func (t *Toolset) listRules(_ context.Context, in json.RawMessage) (string, error) {
	if err := decode(in, &struct{}{}); err != nil {
		return "", err
	}
	rs, err := t.Engine.Rules()
	if err != nil {
		return "", err
	}
	return asJSON(rs)
}

type idArgs struct {
	ID int64 `json:"id"`
}

func (t *Toolset) getRule(_ context.Context, in json.RawMessage) (string, error) {
	var a idArgs
	if err := decode(in, &a); err != nil {
		return "", err
	}
	rs, err := t.Engine.Rules()
	if err != nil {
		return "", err
	}
	for _, r := range rs {
		if r.ID == a.ID {
			return asJSON(r)
		}
	}
	return "", fmt.Errorf("%w: no rule %d", engine.ErrNotFound, a.ID)
}

func (t *Toolset) createRule(ctx context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Rule json.RawMessage `json:"rule"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if len(a.Rule) == 0 || string(a.Rule) == "null" {
		return "", errors.New("rule is required")
	}
	rule := ruleops.NewRule()
	if err := ruleops.DecodeRule(a.Rule, &rule); err != nil {
		return "", fmt.Errorf("rule: %v", err)
	}
	if actor.IsTriage(actor.From(ctx)) && rule.Gate != "" && rule.Gate != engine.GateAI {
		return "", errors.New("triage does not set the rule's gate mode")
	}
	saved, err := t.Rules.Create(rule)
	if err != nil {
		return "", err
	}
	return asJSON(saved)
}

func (t *Toolset) updateRule(ctx context.Context, in json.RawMessage) (string, error) {
	var a struct {
		ID    int64           `json:"id"`
		Patch json.RawMessage `json:"patch"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if a.ID <= 0 {
		return "", errors.New("id must be a positive number")
	}
	if len(a.Patch) == 0 || string(a.Patch) == "null" {
		return "", errors.New("patch is required")
	}
	var before *engine.Rule
	if rs, err := t.Engine.Rules(); err == nil {
		for i := range rs {
			if rs[i].ID == a.ID {
				before = &rs[i]
			}
		}
	}
	saved, err := t.Rules.Patch(a.ID, a.Patch, actor.From(ctx))
	if err != nil {
		return "", err
	}
	out, err := asJSON(saved)
	if err != nil {
		return "", err
	}
	if before != nil {
		if note := keptOverrides(*before, saved); note != "" {
			out += "\n" + note
		}
	}
	return out, nil
}

// keptOverrides names the per-node limits that still hold for a field the
// patch changed.
func keptOverrides(before, after engine.Rule) string {
	type field struct {
		name string
		b, a string
		get  func(engine.Override) string
	}
	fields := []field{
		{"raise", before.Raise, after.Raise, func(o engine.Override) string { return o.Raise }},
		{"raiseFor", before.RaiseFor, after.RaiseFor, func(o engine.Override) string { return o.RaiseFor }},
		{"clear", before.Clear, after.Clear, func(o engine.Override) string { return o.Clear }},
		{"clearFor", before.ClearFor, after.ClearFor, func(o engine.Override) string { return o.ClearFor }},
		{"worse", before.Worse, after.Worse, func(o engine.Override) string { return o.Worse }},
		{"worseFor", before.WorseFor, after.WorseFor, func(o engine.Override) string { return o.WorseFor }},
	}
	var parts []string
	for _, o := range after.Overrides {
		var set []string
		for _, f := range fields {
			if f.b != f.a && f.get(o) != "" {
				set = append(set, f.name+" "+f.get(o))
			}
		}
		if len(set) == 0 {
			continue
		}
		who := o.Node
		if o.Key != "" {
			who += " " + o.Key
		}
		parts = append(parts, who+" ("+strings.Join(set, ", ")+")")
	}
	if len(parts) == 0 {
		return ""
	}
	return "Per-node limits still in force: " + strings.Join(parts, "; ") + "."
}

func (t *Toolset) setRuleOverride(ctx context.Context, in json.RawMessage) (string, error) {
	var a struct {
		ID       int64  `json:"id"`
		Node     string `json:"node"`
		Key      string `json:"key"`
		Raise    string `json:"raise"`
		RaiseFor string `json:"raiseFor"`
		Clear    string `json:"clear"`
		ClearFor string `json:"clearFor"`
		Worse    string `json:"worse"`
		WorseFor string `json:"worseFor"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if a.ID <= 0 || strings.TrimSpace(a.Node) == "" {
		return "", errors.New("id and node are required")
	}
	body, _ := json.Marshal(map[string]string{"key": a.Key, "raise": a.Raise, "raiseFor": a.RaiseFor, "clear": a.Clear, "clearFor": a.ClearFor, "worse": a.Worse, "worseFor": a.WorseFor})
	who := actor.From(ctx)
	source := "mcp"
	if who == "triage" {
		source = "triage"
	}
	saved, err := t.Rules.SetOverride(a.ID, a.Node, body, who, source)
	if err != nil {
		return "", err
	}
	return asJSON(saved)
}

func (t *Toolset) removeRuleOverride(ctx context.Context, in json.RawMessage) (string, error) {
	var a struct {
		ID   int64  `json:"id"`
		Node string `json:"node"`
		Key  string `json:"key"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if a.ID <= 0 || strings.TrimSpace(a.Node) == "" {
		return "", errors.New("id and node are required")
	}
	saved, err := t.Rules.RemoveOverride(a.ID, a.Node, a.Key, actor.From(ctx))
	if err != nil {
		return "", err
	}
	return asJSON(saved)
}

func (t *Toolset) checkRuleChange(_ context.Context, in json.RawMessage) (string, error) {
	var a struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(in, &a); err != nil {
		return "", fmt.Errorf("input: %v", err)
	}
	if a.ID <= 0 {
		return "", errors.New("id must be a positive number")
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(in, &raw); err != nil {
		return "", fmt.Errorf("input: %v", err)
	}
	delete(raw, "id")
	body, _ := json.Marshal(raw)
	var req ruleops.CheckRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return "", err
	}
	res, err := t.Rules.Check(a.ID, req)
	if err != nil {
		return "", err
	}
	return asJSON(res)
}

func (t *Toolset) setEnabled(ctx context.Context, in json.RawMessage) (string, error) {
	var a struct {
		ID      int64 `json:"id"`
		Enabled *bool `json:"enabled"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if a.ID <= 0 || a.Enabled == nil {
		return "", errors.New("id and enabled are required")
	}
	patch, _ := json.Marshal(map[string]bool{"enabled": *a.Enabled})
	saved, err := t.Rules.Patch(a.ID, patch, actor.From(ctx))
	if err != nil {
		return "", err
	}
	return asJSON(saved)
}

func (t *Toolset) deleteRule(ctx context.Context, in json.RawMessage) (string, error) {
	if err := refuseTriage(ctx, "delete rules"); err != nil {
		return "", err
	}
	var a idArgs
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if a.ID <= 0 {
		return "", errors.New("id must be a positive number")
	}
	if err := t.Rules.Delete(a.ID, actor.From(ctx)); err != nil {
		return "", err
	}
	return fmt.Sprintf("rule %d deleted", a.ID), nil
}

func (t *Toolset) testRule(ctx context.Context, in json.RawMessage) (string, error) {
	var a struct {
		ID     int64           `json:"id"`
		Rule   json.RawMessage `json:"rule"`
		Days   int             `json:"days"`
		Source string          `json:"source"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	req := ruleops.TestRequest{Days: a.Days, Source: a.Source}
	if len(a.Rule) > 0 && string(a.Rule) != "null" {
		if err := req.SetRule(a.Rule); err != nil {
			return "", err
		}
	}
	var res any
	var err error
	if a.ID > 0 {
		res, err = t.Rules.TestStored(ctx, a.ID, req)
	} else {
		res, err = t.Rules.TestDraft(ctx, req)
	}
	if err != nil {
		return "", err
	}
	return asJSON(res)
}
