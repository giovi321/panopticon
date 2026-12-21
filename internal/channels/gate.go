package channels

import (
	"slices"
	"time"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/engine"
)

// GateConfig is the part of the gate settings dispatch applies: which paging
// events wait for the gate, and how long.
type GateConfig struct {
	Enabled bool
	// PausedUntil pages every event in scope without the AI while it is in
	// the future.
	PausedUntil time.Time
	// Kinds are the judged event kinds.
	Kinds []string
	// Timeout is how long a gated delivery waits before it is sent anyway;
	// AvailTimeout the same for events of availability rules.
	Timeout, BatchWindow, AvailTimeout time.Duration
	// BurstMax is how many pages of one rule on one node a paging channel
	// sends within BurstWindow; 0 is off. The burst cap applies whether the
	// gate is on or off.
	BurstMax    int
	BurstWindow time.Duration
	// FloodPerHour is how many pages a paging channel sends in a clock hour
	// before the rest wait for the hour's summary; 0 is off. The flood guard
	// applies whether the gate is on or off.
	FloodPerHour int
}

// GateConfigFrom is the dispatch part of the gate settings. An empty kind
// list means the default kinds; a paused_until that does not parse means no
// pause.
func GateConfigFrom(g config.Gate) GateConfig {
	c := GateConfig{Enabled: g.Enabled, Kinds: append([]string(nil), g.Kinds...), Timeout: g.Timeout.Duration,
		BatchWindow: g.BatchWindow.Duration, AvailTimeout: g.Availability.Timeout.Duration, BurstWindow: g.Burst.Window.Duration}
	if g.Burst.MaxPages != nil {
		c.BurstMax = *g.Burst.MaxPages
	}
	if g.Flood.MaxPerHour != nil {
		c.FloodPerHour = *g.Flood.MaxPerHour
	}
	if len(c.Kinds) == 0 {
		c.Kinds = append([]string(nil), config.GateKinds...)
	}
	if g.PausedUntil != "" {
		if t, err := time.Parse(time.RFC3339, g.PausedUntil); err == nil {
			c.PausedUntil = t
		}
	}
	return c
}

// GateState is the store's record of the gate's decisions on an issue.
type GateState interface {
	// IssueGateState is the issue's first and newest applied decision; ok
	// is false before the gate decided anything on the issue.
	IssueGateState(issueID int64) (first, last GateDecision, ok bool, err error)
}

// FollowGrace is how much longer than the issue's newest gated row a follow
// row waits: the gate worker settles it after that row, before the outbox
// releases it.
const FollowGrace = 15 * time.Second

// Follow kinds take the issue's first decision instead of a judgement.
func followKind(kind string) bool {
	return kind == engine.EvBetter || kind == engine.EvRecovered || kind == engine.EvClosed
}

// issueGate is what dispatch knows about an issue's gate decisions: the
// first and newest decision, whether a notify was ever applied (the owner was
// paged about it) and the latest deadline of its deliveries still gated.
type issueGate struct {
	known       bool
	first, last string
	paged       bool
	gatedUntil  time.Time
}

// add records a decision taken during this dispatch.
func (st *issueGate) add(decision string) {
	if !st.known {
		st.known, st.first = true, decision
	}
	st.last = decision
	if decision == GateNotify {
		st.paged = true
	}
}

// Reasons of the decisions dispatch takes itself.
const (
	reasonRuleAlways   = "rule gate set to always"
	reasonRuleNever    = "rule gate set to never"
	reasonHeldRecovery = "recovery of a held issue"
	reasonPagedFollow  = "follows the page of the issue"
	reasonReminder     = "reminder of a paged issue"
	// reasonStateUnreadable is the fail-open reason when the issue's gate
	// state could not be read.
	reasonStateUnreadable = "gate state unreadable"
)

