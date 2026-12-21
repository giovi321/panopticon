package channels

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/engine"
)

// Thresholds of track: lasting. DefaultGrace is how long an issue must have
// been active before it gets a note (vault.grace).
const (
	DefaultGrace    = 10 * time.Minute
	RecurCount      = 3
	RecurWindow     = 7 * 24 * time.Hour
	ReopenWindow    = 24 * time.Hour
	attemptTimeout  = 20 * time.Second
	dispatchBatch   = 500
	dueBatch        = 50
	dispatchEvery   = 5 * time.Second
	deliverEvery    = time.Second
	maxErrorLen     = 500
	StatusPending   = "pending"
	StatusSent      = "sent"
	StatusFailed    = "failed"
	ReasonAlways    = "always"
	ReasonLasting   = "lasting"
	ReasonRecurring = "recurring"
	ReasonReopen    = "reopen"
)

// Facts are what the dispatcher needs about an issue. LastEvent is the
// newest event id up to the cursor.
type Facts struct {
	ID          int64
	Node        string
	Fingerprint string
	RuleID      int64
	Severity    string
	State       string
	Opened      time.Time
	Resolved    time.Time
	LastEvent   int64
}

// NewDelivery is a delivery the dispatcher queues.
type NewDelivery struct {
	IssueID int64
	EventID int64
	Channel string
	Kind    string
	// Status is the starting status: empty means StatusPending; StatusGated
	// waits for the gate until GateUntil; StatusHeld is held at once.
	Status    string
	GateUntil time.Time
}

// Track records that an issue gets a vault issue note.
type Track struct {
	IssueID     int64
	Fingerprint string
	At          time.Time
	Reason      string
	ReopenOf    int64
}

// Pending is a queued delivery that is due. GateDecisionID is the gate
// decision that let it out, 0 when the gate took none.
type Pending struct {
	ID             int64
	IssueID        int64
	EventID        int64
	Channel        string
	Kind           string
	Attempts       int
	GateDecisionID int64
	// GateSource is the source of that decision, empty without one. RuleID
	// and Node are the issue's: the pair the burst cap counts.
	GateSource string
	RuleID     int64
	Node       string
}

// Attempt is one try of a delivery.
type Attempt struct {
	At    time.Time `json:"at"`
	OK    bool      `json:"ok"`
	Error string    `json:"error,omitempty"`
}

// Record is a delivery as GET /api/issues/{ref}/deliveries shows it.
type Record struct {
	ID        int64     `json:"id"`
	EventID   int64     `json:"eventId"`
	Channel   string    `json:"channel"`
	Kind      string    `json:"kind"`
	Status    string    `json:"status"`
	Attempts  []Attempt `json:"attempts"`
	Created   time.Time `json:"created"`
	NextAt    time.Time `json:"nextAt,omitzero"`
	Done      time.Time `json:"done,omitzero"`
	LastError string    `json:"lastError,omitempty"`
	// GateUntil is when a gated delivery goes out without a decision.
	GateUntil time.Time `json:"gateUntil,omitzero"`
	// GateDecisionID is the gate decision that settled the delivery; the
	// reason and source are filled in by the API from that decision.
	GateDecisionID int64  `json:"gateDecisionId,omitempty"`
	GateReason     string `json:"gateReason,omitempty"`
	GateSource     string `json:"gateSource,omitempty"`
}

// ChannelDelivery is one message of a channel as GET
// /api/channels/{id}/deliveries shows it: an issue's delivery, or a notice
// (maintenance or digest) that belongs to no issue.
type ChannelDelivery struct {
	ID        int64     `json:"id"`
	Source    string    `json:"source"` // issue or notice
	IssueID   int64     `json:"issueId,omitempty"`
	Title     string    `json:"title"`
	Kind      string    `json:"kind"`
	Status    string    `json:"status"`
	Attempts  int       `json:"attempts"`
	Created   time.Time `json:"created"`
	NextAt    time.Time `json:"nextAt,omitzero"`
	Done      time.Time `json:"done,omitzero"`
	LastError string    `json:"lastError,omitempty"`
}

// OutboxCounts counts a channel's messages per status. Gated deliveries wait
// for the notification gate; held ones were held by it; superseded ones were
// released with a newer delivery of their issue that carried the page. Capped
// ones were over the burst cap and wait for the window's follow-up; covered
// ones were listed in another page or a summary. Flooded ones were over the
// flood ceiling and wait for the hour's summary.
type OutboxCounts struct {
	Pending    int `json:"pending"`
	Sent       int `json:"sent"`
	Failed     int `json:"failed"`
	Gated      int `json:"gated"`
	Held       int `json:"held"`
	Superseded int `json:"superseded"`
	Capped     int `json:"capped"`
	Covered    int `json:"covered"`
	Flooded    int `json:"flooded"`
}

