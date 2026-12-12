package triage

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

// Engine is what the service needs from the rule engine.
type Engine interface {
	Issue(id int64) (engine.Issue, error)
	Rules() ([]engine.Rule, error)
	AddNote(id int64, kind, who, text string) error
	Subscribe() (<-chan struct{}, func())
}

// Store is what the service needs from the database.
type Store interface {
	TriageCursor() (int64, error)
	SetTriageCursor(id int64) error
	EventsAfter(after int64, limit int) ([]channels.Event, error)
	AddSpend(day, targetID, task string, usd float64, tokensIn, tokensOut int64) error
	SpendDay(day, targetID string) (total float64, byTask map[string]float64, err error)
	ThinkingIssues() ([]int64, error)
}

// TargetSpec is a target in the fallback order with its limits.
type TargetSpec struct {
	Target  Target
	Timeout time.Duration
	// DailyCapUSD skips the target for the rest of the day (UTC) once its
	// recorded spend reaches it; 0 means no cap.
	DailyCapUSD float64
}

// Errors of Ask.
var (
	ErrNoTargets = errors.New("no triage target is configured")
	ErrBusy      = errors.New("triage is already running for this issue")
	ErrOff       = errors.New("triage is off for this issue's rule")
)

// TooSoonError says when the next run may start.
type TooSoonError struct{ RetryAfter time.Duration }

func (e TooSoonError) Error() string {
	return fmt.Sprintf("triage ran for this issue less than the minimum interval ago; try again in %s", e.RetryAfter.Round(time.Second))
}

// Who is the actor of the service's own events.
const Who = "core"

// AskPrefix starts the text of a request made in the UI or the API.
const AskPrefix = "Asked the agent"

// Service runs triage: it watches the events for requests and openings,
// runs the targets in order, and records the result as events.
type Service struct {
	Engine  Engine
	Store   Store
	Builder *Builder
	// Targets and MinInterval are the initial values; SetTargets replaces
	// them while the service runs. Do not write them after Run starts.
	Targets []TargetSpec
	// Router runs the targets of the AI task named by Task, with the daily
	// caps summed over all tasks. When it is set the service uses it and
	// ignores Targets.
	Router *ai.Router
	// Task is the AI task of a run; default ai.TaskTriage.
	Task string
	// MinInterval is the shortest time between two runs for one issue.
	MinInterval time.Duration
	Now         func() time.Time
	Log         *slog.Logger
	// WithTimeout makes the per-target deadline; tests swap it for a fake
	// clock. Default context.WithTimeout.
	WithTimeout func(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc)

	mu      sync.Mutex
	running map[int64]bool
	// outcome is the result of the last run of each target: true answered or
	// was accepted, false failed. A target that never ran is not in it.
	outcome map[string]bool
	last    map[int64]time.Time
	wg      sync.WaitGroup
	ctx     context.Context
	// live holds what SetTargets set; it replaces Targets and MinInterval.
	live atomic.Pointer[tuning]
}

// tuning is the targets and the interval at one moment; never changed once
// stored.
type tuning struct {
	targets     []TargetSpec
	minInterval time.Duration
}

// SetTargets replaces the targets (in fallback order) and the shortest time
// between two runs for one issue. A run that has started keeps the targets it
// began with; the next request uses the new ones. It is safe to call while the
// service runs.
func (s *Service) SetTargets(targets []TargetSpec, minInterval time.Duration) {
	if minInterval < 0 {
		minInterval = 0
	}
	s.live.Store(&tuning{targets: append([]TargetSpec(nil), targets...), minInterval: minInterval})
}

// SetMinInterval replaces the shortest time between two runs for one issue,
// keeping the targets.
func (s *Service) SetMinInterval(d time.Duration) {
	s.SetTargets(s.targetList(), d)
}

func (s *Service) task() string {
	if s.Task != "" {
		return s.Task
	}
	return ai.TaskTriage
}

