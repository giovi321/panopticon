package engine

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

// pending is a raise that is due on a node with failure-passing ancestors.
// It waits in the settle window for an ancestor to go down.
type pending struct {
	r   *compiled
	fp  string
	n   state.Node
	key string
	s   signal
	anc int // number of ancestors, to settle parents before children
}

// resolvePending runs after every rule has been evaluated, so an ancestor
// that opened its issue in this evaluation is already seen. Ancestors
// are settled before their descendants: a node always has fewer ancestors
// than any node below it.
//
// For each pending raise:
//   - an ancestor has an open or snoozed availability issue: fold into it
//   - the settle window has passed and no ancestor is going down: open
//   - otherwise wait. An ancestor going down (its availability raise is
//     holding but not yet for its raiseFor) keeps the child waiting past
//     the window until the ancestor opens (fold) or comes back (open).
func (e *Engine) resolvePending(now time.Time) bool {
	if len(e.pending) == 0 {
		return false
	}
	for i := range e.pending {
		if e.deps != nil {
			e.pending[i].anc = len(e.deps.FailureAncestors(e.pending[i].n.ID))
		}
	}
	sort.SliceStable(e.pending, func(i, j int) bool {
		if e.pending[i].anc != e.pending[j].anc {
			return e.pending[i].anc < e.pending[j].anc
		}
		return e.pending[i].fp < e.pending[j].fp
	})
	changed := false
	for _, pd := range e.pending {
		t := e.track[pd.fp]
		if len(pd.s.nodes) > 0 {
			if e.resolveMixedLocked(now, pd, t) {
				changed = true
			}
			continue
		}
		if root := e.rootIssueLocked(pd.n.ID); root != nil {
			e.foldLocked(now, pd, root)
			t.dueSince, t.raiseSince, t.held = time.Time{}, time.Time{}, ""
			changed = true
			continue
		}
		if now.Sub(t.dueSince) < e.settle || e.ancestorGoingDownLocked(pd.n.ID) {
			continue
		}
		if e.openPendingLocked(now, pd, t, "") {
			changed = true
		}
	}
	e.pending = e.pending[:0]
	return changed
}

// openPendingLocked opens a settled raise, with the boot grace note if it
// waited out one.
func (e *Engine) openPendingLocked(now time.Time, pd pending, t *tracker, note string) bool {
	if t.held != "" {
		if note != "" {
			note = t.held + ". " + note
		} else {
			note = t.held
		}
	}
	t.dueSince, t.raiseSince, t.held = time.Time{}, time.Time{}, ""
	return e.openLocked(now, pd.r, pd.fp, pd.n, pd.key, pd.s, note) != nil
}

// resolveMixedLocked settles a raise of an alert that names several nodes
// (PLAN A5, mixed alerts). The named nodes replace the item's own node:
//   - every named node is down: fold into the first one's root issue
//   - some are down: do not fold; open at once with a note naming them, so
//     an independent fault in the same alert is never held
//   - none is down: wait the settle window, and longer while a named node
//     is going down, then open
func (e *Engine) resolveMixedLocked(now time.Time, pd pending, t *tracker) bool {
	var down, up []string
	var root *Issue
	for _, id := range pd.s.nodes {
		if p := e.outageOfLocked(id); p != nil {
			down = append(down, e.nameOf(id))
			if root == nil {
				root = p
			}
		} else {
			up = append(up, e.nameOf(id))
		}
	}
	switch {
	case len(up) == 0:
		e.foldLocked(now, pd, root)
		t.dueSince, t.raiseSince, t.held = time.Time{}, time.Time{}, ""
		return true
	case len(down) > 0:
		return e.openPendingLocked(now, pd, t, fmt.Sprintf("Mixed alert: %s down, not folded because %s %s not",
			strings.Join(down, ", "), strings.Join(up, ", "), isAre(len(up))))
	}
	if now.Sub(t.dueSince) < e.settle {
		return false
	}
	for _, id := range pd.s.nodes {
		if e.goingDownLocked(id) {
			return false
		}
	}
	return e.openPendingLocked(now, pd, t, "")
}

func isAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

func (e *Engine) nameOf(id string) string {
	if n, ok := e.st.Node(id); ok && n.Name != "" {
		return n.Name
	}
	return id
}

// outageOfLocked is the issue that explains node being down: the root
// issue of a down failure-passing ancestor, or else the node's own open
// or snoozed availability issue.
func (e *Engine) outageOfLocked(node string) *Issue {
	if p := e.rootIssueLocked(node); p != nil {
		return p
	}
	var best *Issue
	for _, p := range e.active {
		if p.Node != node || (p.State != StateOpen && p.State != StateSnoozed) || !e.isOutage(p) {
			continue
		}
		if best == nil || p.ID < best.ID {
			best = p
		}
	}
	return best
}

// goingDownLocked reports whether node, or a failure-passing ancestor, has
// an availability raise holding without an issue yet.
func (e *Engine) goingDownLocked(node string) bool {
	for fp, t := range e.track {
		if t.avail && t.node == node && !t.raiseSince.IsZero() && e.active[fp] == nil && e.folds[fp] == nil {
			return true
		}
	}
	return e.deps != nil && e.ancestorGoingDownLocked(node)
}

// isOutage reports whether p is an availability issue: the node itself
// is down or unreachable. Only such an issue folds the node's dependants;
// a disk warning on a hypervisor does not fold its VMs.
func (e *Engine) isOutage(p *Issue) bool {
	r, ok := e.rules[p.RuleID]
	return ok && r.Type == TypeAvailability && p.ItemKey == ""
}

// rootIssueLocked finds the issue a raise on node folds into: an open or
// snoozed availability issue on a failure-passing ancestor. With several,
// the farthest ancestor wins (the hypervisor over the VM), then the oldest
// issue.
func (e *Engine) rootIssueLocked(node string) *Issue {
	if e.deps == nil {
		return nil
	}
	dist := map[string]int{}
	for _, a := range e.deps.FailureAncestors(node) {
		dist[a.Node] = a.Dist
	}
	var best *Issue
	bestDist := -1
	for _, p := range e.active {
		d, ok := dist[p.Node]
		if !ok || (p.State != StateOpen && p.State != StateSnoozed) || !e.isOutage(p) {
			continue
		}
		if d > bestDist || (d == bestDist && p.ID < best.ID) {
			best, bestDist = p, d
		}
	}
	return best
}

// ancestorGoingDownLocked reports whether an ancestor's availability raise
// is holding without an issue yet: it is down but its raiseFor (or its own
// settle window) has not passed.
func (e *Engine) ancestorGoingDownLocked(node string) bool {
	anc := map[string]bool{}
	for _, a := range e.deps.FailureAncestors(node) {
		anc[a.Node] = true
	}
	for fp, t := range e.track {
		if t.avail && anc[t.node] && !t.raiseSince.IsZero() && e.active[fp] == nil && e.folds[fp] == nil {
			return true
		}
	}
	return false
}

func foldText(name, title string) string {
	if strings.HasPrefix(strings.ToLower(title), strings.ToLower(name)) {
		return "folded in: " + title
	}
	return "folded in: " + name + " " + title
}

func (e *Engine) foldLocked(now time.Time, pd pending, root *Issue) {
	name := nodeName(pd.n)
	title := pd.s.title()
	f, err := e.repo.InsertFold(Fold{
		IssueID: root.ID, Fingerprint: pd.fp, RuleID: pd.r.ID, Node: pd.n.ID, ItemKey: pd.key,
		Name: name, Title: title, At: now,
	})
	if err != nil {
		e.log.Error("save fold", "fingerprint", pd.fp, "issue", root.ID, "err", err)
		return
	}
	e.folds[pd.fp] = &f
	dup := false
	for _, c := range root.Children {
		if c == name {
			dup = true
		}
	}
	if !dup {
		root.Children = append(root.Children, name)
	}
	e.eventLocked(root, Event{At: now, Kind: EvFolded, Who: "core", Text: foldText(name, title)})
}