// ChannelOutbox is a channel's outbox state and its newest messages.
type ChannelOutbox struct {
	Channel string       `json:"channel"`
	Counts  OutboxCounts `json:"counts"`
	// OldestPending is when the oldest pending message was queued.
	OldestPending time.Time         `json:"oldestPending,omitzero"`
	Deliveries    []ChannelDelivery `json:"deliveries"`
}

// Store is what the outbox needs from the database.
type Store interface {
	ListRules() ([]engine.Rule, error)
	Issue(id int64) (engine.Issue, bool, error)
	// OutboxCursor is the last event id turned into deliveries. On first use
	// it starts at the newest event, so history is not sent again.
	OutboxCursor() (int64, error)
	EventsAfter(after int64, limit int) ([]Event, error)
	Event(id int64) (Event, bool, error)
	EventsOf(issueID, upTo int64) ([]Event, error)
	// Facts of the given issues and of every unresolved one that is not
	// tracked, with LastEvent up to upTo.
	TrackCandidates(ids []int64, upTo int64) ([]Facts, error)
	TrackedAmong(ids []int64) (map[int64]bool, error)
	// RuleIssues lists a rule's open and snoozed issues.
	RuleIssues(ruleID int64) ([]engine.Issue, error)
	// ClearMuteNotice marks the end of a rule's mute as told, unless the
	// rule was muted again since.
	ClearMuteNotice(ruleID int64, now time.Time) error
	CountOpened(fingerprint string, from, to time.Time) (int, error)
	// ReopenSource is the newest tracked issue of the fingerprint, other
	// than exclude, resolved at or after since.
	ReopenSource(fingerprint string, since time.Time, exclude int64) (int64, bool, error)
	// ReopenOf is the issue a tracked reopen appends to, or 0.
	ReopenOf(issueID int64) (int64, error)
	GateState
	// GateDecision is one gate decision by id, for the gate line of a page.
	GateDecision(id int64) (GateDecision, bool, error)
	// ReleaseGatedPast sends every gated delivery whose deadline is at or
	// before now, with a fail-open decision per event, and returns their ids.
	ReleaseGatedPast(now time.Time) ([]int64, error)
	// GateDecisions lists the gate decisions f selects, newest first.
	GateDecisions(f GateFilter) ([]GateDecision, error)
	// IssueGatedUntil is the latest deadline of the issue's deliveries still
	// waiting for the gate; zero when none waits.
	IssueGatedUntil(issueID int64) (time.Time, error)
	// CommitDispatch stores deliveries, tracks, held digest events and gate
	// decisions taken during dispatch, and moves the cursor, in one
	// transaction. A delivery whose event and channel a decision in gs covers
	// carries that decision's id.
	CommitDispatch(cursor int64, ds []NewDelivery, ts []Track, dg []DigestEvent, gs []NewGateDecision, now time.Time) error
	// Due lists pending deliveries of a channel whose time has come, at most
	// one per issue: the oldest, so an issue's deliveries keep their order.
	Due(channel string, now time.Time, limit int) ([]Pending, error)
	RecordAttempt(id int64, at time.Time, sendErr string, status string, next time.Time) error
	Deliveries(issueID int64) ([]Record, error)
	// ChannelOutbox is a channel's counts and its newest limit messages.
	ChannelOutbox(channel string, limit int) (ChannelOutbox, error)

	NoticeStore
	BurstStore
	FloodStore
}

// Outbox owns the channels: it routes events into deliveries and sends them.
type Outbox struct {
	store     Store
	now       func() time.Time
	log       *slog.Logger
	publicURL string
	// NoteLinkTemplate is vault.note_link; set before Run.
	NoteLinkTemplate string
	// Grace is vault.grace: how long an issue must be active before it gets
	// a note; 0 means DefaultGrace. Set it before Run; SetGrace changes it
	// later.
	Grace time.Duration
	// liveGrace, backoff and zone change at run time (SetGrace, SetBackoff,
	// SetZone); the queue, the workers and the connections are not touched.
	liveGrace atomic.Int64
	backoff   atomic.Pointer[Backoff]
	zone      atomic.Pointer[time.Location]
	// cur is the set of channels. Reload replaces it as a whole; the outbox
	// in the database, the workers and the connections the channels share
	// are not touched.
	cur    atomic.Pointer[specSet]
	reload chan struct{}
	// setMu makes each change of cur (Reload, SetPaging) one step, so two
	// changes cannot overwrite each other.
	setMu sync.Mutex

	dmu sync.Mutex // one dispatch at a time
	// floodMu holds a *sync.Mutex per channel, see floodLock.
	floodMu sync.Map

	maint Muter
	holds Muter

	// gate is the notification gate's dispatch settings (SetGate); nil is
	// off. onHold and onGated run after a dispatch commit.
	gate    atomic.Pointer[GateConfig]
	onHold  atomic.Pointer[func(issueID int64, text string)]
	onGated atomic.Pointer[func()]
}

