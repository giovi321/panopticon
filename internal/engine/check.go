package engine

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

// Check verdicts.
const (
	VerdictWouldOpen    = "would_open"
	VerdictWouldResolve = "would_resolve"
	VerdictWouldWorsen  = "would_worsen"
	VerdictStaysOpen    = "stays_open"
	VerdictStaysClear   = "stays_clear"
	VerdictNoValue      = "no_value"
)

// CheckIssue is the active issue on an item, as the check reports it.
type CheckIssue struct {
	Ref   string `json:"ref"`
	State string `json:"state"`
}

// CheckItem is what a draft rule means for one matched item now.
type CheckItem struct {
	Node     string      `json:"node"`
	NodeName string      `json:"nodeName"`
	Key      string      `json:"key,omitempty"`
	Value    *float64    `json:"value"`           // nil for availability and stale items
	Unit     string      `json:"unit,omitempty"`  // of the item
	State    string      `json:"state,omitempty"` // node state, availability rules
	Issue    *CheckIssue `json:"issue"`
	Own      bool        `json:"own"` // an override applies to this item
	Verdict  string      `json:"verdict"`
	Text     string      `json:"text"`
	// RaiseHolds is true when the draft's raise condition holds now; the
	// summary counts it. Not part of the JSON.
	RaiseHolds bool `json:"-"`
}

// opWords reads a condition's operator as the check words it.
var opWords = map[string]string{">": "above", ">=": "at or above", "<": "below", "<=": "at or below", "==": "at", "!=": "not at"}

func condWords(c *Condition) string {
	return opWords[c.Op] + " " + strconv.FormatFloat(c.Value, 'f', -1, 64)
}

func afterText(verb string, d string) string {
	if d == "0s" || d == "" || d == "0" {
		return verb + " now"
	}
	return verb + " after " + d
}

