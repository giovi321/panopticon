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
	LatestReview(component string) (store.SmartReview, bool, error)
	LastScoredReview(component string) (store.SmartReview, bool, error)
	ClaimReview(id int64, notBefore time.Time) error
	RequeueFailedReview(id int64, now time.Time) (bool, error)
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
	// OnFinished, when set, is called after a review is stored as done or
	// failed, with the review as stored (node, component, state, verdict,
	// confidence, summary, ids). Items.WriteVerdict is the usual hook.
	OnFinished func(store.SmartReview)

	mu       sync.Mutex
	noTarget bool // the missing target is logged once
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
	return s.process(ctx, r) && ctx.Err() == nil
}

// OnScore is told each time a disk's health score is computed. It queues a
// score_drop review when the score is ScoreDrop points or more below the score
// at the disk's last done review, and the disk has had no review of any kind
// in the last 7 days. A disk that was never reviewed has no baseline and
// queues nothing.
func (s *Service) OnScore(node, component string, score float64, now time.Time) {
	sc := int(score + 0.5)
	last, ok, err := s.Store.LastScoredReview(component)
	if err != nil {
		s.log().Error("smart reviews unreadable", "component", component, "err", err)
		return
	}
	if !ok || last.Score == nil || sc > *last.Score-ScoreDrop {
		return
	}
	newest, ok, err := s.Store.LatestReview(component)
	if err != nil {
		s.log().Error("smart reviews unreadable", "component", component, "err", err)
		return
	}
	if ok && now.Sub(newest.CreatedAt) < ScoreDropEvery {
		return
	}
	if _, err := s.Store.EnqueueReview(store.SmartReview{Node: node, Component: component, Trigger: TriggerScoreDrop, CreatedAt: now}); err != nil {
		s.log().Error("smart review not queued", "component", component, "err", err)
		return
	}
	s.poke()
}