// specSet is the channels at one moment. It is never changed once stored.
type specSet struct {
	specs []Spec
	byID  map[string]*Spec
	wake  map[string]chan struct{}
	// paging are the channels that maintenance windows hold and digests
	// collect for: Telegram and webhook channels, never vault or MQTT.
	paging map[string]bool
}

// newSpecSet checks specs and builds the set. A wake channel of an id that is
// in prev is kept, so a worker waiting on it keeps waiting on the same one.
func newSpecSet(specs []Spec, prev *specSet) (*specSet, error) {
	ss := &specSet{specs: append([]Spec(nil), specs...), byID: map[string]*Spec{}, wake: map[string]chan struct{}{}, paging: map[string]bool{}}
	for i := range ss.specs {
		s := &ss.specs[i]
		if _, dup := ss.byID[s.ID]; dup {
			return nil, fmt.Errorf("channel %q appears twice", s.ID)
		}
		ss.byID[s.ID] = s
		if prev != nil && prev.wake[s.ID] != nil {
			ss.wake[s.ID] = prev.wake[s.ID]
		} else {
			ss.wake[s.ID] = make(chan struct{}, 1)
		}
		if s.Type == "telegram" || s.Type == "webhook" {
			ss.paging[s.ID] = true
		}
	}
	return ss, nil
}

// withPaging returns the set with ids as its paging channels.
func (ss *specSet) withPaging(ids []string) (*specSet, error) {
	m := map[string]bool{}
	for _, id := range ids {
		s, ok := ss.byID[id]
		if !ok {
			return nil, fmt.Errorf("paging_channels: no channel %q", id)
		}
		if s.Type != "telegram" && s.Type != "webhook" {
			return nil, fmt.Errorf("paging_channels: %q is a %s channel; only telegram and webhook channels page", id, s.Type)
		}
		m[id] = true
	}
	next := *ss
	next.paging = m
	return &next, nil
}

// Reload replaces the channels and the paging channels (empty: every
// Telegram and webhook channel). Nothing changes when it fails. The deliveries
// already waiting in the database go to the channel of the same id, as
// configured now; the workers follow the new set within a moment.
func (o *Outbox) Reload(specs []Spec, paging []string) error {
	o.setMu.Lock()
	defer o.setMu.Unlock()
	ss, err := newSpecSet(specs, o.cur.Load())
	if err != nil {
		return err
	}
	if len(paging) > 0 {
		if ss, err = ss.withPaging(paging); err != nil {
			return err
		}
	}
	o.cur.Store(ss)
	select {
	case o.reload <- struct{}{}:
	default:
	}
	return nil
}

func New(store Store, specs []Spec, publicURL string, b Backoff, now func() time.Time, log *slog.Logger) (*Outbox, error) {
	if log == nil {
		log = slog.Default()
	}
	if b.Base <= 0 || b.Max <= 0 || b.MaxAttempts <= 0 {
		return nil, fmt.Errorf("outbox: backoff base, max and max attempts must be positive")
	}
	o := &Outbox{store: store, now: now, log: log, publicURL: publicURL, reload: make(chan struct{}, 1)}
	o.backoff.Store(&b)
	o.zone.Store(time.UTC)
	ss, err := newSpecSet(specs, nil)
	if err != nil {
		return nil, err
	}
	o.cur.Store(ss)
	// Fix the cursor now: events from before the outbox existed are not
	// sent, events from now on are.
	if _, err := store.OutboxCursor(); err != nil {
		return nil, fmt.Errorf("outbox cursor: %w", err)
	}
	return o, nil
}

// SetBackoff replaces the retry backoff and the attempt limit. Deliveries
// that wait keep their place and their due time; the next failure uses the new
// values. The queue, the workers and the channels' connections stay.
func (o *Outbox) SetBackoff(b Backoff) error {
	if b.Base <= 0 || b.Max <= 0 || b.MaxAttempts <= 0 {
		return fmt.Errorf("outbox: backoff base, max and max attempts must be positive")
	}
	o.backoff.Store(&b)
	return nil
}

