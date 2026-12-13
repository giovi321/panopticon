package smartreview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/disks"
	"github.com/giovi321/panopticon/internal/store"
)

// Review limits.
const (
	// ScoreDrop is the fall in the health score, below the score at the last
	// review, that queues a review.
	ScoreDrop = 15
	// ScoreDropEvery is the shortest time between two score_drop reviews of a disk.
	ScoreDropEvery = 7 * 24 * time.Hour
	// MaxAttempts is how many times a review may fail to get an answer from a
	// target before it is marked failed.
	MaxAttempts = 3
	// RetryAfter is the wait after a target error or when no target exists.
	RetryAfter = time.Hour
)

// Review triggers.
const (
	TriggerTest      = "test"
	TriggerScoreDrop = "score_drop"
	TriggerManual    = "manual"
)

// Store is the part of the store the service uses.
type Store interface {
	EnqueueReview(store.SmartReview) (int64, error)
	NextPendingReview(now time.Time) (store.SmartReview, bool, error)
	FinishReview(id int64, o store.ReviewOutcome) error
	ReleaseDeferredReviews(now time.Time) (int64, error)
	SmartTests(store.SmartTestFilter) ([]store.SmartTest, error)
	SmartTestByID(id int64) (store.SmartTest, bool, error)
	SmartReviews(component string, limit int) ([]store.SmartReview, error)
}

// Runner runs a task on the AI targets; *ai.Router is one.
type Runner interface {
	Run(ctx context.Context, task string, req ai.Request) (ai.Answer, string, error)
}

// Inputs is what the service cannot read from the store: the drive, its
// counters, its arrays and its score. The caller gathers it from the
// state, the history store and the disk layout.
type Inputs struct {
	Drive        Drive
	Series       []Series
	Groups       []Group
	Score        *int
	ScoreReasons []disks.Reason
}

// Service runs the queued reviews one at a time. The queue is the
// smart_reviews table, so a restart resumes it.
type Service struct {
	Store  Store
	Router Runner
	// Gather reads the live inputs of a drive; nil gives an empty bundle.
	Gather func(node, component string) Inputs
	// Locate finds the host of a disk component for a manual review that no
	// stored test or review names; optional.
	Locate func(component string) (node string, ok bool)
	// Model returns the model hint sent with a review; empty uses the
	// target's own. Read on every review, so a hot reload reaches it.
	Model func() string
	// MaxBytes caps a bundle; 0 uses DefaultMaxBytes.
	MaxBytes int
	// Poll is how often the queue is looked at; default 30 s.
	Poll time.Duration
	Now  func() time.Time
	Log  *slog.Logger

	mu       sync.Mutex
	base     map[string]int // score at the last review, by node and component
	noTarget bool           // the missing target is logged once
	wakeOnce sync.Once
	wakeCh   chan struct{}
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

func (s *Service) wake() chan struct{} {
	s.wakeOnce.Do(func() { s.wakeCh = make(chan struct{}, 1) })
	return s.wakeCh
}

func (s *Service) poke() {
	select {
	case s.wake() <- struct{}{}:
	default:
	}
}

// Run works through the queue until ctx ends.
func (s *Service) Run(ctx context.Context) {
	poll := s.Poll
	if poll <= 0 {
		poll = 30 * time.Second
	}
	tick := time.NewTicker(poll)
	defer tick.Stop()
	for {
		for ctx.Err() == nil && s.Step(ctx) {
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-s.wake():
		}
	}
}

// Step makes deferred reviews whose day has come pending, then runs the
// oldest review that may start. It reports whether a review was handled.
func (s *Service) Step(ctx context.Context) bool {
	now := s.now()
	if _, err := s.Store.ReleaseDeferredReviews(now); err != nil {
		s.log().Error("smart review queue unreadable", "err", err)
		return false
	}
	r, ok, err := s.Store.NextPendingReview(now)
	if err != nil {
		s.log().Error("smart review queue unreadable", "err", err)
		return false
	}
	if !ok {
		return false
	}
	s.process(ctx, r)
	return ctx.Err() == nil
}

func baseKey(node, component string) string { return node + "\x00" + component }

func (s *Service) setBase(node, component string, score int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.base == nil {
		s.base = map[string]int{}
	}
	s.base[baseKey(node, component)] = score
}

// OnScore is told each time a disk's health score is computed. It queues a
// score_drop review when the score is ScoreDrop points or more below the score
// at the disk's last review, and no score_drop review of the disk was queued in
// the last 7 days. A disk with no earlier review in this run takes the
// score as its baseline.
func (s *Service) OnScore(node, component string, score float64, now time.Time) {
	sc := int(score + 0.5)
	s.mu.Lock()
	if s.base == nil {
		s.base = map[string]int{}
	}
	base, have := s.base[baseKey(node, component)]
	if !have {
		s.base[baseKey(node, component)] = sc
	}
	s.mu.Unlock()
	if !have || sc > base-ScoreDrop {
		return
	}
	revs, err := s.Store.SmartReviews(component, 0)
	if err != nil {
		s.log().Error("smart reviews unreadable", "component", component, "err", err)
		return
	}
	for _, r := range revs {
		if r.Trigger == TriggerScoreDrop && now.Sub(r.CreatedAt) < ScoreDropEvery {
			return
		}
	}
	if _, err := s.Store.EnqueueReview(store.SmartReview{Node: node, Component: component, Trigger: TriggerScoreDrop, CreatedAt: now}); err != nil {
		s.log().Error("smart review not queued", "component", component, "err", err)
		return
	}
	s.poke()
}

// Manual queues a review of a disk on request and returns its id. A manual
// review of the disk that is still waiting is returned instead of a second one.
func (s *Service) Manual(component, actor string) (int64, error) {
	revs, err := s.Store.SmartReviews(component, 0)
	if err != nil {
		return 0, err
	}
	node := ""
	for _, r := range revs {
		if r.Trigger == TriggerManual && (r.State == "pending" || r.State == "deferred") {
			return r.ID, nil
		}
		if node == "" {
			node = r.Node
		}
	}
	if node == "" {
		tests, err := s.Store.SmartTests(store.SmartTestFilter{Component: component, Limit: 1})
		if err != nil {
			return 0, err
		}
		if len(tests) > 0 {
			node = tests[0].Node
		}
	}
	if node == "" && s.Locate != nil {
		node, _ = s.Locate(component)
	}
	if node == "" {
		return 0, fmt.Errorf("no host is known for disk %q", component)
	}
	id, err := s.Store.EnqueueReview(store.SmartReview{Node: node, Component: component, Trigger: TriggerManual, CreatedAt: s.now()})
	if err != nil {
		return 0, err
	}
	s.log().Info("smart review requested", "component", component, "by", actor, "review", id)
	s.poke()
	return id, nil
}

func nextUTCMidnight(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, time.UTC)
}

