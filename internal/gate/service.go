package gate

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/topo"
)

// Timing limits of one request.
const (
	// MinRunner is the shortest deadline a runner is given; below it the
	// request is not made.
	MinRunner = 15 * time.Second
	// RunnerMargin is what the API fallback keeps after the runner's deadline.
	RunnerMargin = 20 * time.Second
	// ContextMargin is how long before the delivery's deadline the request's
	// context ends, so the decision can still be stored.
	ContextMargin = 5 * time.Second
	// DefaultPoll is how often the worker looks at the gated rows.
	DefaultPoll = 5 * time.Second
)

// Runner runs a task on the AI targets; *ai.Router is one.
type Runner interface {
	Run(ctx context.Context, task string, req ai.Request) (ai.Answer, string, error)
}

// Service decides the gated deliveries: it batches them, asks the AI through
// the router and moves each row to pending (notify) or held (hold). Every
// error path fails open: the row is notified, and a row the worker never gets
// to is released by the outbox at its deadline.
type Service struct {
	Store  Store
	Router Runner
	// Notes writes the thread event of a hold ("Held: <reason>"); the caller
	// wires it to Engine.AddNote with engine.EvGateHold. Optional.
	Notes func(issueID int64, text string) error
	// Config is read at every step, so a settings change reaches the worker
	// without a restart.
	Config func() Config
	Now    func() time.Time
	Log    *slog.Logger
	// Poll is how often the gated rows are looked at; default DefaultPoll.
	Poll time.Duration
	// Links and Item feed the bundle (parents on the map, item attributes);
	// optional.
	Links func() []topo.Link
	Item  func(node, key string) (state.Item, bool)

	wakeOnce sync.Once
	wakeCh   chan struct{}

	// mu guards inflight and the read, settle and claim of a step, so Step may
	// be called from several goroutines: two callers never ask for one event.
	mu       sync.Mutex
	inflight map[int64]bool // event ids with a request in flight
	// busy counts the batches in flight per class and busyEnd is the latest
	// moment one of them may run to; sending counts the requests in flight
	// against the daily budget.
	busy    [2]int
	busyEnd [2]time.Time
	sending int
	wg      sync.WaitGroup
	// withTimeout bounds a request's context; tests replace it.
	withTimeout func(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc)
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

func (s *Service) cfg() Config {
	if s.Config == nil {
		return Config{}
	}
	return s.Config()
}

func (s *Service) wake() chan struct{} {
	s.wakeOnce.Do(func() { s.wakeCh = make(chan struct{}, 1) })
	return s.wakeCh
}

// Poke wakes the worker; the outbox calls it after a commit that wrote
// gated rows. It never blocks.
func (s *Service) Poke() {
	select {
	case s.wake() <- struct{}{}:
	default:
	}
}

// Run works through the gated rows until ctx ends. Each batch is decided in
// its own goroutine, so a slow threshold request never holds back an
// availability batch (or the rows that arrive meanwhile).
func (s *Service) Run(ctx context.Context) {
	poll := s.Poll
	if poll <= 0 {
		poll = DefaultPoll
	}
	tick := time.NewTicker(poll)
	defer tick.Stop()
	defer s.wg.Wait()
	for {
		for ctx.Err() == nil && s.launch(ctx) {
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-s.wake():
		}
	}
}

// Reader is the bundle's view of the store and the state.
func (s *Service) Reader() *Source {
	return &Source{Store: s.Store, Links: s.Links, Item: s.Item}
}

// Batch classes: availability events have their own window, timeout and
// in-flight request.
const (
	classAvail = iota
	classOther
)

// Step decides what can be decided now: rows that follow an earlier
// decision first, then the availability batch and the other batch whose
// windows have passed, each in turn and each waiting for its request. It
// reports whether it stored a decision. Step may be called from several
// goroutines; an event with a request in flight is skipped.
func (s *Service) Step(ctx context.Context) bool {
	a := s.stepClass(ctx, classAvail)
	b := s.stepClass(ctx, classOther)
	return a || b
}

// stepClass settles the rows that need no AI, then decides the ready batch of
// one class and waits for it.
func (s *Service) stepClass(ctx context.Context, class int) bool {
	batch, cfg, did := s.claim(class)
	if len(batch) == 0 {
		return did
	}
	defer s.release(batch, class)
	return s.decide(ctx, batch, cfg)
}

// launch is stepClass for Run: a ready batch is decided in a goroutine that
// pokes the worker when it stored something. It reports whether it settled
// rows, so the caller looks again.
func (s *Service) launch(ctx context.Context) bool {
	did := false
	for _, class := range []int{classAvail, classOther} {
		batch, cfg, d := s.claim(class)
		did = did || d
		if len(batch) == 0 {
			continue
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer s.release(batch, class)
			if s.decide(ctx, batch, cfg) {
				s.Poke()
			}
		}()
	}
	return did
}

func (s *Service) release(batch []Pending, class int) {
	s.mu.Lock()
	for _, p := range batch {
		delete(s.inflight, p.EventID)
	}
	if s.busy[class]--; s.busy[class] <= 0 {
		s.busy[class], s.busyEnd[class] = 0, time.Time{}
	}
	s.mu.Unlock()
}

// claim reads the gated rows, settles those that need no AI and marks the
// events of the ready batch of the class as in flight. With the gate off it
// notifies the waiting rows at once.
func (s *Service) claim(class int) (batch []Pending, cfg Config, did bool) {
	cfg = s.cfg()
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.Store.GatedDue(now, 0)
	if err != nil {
		s.log().Error("gated deliveries unreadable", "err", err)
		return nil, cfg, false
	}
	pend := Group(rows)
	if len(pend) == 0 {
		return nil, cfg, false
	}
	if !cfg.Enabled {
		// Rows gated before the gate was switched off are not held back.
		var free []Pending
		for _, p := range pend {
			if !s.inflight[p.EventID] {
				free = append(free, p)
			}
		}
		if len(free) == 0 {
			return nil, cfg, false
		}
		return nil, cfg, s.failOpen(free, channels.GateSourceFailOpen, "gate switched off", Result{}, now)
	}
	rest, did := s.settle(pend, now)
	if did {
		return nil, cfg, true
	}
	if until := cfg.PausedUntil; until.After(now) && len(rest) > 0 {
		// A pause pages what was gated before it, without the AI. Rows that
		// follow an earlier decision were settled above and stay as they are.
		return nil, cfg, s.failOpen(rest, channels.GateSourcePaused, "gate paused", Result{}, now)
	}
	batch = ReadyBatchOf(rest, cfg, now, class)
	if len(batch) == 0 {
		return nil, cfg, false
	}
	if s.busy[class] > 0 && !tooLateToWait(batch, s.busyEnd[class]) {
		// New rows join the next request instead of a second one beside it.
		return nil, cfg, false
	}
	if s.inflight == nil {
		s.inflight = map[int64]bool{}
	}
	for _, p := range batch {
		s.inflight[p.EventID] = true
	}
	s.busy[class]++
	if end := earliestUntil(batch).Add(-ContextMargin); end.After(s.busyEnd[class]) {
		s.busyEnd[class] = end
	}
	return batch, cfg, false
}

// tooLateToWait reports whether a row of the batch would be left with less
// than a request can use if it waited until the in-flight request ends.
func tooLateToWait(batch []Pending, end time.Time) bool {
	for _, p := range batch {
		if p.GateUntil.Sub(end) < MinRunner+ContextMargin {
			return true
		}
	}
	return false
}

// Group turns gated rows into one Pending per event, in the order of the
// oldest row of each. The rows of an event are its paging channels.
func Group(rows []channels.GatedDelivery) []Pending {
	var out []Pending
	at := map[int64]int{}
	for _, g := range rows {
		i, ok := at[g.EventID]
		if !ok {
			i = len(out)
			at[g.EventID] = i
			out = append(out, Pending{EventID: g.EventID, IssueID: g.IssueID, RuleID: g.RuleID, RuleType: g.RuleType, Kind: g.Kind,
				Node: g.Node, Severity: g.Severity, Created: g.Created, GateUntil: g.GateUntil})
		}
		p := &out[i]
		p.Channels = append(p.Channels, g.Channel)
		p.DeliveryIDs = append(p.DeliveryIDs, g.ID)
		if g.Created.Before(p.Created) {
			p.Created = g.Created
		}
		if g.GateUntil.Before(p.GateUntil) {
			p.GateUntil = g.GateUntil
		}
	}
	return out
}

// ReadyBatch picks the events to send to the AI now: the availability events
// once the oldest has waited the availability window (0: at once), else the
// other events once the oldest has waited the batch window.
func ReadyBatch(pend []Pending, cfg Config, now time.Time) []Pending {
	if b := ReadyBatchOf(pend, cfg, now, classAvail); len(b) > 0 {
		return b
	}
	return ReadyBatchOf(pend, cfg, now, classOther)
}

// ReadyBatchOf is ReadyBatch for one class: the whole waiting set of the
// class goes together, so the AI sees the siblings of a burst. Nil when the
// class's window has not passed.
func ReadyBatchOf(pend []Pending, cfg Config, now time.Time, class int) []Pending {
	var set []Pending
	for _, p := range pend {
		if (p.RuleType == engine.TypeAvailability) == (class == classAvail) {
			set = append(set, p)
		}
	}
	if len(set) == 0 {
		return nil
	}
	window := cfg.BatchWindow
	if class == classAvail {
		window = cfg.AvailBatchWindow
	}
	if now.Sub(oldest(set)) >= window {
		return set
	}
	return nil
}

func oldest(ps []Pending) time.Time {
	t := ps[0].Created
	for _, p := range ps[1:] {
		if p.Created.Before(t) {
			t = p.Created
		}
	}
	return t
}

func earliestUntil(ps []Pending) time.Time {
	t := ps[0].GateUntil
	for _, p := range ps[1:] {
		if p.GateUntil.Before(t) {
			t = p.GateUntil
		}
	}
	return t
}

// settle decides the events that need no AI: kinds that follow the issue's
// first decision, a reminder of a notified issue and the second worse of a
// held issue. It returns the events still to judge (events that wait for the
// raise of their issue, and events with a request in flight, are in neither
// list) and whether it stored a decision. The caller holds s.mu.
func (s *Service) settle(pend []Pending, now time.Time) (rest []Pending, did bool) {
	gatedIssues := map[int64]bool{}
	for _, p := range pend {
		if p.Kind == engine.EvRaised || p.Kind == engine.EvWorse || p.Kind == engine.EvReminder || p.Kind == engine.EvUnfolded {
			gatedIssues[p.IssueID] = true
		}
	}
	worseQueued := map[int64]bool{}
	for _, p := range pend {
		if s.inflight[p.EventID] {
			if p.Kind == engine.EvWorse {
				worseQueued[p.IssueID] = true
			}
			continue
		}
		d, settled, wait := s.policy(p, gatedIssues, worseQueued[p.IssueID], now)
		switch {
		case wait:
		case !settled:
			if p.Kind == engine.EvWorse {
				worseQueued[p.IssueID] = true
			}
			rest = append(rest, p)
		default:
			if s.apply(p, d, now) {
				did = true
			}
		}
	}
	return rest, did
}

// policy applies the rules that need no AI to one event: settled with a
// decision, or wait (the raise of the issue is still gated), or neither (the
// event is judged). earlierWorse is true when an earlier worse of the issue
// is already waiting for the AI in this pass.
func (s *Service) policy(p Pending, gatedIssues map[int64]bool, earlierWorse bool, now time.Time) (d channels.NewGateDecision, settled, wait bool) {
	base := channels.NewGateDecision{EventID: p.EventID, IssueID: p.IssueID, RuleID: p.RuleID, Channels: p.Channels, Source: channels.GateSourceFollow}
	switch p.Kind {
	case engine.EvBetter, engine.EvRecovered, engine.EvClosed:
		// A recovery follows the issue only once no judged row of the issue
		// is left to decide: that row can still change the answer.
		if gatedIssues[p.IssueID] {
			return d, false, true
		}
		_, _, ok, err := s.Store.IssueGateState(p.IssueID)
		if err != nil {
			s.log().Error("gate state unreadable", "issue", p.IssueID, "err", err)
			return s.failOpenDecision(p, "gate state unreadable: "+err.Error(), ""), true, false
		}
		if !ok {
			base.Decision, base.Reason = channels.GateNotify, "no gate decision on the issue before this event"
			return base, true, false
		}
		// Paged means the gate let any page of the issue out; an issue whose
		// every decision is a hold (an attach is a hold) stays silent.
		paged, err := s.everNotified(p.IssueID)
		if err != nil {
			s.log().Error("gate decisions unreadable", "issue", p.IssueID, "err", err)
			return s.failOpenDecision(p, "gate decisions unreadable: "+err.Error(), ""), true, false
		}
		if paged {
			base.Decision, base.Reason = channels.GateNotify, "follows the page of the issue"
		} else {
			base.Decision, base.Reason = channels.GateHold, "recovery of a held issue"
		}
		return base, true, false
	case engine.EvReminder:
		_, last, ok, err := s.Store.IssueGateState(p.IssueID)
		if err != nil {
			s.log().Error("gate state unreadable", "issue", p.IssueID, "err", err)
			return s.failOpenDecision(p, "gate state unreadable: "+err.Error(), ""), true, false
		}
		if ok && last.Decision == channels.GateNotify {
			base.Decision, base.Reason = channels.GateNotify, "reminder of a paged issue"
			return base, true, false
		}
	case engine.EvWorse:
		_, last, ok, err := s.Store.IssueGateState(p.IssueID)
		if err != nil || !ok || last.Decision != channels.GateHold {
			if err != nil {
				s.log().Error("gate state unreadable", "issue", p.IssueID, "err", err)
			}
			return d, false, false
		}
		second := earlierWorse
		if !second {
			second, err = s.judgedWorseWhileHeld(p.IssueID)
			if err != nil {
				s.log().Error("gate decisions unreadable", "issue", p.IssueID, "err", err)
				return d, false, false
			}
		}
		if second {
			base.Decision, base.Reason = channels.GateNotify, "second worse while held"
			return base, true, false
		}
	}
	return d, false, false
}

// decisionsOf walks the applied decisions of an issue, newest first, a page
// at a time, until fn returns true. It reports whether fn did.
func (s *Service) decisionsOf(issueID int64, fn func(channels.GateDecision) (stop bool, err error)) (bool, error) {
	var before int64
	for {
		ds, err := s.Store.GateDecisions(channels.GateFilter{IssueID: issueID, BeforeID: before, Limit: 100})
		if err != nil {
			return false, err
		}
		for _, d := range ds {
			if !d.Applied {
				continue
			}
			stop, err := fn(d)
			if err != nil || stop {
				return stop, err
			}
		}
		if len(ds) < 100 {
			return false, nil
		}
		before = ds[len(ds)-1].ID
	}
}

// everNotified reports whether the gate ever let a page of the issue out.
func (s *Service) everNotified(issueID int64) (bool, error) {
	return s.decisionsOf(issueID, func(d channels.GateDecision) (bool, error) { return d.Decision == channels.GateNotify, nil })
}

// judgedWorseWhileHeld reports whether the issue's current held stretch (the
// decisions after its newest notify) already holds a hold made on a worse.
// A hold that started the stretch counts too: the first worse of a stretch is
// the one judged, the next one pages.
func (s *Service) judgedWorseWhileHeld(issueID int64) (bool, error) {
	found := false
	_, err := s.decisionsOf(issueID, func(d channels.GateDecision) (bool, error) {
		if d.Decision == channels.GateNotify {
			return true, nil
		}
		ev, ok, err := s.Store.Event(d.EventID)
		if err != nil {
			return true, err
		}
		if ok && ev.Kind == engine.EvWorse {
			found = true
			return true, nil
		}
		return false, nil
	})
	return found, err
}

func (s *Service) failOpenDecision(p Pending, reason, runID string) channels.NewGateDecision {
	return channels.NewGateDecision{EventID: p.EventID, IssueID: p.IssueID, RuleID: p.RuleID, Channels: p.Channels,
		Decision: channels.GateNotify, Reason: reason, Source: channels.GateSourceFailOpen, RunID: runID}
}

// apply stores a decision and moves the event's rows. A hold that moved rows
// adds its thread event; a decision that moved none (the outbox released the
// rows first) adds none. It reports whether the decision was stored.
func (s *Service) apply(p Pending, d channels.NewGateDecision, now time.Time) bool {
	status := channels.StatusPending
	if d.Decision != channels.GateNotify {
		status = channels.StatusHeld
	}
	applied, err := s.Store.DecideGated(p.DeliveryIDs, d, status, now)
	if err != nil {
		s.log().Error("gate decision not stored", "event", p.EventID, "issue", p.IssueID, "err", err)
		return false
	}
	if applied > 0 && d.Decision != channels.GateNotify && s.Notes != nil {
		if err := s.Notes(p.IssueID, "Held: "+d.Reason); err != nil {
			s.log().Error("gate hold not noted in the thread", "issue", p.IssueID, "err", err)
		}
	}
	return true
}

// failOpen notifies every event of the batch with one reason and source. A
// request that reached a target (res.RunID set) leaves its run id, target,
// model, cost share and latency on the decisions.
func (s *Service) failOpen(batch []Pending, source, reason string, res Result, now time.Time) bool {
	did := false
	for _, p := range batch {
		d := s.failOpenDecision(p, reason, res.RunID)
		d.Source = source
		d.Target, d.Model, d.LatencyMS = res.Target, res.Model, res.Latency.Milliseconds()
		d.CostUSD = res.Cost / float64(len(batch))
		if s.apply(p, d, now) {
			did = true
		}
	}
	return did
}

// UTCDay is the day the daily run budget counts in.
func UTCDay(t time.Time) string { return t.UTC().Format("2006-01-02") }

// Budget reports whether the day's AI requests have reached
// gate.max_runs_per_day.
func (s *Service) Budget(cfg Config, now time.Time) (exceeded bool, used int, err error) {
	if cfg.MaxRunsPerDay <= 0 {
		return false, 0, nil
	}
	used, err = s.Store.GateRunsToday(UTCDay(now))
	if err != nil {
		return false, 0, err
	}
	return used >= cfg.MaxRunsPerDay, used, nil
}

// reserveRun checks the daily budget with the requests already in flight
// counted, and when there is room reserves a place for this one until
// unreserveRun.
func (s *Service) reserveRun(cfg Config, now time.Time) (exceeded bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cfg.MaxRunsPerDay <= 0 {
		s.sending++
		return false, nil
	}
	used, err := s.Store.GateRunsToday(UTCDay(now))
	if err != nil {
		return false, err
	}
	if used+s.sending >= cfg.MaxRunsPerDay {
		return true, nil
	}
	s.sending++
	return false, nil
}

func (s *Service) unreserveRun() {
	s.mu.Lock()
	s.sending--
	s.mu.Unlock()
}

// Timing is how long a request may take for events that must be decided by
// until: the runner's deadline (the configured one, or what is left minus
// RunnerMargin, at least MinRunner) and the context's length (what is left
// minus ContextMargin). ok is false when too little time is left to ask.
func Timing(cfg Config, until, now time.Time) (runner, ctxLen time.Duration, ok bool) {
	remaining := until.Sub(now)
	ctxLen = remaining - ContextMargin
	runner = remaining - RunnerMargin
	if cfg.RunnerDeadline > 0 && runner > cfg.RunnerDeadline {
		runner = cfg.RunnerDeadline
	}
	if runner < MinRunner {
		runner = MinRunner
	}
	return runner, ctxLen, ctxLen >= MinRunner
}

func (s *Service) timeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if s.withTimeout != nil {
		return s.withTimeout(ctx, d)
	}
	return context.WithTimeout(ctx, d)
}