// gateScope decides how a paging delivery of ev starts: pending (with a
// decision when the gate took one), held with a hold decision, or gated until
// a deadline for the gate worker. Order: gate off or a kind out of scope;
// kinds that follow wait behind a gated row of the issue or take its earlier
// decisions; then pause, the rule's gate mode, a reminder of a paged issue,
// the AI.
func gateScope(cfg GateConfig, now time.Time, ev Event, rule engine.Rule, hasRule bool, st issueGate) (status string, until time.Time, d *NewGateDecision) {
	if !cfg.Enabled {
		return StatusPending, time.Time{}, nil
	}
	judged := slices.Contains(cfg.Kinds, ev.Kind)
	follow := followKind(ev.Kind)
	if !judged && !follow {
		return StatusPending, time.Time{}, nil
	}
	decide := func(decision, source, reason string) *NewGateDecision {
		g := &NewGateDecision{EventID: ev.ID, IssueID: ev.IssueID, Decision: decision, Source: source, Reason: reason}
		if hasRule {
			g.RuleID = rule.ID
		}
		return g
	}
	// Follow kinds follow during a pause too: the recovery of a held issue
	// stays silent (decision 337); a pause pages judged kinds only.
	if follow {
		switch {
		case st.gatedUntil.After(now):
			// A row of the issue still waits for the gate: wait behind it,
			// a grace longer, so the gate worker settles this row from the
			// decision that row gets.
			return StatusGated, st.gatedUntil.Add(FollowGrace), nil
		case st.known && st.paged:
			return StatusPending, time.Time{}, decide(GateNotify, GateSourceFollow, reasonPagedFollow)
		case st.known:
			return StatusHeld, time.Time{}, decide(GateHold, GateSourceFollow, reasonHeldRecovery)
		}
		// The gate never saw the issue (raised before the gate, or not on
		// a paging channel): as before.
		return StatusPending, time.Time{}, nil
	}
	if cfg.PausedUntil.After(now) {
		return StatusPending, time.Time{}, decide(GateNotify, GateSourcePaused, "gate paused until "+cfg.PausedUntil.UTC().Format(time.RFC3339))
	}
	mode := engine.GateAI
	if hasRule && rule.Gate != "" {
		mode = rule.Gate
	}
	switch mode {
	case engine.GateAlways:
		return StatusPending, time.Time{}, decide(GateNotify, GateSourceRule, reasonRuleAlways)
	case engine.GateNever:
		return StatusHeld, time.Time{}, decide(GateHold, GateSourceRule, reasonRuleNever)
	}
	if ev.Kind == engine.EvReminder && st.known && st.last == GateNotify {
		return StatusPending, time.Time{}, decide(GateNotify, GateSourceFollow, reasonReminder)
	}
	wait := cfg.Timeout
	if hasRule && rule.Type == engine.TypeAvailability && cfg.AvailTimeout > 0 {
		wait = cfg.AvailTimeout
	}
	if wait <= 0 {
		// No deadline means no fail-open: page.
		return StatusPending, time.Time{}, nil
	}
	return StatusGated, now.Add(wait), nil
}

// SetGate replaces the gate settings dispatch applies; the next pass uses
// them. Rows already gated keep their deadline.
func (o *Outbox) SetGate(c GateConfig) {
	c.Kinds = append([]string(nil), c.Kinds...)
	o.gate.Store(&c)
}

// Gate is the gate settings in force.
func (o *Outbox) Gate() GateConfig {
	if c := o.gate.Load(); c != nil {
		return *c
	}
	return GateConfig{}
}

// SetOnHold sets what runs for each event dispatch held (a rule set to never,
// the recovery of a held issue), after the commit: the main writes the
// thread event gate_hold with text "Held: <reason>".
func (o *Outbox) SetOnHold(f func(issueID int64, text string)) { o.onHold.Store(&f) }

// SetOnGated sets what runs after a dispatch committed at least one gated
// delivery: the gate worker's poke.
func (o *Outbox) SetOnGated(f func()) { o.onGated.Store(&f) }

// gatePass keeps an issue's gate state across the events of one dispatch, so
// a raise and its recovery in the same pass see each other.
type gatePass struct {
	o      *Outbox
	cfg    GateConfig
	now    time.Time
	issues map[int64]*issueGate
	events map[int64]*gateEvent
	order  []int64
}