// SetGrace sets how long an issue must be active before it gets a note; a
// value of 0 or less keeps the one in force.
func (o *Outbox) SetGrace(d time.Duration) {
	if d > 0 {
		o.liveGrace.Store(int64(d))
	}
}

// Known reports whether a channel id is configured, enabled or not.
func (o *Outbox) Known(id string) bool {
	if o == nil {
		return false
	}
	_, ok := o.cur.Load().byID[id]
	return ok
}

// Info is a channel as GET /api/channels shows it: no secrets.
type Info struct {
	ID          string         `json:"id"`
	Type        string         `json:"type"`
	Enabled     bool           `json:"enabled"`
	Events      []string       `json:"events"`
	TrackedOnly bool           `json:"trackedOnly"`
	Settings    map[string]any `json:"settings"`
	// Source is "db": channels are saved in Settings.
	Source string `json:"source"`
	Status string `json:"status,omitempty"`
}

func (o *Outbox) Channels() []Info {
	out := []Info{}
	if o == nil {
		return out
	}
	for _, s := range o.cur.Load().specs {
		in := Info{ID: s.ID, Type: s.Type, Enabled: s.Enabled, Events: s.Events, TrackedOnly: s.trackedOnly(), Settings: s.Settings, Source: s.Source}
		if in.Source == "" {
			in.Source = "db"
		}
		if in.Settings == nil {
			in.Settings = map[string]any{}
		}
		if in.Events == nil {
			in.Events = []string{}
		}
		if st, ok := s.Channel.(Statuser); ok {
			in.Status = st.Status()
		}
		out = append(out, in)
	}
	return out
}

// ErrUnknownChannel is returned for a channel id not in the config.
var ErrUnknownChannel = errors.New("no such channel")

// Test sends a test message through a channel at once, enabled or not.
func (o *Outbox) Test(ctx context.Context, id string) error {
	s, ok := o.cur.Load().byID[id]
	if !ok {
		return ErrUnknownChannel
	}
	ctx, cancel := context.WithTimeout(ctx, attemptTimeout)
	defer cancel()
	return s.Channel.Send(ctx, TestDelivery(id, o.publicURL, o.now()))
}

// Deliveries lists an issue's deliveries with their attempts.
func (o *Outbox) Deliveries(issueID int64) ([]Record, error) { return o.store.Deliveries(issueID) }

// ChannelOutbox is a configured channel's outbox state and its newest limit
// messages, newest first.
func (o *Outbox) ChannelOutbox(id string, limit int) (ChannelOutbox, error) {
	if _, ok := o.cur.Load().byID[id]; !ok {
		return ChannelOutbox{}, ErrUnknownChannel
	}
	return o.store.ChannelOutbox(id, limit)
}

func (o *Outbox) routes(r engine.Rule, ok bool, s *Spec, kind string) bool {
	if ok {
		if ids, set := r.Routes[kind]; set {
			for _, id := range ids {
				if id == s.ID {
					return true
				}
			}
			return false
		}
	}
	return s.wants(kind)
}

// RouteSummaryKinds are the event kinds the Actions section lists.
var RouteSummaryKinds = []string{engine.EvRaised, engine.EvWorse, engine.EvReminder, engine.EvRecovered}

// RouteSummary says which enabled channels receive each of the kinds raised,
// worse, reminder and recovered for the rule: its own routes where it sets
// the kind, the channel defaults otherwise. It asks the same decision
// dispatch makes. Every kind is present; a kind nobody receives has an empty list.
func (o *Outbox) RouteSummary(r engine.Rule) map[string][]string {
	out := map[string][]string{}
	for _, k := range RouteSummaryKinds {
		out[k] = []string{}
	}
	if o == nil {
		return out
	}
	ss := o.cur.Load()
	for _, k := range RouteSummaryKinds {
		for i := range ss.specs {
			s := &ss.specs[i]
			if s.Enabled && o.routes(r, true, s, k) {
				out[k] = append(out[k], s.ID)
			}
		}
	}
	return out
}

// pass is what one dispatch reads: the events after the cursor, the rules,
// the issues that may get a note and the tracks decided for them.
type pass struct {
	cur, upTo int64
	evs       []Event
	ruleList  []engine.Rule
	rules     map[int64]engine.Rule
	facts     map[int64]Facts
	tracked   map[int64]bool
	ts        []Track
}