// decide asks the AI about a batch and stores the decisions.
func (s *Service) decide(ctx context.Context, batch []Pending, cfg Config) bool {
	now := s.now()
	exceeded, err := s.reserveRun(cfg, now)
	if err == nil && !exceeded {
		defer s.unreserveRun()
	}
	switch {
	case err != nil:
		s.log().Error("gate run budget unreadable", "err", err)
		return s.failOpen(batch, channels.GateSourceFailOpen, "run budget unreadable: "+err.Error(), Result{}, now)
	case exceeded:
		return s.failOpen(batch, channels.GateSourceCap, fmt.Sprintf("gate budget of %d requests a day reached", cfg.MaxRunsPerDay), Result{}, now)
	}
	// A row too close to its deadline fails open alone; the others are asked
	// with their own earliest deadline.
	var ask, late []Pending
	for _, p := range batch {
		if _, _, ok := Timing(cfg, p.GateUntil, now); ok {
			ask = append(ask, p)
		} else {
			late = append(late, p)
		}
	}
	did := false
	if len(late) > 0 {
		did = s.failOpen(late, channels.GateSourceFailOpen, "too little time left to ask the gate", Result{}, now)
	}
	if len(ask) == 0 {
		return did
	}
	batch = ask
	bundle, ids, err := Build(s.Reader(), batch, cfg, now)
	if err != nil {
		s.log().Error("gate bundle failed", "err", err)
		return s.failOpen(batch, channels.GateSourceFailOpen, "the decision bundle could not be built: "+clip(err.Error(), 150), Result{}, s.now()) || did
	}
	// The context is measured from after the build, so it ends at the
	// earliest deadline minus the margin.
	runner, ctxLen, ok := Timing(cfg, earliestUntil(batch), s.now())
	if !ok {
		return s.failOpen(batch, channels.GateSourceFailOpen, "too little time left to ask the gate", Result{}, s.now()) || did
	}
	rctx, cancel := s.timeout(ctx, ctxLen)
	res, err := s.Ask(rctx, cfg, Instructions(cfg.Instructions), bundle, ids, runner)
	timedOut := ctx.Err() == nil && errors.Is(rctx.Err(), context.DeadlineExceeded)
	cancel()
	if ctx.Err() != nil {
		return did // stopping: the rows wait out their deadline
	}
	now = s.now()
	if err != nil {
		source, reason := Classify(err)
		if timedOut {
			source, reason = channels.GateSourceFailOpen, fmt.Sprintf("the gate did not answer within %s", ctxLen.Round(time.Second))
		}
		s.log().Warn("gate request failed, notifying", "events", len(ids), "source", source, "err", err)
		return s.failOpen(batch, source, reason, res, now) || did
	}
	share := res.Cost / float64(len(batch))
	for _, p := range batch {
		a := res.Answers[p.EventID]
		d := channels.NewGateDecision{EventID: p.EventID, IssueID: p.IssueID, RuleID: p.RuleID, Channels: p.Channels,
			Target: res.Target, Model: res.Model, CostUSD: share, LatencyMS: res.Latency.Milliseconds(), RunID: res.RunID}
		if a.Err != nil {
			d.Decision, d.Source = channels.GateNotify, channels.GateSourceFailOpen
			d.Reason = "no usable answer for the event: " + clip(a.Err.Error(), 150)
		} else {
			d.Decision, d.Reason, d.Confidence, d.Source = a.Decision, a.Reason, a.Confidence, channels.GateSourceAI
		}
		if s.apply(p, d, now) {
			did = true
		}
	}
	return did
}