func (e *Engine) endFoldLocked(f *Fold, now time.Time) {
	if err := e.repo.EndFold(f.ID, now); err != nil {
		e.log.Error("end fold", "fold", f.ID, "err", err)
	}
	delete(e.folds, f.Fingerprint)
}

// eventByID adds an event to an issue that may no longer be active.
func (e *Engine) eventByID(id int64, ev Event) {
	if err := e.repo.AddEvent(id, ev); err != nil {
		e.log.Error("add event", "id", id, "err", err)
	}
}

func (e *Engine) activeByID(id int64) *Issue {
	for _, p := range e.active {
		if p.ID == id {
			return p
		}
	}
	return nil
}

// stepFolded advances a fingerprint that is folded into an ancestor's
// issue. The fold ends when the child recovers (its clear condition held
// for clearFor) or when the ancestor's issue is resolved. In the second
// case a child whose raise still holds opens its own issue at once: it now
// has its own cause.
func (e *Engine) stepFolded(now time.Time, r *compiled, fp string, n state.Node, key string, s signal, f *Fold, t *tracker) bool {
	name := nodeName(n)
	root := e.activeByID(f.IssueID)
	if root == nil {
		e.endFoldLocked(f, now)
		*t = tracker{node: n.ID, avail: r.Type == TypeAvailability}
		rootName := "the root cause"
		if rp, ok, err := e.repo.Issue(f.IssueID); err == nil && ok {
			rootName = rp.Root
		}
		if !s.raise {
			e.eventByID(f.IssueID, Event{At: now, Kind: EvUnfolded, Who: "core",
				Text: name + " no longer failing after " + rootName + " recovered"})
			return true
		}
		if until, who := e.graceLocked(now, r, n, s); !until.IsZero() {
			// Still failing, but its parent has just come back: wait out the
			// boot grace before it gets its own issue. The raise stays due
			// and needs no further settle window, the parent is known up.
			e.eventByID(f.IssueID, Event{At: now, Kind: EvUnfolded, Who: "core",
				Text: fmt.Sprintf("%s still failing after %s recovered; held by the boot grace of %s", name, rootName, who)})
			t.raiseSince = now.Add(-r.raiseFor)
			t.dueSince = now.Add(-e.settle)
			t.held = fmt.Sprintf("Was folded into %s; %s recovered. Held by the boot grace of %s", LocalRef(f.IssueID), rootName, who)
			return true
		}
		p := e.openLocked(now, r, fp, n, key, s,
			fmt.Sprintf("Was folded into %s; %s recovered and %s is still failing, so it has its own cause", LocalRef(f.IssueID), rootName, name))
		if p != nil {
			e.eventByID(f.IssueID, Event{At: now, Kind: EvUnfolded, Who: "core",
				Text: fmt.Sprintf("%s still failing after %s recovered: own issue %s", name, rootName, LocalRef(p.ID))})
		}
		return true
	}
	hold := func(since *time.Time, holds bool, d time.Duration) bool {
		if !holds {
			*since = time.Time{}
			return false
		}
		if since.IsZero() {
			*since = now
		}
		return now.Sub(*since) >= d
	}
	if hold(&t.clearSince, s.clear, r.clearFor) {
		e.endFoldLocked(f, now)
		*t = tracker{node: n.ID, avail: r.Type == TypeAvailability}
		e.eventLocked(root, Event{At: now, Kind: EvUnfolded, Who: "core",
			Text: name + " recovered: " + r.describeClear(s.value)})
		return true
	}
	return false
}

// NodeSummary returns, per node id, the number of open or snoozed issues
// and the id of the issue the node is folded into, if any. Issues of
// an informational rule are not counted.
func (e *Engine) NodeSummary() (open map[string]int, foldedInto map[string]int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	open, foldedInto = map[string]int{}, map[string]int64{}
	for _, p := range e.active {
		if (p.State == StateOpen || p.State == StateSnoozed) && !p.Informational {
			open[p.Node]++
		}
	}
	for _, f := range e.folds {
		if cur, ok := foldedInto[f.Node]; !ok || f.IssueID < cur {
			foldedInto[f.Node] = f.IssueID
		}
	}
	return open, foldedInto
}