// plan reads the store and decides which issues get a note. It stores
// nothing: Dispatch commits the result, PlanTracks drops it.
func (o *Outbox) plan(now time.Time) (*pass, error) {
	p := &pass{rules: map[int64]engine.Rule{}, facts: map[int64]Facts{}}
	var err error
	if p.cur, err = o.store.OutboxCursor(); err != nil {
		return nil, err
	}
	if p.evs, err = o.store.EventsAfter(p.cur, dispatchBatch); err != nil {
		return nil, err
	}
	if p.ruleList, err = o.store.ListRules(); err != nil {
		return nil, err
	}
	for _, r := range p.ruleList {
		p.rules[r.ID] = r
	}
	var ids []int64
	seen := map[int64]bool{}
	for _, ev := range p.evs {
		if !seen[ev.IssueID] {
			seen[ev.IssueID] = true
			ids = append(ids, ev.IssueID)
		}
	}
	p.upTo = p.cur
	if len(p.evs) > 0 {
		p.upTo = p.evs[len(p.evs)-1].ID
	}
	cands, err := o.store.TrackCandidates(ids, p.upTo)
	if err != nil {
		return nil, err
	}
	for _, f := range cands {
		p.facts[f.ID] = f
	}
	if p.tracked, err = o.store.TrackedAmong(ids); err != nil {
		return nil, err
	}
	// A resolved issue is decided only in the pass that holds its resolve
	// event; later events of it never start a note (decision 108).
	resolves := map[int64]bool{}
	for _, ev := range p.evs {
		if ev.Kind == engine.EvRecovered || ev.Kind == engine.EvClosed {
			resolves[ev.IssueID] = true
		}
	}
	// Oldest local id first, so backfilled notes are numbered in that order.
	sort.Slice(cands, func(i, j int) bool { return cands[i].ID < cands[j].ID })
	for _, f := range cands {
		if p.tracked[f.ID] || f.LastEvent == 0 {
			continue
		}
		if f.State == engine.StateResolved && !resolves[f.ID] {
			continue
		}
		rule, ok := p.rules[f.RuleID]
		t, yes, err := o.decideTrack(f, rule, ok, now)
		if err != nil {
			return nil, err
		}
		if yes {
			p.ts = append(p.ts, t)
		}
	}
	return p, nil
}

// PlanTracks returns the tracks the next dispatch would start, without
// storing anything.
func (o *Outbox) PlanTracks(now time.Time) ([]Track, error) {
	o.dmu.Lock()
	defer o.dmu.Unlock()
	p, err := o.plan(now)
	if err != nil {
		return nil, err
	}
	return p.ts, nil
}

// Dispatch turns the events after the cursor into deliveries and starts
// notes for issues that became worth tracking. One pass.
func (o *Outbox) Dispatch() error {
	o.dmu.Lock()
	defer o.dmu.Unlock()
	now := o.now()
	// Gated deliveries past their deadline go out now, decided or not: the
	// gate fails open even when its worker is stopped or the rest of this
	// pass fails. This runs first, so the events of this pass see the
	// released rows as paged.
	released, err := o.store.ReleaseGatedPast(now)
	if err != nil {
		o.log.Error("gate: gated deliveries past their deadline not released; next pass tries again", "err", err)
	}
	if len(released) > 0 {
		defer o.wakeAll()
	}
	p, err := o.plan(now)
	if err != nil {
		return err
	}
	evs, upTo, ruleList, rules, facts, tracked := p.evs, p.upTo, p.ruleList, p.rules, p.facts, p.tracked

	ss := o.cur.Load()
	var ds []NewDelivery
	var dg []DigestEvent
	gp := o.newGatePass(now)
	for _, ev := range evs {
		f, known := facts[ev.IssueID]
		var rule engine.Rule
		hasRule := false
		if known {
			rule, hasRule = rules[f.RuleID]
		}
		for i := range ss.specs {
			s := &ss.specs[i]
			if !s.Enabled {
				continue
			}
			if s.trackedOnly() && !tracked[ev.IssueID] {
				continue
			}
			if known && s.muted(f.State, ev.Kind) {
				continue
			}
			if !o.routes(rule, hasRule, s, ev.Kind) {
				continue
			}
			if ss.paging[s.ID] {
				// A hold's own thread events never page (the end notice tells), the
				// vault's number announcement and a change of limits are not alerts,
				// and the gate's hold note is the record of an event held back.
				if ev.Kind == engine.EvHold || ev.Kind == engine.EvNoted || ev.Kind == engine.EvRuleChanged || ev.Kind == engine.EvReported ||
					ev.Kind == engine.EvGateHold {
					continue
				}
				// Held by a node hold: the notice at the end of the hold tells.
				if known && o.holds != nil && MaintenanceHolds(ev.Kind) && o.holds.Muted(f.Node, ev.At) {
					continue
				}
				// Held by a maintenance window: the window's summary tells.
				if known && o.maint != nil && MaintenanceHolds(ev.Kind) && o.maint.Muted(f.Node, ev.At) {
					continue
				}
				// Held by the rule's mute: the notice at the end of the mute tells.
				if hasRule && MaintenanceHolds(ev.Kind) && rule.MutedAt(ev.At) {
					continue
				}
				// A digest rule's events wait for its daily time.
				if hasRule && rule.Digest != "" {
					if h, m, err := engine.ParseDigest(rule.Digest); err == nil {
						dg = append(dg, DigestEvent{RuleID: rule.ID, Channel: s.ID, EventID: ev.ID,
							Due: engine.NextDigest(ev.At, h, m, o.Zone())})
						continue
					}
				}
			}
			nd := NewDelivery{IssueID: ev.IssueID, EventID: ev.ID, Channel: s.ID, Kind: ev.Kind}
			if ss.paging[s.ID] {
				// The notification gate goes last: what holds, windows, mutes
				// and digests took never reaches it.
				nd.Status, nd.GateUntil = gp.decide(ev, rule, hasRule, s.ID)
			}
			ds = append(ds, nd)
		}
	}

	ts := p.ts
	for _, t := range ts {
		for i := range ss.specs {
			s := &ss.specs[i]
			if s.Enabled && s.trackedOnly() {
				ds = append(ds, NewDelivery{IssueID: t.IssueID, EventID: facts[t.IssueID].LastEvent, Channel: s.ID, Kind: KindTracked})
			}
		}
	}
	if len(evs) > 0 || len(ts) > 0 {
		if err := o.store.CommitDispatch(upTo, ds, ts, dg, gp.decisions(), now); err != nil {
			return err
		}
		gp.afterCommit()
	}
	flushed, err := o.flushDigests(now)
	if err != nil {
		return err
	}
	bursts, err := o.flushBursts(now)
	if err != nil {
		return err
	}
	flushed += bursts
	floods, err := o.flushFloods(now)
	if err != nil {
		return err
	}
	flushed += floods
	told, err := o.tellMuteEnds(ruleList, now)
	if err != nil {
		return err
	}
	flushed += told
	if len(ds) > 0 || flushed > 0 {
		o.wakeAll()
	}
	return nil
}

