package engine

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

// Rules lists every rule, enabled or not. Each override says whether its
// node is selected by the rule now.
func (e *Engine) Rules() ([]Rule, error) {
	rs, err := e.repo.ListRules()
	if err != nil {
		return nil, err
	}
	nodes := e.st.Nodes()
	for i := range rs {
		rs[i] = withSelected(rs[i], nodes)
	}
	return rs, nil
}

// withSelected returns the rule with a copy of its overrides, each marked
// selected when its node is known and the rule's selector matches it. The
// overrides are never nil.
func withSelected(r Rule, nodes []state.Node) Rule {
	os := make([]Override, len(r.Overrides))
	copy(os, r.Overrides)
	for i := range os {
		os[i].Selected = false
		for _, n := range nodes {
			if strings.EqualFold(n.ID, os[i].Node) {
				os[i].Selected = r.Selector.Matches(n.ID, n.Kind, n.Tags)
				break
			}
		}
	}
	r.Overrides = os
	return r
}

// CreateRule validates and stores a rule.
func (e *Engine) CreateRule(r Rule) (Rule, error) {
	r.MutedUntil, r.MutedBy, r.MuteSet = nil, "", time.Time{}
	r.Overrides = nil
	n, err := r.Normalize()
	if err != nil {
		return Rule{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	saved, err := e.repo.InsertRule(n)
	if err != nil {
		return Rule{}, err
	}
	saved.Overrides = []Override{}
	c, _ := compile(saved)
	e.rules[saved.ID] = c
	e.evaluateLocked()
	e.notifyLocked()
	return saved, nil
}

// PatchRule applies change to the stored rule, validates the result and saves it.
func (e *Engine) PatchRule(id int64, change func(*Rule) error) (Rule, error) {
	return e.PatchRuleBy(id, "", change)
}

// PatchRuleBy is PatchRule for an actor: the open issues the change closes
// record who saved it ("core" when actor is empty).
func (e *Engine) PatchRuleBy(id int64, actor string, change func(*Rule) error) (Rule, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	cur, ok := e.rules[id]
	if !ok {
		return Rule{}, ErrNotFound
	}
	r := cur.Rule
	if r.MutedUntil != nil { // a patch decodes through the pointer: give it a copy
		t := *r.MutedUntil
		r.MutedUntil = &t
	}
	if err := change(&r); err != nil {
		return Rule{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	r.ID = id
	// A patch never changes the overrides: they have their own calls.
	r.Overrides = slices.Clone(cur.Rule.Overrides)
	n, err := r.Normalize()
	if err != nil {
		return Rule{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	n.ID = id
	// A node's own limit that held before must still hold: refuse a change
	// that would drop it out of force silently.
	if err := storedOverridesHold(cur, n, nil); err != nil {
		return Rule{}, err
	}
	if err := e.applyMute(cur.Rule, &n); err != nil {
		return Rule{}, err
	}
	if err := e.repo.UpdateRule(n); err != nil {
		return Rule{}, err
	}
	n.Overrides = slices.Clone(cur.Rule.Overrides)
	c, _ := compile(n)
	e.rules[id] = c
	e.markRecheckLocked(cur, actor)
	for _, p := range e.active {
		if p.RuleID == id {
			p.Informational = n.Informational
		}
	}
	e.evaluateLocked()
	e.notifyLocked()
	return withSelected(c.Rule, e.st.Nodes()), nil
}

// storedOverridesHold checks that every override of cur that is in force
// still merges into n (a changed version of the rule) as a sound limit, and
// answers with the reason PatchRule gives when one does not. Overrides in
// skip are left out: a draft replaces or drops them.
func storedOverridesHold(cur *compiled, n Rule, skip func(Override) bool) error {
	for _, o := range cur.Rule.Overrides {
		if _, inForce := cur.overrides[overrideKey(o.Node, o.Key)]; !inForce {
			continue
		}
		if skip != nil && skip(o) {
			continue
		}
		if err := checkOverride(n, o); err != nil {
			return fmt.Errorf("%w: %s's own limit would not hold under this change: %v; change or remove it first",
				ErrInvalid, scopeName(o.Node, o.Key), err)
		}
	}
	return nil
}

// CheckStoredOverrides is that check for a draft of rule id that is not
// saved: Test and Check refuse a draft Save would refuse. skip leaves out
// the overrides the draft replaces or removes.
func (e *Engine) CheckStoredOverrides(id int64, draft Rule, skip func(Override) bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	cur, ok := e.rules[id]
	if !ok {
		return ErrNotFound
	}
	return storedOverridesHold(cur, draft, skip)
}

// MaxMute is the longest a rule can be muted.
const MaxMute = 366 * 24 * time.Hour

// applyMute checks a change of the rule's mute and records when it was set.
// The paging channels tell the end of the mute once MuteSet is non-zero.
func (e *Engine) applyMute(old Rule, n *Rule) error {
	same := (old.MutedUntil == nil && n.MutedUntil == nil) ||
		(old.MutedUntil != nil && n.MutedUntil != nil && old.MutedUntil.Equal(*n.MutedUntil))
	if same {
		n.MuteSet, n.MutedBy = old.MuteSet, old.MutedBy
		return nil
	}
	now := e.now()
	if n.MutedUntil != nil {
		u := n.MutedUntil.UTC()
		if !u.After(now) {
			return fmt.Errorf("%w: mutedUntil must be in the future", ErrInvalid)
		}
		if u.After(now.Add(MaxMute)) {
			return fmt.Errorf("%w: mutedUntil must be within a year", ErrInvalid)
		}
		n.MutedUntil = &u
		if old.MuteSet.IsZero() {
			n.MuteSet = now
		} else {
			n.MuteSet = old.MuteSet
		}
		return nil
	}
	n.MutedBy = ""
	if old.MutedAt(now) && old.MuteSet.IsZero() {
		n.MuteSet = now
	} else {
		n.MuteSet = old.MuteSet
	}
	return nil
}

// RuleMuted reports whether the paging of a rule's issues is held at t.
func (e *Engine) RuleMuted(id int64, at time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	c, ok := e.rules[id]
	return ok && c.Rule.MutedAt(at)
}

// DeleteRule removes the rule; its open issues close.
func (e *Engine) DeleteRule(id int64) error { return e.DeleteRuleBy(id, "") }

// DeleteRuleBy is DeleteRule for an actor, recorded on the closing events
// ("core" when actor is empty).
func (e *Engine) DeleteRuleBy(id int64, actor string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	cur, ok := e.rules[id]
	if !ok {
		return ErrNotFound
	}
	if err := e.repo.DeleteRule(id); err != nil {
		return err
	}
	delete(e.rules, id)
	e.markRecheckLocked(cur, actor)
	e.evaluateLocked()
	e.notifyLocked()
	return nil
}

// Issues lists open and snoozed issues, or every issue with all.
func (e *Engine) Issues(all bool) ([]Issue, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	ps, err := e.repo.Issues(all)
	for i := range ps {
		e.annotateHeldLocked(&ps[i])
	}
	return ps, err
}

// Resolve turns an issue reference into the local id. A vault number gives
// the newest issue with that number. ErrNotFound when no issue matches;
// ErrInvalid for a bad ref.
func (e *Engine) Resolve(ref string) (int64, error) {
	r, err := ParseRef(ref)
	if err != nil {
		return 0, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if r.Local == 0 {
		ids, err := e.repo.IssueIDsByNumber(r.Number)
		if err != nil {
			return 0, err
		}
		if len(ids) == 0 {
			return 0, fmt.Errorf("issue %w", ErrNotFound)
		}
		return ids[0], nil
	}
	if _, ok, err := e.repo.Issue(r.Local); err != nil {
		return 0, err
	} else if !ok {
		return 0, fmt.Errorf("issue %w", ErrNotFound)
	}
	return r.Local, nil
}

// IssuesByNumber lists the issues with the vault number, newest first, with
// their events.
func (e *Engine) IssuesByNumber(n int) ([]Issue, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	ids, err := e.repo.IssueIDsByNumber(n)
	if err != nil {
		return nil, err
	}
	out := []Issue{}
	for _, id := range ids {
		p, ok, err := e.repo.Issue(id)
		if err != nil {
			return nil, err
		}
		if ok {
			e.annotateHeldLocked(&p)
			out = append(out, p)
		}
	}
	return out, nil
}

func (e *Engine) Issue(id int64) (Issue, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	p, ok, err := e.repo.Issue(id)
	if err != nil {
		return Issue{}, err
	}
	if !ok {
		return Issue{}, ErrNotFound
	}
	e.annotateHeldLocked(&p)
	return p, nil
}

// Decide applies a decision by the owner: snooze (needs until), unsnooze or
// ignore. Muting has no effect yet; channels arrive in M4.
func (e *Engine) Decide(id int64, kind string, until time.Time, who string) (Issue, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.now()
	var p *Issue
	for _, a := range e.active {
		if a.ID == id {
			p = a
		}
	}
	if p == nil {
		if _, ok, err := e.repo.Issue(id); err != nil {
			return Issue{}, err
		} else if !ok {
			return Issue{}, ErrNotFound
		}
		return Issue{}, fmt.Errorf("%w: issue %d is resolved", ErrConflict, id)
	}
	var text string
	switch kind {
	case "snooze":
		if until.IsZero() {
			return Issue{}, fmt.Errorf("%w: snooze needs until, an RFC3339 time", ErrInvalid)
		}
		if !until.After(now) {
			return Issue{}, fmt.Errorf("%w: until must be in the future", ErrInvalid)
		}
		p.State, p.SnoozedUntil = StateSnoozed, until.UTC()
		text = "Snoozed until " + until.UTC().Format("Mon 2 Jan 15:04 UTC")
	case "unsnooze":
		if p.State != StateSnoozed && p.State != StateIgnored {
			return Issue{}, fmt.Errorf("%w: issue %d is %s", ErrConflict, id, p.State)
		}
		p.State, p.SnoozedUntil = StateOpen, time.Time{}
		p.Reminded = now
		text = "Unsnoozed"
	case "ignore":
		p.State, p.SnoozedUntil = StateIgnored, time.Time{}
		text = "Ignored"
	default:
		return Issue{}, fmt.Errorf("%w: kind %q: must be snooze, unsnooze or ignore", ErrInvalid, kind)
	}
	e.updateLocked(p)
	e.eventLocked(p, Event{At: now, Kind: EvDecision, Who: who, Text: text})
	e.notifyLocked()
	out, _, err := e.repo.Issue(id)
	return out, err
}

// Acknowledge records that the owner has seen the issue at the engine's
// current time: its page was opened or a decision was taken. The stack
// light stops blinking for it. It adds no thread event. A resolved issue
// is acknowledged too, so its record is complete.
func (e *Engine) Acknowledge(id int64) (Issue, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.now()
	for _, a := range e.active {
		if a.ID == id {
			a.AcknowledgedAt = now
			e.updateLocked(a)
			e.notifyLocked()
			out, _, err := e.repo.Issue(id)
			return out, err
		}
	}
	p, ok, err := e.repo.Issue(id)
	if err != nil {
		return Issue{}, err
	}
	if !ok {
		return Issue{}, ErrNotFound
	}
	p.AcknowledgedAt = now
	if err := e.repo.UpdateIssue(p); err != nil {
		return Issue{}, err
	}
	e.notifyLocked()
	return p, nil
}

// ForgetNode removes a node and its items from the state and the store and
// closes the node's open issues.
func (e *Engine) ForgetNode(id string, del func(id string) error) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	found := false
	for _, n := range e.st.Nodes() {
		if n.ID == id {
			found = true
		}
	}
	if !found {
		return ErrNotFound
	}
	now := e.now()
	for fp, p := range e.active {
		if p.Node == id {
			p.State = StateResolved
			p.Resolved = now
			p.SnoozedUntil = time.Time{}
			e.updateLocked(p)
			e.eventLocked(p, Event{At: now, Kind: EvClosed, Who: "me", Text: "node forgotten"})
			delete(e.active, fp)
			delete(e.track, fp)
		}
	}
	for _, f := range e.folds {
		if f.Node == id {
			e.endFoldLocked(f, now)
		}
	}
	if _, ok := e.holds[id]; ok {
		if err := e.holdRepo.DeleteHold(id); err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		delete(e.holds, id)
	}
	e.st.Forget(id)
	if del != nil {
		if err := del(id); err != nil {
			return err
		}
	}
	e.notifyLocked()
	return nil
}

// --- per-node limits ---

// condText is a condition without the [VALUE] placeholder: "> 90".
func condText(c string) string {
	c = strings.TrimSpace(c)
	if len(c) >= 7 && strings.EqualFold(c[:7], "[VALUE]") {
		c = strings.TrimSpace(c[7:])
	}
	return c
}

// limitParts reads the limits of a normalized rule as label, condition and
// duration. Worse is left out when the rule has none.
type limitPart struct{ label, cond, dur string }

func limitParts(r Rule) []limitPart {
	ps := []limitPart{
		{"raise", condText(r.Raise), r.RaiseFor},
		{"clear", condText(r.Clear), r.ClearFor},
	}
	if r.Worse != "" {
		wf := r.WorseFor
		if wf == "" {
			wf = r.RaiseFor
		}
		ps = append(ps, limitPart{"worse", condText(r.Worse), wf})
	}
	return ps
}

func (p limitPart) String() string {
	if p.cond == "" {
		return p.label + " for " + p.dur
	}
	return p.label + " " + p.cond + " for " + p.dur
}

// describeLimits writes the limits of a rule: "raise > 95 for 10m, clear < 80
// for 10m", with ", worse > 98 for 10m" when it has one.
func describeLimits(r Rule) string {
	var out []string
	for _, p := range limitParts(r) {
		out = append(out, p.String())
	}
	return strings.Join(out, ", ")
}

// describeChange writes the new limits, each with what it was when it
// changed: "raise > 95 for 10m (was > 90), clear < 80 for 10m".
func describeChange(old, cur Rule) string {
	olds := map[string]limitPart{}
	for _, p := range limitParts(old) {
		olds[p.label] = p
	}
	var out []string
	for _, p := range limitParts(cur) {
		text := p.String()
		o, had := olds[p.label]
		var was string
		switch {
		case !had:
			was = "off"
		case o.cond != p.cond && o.dur != p.dur:
			was = strings.TrimSpace(o.cond + " for " + o.dur)
		case o.cond != p.cond:
			was = o.cond
		case o.dur != p.dur:
			was = o.dur
		}
		if was != "" {
			text += " (was " + was + ")"
		}
		out = append(out, text)
	}
	if o, had := olds["worse"]; had && cur.Worse == "" {
		out = append(out, "worse off (was "+o.cond+" for "+o.dur+")")
	}
	return strings.Join(out, ", ")
}

// limitsOf is the rule as it evaluates (node, key) now.
func limitsOf(c *compiled, node, key string) Rule { return c.forItem(node, key).Rule }

func sameLimits(a, b Rule) bool {
	return a.Raise == b.Raise && a.RaiseFor == b.RaiseFor && a.Clear == b.Clear &&
		a.ClearFor == b.ClearFor && a.Worse == b.Worse && a.WorseFor == b.WorseFor
}

func sameNode(a, b string) bool { return strings.EqualFold(a, b) }

func scopeName(node, key string) string {
	if key == "" {
		return node
	}
	return node + " " + key
}

// coveredLocked lists the active issues of the rule on the node that a
// limit set for (node, key) applies to: a node-wide limit covers every item
// without a limit of its own.
func (e *Engine) coveredLocked(c *compiled, node, key string) []*Issue {
	var out []*Issue
	for _, p := range e.active {
		if p.RuleID != c.ID || !sameNode(p.Node, node) {
			continue
		}
		if p.State != StateOpen && p.State != StateSnoozed {
			continue
		}
		if key != "" && p.ItemKey != key {
			continue
		}
		if key == "" {
			if _, own := c.overrides[overrideKey(node, p.ItemKey)]; own && p.ItemKey != "" {
				continue
			}
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// SetOverride stores the override of a rule for a node (and item key) and
// applies it at once. The caller sets SetBy and Source; the time is now.
func (e *Engine) SetOverride(ruleID int64, o Override) (Rule, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.overrideRepo == nil {
		return Rule{}, fmt.Errorf("%w: per-node limits need the store", ErrInvalid)
	}
	c, ok := e.rules[ruleID]
	if !ok {
		return Rule{}, ErrNotFound
	}
	o.Node = strings.ToLower(strings.TrimSpace(o.Node))
	o.Selected = false
	var node *state.Node
	for _, n := range e.st.Nodes() {
		if strings.EqualFold(n.ID, o.Node) && c.matchesNode(n.ID, n.Kind, n.Tags) {
			n := n
			node = &n
			break
		}
	}
	if node == nil {
		return Rule{}, fmt.Errorf("%w: rule %d does not select %s now", ErrInvalid, ruleID, o.Node)
	}
	if o.Key != "" {
		found := false
		if glob(c.Selector.Key, o.Key) {
			for _, it := range e.st.Items(node.ID) {
				if it.Key == o.Key {
					found = true
					break
				}
			}
		}
		if !found {
			return Rule{}, fmt.Errorf("%w: %s has no item %s this rule matches", ErrInvalid, o.Node, o.Key)
		}
	}
	if err := checkOverride(c.Rule, o); err != nil {
		return Rule{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	now := e.now()
	o.SetAt = now.UTC()
	before := limitsOf(c, o.Node, o.Key)
	if err := e.overrideRepo.PutOverride(ruleID, o); err != nil {
		return Rule{}, err
	}
	rule := c.Rule
	rule.Overrides = slices.Clone(rule.Overrides)
	replaced := false
	for i, x := range rule.Overrides {
		if sameNode(x.Node, o.Node) && x.Key == o.Key {
			rule.Overrides[i], replaced = o, true
		}
	}
	if !replaced {
		rule.Overrides = append(rule.Overrides, o)
	}
	sort.SliceStable(rule.Overrides, func(i, j int) bool {
		a, b := rule.Overrides[i], rule.Overrides[j]
		if a.Node != b.Node {
			return a.Node < b.Node
		}
		return a.Key < b.Key
	})
	nc, err := compile(rule)
	if err != nil {
		return Rule{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	e.rules[ruleID] = nc
	e.markRecheckLocked(c, o.SetBy)
	after := nc.forItem(o.Node, o.Key).Rule
	if !sameLimits(before, after) { // an identical re-save only refreshes who and when
		text := fmt.Sprintf("Limit for %s changed: %s", scopeName(o.Node, o.Key), describeChange(before, after))
		for _, p := range e.coveredLocked(nc, o.Node, o.Key) {
			e.eventLocked(p, Event{At: now, Kind: EvRuleChanged, Who: o.SetBy, Text: text})
		}
	}
	e.evaluateLocked()
	e.notifyLocked()
	return withSelected(nc.Rule, e.st.Nodes()), nil
}

// RemoveOverride removes the override of a rule for a node (and item key):
// the node goes back to the rule's limits, or to the node-wide override for
// an item key. ErrNotFound when there is none.
func (e *Engine) RemoveOverride(ruleID int64, node, key, actor string) (Rule, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.overrideRepo == nil {
		return Rule{}, fmt.Errorf("%w: per-node limits need the store", ErrInvalid)
	}
	c, ok := e.rules[ruleID]
	if !ok {
		return Rule{}, ErrNotFound
	}
	node = strings.ToLower(strings.TrimSpace(node))
	idx := slices.IndexFunc(c.Rule.Overrides, func(x Override) bool { return sameNode(x.Node, node) && x.Key == key })
	if idx < 0 {
		return Rule{}, fmt.Errorf("override %w", ErrNotFound)
	}
	if err := e.overrideRepo.DeleteOverride(ruleID, node, key); err != nil {
		return Rule{}, err
	}
	rule := c.Rule
	rule.Overrides = slices.Delete(slices.Clone(rule.Overrides), idx, idx+1)
	nc, err := compile(rule)
	if err != nil {
		return Rule{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	e.rules[ruleID] = nc
	e.markRecheckLocked(c, actor)
	now := e.now()
	text := fmt.Sprintf("Own limit for %s removed: back to %s", scopeName(node, key), describeLimits(nc.forItem(node, key).Rule))
	for _, p := range e.coveredLocked(nc, node, key) {
		e.eventLocked(p, Event{At: now, Kind: EvRuleChanged, Who: actor, Text: text})
	}
	e.evaluateLocked()
	e.notifyLocked()
	return withSelected(nc.Rule, e.st.Nodes()), nil
}

// AnnounceRuleChange adds the "every node" event to the active issues of the
// rule when a limit or a duration changed from before to after. An issue
// whose node has its own limit for a changed field says it keeps it.
func (e *Engine) AnnounceRuleChange(before, after Rule, actor string) {
	// Compare the normalized forms, so a caller's raw strings cannot make a
	// change out of nothing.
	if c, err := compile(before); err == nil {
		before = c.Rule
	}
	if c, err := compile(after); err == nil {
		after = c.Rule
	}
	changed := map[string]bool{}
	if before.Raise != after.Raise {
		changed["raise"] = true
	}
	if before.RaiseFor != after.RaiseFor {
		changed["raiseFor"] = true
	}
	if before.Clear != after.Clear {
		changed["clear"] = true
	}
	if before.ClearFor != after.ClearFor {
		changed["clearFor"] = true
	}
	if before.Worse != after.Worse {
		changed["worse"] = true
	}
	if before.WorseFor != after.WorseFor {
		changed["worseFor"] = true
	}
	if len(changed) == 0 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	c, ok := e.rules[after.ID]
	if !ok {
		return
	}
	now := e.now()
	text := "Rule changed for every node: " + describeChange(before, after)
	var ids []*Issue
	for _, p := range e.active {
		if p.RuleID == after.ID && (p.State == StateOpen || p.State == StateSnoozed) {
			ids = append(ids, p)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].ID < ids[j].ID })
	for _, p := range ids {
		t := text
		if o, ok := e.overrideInForce(c, p.Node, p.ItemKey); ok && overrideSets(o, changed) {
			t += "; " + p.Node + " keeps its own limit"
		}
		e.eventLocked(p, Event{At: now, Kind: EvRuleChanged, Who: actor, Text: t})
	}
	e.notifyLocked()
}

// overrideInForce is the stored override that evaluates (node, key), if any.
func (e *Engine) overrideInForce(c *compiled, node, key string) (Override, bool) {
	for _, k := range []string{key, ""} {
		if _, ok := c.overrides[overrideKey(node, k)]; !ok {
			continue
		}
		for _, o := range c.Rule.Overrides {
			if sameNode(o.Node, node) && o.Key == k {
				return o, true
			}
		}
	}
	return Override{}, false
}

// overrideSets reports whether the override sets any of the changed fields.
func overrideSets(o Override, changed map[string]bool) bool {
	return (changed["raise"] && o.Raise != "") || (changed["raiseFor"] && o.RaiseFor != "") ||
		(changed["clear"] && o.Clear != "") || (changed["clearFor"] && o.ClearFor != "") ||
		(changed["worse"] && o.Worse != "") || (changed["worseFor"] && o.WorseFor != "")
}