// hasTargets reports whether a run has a target to try.
func (s *Service) hasTargets() bool {
	if s.Router != nil {
		return len(s.Router.TaskTargets(s.task())) > 0
	}
	return len(s.targetList()) > 0
}

func (s *Service) targetList() []TargetSpec {
	if t := s.live.Load(); t != nil {
		return t.targets
	}
	return s.Targets
}

func (s *Service) interval() time.Duration {
	if t := s.live.Load(); t != nil {
		return t.minInterval
	}
	return s.MinInterval
}

func (s *Service) init() {
	if s.running == nil {
		s.running = map[int64]bool{}
		s.last = map[int64]time.Time{}
	}
	if s.Log == nil {
		s.Log = slog.Default()
	}
	if s.WithTimeout == nil {
		s.WithTimeout = context.WithTimeout
	}
	if s.ctx == nil {
		s.ctx = context.Background()
	}
}

// TargetNames lists the targets in fallback order.
func (s *Service) TargetNames() []string {
	if s.Router != nil {
		return s.Router.TaskTargets(s.task())
	}
	out := []string{}
	for _, t := range s.targetList() {
		out = append(out, t.Target.Name())
	}
	return out
}

func (s *Service) ruleOf(p engine.Issue) (engine.Rule, bool) {
	rs, err := s.Engine.Rules()
	if err != nil {
		return engine.Rule{}, false
	}
	for _, r := range rs {
		if r.ID == p.RuleID {
			return r, true
		}
	}
	return engine.Rule{}, false
}

// check says whether a run may start now for the issue.
func (s *Service) checkLocked(p engine.Issue) error {
	if !s.hasTargets() {
		return ErrNoTargets
	}
	if r, ok := s.ruleOf(p); ok && r.Triage == engine.TriageOff {
		return ErrOff
	}
	if s.running[p.ID] {
		return ErrBusy
	}
	if t, ok := s.last[p.ID]; ok && s.interval() > 0 {
		if wait := t.Add(s.interval()).Sub(s.Now()); wait > 0 {
			return TooSoonError{RetryAfter: wait}
		}
	}
	return nil
}

// Ask records a request for triage by who (the UI's "Ask the agent"); the
// service picks it up from the events like a request from the vault.
func (s *Service) Ask(id int64, question, who string) error {
	s.mu.Lock()
	s.init()
	p, err := s.Engine.Issue(id)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	err = s.checkLocked(p)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	text := AskPrefix
	if q := strings.TrimSpace(question); q != "" {
		text += ": " + q
	}
	return s.Engine.AddNote(id, engine.EvTriageRequested, who, text)
}

// State is GET /api/triage.
// TargetState is one target in GET /api/health: "ok" when its last run
// answered or was accepted, "unavailable" when it failed, "untested" before
// its first run. No addresses or keys.
type TargetState struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

// TargetStates lists the targets in fallback order with their last outcome.
func (s *Service) TargetStates() []TargetState {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []TargetState{}
	for _, n := range s.TargetNames() {
		st := "untested"
		ok, ran := s.outcome[n]
		if s.Router != nil {
			ok, ran = s.Router.Outcome(n)
		}
		if ran {
			st = "unavailable"
			if ok {
				st = "ok"
			}
		}
		out = append(out, TargetState{Name: n, State: st})
	}
	return out
}

func (s *Service) record(name string, ok bool) {
	s.mu.Lock()
	if s.outcome == nil {
		s.outcome = map[string]bool{}
	}
	s.outcome[name] = ok
	s.mu.Unlock()
}

type State struct {
	Targets     []string `json:"targets"`
	MinInterval string   `json:"minInterval"`
	Running     []int64  `json:"running"`
}

func (s *Service) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	st := State{Targets: s.TargetNames(), MinInterval: s.interval().String(), Running: []int64{}}
	for id, on := range s.running {
		if on {
			st.Running = append(st.Running, id)
		}
	}
	return st
}