// grace is how long an issue must be active before it gets a note.
func (o *Outbox) grace() time.Duration {
	if g := time.Duration(o.liveGrace.Load()); g > 0 {
		return g
	}
	if o.Grace > 0 {
		return o.Grace
	}
	return DefaultGrace
}

// decideTrack decides whether an issue gets a note, in this order: a rule
// that is never tracked or informational gives none; a reopen of a noted
// issue of the fingerprint appends to its note; track always; the third
// opening of the fingerprint within the recurrence window; otherwise the
// issue must have been active for the grace. Severity does not matter.
func (o *Outbox) decideTrack(f Facts, rule engine.Rule, hasRule bool, now time.Time) (Track, bool, error) {
	t := Track{IssueID: f.ID, Fingerprint: f.Fingerprint, At: now}
	track := engine.TrackLasting
	if hasRule && rule.Track != "" {
		track = rule.Track
	}
	if track == engine.TrackNever || (hasRule && rule.Informational) {
		return t, false, nil
	}
	src, ok, err := o.store.ReopenSource(f.Fingerprint, f.Opened.Add(-ReopenWindow), f.ID)
	if err != nil {
		return t, false, err
	}
	if ok {
		t.Reason, t.ReopenOf = ReasonReopen, src
		return t, true, nil
	}
	if track == engine.TrackAlways {
		t.Reason = ReasonAlways
		return t, true, nil
	}
	n, err := o.store.CountOpened(f.Fingerprint, f.Opened.Add(-RecurWindow), f.Opened)
	if err != nil {
		return t, false, err
	}
	if n >= RecurCount {
		t.Reason = ReasonRecurring
		return t, true, nil
	}
	end := now
	if !f.Resolved.IsZero() {
		end = f.Resolved
	}
	if end.Sub(f.Opened) >= o.grace() {
		t.Reason = ReasonLasting
		return t, true, nil
	}
	return t, false, nil
}

