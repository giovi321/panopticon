package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/topo"
)

var (
	ErrNotFound = errors.New("not found")
	ErrInvalid  = errors.New("invalid")
	ErrConflict = errors.New("conflict")
)

const ReminderEvery = 24 * time.Hour

// DefaultSettle is how long a child's raise waits for an ancestor to go
// down before it opens its own issue, as in the n8n outage gate.
const DefaultSettle = 180 * time.Second

// Deps gives the engine the failure-passing ancestors of a node. The map
// (topo.Map) implements it.
type Deps interface {
	FailureAncestors(node string) []topo.Ancestor
}

// Engine evaluates the rules on each observation and on a tick, and keeps one
// issue per fingerprint (rule, node, item key).
type Engine struct {
	repo       Repo
	st         *state.State
	now        func() time.Time
	staleAfter time.Duration
	log        *slog.Logger

	deps   Deps
	settle time.Duration

	// Boot grace: after a node comes back, raises of its
	// delivery-failure items and of the availability rules of the nodes that
	// depend on it wait bootGrace. In memory: a restart forgets boots.
	bootGrace time.Duration
	nodeState map[string]string    // node state at the last evaluation
	uptime    map[string]float64   // last uptime value per node, seconds
	bootAt    map[string]time.Time // when the node last came back

	mu      sync.Mutex
	rules   map[int64]*compiled
	active  map[string]*Issue // by fingerprint
	track   map[string]*tracker
	folds   map[string]*Fold // active folds by child fingerprint
	pending []pending        // raises waiting in the settle window, this evaluation
	// recheck holds, by rule, the rule as it was before a change (of its
	// limits, its scope, its switch or its deletion) and who made it, for
	// the next evaluation only: an open issue of the rule that the change
	// leaves without a reason resolves there.
	recheck map[int64]*recheckMark
	subs    map[chan struct{}]struct{}

	// Node holds: the repo (nil when it cannot store them), active holds by
	// node and the spans of holds that ended in the last hour.
	holdRepo     HoldRepo
	holdNotifier HoldNotifier
	holds        map[string]*Hold
	endedHolds   []Hold

	// overrideRepo stores per-node limits; nil when the store cannot.
	overrideRepo OverrideRepo
}

// recheckMark is one pending re-check of a rule's open issues.
type recheckMark struct {
	old *compiled
	who string
}

// tracker holds the continuous-hold clocks of one fingerprint. They live in
// memory only: after a restart a condition has to hold again for its full
// duration, which delays but never duplicates. dueSince is when the raise
// became due and the settle window started.
type tracker struct {
	raiseSince, clearSince, worseSince time.Time
	dueSince                           time.Time
	node                               string
	avail                              bool
	// held is the note added to the raised event when the raise waited out
	// a boot grace.
	held string
}

// DefaultBootGrace is how long delivery-failure raises wait after a node
// comes back, as in the n8n outage gate.
const DefaultBootGrace = 300 * time.Second

// UptimeKey is the item whose drop marks a reboot.
const UptimeKey = "uptime"

func New(repo Repo, st *state.State, now func() time.Time, staleAfter time.Duration, log *slog.Logger) *Engine {
	if log == nil {
		log = slog.Default()
	}
	return &Engine{
		repo: repo, st: st, now: now, staleAfter: staleAfter, log: log,
		rules:     map[int64]*compiled{},
		active:    map[string]*Issue{},
		track:     map[string]*tracker{},
		folds:     map[string]*Fold{},
		subs:      map[chan struct{}]struct{}{},
		holds:     map[string]*Hold{},
		settle:    DefaultSettle,
		bootGrace: DefaultBootGrace,
		nodeState: map[string]string{},
		uptime:    map[string]float64{},
		bootAt:    map[string]time.Time{},
	}
}

// SetBootGrace sets the boot grace; 0 switches it off. Call it before Run.
func (e *Engine) SetBootGrace(d time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.bootGrace = d
}

// SetOverrideRepo switches on per-node limits, kept in r. Call it before Load
// and Run.
func (e *Engine) SetOverrideRepo(r OverrideRepo) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.overrideRepo = r
}

// SetDeps switches on root-cause folding over the map's failure-passing
// links, with the given settle window. Call it before Load and Run.
func (e *Engine) SetDeps(d Deps, settle time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.deps, e.settle = d, settle
}