func (s *Service) input(r store.SmartReview) (BundleInput, *store.SmartTest, error) {
	var in Inputs
	if s.Gather != nil {
		in = s.Gather(r.Node, r.Component)
	}
	bi := BundleInput{Now: s.now(), MaxBytes: s.MaxBytes, Trigger: r.Trigger, Drive: in.Drive, Series: in.Series,
		Groups: in.Groups, Score: in.Score, ScoreReasons: in.ScoreReasons}
	if bi.Drive.Component == "" {
		bi.Drive.Component = r.Component
	}
	if bi.Drive.Host == "" {
		bi.Drive.Host = r.Node
	}
	var test *store.SmartTest
	if r.TestID != nil {
		t, ok, err := s.Store.SmartTestByID(*r.TestID)
		if err != nil {
			return bi, nil, err
		}
		if ok {
			test = &t
		}
	}
	bi.Test = test
	tests, err := s.Store.SmartTests(store.SmartTestFilter{Node: r.Node, Component: r.Component, Limit: MaxTests})
	if err != nil {
		return bi, nil, err
	}
	if test == nil && len(tests) > 0 {
		// A review no test triggered still reads the newest report.
		bi.Report = tests[0].Payload
	}
	bi.Tests = tests
	revs, err := s.Store.SmartReviews(r.Component, MaxReviews+1)
	if err != nil {
		return bi, nil, err
	}
	for _, p := range revs {
		if p.ID != r.ID && p.State == "done" && len(bi.Reviews) < MaxReviews {
			bi.Reviews = append(bi.Reviews, p)
		}
	}
	if bi.Drive.PowerOnHours == 0 && test != nil {
		bi.Drive.PowerOnHours = test.PowerOnHours
	}
	for gi := range bi.Groups {
		for mi := range bi.Groups[gi].Members {
			m := &bi.Groups[gi].Members[mi]
			if m.Component == "" {
				continue
			}
			if m.LatestTest == "" {
				if ts, err := s.Store.SmartTests(store.SmartTestFilter{Component: m.Component, Limit: 1}); err == nil && len(ts) > 0 {
					m.LatestTest = ts[0].Result
				}
			}
			if m.LatestVerdict == "" {
				if rs, err := s.Store.SmartReviews(m.Component, 10); err == nil {
					for _, p := range rs {
						if p.State == "done" && p.Verdict != "" {
							m.LatestVerdict = p.Verdict
							break
						}
					}
				}
			}
		}
	}
	return bi, test, nil
}

func (s *Service) model() string {
	if s.Model == nil {
		return ""
	}
	return s.Model()
}