// Recover closes runs that a restart cut off.
func (s *Service) Recover() error {
	ids, err := s.Store.ThinkingIssues()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.Engine.AddNote(id, engine.EvTriageFailed, Who, "Triage failed: interrupted by a restart of Panopticon"); err != nil {
			return err
		}
	}
	return nil
}

// Run polls the events on every engine change and every 5 s until ctx
// ends, then waits for the running triage.
func (s *Service) Run(ctx context.Context) {
	s.mu.Lock()
	s.init()
	s.ctx = ctx
	s.mu.Unlock()
	if err := s.Recover(); err != nil {
		s.Log.Error("triage recover", "err", err)
	}
	ch, cancel := s.Engine.Subscribe()
	defer cancel()
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		if err := s.Poll(); err != nil {
			s.Log.Error("triage poll", "err", err)
		}
		select {
		case <-ctx.Done():
			s.wg.Wait()
			return
		case <-t.C:
		case <-ch:
		}
	}
}

// Wait blocks until every started run has ended.
func (s *Service) Wait() { s.wg.Wait() }

// Poll handles the events after the cursor: triage requests, and raises of
// issues whose rule says triage: on_open.
func (s *Service) Poll() error {
	s.mu.Lock()
	s.init()
	s.mu.Unlock()
	cur, err := s.Store.TriageCursor()
	if err != nil {
		return err
	}
	evs, err := s.Store.EventsAfter(cur, 500)
	if err != nil {
		return err
	}
	for _, ev := range evs {
		switch ev.Kind {
		case engine.EvTriageRequested:
			s.request(ev)
		case engine.EvRaised:
			s.opened(ev)
		}
		cur = ev.ID
	}
	if len(evs) > 0 {
		return s.Store.SetTriageCursor(cur)
	}
	return nil
}

var agentWord = regexp.MustCompile(`(?i)@agent\b[:,]?`)

// questionOf takes the question out of a request's text.
func questionOf(ev channels.Event) string {
	t := strings.TrimSpace(ev.Text)
	if strings.HasPrefix(t, AskPrefix) {
		return strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(t, AskPrefix), ":"))
	}
	t = strings.TrimSpace(agentWord.ReplaceAllString(t, ""))
	if w, rest, _ := strings.Cut(t, " "); strings.EqualFold(w, "triage") {
		t = strings.TrimSpace(rest)
	} else if strings.EqualFold(t, "triage") {
		t = ""
	}
	return t
}

func (s *Service) request(ev channels.Event) {
	s.mu.Lock()
	p, err := s.Engine.Issue(ev.IssueID)
	if err != nil {
		s.mu.Unlock()
		return
	}
	if err := s.checkLocked(p); err != nil {
		s.mu.Unlock()
		s.note(p.ID, engine.EvComment, "Triage not started: "+err.Error())
		return
	}
	s.startLocked(p, questionOf(ev))
	s.mu.Unlock()
}

func (s *Service) opened(ev channels.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.Engine.Issue(ev.IssueID)
	if err != nil {
		return
	}
	r, ok := s.ruleOf(p)
	if !ok || r.Triage != engine.TriageOnOpen || !s.hasTargets() {
		return
	}
	if s.checkLocked(p) != nil {
		return
	}
	s.startLocked(p, "")
}

func (s *Service) note(id int64, kind, text string) {
	if err := s.Engine.AddNote(id, kind, Who, text); err != nil {
		s.Log.Error("triage event", "issue", id, "kind", kind, "err", err)
	}
}

func (s *Service) startLocked(p engine.Issue, question string) {
	s.running[p.ID] = true
	s.last[p.ID] = s.Now()
	text := "Sent to triage: " + strings.Join(s.TargetNames(), ", then ")
	if question != "" {
		text += ". Question: " + question
	}
	s.note(p.ID, engine.EvTriageStarted, text)
	s.wg.Add(1)
	ctx := s.ctx
	go func() {
		defer s.wg.Done()
		s.run(ctx, p.ID, question)
		s.mu.Lock()
		delete(s.running, p.ID)
		s.mu.Unlock()
	}()
}