func numText(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// checkInvalid wraps a draft that does not compile as ErrInvalid.
func checkInvalid(err error) error { return fmt.Errorf("%w: %v", ErrInvalid, err) }

// CheckDraftOverride validates an override that is about to go into a draft
// of rule r, with the checks a stored one passes: the node is selected now,
// a keyed override names an item of that node the rule matches, and the
// merge compiles with a sound clear against raise. The error wraps ErrInvalid.
func (e *Engine) CheckDraftOverride(r Rule, o Override) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	o.Node = strings.ToLower(strings.TrimSpace(o.Node))
	found := false
	for _, n := range e.st.Nodes() {
		if strings.EqualFold(n.ID, o.Node) && r.Selector.Matches(n.ID, n.Kind, n.Tags) {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("%w: the rule does not select %s now", ErrInvalid, o.Node)
	}
	if o.Key != "" {
		ok := false
		if glob(r.Selector.Key, o.Key) {
			for _, it := range e.st.Items(o.Node) {
				if it.Key == o.Key {
					ok = true
					break
				}
			}
		}
		if !ok {
			return fmt.Errorf("%w: %s has no item %s this rule matches", ErrInvalid, o.Node, o.Key)
		}
	}
	if err := checkOverride(r, o); err != nil {
		return checkInvalid(err)
	}
	return nil
}

// MatchedNodes counts the nodes the rule matches now: for a threshold rule,
// the nodes its selector matches that have at least one item matching the
// rule's key glob; for an availability rule, the nodes its selector matches.
func (e *Engine) MatchedNodes(r Rule) int {
	reports := map[string]bool{}
	if r.Type != TypeAvailability {
		for _, it := range e.st.Items("") {
			if glob(r.Selector.Key, it.Key) {
				reports[it.Node] = true
			}
		}
	}
	n := 0
	for _, nd := range e.st.Nodes() {
		if !r.Selector.Matches(nd.ID, nd.Kind, nd.Tags) {
			continue
		}
		if r.Type == TypeAvailability || reports[nd.ID] {
			n++
		}
	}
	return n
}

// CheckRule reads a draft rule (its overrides included) against the values
// and the issues now and says, per matched item, what its limits mean. It
// ignores the hold clocks and changes nothing: no tracker, issue or store
// write. The draft is compiled here, so a draft that does not compile is an
// ErrInvalid.
func (e *Engine) CheckRule(draft Rule) ([]CheckItem, error) {
	c, err := compile(draft)
	if err != nil {
		return nil, checkInvalid(err)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.now()
	nodes := e.st.Nodes()
	out := []CheckItem{}

	issueOf := func(fp string) (*Issue, *CheckIssue) {
		p := e.active[fp]
		if p == nil {
			return nil, nil
		}
		return p, &CheckIssue{Ref: RefOf(p.ID, p.Number), State: p.State}
	}

	switch c.Type {
	case TypeAvailability:
		for _, n := range nodes {
			if !c.matchesNode(n.ID, n.Kind, n.Tags) {
				continue
			}
			lim := c.forItem(n.ID, "")
			ns := e.st.NodeState(n)
			raise := ns == "down" || ns == "stale"
			clear := ns == "up" || ns == "off" || !n.GoneSince.IsZero()
			p, ci := issueOf(fingerprint(c.ID, n.ID, ""))
			it := CheckItem{Node: n.ID, NodeName: nodeName(n), State: ns, Issue: ci, Own: lim != c, RaiseHolds: raise}
			switch {
			case p == nil && raise:
				it.Verdict, it.Text = VerdictWouldOpen, afterText("would open", shortDur(lim.raiseFor))+" "+ns
			case p == nil:
				it.Verdict, it.Text = VerdictStaysClear, "stays clear"
			case clear:
				it.Verdict, it.Text = VerdictWouldResolve, afterText("would resolve", shortDur(lim.clearFor))+" "+ns
			default:
				it.Verdict, it.Text = VerdictStaysOpen, "stays open: node is "+ns
			}
			out = append(out, it)
		}
	default:
		for _, it := range e.st.Items("") {
			var n *state.Node
			for i := range nodes {
				if nodes[i].ID == it.Node {
					n = &nodes[i]
					break
				}
			}
			if n == nil || !c.matchesNode(n.ID, n.Kind, n.Tags) || !glob(c.Selector.Key, it.Key) {
				continue
			}
			lim := c.forItem(it.Node, it.Key)
			p, ci := issueOf(fingerprint(c.ID, it.Node, it.Key))
			ci2 := CheckItem{Node: it.Node, NodeName: nodeName(*n), Key: it.Key, Unit: it.Unit, Issue: ci, Own: lim != c}
			fresh := e.itemFresh(now, it, *n, c.staleAfter)
			if !fresh {
				ci2.Verdict, ci2.Text = VerdictNoValue, "no current value"
				out = append(out, ci2)
				continue
			}
			v := *it.Num
			ci2.Value = &v
			raise, clear := lim.raise.Holds(v), lim.clear.Holds(v)
			worse := lim.worse != nil && lim.worse.Holds(v)
			ci2.RaiseHolds = raise
			switch {
			case p == nil && raise:
				ci2.Verdict, ci2.Text = VerdictWouldOpen, afterText("would open", shortDur(lim.raiseFor))+" "+condWords(lim.raise)
			case p == nil:
				ci2.Verdict, ci2.Text = VerdictStaysClear, "stays clear"
			case !raise && (p.State == StateOpen || p.State == StateSnoozed) && raiseChanged(e.rules[c.ID], it.Node, it.Key, lim):
				ci2.Verdict, ci2.Text = VerdictWouldResolve, "would resolve at once: "+condWords(lim.raise)+" no longer holds"
			case clear:
				ci2.Verdict, ci2.Text = VerdictWouldResolve, afterText("would resolve", shortDur(lim.clearFor))+" "+condWords(lim.clear)
			case p.Severity == SevWarning && worse:
				ci2.Verdict, ci2.Text = VerdictWouldWorsen, afterText("would turn critical", shortDur(lim.worseFor))+" "+condWords(lim.worse)
			case raise:
				ci2.Verdict, ci2.Text = VerdictStaysOpen, "stays open: "+numText(v)+" is past the raise limit"
			default:
				ci2.Verdict, ci2.Text = VerdictStaysOpen, "stays open: "+numText(v)+" is between the limits"
			}
			out = append(out, ci2)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Node != out[j].Node {
			return out[i].Node < out[j].Node
		}
		return out[i].Key < out[j].Key
	})
	return out, nil
}

// raiseChanged reports whether the raise condition lim sets for (node, key)
// differs from the one the stored rule sets there. A saved change of it that
// no longer holds on a current value resolves an open issue at once. A rule
// without a raise condition on either side (an availability rule) has nothing
// to compare, so it is not a raise change.
func raiseChanged(stored *compiled, node, key string, lim *compiled) bool {
	if stored == nil || lim == nil || lim.raise == nil {
		return false
	}
	old := stored.forItem(node, key).raise
	return old != nil && *old != *lim.raise
}

// itemFresh is true when the item has a current number: seen within the
// rule's stale time (staleAfter, or the node's own when zero), a number, and
// its node not gone.
func (e *Engine) itemFresh(now time.Time, it state.Item, n state.Node, staleAfter time.Duration) bool {
	limit := e.st.StaleAfterFor(it.Node)
	if staleAfter > 0 {
		limit = staleAfter
	}
	return !it.Seen.IsZero() && now.Sub(it.Seen) <= limit && it.Num != nil && n.GoneSince.IsZero()
}

// ItemFresh is itemFresh for a stored rule and an item: the test /check
// applies before it reads a value.
func (e *Engine) ItemFresh(r Rule, it state.Item) bool {
	n, ok := e.st.Node(it.Node)
	if !ok {
		return false
	}
	d, _ := parseDur("staleAfter", r.StaleAfter, 0)
	return e.itemFresh(e.now(), it, n, d)
}
