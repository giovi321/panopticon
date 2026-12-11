package api

import (
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
)

// Limits are the limits of a rule as the Actions section shows them.
type Limits struct {
	Raise    string `json:"raise,omitempty"`
	RaiseFor string `json:"raiseFor"`
	Clear    string `json:"clear,omitempty"`
	ClearFor string `json:"clearFor"`
	Worse    string `json:"worse,omitempty"`
	WorseFor string `json:"worseFor,omitempty"`
}

func limitsOf(r engine.Rule) Limits {
	return Limits{Raise: r.Raise, RaiseFor: r.RaiseFor, Clear: r.Clear, ClearFor: r.ClearFor, Worse: r.Worse, WorseFor: r.WorseFor}
}

// IssueRule is what the Actions section reads about an issue's rule.
type IssueRule struct {
	ID            int64               `json:"id"`
	Name          string              `json:"name"`
	Type          string              `json:"type"`
	Deleted       bool                `json:"deleted"`
	Informational bool                `json:"informational"`
	InForce       Limits              `json:"inForce"`    // for this node and item
	RuleLimits    Limits              `json:"ruleLimits"` // the rule's own
	Own           *engine.Override    `json:"own"`        // the override in force, if any
	NodeOverride  bool                `json:"nodeOverride"`
	Numeric       bool                `json:"numeric"` // raise and clear are ordered comparisons
	Value         *float64            `json:"value"`
	Unit          string              `json:"unit,omitempty"`
	Matched       int                 `json:"matched"`     // nodes the rule matches now
	ItemsOnNode   int                 `json:"itemsOnNode"` // items it matches on this node
	Routes        map[string][]string `json:"routes"`
	Digest        string              `json:"digest,omitempty"`
	MutedUntil    *time.Time          `json:"mutedUntil"`
}

// NodeFacts is what a hold on the issue's node would touch.
type NodeFacts struct {
	OpenIssues int        `json:"openIssues"`
	HeldUntil  *time.Time `json:"heldUntil"`
	Others     []string   `json:"others"`
}

func ordered(c string) bool {
	cond, err := engine.ParseCondition(c)
	if err != nil {
		return false
	}
	switch cond.Op {
	case ">", ">=", "<", "<=":
		return true
	}
	return false
}

// issueRule reads the rule facts of an issue: a map for a deleted rule,
// an IssueRule otherwise. It returns nil when the engine has no rule list.
func (s *Server) issueRule(p engine.Issue) any {
	rules, err := s.Engine.Rules()
	if err != nil {
		return nil
	}
	var rule *engine.Rule
	for i := range rules {
		if rules[i].ID == p.RuleID {
			rule = &rules[i]
			break
		}
	}
	if rule == nil {
		return map[string]any{"id": p.RuleID, "deleted": true}
	}
	limits, own, err := rule.LimitsFor(p.Node, p.ItemKey)
	if err != nil {
		limits = *rule
	}
	if own != nil {
		for _, o := range rule.Overrides {
			if strings.EqualFold(o.Node, own.Node) && o.Key == own.Key {
				own.Selected = o.Selected
			}
		}
	}
	out := IssueRule{
		ID: rule.ID, Name: rule.Name, Type: rule.Type, Informational: rule.Informational,
		InForce: limitsOf(limits), RuleLimits: limitsOf(*rule), Own: own,
		Numeric: rule.Type != engine.TypeAvailability && ordered(limits.Raise) && ordered(limits.Clear),
		Matched: s.Engine.MatchedNodes(*rule),
		Routes:  s.Outbox.RouteSummary(*rule), Digest: rule.Digest,
	}
	for _, o := range rule.Overrides {
		if strings.EqualFold(o.Node, p.Node) {
			out.NodeOverride = true
		}
	}
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	if rule.MutedAt(now) {
		out.MutedUntil = rule.MutedUntil
	}
	if s.State != nil && rule.Type != engine.TypeAvailability {
		for _, it := range s.State.Items(p.Node) {
			if !engine.Glob(rule.Selector.Key, it.Key) {
				continue
			}
			out.ItemsOnNode++
			if it.Key == p.ItemKey {
				out.Unit = it.Unit
				if s.Engine.ItemFresh(*rule, it) {
					out.Value = it.Num
				}
			}
		}
	}
	return out
}

// nodeFacts counts the non-informational open and snoozed issues of the
// issue's node and lists the refs of the others.
func (s *Server) nodeFacts(p engine.Issue) *NodeFacts {
	ps, err := s.Engine.Issues(false)
	if err != nil {
		return nil
	}
	nf := &NodeFacts{Others: []string{}}
	for _, q := range ps {
		if !strings.EqualFold(q.Node, p.Node) || q.Informational {
			continue
		}
		nf.OpenIssues++
		if q.ID != p.ID {
			nf.Others = append(nf.Others, q.Ref)
		}
	}
	// The node's hold decides, not the issues that are listed: a node whose
	// only issue is resolved is held all the same.
	if h, ok := s.Engine.HoldOf(p.Node); ok {
		until := h.Until
		nf.HeldUntil = &until
	}
	return nf
}