// run tries the targets in order. The first answer becomes an agent note
// by that target; when every target fails, a triage_failed event lists why.
func (s *Service) run(ctx context.Context, id int64, question string) {
	bd, err := s.Builder.Build(id, question)
	if err != nil {
		s.note(id, engine.EvTriageFailed, "Triage failed: context bundle: "+err.Error())
		return
	}
	req := Request{Session: NewSession(), Bundle: bd, Question: question}
	if s.Router != nil {
		s.runRouted(ctx, id, req)
		return
	}
	var why []string
	for _, ts := range s.targetList() {
		name := ts.Target.Name()
		day := s.Now().UTC().Format("2006-01-02")
		if ts.DailyCapUSD > 0 {
			spent, _, err := s.Store.SpendDay(day, name)
			if err == nil && spent >= ts.DailyCapUSD {
				why = append(why, fmt.Sprintf("%s: daily cap of USD %.2f reached", name, ts.DailyCapUSD))
				continue
			}
		}
		tctx, cancel := s.WithTimeout(ctx, ts.Timeout)
		ans, err := ts.Target.Run(tctx, req)
		timedOut := errors.Is(context.Cause(tctx), context.DeadlineExceeded)
		cancel()
		if serr := s.Store.AddSpend(day, name, "triage", ans.CostUSD, 0, 0); serr != nil {
			s.Log.Error("triage spend", "target", name, "err", serr)
		}
		if errors.Is(err, ErrDeferred) {
			s.record(name, true)
			s.Log.Info("triage deferred", "issue", id, "target", name)
			return
		}
		s.record(name, err == nil)
		if err == nil {
			s.Log.Info("triage answered", "issue", id, "target", name, "costUSD", ans.CostUSD, "tokens", ans.Tokens)
			if e := s.Engine.AddNote(id, engine.EvAgentNote, name, ans.Text); e != nil {
				s.Log.Error("agent note", "issue", id, "err", e)
			}
			return
		}
		if timedOut {
			err = fmt.Errorf("timed out after %s (%v)", ts.Timeout, err)
		}
		s.Log.Warn("triage target failed", "issue", id, "target", name, "err", err)
		why = append(why, name+": "+err.Error())
		if ctx.Err() != nil {
			why = append(why, "Panopticon is stopping")
			break
		}
	}
	s.note(id, engine.EvTriageFailed, "Triage failed: "+strings.Join(why, "; "))
}

// runRouted gives the request to the router. The first answer becomes an
// agent note by the target that gave it; when every target fails, a
// triage_failed event lists why.
func (s *Service) runRouted(ctx context.Context, id int64, req Request) {
	p := NewPayload(req, "", false)
	r := ai.Request{Kind: ai.KindTriage, Session: req.Session, Data: req.Bundle,
		Fields: map[string]any{"issue": p.Issue, "bundle": p.Bundle, "files": p.Files}}
	if req.Question != "" {
		r.Fields["question"] = req.Question
	}
	ans, target, err := s.Router.Run(ctx, s.task(), r)
	switch {
	case errors.Is(err, ai.ErrDeferred):
		s.Log.Info("triage deferred", "issue", id, "target", target)
	case err == nil:
		cost := 0.0
		if ans.CostUSD != nil {
			cost = *ans.CostUSD
		}
		s.Log.Info("triage answered", "issue", id, "target", target, "costUSD", cost, "tokens", ans.TokensIn+ans.TokensOut)
		if e := s.Engine.AddNote(id, engine.EvAgentNote, target, ans.Text); e != nil {
			s.Log.Error("agent note", "issue", id, "err", e)
		}
	default:
		s.note(id, engine.EvTriageFailed, "Triage failed: "+err.Error())
	}
}