func (o *Outbox) wakeAll() {
	for _, ch := range o.cur.Load().wake {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// DeliverDue sends the due deliveries and notices of one channel and
// reports how many were sent.
func (o *Outbox) DeliverDue(ctx context.Context, channel string) (int, error) {
	s, ok := o.cur.Load().byID[channel]
	if !ok {
		return 0, ErrUnknownChannel
	}
	sent, err := o.deliverNotices(ctx, s)
	if err != nil {
		return sent, err
	}
	for {
		now := o.now()
		due, err := o.store.Due(channel, now, dueBatch)
		if err != nil {
			return sent, err
		}
		progressed := false
		// covered are the rows a page of this batch listed: they are not
		// sent, whatever the batch read before.
		b := &batch{covered: map[int64]bool{}}
		for _, p := range due {
			if ctx.Err() != nil {
				return sent, ctx.Err()
			}
			if b.covered[p.ID] {
				continue
			}
			// Each attempt goes through the channel as configured now: a
			// reload that changed it is used for the rest of the batch, and
			// one that removed or disabled it ends the batch.
			cur, ok := o.cur.Load().byID[channel]
			if !ok {
				return sent, ErrUnknownChannel
			}
			if !cur.Enabled {
				return sent, nil
			}
			ok, moved := o.attempt(ctx, cur, p, b)
			if ok {
				sent++
			}
			progressed = progressed || ok || moved
		}
		if b.tripped {
			// The flood guard's trip notice goes out at once, after the
			// pages it follows, through the channel as configured now.
			cur, ok := o.cur.Load().byID[channel]
			if !ok {
				return sent, ErrUnknownChannel
			}
			if !cur.Enabled {
				return sent, nil
			}
			n, err := o.deliverNotices(ctx, cur)
			sent += n
			if err != nil {
				return sent, err
			}
		}
		if !progressed {
			return sent, nil
		}
	}
}

// batch is what one round of DeliverDue learns while it sends: the rows a
// sent page listed (covered) and whether the flood guard queued its trip
// notice.
type batch struct {
	covered map[int64]bool
	tripped bool
}

// attempt sends one delivery and records the attempt. It reports success,
// and moved when the burst cap or the flood guard took the row instead of
// sending it. The rows a sent page listed are added to the batch's covered.
func (o *Outbox) attempt(ctx context.Context, s *Spec, p Pending, b *batch) (sent, moved bool) {
	if o.floodOn(s.ID) {
		// The flood count, the send and its record are one step for the
		// channel: a burst follow-up of the dispatch pass waits for it.
		mu := o.floodLock(s.ID)
		mu.Lock()
		defer mu.Unlock()
	}
	now := o.now()
	n := p.Attempts + 1
	// The burst cap goes first: a row it takes is not built or sent and
	// costs no flood budget.
	hold, note := o.burstCheck(s, p, now)
	if hold {
		return false, true
	}
	// Then the flood guard: a page it holds covers no siblings.
	if hold, tripped := o.floodCheck(s, p, now); hold {
		b.tripped = b.tripped || tripped
		return false, true
	}
	d, err := o.build(p, now)
	if err == nil {
		d.Attempt = n
		d.Burst = note
		actx, cancel := context.WithTimeout(ctx, attemptTimeout)
		err = s.Channel.Send(actx, d)
		cancel()
	}
	if err == nil {
		if rerr := o.store.RecordAttempt(p.ID, now, "", StatusSent, time.Time{}); rerr != nil {
			o.log.Error("record delivery", "id", p.ID, "err", rerr)
		}
		if note != nil {
			o.cover(p, note, now)
			for _, l := range note.Lines {
				b.covered[l.DeliveryID] = true
			}
		}
		return true, false
	}
	msg := err.Error()
	if len(msg) > maxErrorLen {
		msg = msg[:maxErrorLen]
	}
	bo := *o.backoff.Load()
	status, next := StatusPending, now.Add(bo.Delay(n))
	if IsPermanent(err) || n >= bo.MaxAttempts {
		status, next = StatusFailed, time.Time{}
	}
	o.log.Warn("delivery failed", "channel", s.ID, "delivery", p.ID, "issue", p.IssueID, "kind", p.Kind,
		"attempt", n, "status", status, "err", msg)
	if rerr := o.store.RecordAttempt(p.ID, now, msg, status, next); rerr != nil {
		o.log.Error("record delivery", "id", p.ID, "err", rerr)
	}
	return false, false
}

func (o *Outbox) build(p Pending, now time.Time) (Delivery, error) {
	prob, ok, err := o.store.Issue(p.IssueID)
	if err != nil {
		return Delivery{}, err
	}
	if !ok {
		return Delivery{}, Permanent(fmt.Errorf("issue %d is gone", p.IssueID))
	}
	ev, ok, err := o.store.Event(p.EventID)
	if err != nil {
		return Delivery{}, err
	}
	if !ok {
		return Delivery{}, Permanent(fmt.Errorf("event %d is gone", p.EventID))
	}
	d := Delivery{ID: p.ID, Channel: p.Channel, Kind: p.Kind, Issue: prob, Event: ev,
		Link: IssueLink(o.publicURL, prob.Ref), Now: now}
	if o.NoteLinkTemplate != "" {
		d.NoteLink = config.NoteLink(o.NoteLinkTemplate, prob.Note)
	}
	if rules, err := o.store.ListRules(); err == nil {
		for _, r := range rules {
			if r.ID == prob.RuleID {
				d.Rule = r.Name
			}
		}
	}
	if p.GateDecisionID != 0 {
		d.Gate = o.gateNote(p.GateDecisionID)
	}
	if p.Kind == KindTracked {
		if d.Thread, err = o.store.EventsOf(p.IssueID, p.EventID); err != nil {
			return Delivery{}, err
		}
		if t, ok := o.reopenOf(p.IssueID); ok {
			d.ReopenOf = t
		}
	}
	return d, nil
}

// gateNote reads the gate decision a delivery names, and the hold it
// replaced. A read that fails leaves the line out: the page still goes.
func (o *Outbox) gateNote(id int64) *GateNote {
	g, ok, err := o.store.GateDecision(id)
	if err != nil || !ok {
		if err != nil {
			o.log.Warn("gate: decision not read; the page goes without its gate line", "decision", id, "err", err)
		}
		return nil
	}
	n := &GateNote{DecisionID: g.ID, Decision: g.Decision, Source: g.Source, Reason: g.Reason}
	if g.Supersedes != 0 {
		h, ok, err := o.store.GateDecision(g.Supersedes)
		if err != nil {
			o.log.Warn("gate: held decision not read", "decision", g.Supersedes, "err", err)
		}
		if ok {
			n.HeldAt, n.HeldReason = h.Created.In(o.Zone()), h.Reason
		}
	}
	return n
}

func (o *Outbox) reopenOf(issueID int64) (int64, bool) {
	id, err := o.store.ReopenOf(issueID)
	return id, err == nil && id != 0
}

// Run dispatches on every engine change and every 5 s, and runs one worker
// per enabled channel, until ctx ends. A slow or failing channel holds up
// only its own worker; the engine never waits for any of it. After Reload the
// workers follow the new set: one starts for a channel that is new or
// enabled, one stops for a channel that is gone or disabled, and a channel
// that stays keeps its worker, which sends through the channel as configured
// now.
func (o *Outbox) Run(ctx context.Context, changed <-chan struct{}) {
	var wg sync.WaitGroup
	// A channel has at most one worker at a time: a worker stopped by a
	// reload may still be finishing an attempt, and a new worker for the
	// same id waits for it to end before it starts.
	type worker struct{ stop, done chan struct{} }
	workers := map[string]*worker{}
	ending := map[string]chan struct{}{} // done channel of the last stopped worker, by id
	reconcile := func() {
		ss := o.cur.Load()
		for id, w := range workers {
			if s := ss.byID[id]; s == nil || !s.Enabled {
				close(w.stop)
				ending[id] = w.done
				delete(workers, id)
			}
		}
		for i := range ss.specs {
			s := &ss.specs[i]
			if !s.Enabled || workers[s.ID] != nil {
				continue
			}
			w := &worker{stop: make(chan struct{}), done: make(chan struct{})}
			workers[s.ID] = w
			stop, prev := w.stop, ending[s.ID]
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer close(w.done)
				if prev != nil {
					select {
					case <-prev:
					case <-stop:
						// Stopped while waiting: done closes only after the
						// predecessor's, so the next worker still waits for
						// the attempt that is running.
						<-prev
						return
					case <-ctx.Done():
						return
					}
				}
				t := time.NewTicker(deliverEvery)
				defer t.Stop()
				for {
					if _, err := o.DeliverDue(ctx, s.ID); err != nil && ctx.Err() == nil && !errors.Is(err, ErrUnknownChannel) {
						o.log.Error("deliver", "channel", s.ID, "err", err)
					}
					// The wake channel is read from the current set, so a
					// channel kept across a reload keeps being woken.
					wake := o.cur.Load().wake[s.ID]
					select {
					case <-ctx.Done():
						return
					case <-stop:
						return
					case <-t.C:
					case <-wake:
					}
				}
			}()
		}
	}
	reconcile()
	t := time.NewTicker(dispatchEvery)
	defer t.Stop()
	for {
		if err := o.Dispatch(); err != nil {
			o.log.Error("dispatch", "err", err)
		}
		select {
		case <-ctx.Done():
			wg.Wait()
			return
		case <-t.C:
		case <-changed:
		case <-o.reload:
			reconcile()
		}
	}
}
