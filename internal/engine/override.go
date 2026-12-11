package engine

import (
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// Override is a per-node (and optionally per-item) set of limits that
// replaces the same fields of a rule. A field left empty means "as the rule".
type Override struct {
	Node     string    `json:"node"`
	Key      string    `json:"key,omitempty"`
	Raise    string    `json:"raise,omitempty"`
	RaiseFor string    `json:"raiseFor,omitempty"`
	Clear    string    `json:"clear,omitempty"`
	ClearFor string    `json:"clearFor,omitempty"`
	Worse    string    `json:"worse,omitempty"`
	WorseFor string    `json:"worseFor,omitempty"`
	SetBy    string    `json:"setBy"`
	SetAt    time.Time `json:"setAt"`
	Source   string    `json:"source"`
	Selected bool      `json:"selected"` // filled on read, never stored
}

// overrideKey is the lookup key of an override in a compiled rule.
func overrideKey(node, key string) string { return strings.ToLower(node) + "\x00" + key }

// Merge returns the rule with the override's set fields in place of its own.
// The result carries no overrides.
func (r Rule) Merge(o Override) Rule {
	m := r
	m.Overrides = nil
	if o.Raise != "" {
		m.Raise = o.Raise
	}
	if o.RaiseFor != "" {
		m.RaiseFor = o.RaiseFor
	}
	if o.Clear != "" {
		m.Clear = o.Clear
	}
	if o.ClearFor != "" {
		m.ClearFor = o.ClearFor
	}
	if o.Worse != "" {
		m.Worse = o.Worse
	}
	if o.WorseFor != "" {
		m.WorseFor = o.WorseFor
	}
	return m
}

// checkOverride validates an override against its rule: the availability
// limits, the ordering of clear against raise, and that the merged rule
// compiles.
func checkOverride(r Rule, o Override) error {
	_, err := compileOverride(r, o)
	return err
}

func compileOverride(r Rule, o Override) (*compiled, error) {
	if strings.TrimSpace(o.Node) == "" {
		return nil, fmt.Errorf("override: node is required")
	}
	if r.Type == TypeAvailability {
		if o.Key != "" {
			return nil, fmt.Errorf("an availability rule has no items: an override takes no key")
		}
		if o.Raise != "" || o.Clear != "" || o.Worse != "" || o.WorseFor != "" {
			return nil, fmt.Errorf("an availability rule's override may set only raiseFor and clearFor")
		}
	}
	c, err := compile(r.Merge(o))
	if err != nil {
		return nil, err
	}
	if c.raise != nil && c.clear != nil {
		rc, cc := c.raise, c.clear
		switch {
		case (rc.Op == ">" || rc.Op == ">=") && (cc.Op == "<" || cc.Op == "<=") && cc.Value > rc.Value:
			return nil, fmt.Errorf("clear %q is above raise %q: the issue would clear before it could raise", c.Clear, c.Raise)
		case (rc.Op == "<" || rc.Op == "<=") && (cc.Op == ">" || cc.Op == ">=") && cc.Value < rc.Value:
			return nil, fmt.Errorf("clear %q is below raise %q: the issue would clear before it could raise", c.Clear, c.Raise)
		}
	}
	return c, nil
}

// forItem returns the limits for an item: the override for (node, key), then
// the one for (node), then the rule itself.
func (c *compiled) forItem(node, key string) *compiled {
	if o, ok := c.overrides[overrideKey(node, key)]; ok {
		return o
	}
	if o, ok := c.overrides[overrideKey(node, "")]; ok {
		return o
	}
	return c
}

// compileOverrides compiles each override of the rule. One that no longer
// passes (the rule was edited since) is skipped with a warning and stays
// stored.
func (c *compiled) compileOverrides() {
	c.overrides = nil
	for _, o := range c.Rule.Overrides {
		oc, err := compileOverride(c.Rule, o)
		if err != nil {
			slog.Warn("override skipped", "rule", c.Name, "node", o.Node, "key", o.Key, "err", err)
			continue
		}
		if c.overrides == nil {
			c.overrides = map[string]*compiled{}
		}
		c.overrides[overrideKey(o.Node, o.Key)] = oc
	}
}

// OverrideRepo stores per-node limits. The store implements it; ListRules
// returns each rule with its overrides.
type OverrideRepo interface {
	PutOverride(ruleID int64, o Override) error
	DeleteOverride(ruleID int64, node, key string) error
}

// LimitsFor returns the limits that evaluate the item (node, key) of the
// rule: the rule merged with the override in force, or the rule itself. own
// is the stored override in force, nil when the rule's own limits apply. The
// returned rule carries no overrides.
func (r Rule) LimitsFor(node, key string) (limits Rule, own *Override, err error) {
	c, err := compile(r)
	if err != nil {
		return r, nil, err
	}
	oc := c.forItem(node, key)
	if oc == c {
		m := c.Rule
		m.Overrides = nil
		return m, nil, nil
	}
	for _, k := range []string{key, ""} {
		if _, ok := c.overrides[overrideKey(node, k)]; !ok {
			continue
		}
		for i := range c.Rule.Overrides {
			if sameNode(c.Rule.Overrides[i].Node, node) && c.Rule.Overrides[i].Key == k {
				o := c.Rule.Overrides[i]
				return oc.Rule, &o, nil
			}
		}
	}
	return oc.Rule, nil, nil
}