// gateEvent is the outcome for one event, shared by its paging channels.
type gateEvent struct {
	status string
	until  time.Time
	d      *NewGateDecision
}

func (o *Outbox) newGatePass(now time.Time) *gatePass {
	cfg := o.Gate()
	return &gatePass{o: o, cfg: cfg, now: now, issues: map[int64]*issueGate{}, events: map[int64]*gateEvent{}}
}

// state reads an issue's gate state once per pass. A read that fails leaves
// ok false: the caller pages (fail-open).
func (gp *gatePass) state(issueID int64) (*issueGate, bool) {
	if st := gp.issues[issueID]; st != nil {
		return st, true
	}
	st := &issueGate{}
	first, last, ok, err := gp.o.store.IssueGateState(issueID)
	if err != nil {
		gp.o.log.Error("gate: issue state not read; its events page", "issue", issueID, "err", err)
		return nil, false
	}
	if ok {
		st.known, st.first, st.last = true, first.Decision, last.Decision
		st.paged = first.Decision == GateNotify || last.Decision == GateNotify
		if !st.paged {
			ds, err := gp.o.store.GateDecisions(GateFilter{IssueID: issueID, Decision: GateNotify})
			if err != nil {
				gp.o.log.Error("gate: issue decisions not read; its events page", "issue", issueID, "err", err)
				return nil, false
			}
			for _, d := range ds {
				st.paged = st.paged || d.Applied
			}
		}
	}
	if st.gatedUntil, err = gp.o.store.IssueGatedUntil(issueID); err != nil {
		gp.o.log.Error("gate: gated deliveries not read; the issue's events page", "issue", issueID, "err", err)
		return nil, false
	}
	gp.issues[issueID] = st
	return st, true
}

// decide is the outcome of ev on paging channel ch: the status and deadline
// of its delivery. The event's decision, if any, covers ch.
func (gp *gatePass) decide(ev Event, rule engine.Rule, hasRule bool, ch string) (string, time.Time) {
	ge := gp.events[ev.ID]
	if ge == nil {
		ge = &gateEvent{status: StatusPending}
		if gp.cfg.Enabled && (slices.Contains(gp.cfg.Kinds, ev.Kind) || followKind(ev.Kind)) {
			if st, ok := gp.state(ev.IssueID); ok {
				ge.status, ge.until, ge.d = gateScope(gp.cfg, gp.now, ev, rule, hasRule, *st)
				if ge.d != nil {
					st.add(ge.d.Decision)
				}
				if ge.status == StatusGated && ge.until.After(st.gatedUntil) {
					st.gatedUntil = ge.until
				}
			} else {
				// The page goes now and the failure is on record: a fail-open
				// decision, counted and shown on the page.
				ge.d = &NewGateDecision{EventID: ev.ID, IssueID: ev.IssueID, Decision: GateNotify, Source: GateSourceFailOpen,
					Reason: reasonStateUnreadable}
				if hasRule {
					ge.d.RuleID = rule.ID
				}
			}
		}
		gp.events[ev.ID] = ge
		gp.order = append(gp.order, ev.ID)
	}
	if ge.d != nil {
		ge.d.Channels = append(ge.d.Channels, ch)
	}
	return ge.status, ge.until
}

// decisions are the decisions taken in the pass, in event order.
func (gp *gatePass) decisions() []NewGateDecision {
	var out []NewGateDecision
	for _, id := range gp.order {
		if d := gp.events[id].d; d != nil {
			out = append(out, *d)
		}
	}
	return out
}

// afterCommit writes the hold notes and pokes the gate worker.
func (gp *gatePass) afterCommit() {
	gated := false
	for _, id := range gp.order {
		ge := gp.events[id]
		gated = gated || ge.status == StatusGated
		if ge.d != nil && ge.d.Decision == GateHold {
			if f := gp.o.onHold.Load(); f != nil && *f != nil {
				(*f)(ge.d.IssueID, "Held: "+ge.d.Reason)
			}
		}
	}
	if gated {
		if f := gp.o.onGated.Load(); f != nil && *f != nil {
			(*f)()
		}
	}
}
