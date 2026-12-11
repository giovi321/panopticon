package ruleops

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/giovi321/panopticon/internal/engine"
)

// OverrideKey names one override of a rule: a node and, optionally, an item
// key.
type OverrideKey struct {
	Node string `json:"node"`
	Key  string `json:"key,omitempty"`
}

// CheckRequest is what POST /api/rules/{id}/check takes. Every part is
// optional; together they are a draft that is never stored.
type CheckRequest struct {
	// Rule holds the draft's fields; those the body sent go over the stored
	// rule, the stored overrides stay.
	Rule *engine.Rule `json:"rule"`
	// Override is a draft override, put in place of the stored one of its
	// node and key.
	Override *engine.Override `json:"override"`
	// RemoveOverrides are the overrides the draft leaves out.
	RemoveOverrides []OverrideKey `json:"removeOverrides"`
	// Issue is the issue the owner is on; the summary leaves it out of
	// "other".
	Issue string `json:"issue"`

	// rawRule is the rule object as sent, so that only its fields go over
	// the stored rule.
	rawRule json.RawMessage
}

// UnmarshalJSON reads the request strictly and keeps the rule as sent.
func (r *CheckRequest) UnmarshalJSON(b []byte) error {
	var in struct {
		Rule            json.RawMessage  `json:"rule"`
		Override        *engine.Override `json:"override"`
		RemoveOverrides []OverrideKey    `json:"removeOverrides"`
		Issue           string           `json:"issue"`
	}
	if err := DecodeRule(b, &in); err != nil {
		return errors.Join(engine.ErrInvalid, fmt.Errorf("body: %w", err))
	}
	*r = CheckRequest{Override: in.Override, RemoveOverrides: in.RemoveOverrides, Issue: in.Issue}
	if len(in.Rule) > 0 && string(in.Rule) != "null" {
		var rule engine.Rule
		if err := DecodeRule(in.Rule, &rule); err != nil {
			return errors.Join(engine.ErrInvalid, fmt.Errorf("rule: %w", err))
		}
		r.Rule, r.rawRule = &rule, in.Rule
	}
	return nil
}

// CheckResult is what a draft means for the items it matches now.
type CheckResult struct {
	Items   []engine.CheckItem `json:"items"`
	Matched int                `json:"matched"` // nodes the draft matches
	Above   int                `json:"above"`   // items whose value holds the draft raise now
	Opens   []string           `json:"opens"`   // "nimbus" or "nimbus fs_usage/root"
	Closes  []string           `json:"closes"`  // refs
	Summary string             `json:"summary"`
}

// refuseBrokenOverrides refuses a draft of rule id whose fields break a
// stored override that is in force, with the reason Save gives. The overrides
// the draft replaces or removes are left out.
func (o *Ops) refuseBrokenOverrides(id int64, draft engine.Rule, override *engine.Override, remove []OverrideKey) error {
	return o.Engine.CheckStoredOverrides(id, draft, func(x engine.Override) bool {
		if override != nil && sameOverride(x, override.Node, override.Key) {
			return true
		}
		for _, k := range remove {
			if sameOverride(x, k.Node, k.Key) {
				return true
			}
		}
		return false
	})
}

func sameOverride(o engine.Override, node, key string) bool {
	return strings.EqualFold(o.Node, node) && o.Key == key
}

// withDraftOverrides puts override in place of the stored one of its node
// and key (validated as a stored one is) and drops the overrides in remove.
// The rule given is not changed.
func (o *Ops) withDraftOverrides(r engine.Rule, override *engine.Override, remove []OverrideKey) (engine.Rule, error) {
	list := make([]engine.Override, 0, len(r.Overrides)+1)
	for _, x := range r.Overrides {
		keep := true
		for _, k := range remove {
			if sameOverride(x, k.Node, k.Key) {
				keep = false
			}
		}
		if override != nil && sameOverride(x, override.Node, override.Key) {
			keep = false
		}
		if keep {
			list = append(list, x)
		}
	}
	if override != nil {
		d := *override
		d.Node = strings.ToLower(strings.TrimSpace(d.Node))
		d.Selected = false
		if err := o.Engine.CheckDraftOverride(r, d); err != nil {
			return r, err
		}
		list = append(list, d)
	}
	r.Overrides = list
	return r, nil
}

// Check says what the draft in req means now for rule ruleID, without
// storing anything.
func (o *Ops) Check(ruleID int64, req CheckRequest) (CheckResult, error) {
	var own engine.Ref
	if req.Issue != "" {
		var perr error
		if own, perr = engine.ParseRef(req.Issue); perr != nil {
			return CheckResult{}, perr
		}
	}
	rules, err := o.Engine.Rules()
	if err != nil {
		return CheckResult{}, err
	}
	var draft engine.Rule
	found := false
	for _, x := range rules {
		if x.ID == ruleID {
			draft, found = x, true
		}
	}
	if !found {
		return CheckResult{}, engine.ErrNotFound
	}
	if req.Rule != nil {
		overrides := draft.Overrides
		if len(req.rawRule) > 0 {
			if err := DecodeRule(req.rawRule, &draft); err != nil {
				return CheckResult{}, errors.Join(engine.ErrInvalid, fmt.Errorf("rule: %w", err))
			}
		} else {
			draft = *req.Rule
		}
		// Overrides change only through override and removeOverrides.
		draft.Overrides = overrides
		if err := o.refuseBrokenOverrides(ruleID, draft, req.Override, req.RemoveOverrides); err != nil {
			return CheckResult{}, err
		}
	}
	draft.ID = ruleID
	if draft, err = o.withDraftOverrides(draft, req.Override, req.RemoveOverrides); err != nil {
		return CheckResult{}, err
	}
	if err := o.CheckRoutes(draft); err != nil {
		return CheckResult{}, errors.Join(engine.ErrInvalid, err)
	}
	items, err := o.Engine.CheckRule(draft)
	if err != nil {
		return CheckResult{}, err
	}
	res := CheckResult{Items: items, Matched: o.Engine.MatchedNodes(draft), Opens: []string{}, Closes: []string{}}
	perNode := map[string]int{}
	for _, it := range items {
		perNode[it.Node]++
	}
	var closeBy []string // "#256 on orion", the request's own issue left out
	for _, it := range items {
		if it.RaiseHolds && it.Value != nil {
			res.Above++
		}
		switch it.Verdict {
		case engine.VerdictWouldOpen:
			name := it.Node
			if it.Key != "" && perNode[it.Node] > 1 { // the key only when the node has several items
				name += " " + it.Key
			}
			res.Opens = append(res.Opens, name)
		case engine.VerdictWouldResolve:
			res.Closes = append(res.Closes, it.Issue.Ref)
			if req.Issue != "" {
				if ref, err := engine.ParseRef(it.Issue.Ref); err == nil && ref == own {
					continue
				}
			}
			closeBy = append(closeBy, it.Issue.Ref+" on "+it.Node)
		}
	}
	var parts []string
	if len(res.Opens) > 0 {
		parts = append(parts, "Opens on "+strings.Join(res.Opens, ", ")+".")
	}
	if len(closeBy) > 0 {
		parts = append(parts, "Closes "+strings.Join(closeBy, ", ")+".")
	}
	res.Summary = "No other issue opens or closes"
	if len(parts) > 0 {
		res.Summary = strings.Join(parts, " ")
	}
	return res, nil
}