// Load seeds the default rules once, then reads rules and the open issues
// so a restart does not duplicate them.
func (e *Engine) Load() error {
	if err := e.repo.SeedRules(DefaultRules()); err != nil {
		return fmt.Errorf("seed rules: %w", err)
	}
	if rs, ok := e.repo.(ruleSetSeeder); ok {
		if err := rs.SeedRuleSet(DockerRulesKey, DockerRules()); err != nil {
			return fmt.Errorf("seed docker rules: %w", err)
		}
		if err := rs.SeedRuleSet(IntegrationRulesKey, IntegrationRules()); err != nil {
			return fmt.Errorf("seed integration rules: %w", err)
		}
		if err := rs.SeedRuleSet(WebhookRulesKey, WebhookRules()); err != nil {
			return fmt.Errorf("seed webhook rules: %w", err)
		}
		if err := rs.SeedRuleSet(UnifiRulesKey, UnifiRules()); err != nil {
			return fmt.Errorf("seed unifi rules: %w", err)
		}
		if err := rs.SeedRuleSet(DiskRulesKey, DiskRules()); err != nil {
			return fmt.Errorf("seed disk rules: %w", err)
		}
		if err := rs.SeedRuleSet(StorageRulesKey, StorageRules()); err != nil {
			return fmt.Errorf("seed storage rules: %w", err)
		}
		if err := rs.SeedRuleSet(SmartRulesKey, SmartRules()); err != nil {
			return fmt.Errorf("seed smart rules: %w", err)
		}
		if err := rs.SeedRuleSet(KernelRulesKey, KernelRules()); err != nil {
			return fmt.Errorf("seed kernel rules: %w", err)
		}
	}
	rules, err := e.repo.ListRules()
	if err != nil {
		return err
	}
	probs, err := e.repo.ActiveIssues()
	if err != nil {
		return err
	}
	folds, err := e.repo.ActiveFolds()
	if err != nil {
		return err
	}
	var holds []Hold
	hr, hasHolds := e.repo.(HoldRepo)
	if hasHolds {
		if holds, err = hr.Holds(); err != nil {
			return fmt.Errorf("load holds: %w", err)
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if hasHolds {
		e.holdRepo = hr
		for i := range holds {
			h := holds[i]
			e.holds[h.Node] = &h
		}
	}
	for _, r := range rules {
		c, err := compile(r)
		if err != nil {
			e.log.Error("rule skipped: invalid", "rule", r.ID, "err", err)
			continue
		}
		e.rules[r.ID] = c
	}
	for i := range probs {
		p := probs[i]
		e.loadWebhookState(&p)
		e.active[p.Fingerprint] = &p
	}
	for i := range folds {
		f := folds[i]
		e.folds[f.Fingerprint] = &f
	}
	return nil
}

// Run evaluates when the state changes (at most once a second) and every 15 s
// until ctx ends.
func (e *Engine) Run(ctx context.Context) {
	ch, cancel := e.st.Subscribe()
	defer cancel()
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-ch:
			select {
			case <-time.After(time.Second):
			case <-ctx.Done():
				return
			}
		}
		e.Evaluate()
	}
}

// Subscribe returns a channel signalled after issues or rules change.
func (e *Engine) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	e.mu.Lock()
	e.subs[ch] = struct{}{}
	e.mu.Unlock()
	return ch, func() {
		e.mu.Lock()
		delete(e.subs, ch)
		e.mu.Unlock()
	}
}

func (e *Engine) notifyLocked() {
	for ch := range e.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Evaluate runs every enabled rule once.
func (e *Engine) Evaluate() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.evaluateLocked()
}