// Manual queues a review of a disk on request and returns its id. A manual
// review of the disk that is still waiting is returned instead of a second one.
// When the newest passed or failed long test of the disk has a failed review
// or none, the request reviews that test: the failed review is queued again,
// or a new review is linked to it, so the test counts toward the first cycle.
func (s *Service) Manual(component, actor string) (int64, error) {
	revs, err := s.Store.SmartReviews(component, 0)
	if err != nil {
		return 0, err
	}
	if id, ok, err := s.reviewLatestTest(component, revs, actor); err != nil || ok {
		return id, err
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

// reviewLatestTest handles a manual request for a disk whose newest judged
// long test has a failed review or none. ok is false when the request is an
// ordinary manual review.
func (s *Service) reviewLatestTest(component string, revs []store.SmartReview, actor string) (int64, bool, error) {
	tests, err := s.Store.SmartTests(store.SmartTestFilter{Component: component, Type: "long", Limit: 20})
	if err != nil {
		return 0, false, err
	}
	var t *store.SmartTest
	for i := range tests {
		if tests[i].Result == "passed" || tests[i].Result == "failed" {
			t = &tests[i]
			break
		}
	}
	if t == nil {
		return 0, false, nil
	}
	for _, r := range revs {
		if r.TestID == nil || *r.TestID != t.ID {
			continue
		}
		switch r.State {
		case "failed":
			ok, err := s.Store.RequeueFailedReview(r.ID, s.now())
			if err != nil || !ok {
				return 0, false, err
			}
			s.log().Info("smart review of a test queued again", "component", component, "by", actor, "review", r.ID, "test", t.ID)
			s.poke()
			return r.ID, true, nil
		default:
			// Done, or still on its way: the request is an ordinary manual review.
			return 0, false, nil
		}
	}
	tid := t.ID
	id, err := s.Store.EnqueueReview(store.SmartReview{TestID: &tid, Node: t.Node, Component: component, Trigger: TriggerManual, CreatedAt: s.now()})
	if err != nil {
		return 0, false, err
	}
	s.log().Info("smart review of a test requested", "component", component, "by", actor, "review", id, "test", t.ID)
	s.poke()
	return id, true, nil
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
	switch {
	case test != nil:
		// The arrays in a test's report are taken only from the drive's
		// newest test, the one just finished; an older report would bring
		// back members and states that changed since (a swapped disk, a
		// past rebuild). The storage layout stands for the current state.
		fillFromPayload(&bi, test.Payload, len(tests) == 0 || tests[0].ID == test.ID)
	case len(tests) > 0:
		fillFromPayload(&bi, tests[0].Payload, false)
	}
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
					m.LatestTest, m.LatestTestType = ts[0].Result, ts[0].Type
				}
			}
			if m.BaseVerdict == "" {
				// The partner's base verdict, never its final one: a final
				// verdict may have been raised because of this drive. A review
				// stored before base verdicts were kept leaves it unknown.
				if rs, err := s.Store.SmartReviews(m.Component, 10); err == nil {
					for _, p := range rs {
						if p.State == "done" && p.Verdict != "" {
							m.BaseVerdict = p.BaseVerdict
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

// run is the state of a review while it is being run.
type run struct {
	cost   float64
	tokens int64
	raw    string
	target string
}

// process runs one review and writes its outcome. It reports whether the
// outcome was stored. The review is claimed first (its not_before moves an
// hour on), so a review whose run is cut short, or whose outcome cannot be
// written, is not offered again at once.
func (s *Service) process(ctx context.Context, r store.SmartReview) bool {
	log := s.log().With("review", r.ID, "component", r.Component)
	if err := s.Store.ClaimReview(r.ID, s.now().Add(RetryAfter)); err != nil {
		log.Error("smart review not claimed", "err", err)
		return false
	}
	bi, _, err := s.input(r)
	if err != nil {
		log.Error("smart review inputs unreadable", "err", err)
		return false
	}
	decision := Decide(bi)
	bi.Decision = &decision
	bundle, err := BuildBundle(bi)
	if err != nil {
		return s.finish(r, store.ReviewOutcome{State: "failed", Summary: "The review bundle could not be built: " + err.Error(), Attempts: r.Attempts + 1})
	}

	st := run{cost: r.CostUSD, tokens: r.Tokens}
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
				return false // stopping: the review waits out its claim
			}
			return s.handleRunError(r, err, st)
		}
		s.mu.Lock()
		s.noTarget = false
		s.mu.Unlock()
		st.target, st.raw = id, ans.Text
		if ans.CostUSD != nil {
			st.cost += *ans.CostUSD
		}
		st.tokens += ans.TokensIn + ans.TokensOut
		verdict, parseErr = ParseReply(ans.Text)
		if parseErr == nil {
			break
		}
		log.Warn("smart review reply did not parse", "try", try+1, "err", parseErr)
	}
	out := store.ReviewOutcome{Target: st.target, RawText: st.raw, CostUSD: st.cost, Tokens: st.tokens, Attempts: r.Attempts + 1}
	if parseErr != nil {
		out.State = "failed"
		out.Summary = "The reply could not be read: " + parseErr.Error()
		return s.finish(r, out)
	}
	if verdict.BaseVerdict != decision.Base || verdict.Verdict != decision.Verdict || verdict.ArrayRisk != decision.ArrayRisk {
		log.Warn("smart review reply changed the computed verdict; the computed one is kept",
			"reply_base", verdict.BaseVerdict, "reply_verdict", verdict.Verdict, "reply_array_risk", verdict.ArrayRisk,
			"base", decision.Base, "verdict", decision.Verdict, "array_risk", decision.ArrayRisk)
	}
	// The verdict is the rules' and never the model's.
	verdict.BaseVerdict, verdict.Verdict, verdict.ArrayRisk = decision.Base, decision.Verdict, decision.ArrayRisk
	reasons, _ := json.Marshal(append([]Reason{}, verdict.Reasons...))
	actions, _ := json.Marshal(append([]string{}, verdict.Actions...))
	out.State, out.Verdict, out.Confidence, out.Summary = "done", verdict.Verdict, verdict.Confidence, verdict.Summary
	out.BaseVerdict = verdict.BaseVerdict
	out.ArrayRisk, out.Reasons, out.Actions = verdict.ArrayRisk, reasons, actions
	out.Score = bi.Score
	return s.finish(r, out)
}

func (s *Service) handleRunError(r store.SmartReview, err error, st run) bool {
	now := s.now()
	log := s.log().With("review", r.ID, "component", r.Component)
	base := store.ReviewOutcome{Target: st.target, RawText: st.raw, CostUSD: st.cost, Tokens: st.tokens}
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
		base.State, base.Attempts, base.NotBefore = "pending", r.Attempts, now.Add(RetryAfter)
	case errors.As(err, &re) && re.Capped:
		log.Info("smart review deferred to the next UTC day", "why", err.Error())
		base.State, base.Attempts, base.NotBefore = "deferred", r.Attempts, nextUTCMidnight(now)
	default:
		attempts := r.Attempts + 1
		base.Attempts = attempts
		if attempts >= MaxAttempts {
			base.State = "failed"
			base.Summary = "No target answered after " + fmt.Sprint(attempts) + " tries: " + strings.TrimSpace(err.Error())
		} else {
			base.State = "pending"
			base.NotBefore = now.Add(RetryAfter)
		}
		log.Warn("smart review target failed", "attempt", attempts, "err", err)
	}
	return s.finish(r, base)
}

func (s *Service) finish(r store.SmartReview, o store.ReviewOutcome) bool {
	if o.FinishedAt.IsZero() && o.State != "pending" {
		o.FinishedAt = s.now()
	}
	if o.Target == "" {
		o.Target = r.Target
	}
	if err := s.Store.FinishReview(r.ID, o); err != nil {
		s.log().Error("smart review outcome not stored", "review", r.ID, "err", err)
		return false
	}
	if s.OnFinished != nil && (o.State == "done" || o.State == "failed") {
		r.State, r.Verdict, r.Confidence, r.Summary = o.State, o.Verdict, o.Confidence, o.Summary
		s.OnFinished(r)
	}
	return true
}

// payloadInfo is the part of a stored test payload the bundle fills from.
type payloadInfo struct {
	Smartctl struct {
		Firmware string `json:"firmware_version"`
	} `json:"smartctl"`
	Arrays []struct {
		Name       string `json:"name"`
		Level      string `json:"level"`
		State      string `json:"state"`
		SyncAction string `json:"sync_action"`
		Members    []struct {
			Device string `json:"device"`
			Serial string `json:"serial"`
		} `json:"members"`
	} `json:"arrays"`
}

// fillFromPayload sets the firmware from the agent's payload and, when
// arrays is true, the arrays' level, state, sync action and members; the
// layout's values stay where the payload says nothing.
func fillFromPayload(bi *BundleInput, payload []byte, arrays bool) {
	if len(payload) == 0 {
		return
	}
	var p payloadInfo
	if json.Unmarshal(payload, &p) != nil {
		return
	}
	if bi.Drive.Firmware == "" {
		bi.Drive.Firmware = p.Smartctl.Firmware
	}
	if !arrays {
		return
	}
	for _, a := range p.Arrays {
		if a.Name == "" {
			continue
		}
		gi := -1
		for i := range bi.Groups {
			if bi.Groups[i].Name == a.Name {
				gi = i
			}
		}
		if gi < 0 {
			bi.Groups = append(bi.Groups, Group{Name: a.Name})
			gi = len(bi.Groups) - 1
		}
		g := &bi.Groups[gi]
		if a.Level != "" {
			g.Level = a.Level
		}
		if a.State != "" {
			g.State = a.State
		}
		if a.SyncAction != "" {
			g.SyncAction = a.SyncAction
		}
		for _, m := range a.Members {
			have := false
			for _, e := range g.Members {
				have = have || (m.Serial != "" && e.Serial == m.Serial) || (m.Serial == "" && e.Device == m.Device)
			}
			if !have {
				g.Members = append(g.Members, Member{Device: m.Device, Serial: m.Serial})
			}
		}
	}
}