func (s *Service) request(r store.SmartReview, bundle string) ai.Request {
	return ai.Request{
		Kind:  ai.KindSmartReview,
		Model: s.model(),
		Fields: map[string]any{
			"component":    r.Component,
			"node":         r.Node,
			"bundle":       bundle,
			"instructions": Instructions(),
		},
	}
}

// process runs one review and writes its outcome.
func (s *Service) process(ctx context.Context, r store.SmartReview) {
	log := s.log().With("review", r.ID, "component", r.Component)
	bi, _, err := s.input(r)
	if err != nil {
		log.Error("smart review inputs unreadable", "err", err)
		return
	}
	if bi.Score != nil {
		s.setBase(r.Node, r.Component, *bi.Score)
	}
	bundle, err := BuildBundle(bi)
	if err != nil {
		s.finish(r, store.ReviewOutcome{State: "failed", Summary: "The review bundle could not be built: " + err.Error(), Attempts: r.Attempts + 1})
		return
	}

	var cost float64
	var tokens int64
	var raw, target string
	var verdict Verdict
	var parseErr error
	for try := 0; try < 2; try++ {
		req := s.request(r, bundle)
		if try == 1 {
			req.Fields["bundle"] = bundle + "\n## Previous reply rejected\n" + parseErr.Error() +
				"\nReply again with exactly one JSON object as the instructions describe.\n"
		}
		ans, id, err := s.Router.Run(ctx, Task, req)
		if err != nil {
			if ctx.Err() != nil {
				return // stopping: the review stays pending
			}
			s.handleRunError(r, err, cost, tokens)
			return
		}
		s.mu.Lock()
		s.noTarget = false
		s.mu.Unlock()
		target, raw = id, ans.Text
		if ans.CostUSD != nil {
			cost += *ans.CostUSD
		}
		tokens += ans.TokensIn + ans.TokensOut
		verdict, parseErr = ParseReply(ans.Text)
		if parseErr == nil {
			break
		}
		log.Warn("smart review reply did not parse", "try", try+1, "err", parseErr)
	}
	out := store.ReviewOutcome{Target: target, RawText: raw, CostUSD: cost, Tokens: tokens, Attempts: r.Attempts + 1}
	if parseErr != nil {
		out.State = "failed"
		out.Summary = "The reply could not be read: " + parseErr.Error()
		s.finish(r, out)
		return
	}
	reasons, _ := json.Marshal(append([]Reason{}, verdict.Reasons...))
	actions, _ := json.Marshal(append([]string{}, verdict.Actions...))
	out.State, out.Verdict, out.Confidence, out.Summary = "done", verdict.Verdict, verdict.Confidence, verdict.Summary
	out.ArrayRisk, out.Reasons, out.Actions = verdict.ArrayRisk, reasons, actions
	s.finish(r, out)
}

func (s *Service) handleRunError(r store.SmartReview, err error, cost float64, tokens int64) {
	now := s.now()
	log := s.log().With("review", r.ID, "component", r.Component)
	var re *ai.RunError
	switch {
	case errors.Is(err, ai.ErrNoTargets):
		s.mu.Lock()
		first := !s.noTarget
		s.noTarget = true
		s.mu.Unlock()
		if first {
			log.Warn("no target can run SMART reviews; they wait until one is configured")
		}
		s.finish(r, store.ReviewOutcome{State: "pending", Attempts: r.Attempts, NotBefore: now.Add(RetryAfter)})
	case errors.As(err, &re) && re.Capped:
		log.Info("smart review deferred to the next UTC day", "why", err.Error())
		s.finish(r, store.ReviewOutcome{State: "deferred", Attempts: r.Attempts, NotBefore: nextUTCMidnight(now)})
	default:
		attempts := r.Attempts + 1
		out := store.ReviewOutcome{Attempts: attempts, CostUSD: cost, Tokens: tokens}
		if attempts >= MaxAttempts {
			out.State = "failed"
			out.Summary = "No target answered after " + fmt.Sprint(attempts) + " tries: " + strings.TrimSpace(err.Error())
		} else {
			out.State = "pending"
			out.NotBefore = now.Add(RetryAfter)
		}
		log.Warn("smart review target failed", "attempt", attempts, "err", err)
		s.finish(r, out)
	}
}

func (s *Service) finish(r store.SmartReview, o store.ReviewOutcome) {
	if o.FinishedAt.IsZero() && o.State != "pending" {
		o.FinishedAt = s.now()
	}
	if o.Target == "" {
		o.Target = r.Target
	}
	if err := s.Store.FinishReview(r.ID, o); err != nil {
		s.log().Error("smart review outcome not stored", "review", r.ID, "err", err)
	}
}