// Result describes one AI request. Answers is filled by Ask only.
type Result struct {
	Answers map[int64]Answer
	// Target and Model are the target that answered and the model it used.
	Target, Model string
	// Cost is the request's cost in USD; Latency its duration.
	Cost    float64
	Latency time.Duration
	// RunID names the request: every decision made from it carries it, a
	// fail-open one included, so GateRunsToday counts requests. Empty when no
	// request reached a target (no target configured, or every target at its
	// cap).
	RunID string
}

// ReplyError is a reply that could not be read at all.
type ReplyError struct{ Err error }

func (e *ReplyError) Error() string { return "the answer could not be read: " + e.Err.Error() }
func (e *ReplyError) Unwrap() error { return e.Err }

// NewRunID returns a fresh request id.
func NewRunID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("r%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

// Request is the AI request of the gate task: instructions as system text,
// the bundle and the event ids as fields. A caller may add fields to the
// returned request (the late review adds "mode").
func Request(cfg Config, instructions, bundle string, ids []int64, runner time.Duration) ai.Request {
	return ai.Request{
		Kind:     ai.KindNotifyGate,
		Model:    cfg.Model,
		Deadline: runner,
		Fields:   map[string]any{"instructions": instructions, "bundle": bundle, "events": ids},
	}
}

// Call sends req on the notify-gate task and returns the raw answer text. It
// applies the run rules every gate request shares: Result.RunID is set when
// the request reached a target (error or not) and empty when no target was
// configured or every one was at its cap. With countRun, a request that got a
// run id is also added to the day's run count, which is how a caller that
// stores no decision (a late review that answers hold_ok everywhere) still
// spends gate.max_runs_per_day; a caller whose decisions carry Result.RunID
// passes false, since GateRunsToday already counts those. The caller applies
// the budget (Budget) and the timing (Timing) before calling.
func (s *Service) Call(ctx context.Context, req ai.Request, countRun bool) (string, Result, error) {
	res := Result{RunID: NewRunID()}
	start := s.now()
	ans, target, err := s.Router.Run(ctx, ai.TaskNotifyGate, req)
	res.Latency = s.now().Sub(start)
	var re *ai.RunError
	if err != nil && (errors.Is(err, ai.ErrNoTargets) || (errors.As(err, &re) && re.Capped)) {
		res.RunID = "" // nothing ran
	}
	if res.RunID != "" && countRun {
		if cerr := s.Store.CountGateRun(UTCDay(s.now())); cerr != nil {
			s.log().Error("gate run not counted", "err", cerr)
		}
	}
	if err != nil {
		return "", res, err
	}
	res.Target, res.Model = target, ans.Model
	if ans.CostUSD != nil {
		res.Cost = *ans.CostUSD
	}
	if res.Latency <= 0 {
		res.Latency = ans.Duration
	}
	return ans.Text, res, nil
}

// Ask is Call plus ParseReply for the event ids: the gate's own batch
// request. Its decisions carry Result.RunID, so it does not count the run
// itself. The error says why there is no usable answer; Classify turns it
// into a source and a reason.
func (s *Service) Ask(ctx context.Context, cfg Config, instructions, bundle string, ids []int64, runner time.Duration) (Result, error) {
	text, res, err := s.Call(ctx, Request(cfg, instructions, bundle, ids, runner), false)
	if err != nil {
		return res, err
	}
	res.Answers, err = ParseReply(text, ids)
	if err != nil {
		return res, &ReplyError{Err: err}
	}
	return res, nil
}

// Classify says what a failed request records on its fail-open decisions: the
// source (cap when every target was at its cap, else fail-open) and a reason
// naming the failure. A timeout of the request's own context is told apart by
// the caller, who sees the context.
func Classify(err error) (source, reason string) {
	var re *ai.RunError
	switch {
	case errors.Is(err, ai.ErrNoTargets):
		return channels.GateSourceFailOpen, "no AI target is configured for the gate"
	case errors.As(err, &re) && re.Capped:
		return channels.GateSourceCap, "AI spend cap reached: " + clip(err.Error(), 150)
	case errors.Is(err, context.DeadlineExceeded):
		return channels.GateSourceFailOpen, "the gate did not answer in time"
	}
	return channels.GateSourceFailOpen, "the gate failed: " + clip(err.Error(), 150)
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "..."
	}
	return s
}