func (e *Engine) evaluateLocked() {
	// The marks of a rule change last for one pass, whatever way it ends.
	defer func() { e.recheck = nil }()
	now := e.now()
	changed := false
	nodes := e.st.Nodes()
	nodeByID := make(map[string]state.Node, len(nodes))
	for _, n := range nodes {
		nodeByID[n.ID] = n
	}
	items := e.st.Items("")
	visited := map[string]bool{}
	e.pending = e.pending[:0]
	e.observeBootsLocked(now, nodes, items)

	ids := make([]int64, 0, len(e.rules))
	for id := range e.rules {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	for _, id := range ids {
		r := e.rules[id]
		if !r.Enabled {
			continue
		}
		switch r.Type {
		case TypeThreshold:
			for _, it := range items {
				// Per-host stale time from the agent's interval, unless the
				// rule sets its own.
				limit := e.st.StaleAfterFor(it.Node)
				if r.staleAfter > 0 {
					limit = r.staleAfter
				}
				n, ok := nodeByID[it.Node]
				if !ok || !r.matchesNode(n.ID, n.Kind, n.Tags) || !glob(r.Selector.Key, it.Key) {
					continue
				}
				fp := fingerprint(r.ID, it.Node, it.Key)
				visited[fp] = true
				// The limits of this node and item: its override, or the rule's.
				lim := r.forItem(it.Node, it.Key)
				// A stale item satisfies neither condition.
				fresh := !it.Seen.IsZero() && now.Sub(it.Seen) <= limit && it.Num != nil
				s := signal{}
				var v float64
				if fresh {
					v = *it.Num
					s.fresh = true
					s.raise, s.clear = lim.raise.Holds(v), lim.clear.Holds(v)
					s.worse = lim.worse != nil && lim.worse.Holds(v)
				}
				s.title = func() string {
					if t, ok := storageTitle(n, it); ok {
						return diskTitle(e.st, n, it, t)
					}
					if t, ok := webhookTitle(n, it); ok {
						return t
					}
					if t, ok := containerTitle(e.st, n, it); ok {
						return t
					}
					return diskTitle(e.st, n, it, thresholdTitle(n, it, v))
				}
				s.value = formatValue(it, v)
				if fresh {
					s.message = webhookMessage(it)
				}
				if !n.GoneSince.IsZero() {
					// A container that left its host's list is gone, not
					// down: its issues clear and nothing new opens.
					s = signal{clear: true, title: s.title, value: "gone"}
				}
				s.class, s.nodes = it.Class, it.Nodes
				if changedBy := e.step(now, lim, fp, n, it.Key, s); changedBy {
					changed = true
				}
			}
		case TypeAvailability:
			for _, n := range nodes {
				if !r.matchesNode(n.ID, n.Kind, n.Tags) {
					continue
				}
				fp := fingerprint(r.ID, n.ID, "")
				visited[fp] = true
				ns := e.st.NodeState(n)
				s := signal{
					raise: ns == "down" || ns == "stale",
					clear: ns == "up" || ns == "off" || !n.GoneSince.IsZero(),
					title: func() string {
						if n.Kind == "stack" && n.Parent != "" {
							return n.Parent + " / " + n.Name + " down"
						}
						return n.Name + " unreachable"
					},
					value: ns,
				}
				if e.step(now, r.forItem(n.ID, ""), fp, n, "", s) {
					changed = true
				}
			}
		}
	}

	if e.resolvePending(now) {
		changed = true
	}
	for fp, f := range e.folds {
		if !visited[fp] {
			e.endFoldLocked(f, now)
		}
	}
	for fp, p := range e.active {
		if visited[fp] {
			continue
		}
		delete(e.track, fp)
		r, ok := e.rules[p.RuleID]
		who := "core"
		mark := e.recheck[p.RuleID]
		if mark != nil && mark.who != "" {
			who = mark.who
		}
		switch {
		case !ok:
			e.closeLocked(p, now, who, "rule deleted")
			changed = true
		case !r.Enabled:
			e.closeLocked(p, now, who, "rule disabled")
			changed = true
		case mark != nil && e.scopeExcludes(r, p, nodeByID):
			// A change of the rule's selector left the item out.
			e.closeLocked(p, now, who, "rule no longer applies to "+e.nodeLabel(p.Node, nodeByID))
			changed = true
		}
	}
	for fp := range e.track {
		if !visited[fp] {
			delete(e.track, fp)
		}
	}

	for _, p := range e.active {
		if p.State == StateSnoozed && !p.SnoozedUntil.After(now) {
			p.State = StateOpen
			p.SnoozedUntil = time.Time{}
			e.updateLocked(p)
			e.eventLocked(p, Event{At: now, Kind: EvDecision, Who: "core", Text: "Snooze ended"})
			changed = true
		}
		if p.State == StateOpen && now.Sub(p.Reminded) >= ReminderEvery {
			p.Reminded = now
			e.updateLocked(p)
			e.eventLocked(p, Event{At: now, Kind: EvReminder, Who: "core",
				Text: "Still open, age " + formatAge(now.Sub(p.Opened))})
			changed = true
		}
	}
	if e.flushReportedLocked(now) {
		changed = true
	}
	if e.endHoldsLocked(now) {
		changed = true
	}
	if changed {
		e.notifyLocked()
	}
}

type signal struct {
	raise, clear, worse bool
	fresh               bool // the value is a current number
	title               func() string
	value               string
	class               string   // item class, for the boot grace
	nodes               []string // nodes a mixed alert names
	message             string   // a webhook item's message, else empty
}

// step advances one fingerprint and reports whether an issue changed.
func (e *Engine) step(now time.Time, r *compiled, fp string, n state.Node, key string, s signal) bool {
	t := e.track[fp]
	if t == nil {
		t = &tracker{}
		e.track[fp] = t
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
	t.node, t.avail = n.ID, r.Type == TypeAvailability
	p := e.active[fp]
	if p == nil {
		if f := e.folds[fp]; f != nil {
			return e.stepFolded(now, r, fp, n, key, s, f, t)
		}
		t.clearSince, t.worseSince = time.Time{}, time.Time{}
		if !hold(&t.raiseSince, s.raise, r.raiseFor) {
			t.dueSince, t.held = time.Time{}, ""
			return false
		}
		// The raise is due. The settle window counts from here, also while
		// a boot grace holds it.
		if t.dueSince.IsZero() {
			t.dueSince = now
		}
		if until, who := e.graceLocked(now, r, n, s); !until.IsZero() {
			if t.held == "" {
				t.held = "Held by the boot grace of " + who
			}
			return false
		}
		if len(s.nodes) > 0 || (e.deps != nil && len(e.deps.FailureAncestors(n.ID)) > 0) {
			// resolvePending folds it, waits or opens it once every rule has
			// been evaluated.
			e.pending = append(e.pending, pending{r: r, fp: fp, n: n, key: key, s: s})
			return false
		}
		note := t.held
		t.raiseSince, t.dueSince, t.held = time.Time{}, time.Time{}, ""
		return e.openLocked(now, r, fp, n, key, s, note) != nil
	}

	if mark := e.recheck[r.ID]; mark != nil && s.fresh && !s.raise &&
		(p.State == StateOpen || p.State == StateSnoozed) && raiseChanged(mark.old, n.ID, key, r) {
		// The raise condition of this item changed and no longer holds.
		who := mark.who
		if who == "" {
			who = "core"
		}
		e.closeLocked(p, now, who, fmt.Sprintf("rule changed: %s no longer holds (now %s)", r.Raise, s.value))
		*t = tracker{}
		return true
	}

	changed := false
	if p.State == StateOpen || p.State == StateSnoozed {
		if p.Severity == SevWarning && r.worse != nil && hold(&t.worseSince, s.worse, r.worseFor) {
			p.Severity = SevCritical
			p.Title = s.title()
			e.updateLocked(p)
			e.eventLocked(p, Event{At: now, Kind: EvWorse, Who: "core",
				Text: fmt.Sprintf("Worse: %s held for %s (now %s), severity critical", r.Worse, shortDur(r.worseFor), s.value)})
			changed = true
		} else if r.worse == nil || p.Severity != SevWarning {
			t.worseSince = time.Time{}
		}
	}
	if hold(&t.clearSince, s.clear, r.clearFor) {
		p.State = StateResolved
		p.Resolved = now
		p.SnoozedUntil = time.Time{}
		e.updateLocked(p)
		e.eventLocked(p, Event{At: now, Kind: EvRecovered, Who: "core",
			Text: "Recovered: " + r.describeClear(s.value) + messageSuffix(s.message)})
		delete(e.active, fp)
		*t = tracker{}
		return true
	}
	// While the clear condition does not hold the raise clock stays unused.
	t.raiseSince = time.Time{}
	if s.fresh {
		p.clearing = s.clear
	}
	if !s.clear && e.reportLocked(p, now, s.message) {
		changed = true
	}
	return changed
}

// openLocked opens an issue for fp. note, when set, is added to the raised
// event.
func (e *Engine) openLocked(now time.Time, r *compiled, fp string, n state.Node, key string, s signal, note string) *Issue {
	np := Issue{
		Title: s.title(), Severity: r.Severity, Root: nodeName(n), Children: []string{},
		Opened: now, Triage: "idle", State: StateOpen, Fingerprint: fp, RuleID: r.ID,
		Node: n.ID, ItemKey: key, Reminded: now, Informational: r.Informational,
	}
	text := "Raised: " + r.describeRaise(s.value)
	if note != "" {
		text += ". " + note
	}
	text += messageSuffix(s.message)
	saved, err := e.repo.InsertIssue(np, Event{At: now, Kind: EvRaised, Who: "core", Text: text})
	if err != nil {
		e.log.Error("save issue", "fingerprint", fp, "err", err)
		return nil
	}
	saved.lastMessage, saved.lastReportedAt = s.message, now
	e.active[fp] = &saved
	if h, ok := e.holds[n.ID]; ok && now.Before(h.Until) {
		e.eventLocked(&saved, Event{At: now, Kind: EvHold, Who: "core",
			Text: "Opened while " + nodeName(n) + " is held until " + holdTime(h.Until)})
	}
	return &saved
}

// markRecheckLocked keeps the rule as it was before a change of its limits
// for the next evaluation. The first mark before a pass wins.
func (e *Engine) markRecheckLocked(old *compiled, who string) {
	if e.recheck == nil {
		e.recheck = map[int64]*recheckMark{}
	}
	if _, ok := e.recheck[old.ID]; !ok {
		e.recheck[old.ID] = &recheckMark{old: old, who: who}
	}
}

// scopeExcludes reports whether the rule's selector no longer takes the
// node and item key of p. A node that is not known now is not an exclusion:
// the normal path handles missing data.
func (e *Engine) scopeExcludes(r *compiled, p *Issue, nodes map[string]state.Node) bool {
	n, ok := nodes[p.Node]
	if !ok {
		return false
	}
	if !r.matchesNode(n.ID, n.Kind, n.Tags) {
		return true
	}
	return r.Type == TypeThreshold && !glob(r.Selector.Key, p.ItemKey)
}

func (e *Engine) nodeLabel(id string, nodes map[string]state.Node) string {
	if n, ok := nodes[id]; ok {
		return nodeName(n)
	}
	return id
}

func nodeName(n state.Node) string {
	if n.Name == "" {
		return n.ID
	}
	return n.Name
}

func (r *compiled) describeRaise(value string) string {
	if r.Type == TypeAvailability {
		return fmt.Sprintf("node %s for %s", value, shortDur(r.raiseFor))
	}
	return fmt.Sprintf("%s held for %s (now %s)", r.Raise, shortDur(r.raiseFor), value)
}

func (r *compiled) describeClear(value string) string {
	if r.Type == TypeAvailability {
		return fmt.Sprintf("node up for %s", shortDur(r.clearFor))
	}
	return fmt.Sprintf("%s held for %s (now %s)", r.Clear, shortDur(r.clearFor), value)
}

func (e *Engine) updateLocked(p *Issue) {
	if err := e.repo.UpdateIssue(*p); err != nil {
		e.log.Error("update issue", "id", p.ID, "err", err)
	}
}

func (e *Engine) eventLocked(p *Issue, ev Event) {
	if err := e.repo.AddEvent(p.ID, ev); err != nil {
		e.log.Error("add event", "id", p.ID, "err", err)
	}
}

// closeLocked resolves an issue because a saved rule change ended its reason
// to exist. It is reported as a recovery, so channels route it
// exactly as a normal recovery.
func (e *Engine) closeLocked(p *Issue, now time.Time, who, why string) {
	p.State = StateResolved
	p.Resolved = now
	p.SnoozedUntil = time.Time{}
	e.updateLocked(p)
	e.eventLocked(p, Event{At: now, Kind: EvRecovered, Who: who, Text: "Recovered: " + why})
	delete(e.active, p.Fingerprint)
	delete(e.track, p.Fingerprint)
}

func fingerprint(rule int64, node, key string) string {
	return strconv.FormatInt(rule, 10) + "|" + node + "|" + key
}

func thresholdTitle(n state.Node, it state.Item, v float64) string {
	name := it.Name
	if name == "" {
		name = it.Key
	}
	host := n.Name
	if host == "" {
		host = n.ID
	}
	if !strings.HasPrefix(strings.ToLower(name), strings.ToLower(host)) {
		name = host + " " + name
	}
	if it.Kind == state.KindBool {
		return name
	}
	val := formatValue(it, v)
	return name + " at " + val
}

func formatValue(it state.Item, v float64) string {
	if it.Kind == state.KindBool {
		if v != 0 {
			return "true"
		}
		return "false"
	}
	s := strconv.FormatFloat(math.Round(v*10)/10, 'f', -1, 64)
	if it.Unit != "" {
		s += " " + it.Unit
	}
	return s
}

func formatAge(d time.Duration) string {
	switch {
	case d >= 48*time.Hour:
		return fmt.Sprintf("%d days", int(d.Hours()/24))
	case d >= time.Hour:
		return fmt.Sprintf("%d h", int(d.Hours()))
	}
	return fmt.Sprintf("%d min", int(d.Minutes()))
}
