package smartreview

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/store"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Set(t time.Time) {
	c.mu.Lock()
	c.t = t
	c.mu.Unlock()
}

// script is a target that answers from a list, one entry per run; the last
// entry repeats.
type script struct {
	id    string
	steps []step
	cost  float64

	mu      sync.Mutex
	runs    int
	cur     int32
	peak    int32
	lastReq ai.Request
	reqs    []ai.Request
	hold    time.Duration
	// wait makes a run block until its context ends, as a target that hangs does.
	wait bool
}

type step struct {
	text   string
	err    error
	status string
}

func (s *script) ID() string          { return s.id }
func (s *script) Type() string        { return ai.TypeAnthropic }
func (s *script) AnswersInCall() bool { return true }
func (s *script) Run(ctx context.Context, req ai.Request) (ai.Answer, error) {
	n := atomic.AddInt32(&s.cur, 1)
	defer atomic.AddInt32(&s.cur, -1)
	for {
		p := atomic.LoadInt32(&s.peak)
		if n <= p || atomic.CompareAndSwapInt32(&s.peak, p, n) {
			break
		}
	}
	if s.hold > 0 {
		time.Sleep(s.hold)
	}
	if s.wait {
		<-ctx.Done()
		s.mu.Lock()
		s.runs++
		s.mu.Unlock()
		return ai.Answer{}, ctx.Err()
	}
	s.mu.Lock()
	i := s.runs
	s.runs++
	s.lastReq = req
	s.reqs = append(s.reqs, req)
	s.mu.Unlock()
	if i >= len(s.steps) {
		i = len(s.steps) - 1
	}
	st := s.steps[i]
	if st.status != "" {
		return ai.Answer{Status: st.status, Text: st.text}, nil
	}
	if st.err != nil {
		return ai.Answer{Status: ai.StatusFailed}, st.err
	}
	c := s.cost
	return ai.Answer{Status: ai.StatusOK, Text: st.text, CostUSD: &c, TokensIn: 1000, TokensOut: 200}, nil
}

func (s *script) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.runs
}

type env struct {
	db  *store.Store
	clk *clock
	tgt *script
	svc *Service
	rt  *ai.Router
}

func newEnv(t *testing.T, cap float64, share float64, tgt *script) *env {
	t.Helper()
	db := openStore(t)
	clk := &clock{t: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)}
	rt := ai.NewRouter(db)
	rt.Now = clk.Now
	rt.CapShare = func(string) float64 { return share }
	rt.Estimate = func(ai.TargetConfig) float64 { return 0.1 }
	rt.Set(ai.Routing{
		Targets: []ai.Entry{{Target: tgt, Cfg: ai.TargetConfig{ID: tgt.id, Type: ai.TypeAnthropic, Enabled: true, DailyCapUSD: cap}}},
		Tasks:   map[string][]string{Task: {tgt.id}, ai.TaskTriage: {tgt.id}},
	})
	svc := &Service{
		Store: db, Router: rt, Now: clk.Now, Poll: 5 * time.Millisecond,
		Model: func() string { return "sonnet" },
		Gather: func(node, component string) Inputs {
			score := 80
			return Inputs{Drive: Drive{Host: node, Component: component, Serial: "ABC123", Name: "sda"}, Score: &score}
		},
	}
	return &env{db: db, clk: clk, tgt: tgt, svc: svc, rt: rt}
}

func (e *env) addTest(t *testing.T, component string, started time.Time) int64 {
	t.Helper()
	id, _, err := e.db.InsertSmartTest(store.SmartTest{
		Node: "host1", Component: component, Serial: "ABC123", Device: "sda", Type: "long", RunID: "r",
		StartedAt: started, EndedAt: started.Add(8 * time.Hour), Result: "passed",
		Payload: []byte(`{"smartctl":{"model_name":"Example HDD"}}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.EnqueueReview(store.SmartReview{TestID: &id, Node: "host1", Component: component, Trigger: "test", CreatedAt: e.clk.Now()}); err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *env) reviews(t *testing.T, component string) []store.SmartReview {
	t.Helper()
	rs, err := e.db.SmartReviews(component, 0)
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

func TestOneAtATime(t *testing.T) {
	tgt := &script{id: "a", steps: []step{{text: goodReply}}, hold: 20 * time.Millisecond}
	e := newEnv(t, 0, 0, tgt)
	for i := 0; i < 4; i++ {
		e.addTest(t, "disk-abc123", time.Date(2026, 11, 1+i, 1, 0, 0, 0, time.UTC))
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.svc.Run(ctx); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		n := 0
		for _, r := range e.reviews(t, "disk-abc123") {
			if r.State == "done" {
				n++
			}
		}
		if n == 4 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if got := atomic.LoadInt32(&tgt.peak); got != 1 {
		t.Fatalf("peak concurrent reviews = %d, want 1", got)
	}
	if tgt.count() != 4 {
		t.Fatalf("target ran %d times, want 4", tgt.count())
	}
}

func TestRetryOnceOnBadReply(t *testing.T) {
	tgt := &script{id: "a", steps: []step{{text: "not json at all"}, {text: "still { not json"}}}
	e := newEnv(t, 0, 0, tgt)
	e.addTest(t, "disk-abc123", time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC))
	if !e.svc.Step(context.Background()) {
		t.Fatal("Step found no review")
	}
	if tgt.count() != 2 {
		t.Fatalf("target ran %d times, want 2 (one retry)", tgt.count())
	}
	second := tgt.reqs[1].Fields["bundle"].(string)
	if !strings.Contains(second, "not a JSON object") && !strings.Contains(second, "JSON") {
		t.Errorf("retry request does not carry the parse error:\n%s", second)
	}
	if strings.Contains(second, Instructions()) {
		t.Error("instructions are inside the bundle")
	}
	if ins, _ := tgt.reqs[1].Fields["instructions"].(string); ins != Instructions() {
		t.Error("instructions field missing on the retry")
	}
	r := e.reviews(t, "disk-abc123")[0]
	if r.State != "failed" || r.RawText != "still { not json" || r.Verdict != "" {
		t.Fatalf("review = state %q raw %q verdict %q, want failed with the second raw text", r.State, r.RawText, r.Verdict)
	}

	// A bad first reply and a good second one is a done review.
	tgt2 := &script{id: "a", steps: []step{{text: "oops"}, {text: goodReply}}}
	e2 := newEnv(t, 0, 0, tgt2)
	e2.addTest(t, "disk-abc123", time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC))
	e2.svc.Step(context.Background())
	// The verdict is computed: the test's report holds no counters, so watch.
	if r := e2.reviews(t, "disk-abc123")[0]; r.State != "done" || r.Verdict != "watch" {
		t.Fatalf("review after a good retry = %q %q", r.State, r.Verdict)
	}
}

func TestDeferredPastShare(t *testing.T) {
	tgt := &script{id: "a", steps: []step{{text: goodReply}}}
	// The daily cap is USD 10 and the share 0.5: USD 5 for reviews, of
	// which USD 4.95 is spent. A review is estimated at USD 0.1.
	e := newEnv(t, 10, 0.5, tgt)
	day := e.clk.Now().Format("2006-01-02")
	if err := e.db.AddSpend(day, "a", Task, 4.95, 0, 0); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		e.addTest(t, "disk-abc"+string(rune('a'+i)), time.Date(2026, 11, 28, 1, i, 0, 0, time.UTC))
	}
	for e.svc.Step(context.Background()) {
	}
	if tgt.count() != 0 {
		t.Fatalf("target ran %d times past the share, want 0", tgt.count())
	}
	next := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 8; i++ {
		r := e.reviews(t, "disk-abc"+string(rune('a'+i)))[0]
		if r.State != "deferred" || !r.NotBefore.Equal(next) {
			t.Fatalf("review %d = state %q not_before %v, want deferred until %v", i, r.State, r.NotBefore, next)
		}
	}
	// Issue triage keeps its budget.
	if _, id, err := e.rt.Run(context.Background(), ai.TaskTriage, ai.Request{Kind: ai.KindTriage}); err != nil || id != "a" {
		t.Fatalf("triage after the burst: target %q, err %v", id, err)
	}
	// The next UTC day the deferred reviews run.
	e.clk.Set(next.Add(time.Minute))
	for e.svc.Step(context.Background()) {
	}
	for i := 0; i < 8; i++ {
		if r := e.reviews(t, "disk-abc"+string(rune('a'+i)))[0]; r.State != "done" {
			t.Fatalf("review %d is %q on the next day, want done", i, r.State)
		}
	}
}

func TestTargetErrorRetriedLater(t *testing.T) {
	tgt := &script{id: "a", steps: []step{{err: errors.New("usage limit reached")}}}
	e := newEnv(t, 0, 0, tgt)
	e.addTest(t, "disk-abc123", time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC))
	start := e.clk.Now()

	e.svc.Step(context.Background())
	r := e.reviews(t, "disk-abc123")[0]
	if r.State != "pending" || r.Attempts != 1 || !r.NotBefore.Equal(start.Add(time.Hour)) {
		t.Fatalf("after one error: state %q attempts %d not_before %v, want pending 1 %v", r.State, r.Attempts, r.NotBefore, start.Add(time.Hour))
	}
	if tgt.count() != 1 {
		t.Fatalf("a target error was retried at once (%d runs): it is not a bad reply", tgt.count())
	}
	if e.svc.Step(context.Background()) {
		t.Fatal("review started before its not_before")
	}

	e.clk.Set(start.Add(time.Hour))
	e.svc.Step(context.Background())
	if r := e.reviews(t, "disk-abc123")[0]; r.State != "pending" || r.Attempts != 2 {
		t.Fatalf("after two errors: %q %d", r.State, r.Attempts)
	}
	e.clk.Set(start.Add(2 * time.Hour))
	e.svc.Step(context.Background())
	r = e.reviews(t, "disk-abc123")[0]
	if r.State != "failed" || r.Attempts != 3 {
		t.Fatalf("after three errors: state %q attempts %d, want failed 3", r.State, r.Attempts)
	}
	if tgt.count() != 3 {
		t.Fatalf("target ran %d times, want 3", tgt.count())
	}
}

func TestNoTargetsKeepsPending(t *testing.T) {
	tgt := &script{id: "a", steps: []step{{text: goodReply}}}
	e := newEnv(t, 0, 0, tgt)
	e.rt.Set(ai.Routing{})
	e.addTest(t, "disk-abc123", time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC))
	start := e.clk.Now()
	e.svc.Step(context.Background())
	r := e.reviews(t, "disk-abc123")[0]
	if r.State != "pending" || r.Attempts != 0 || !r.NotBefore.Equal(start.Add(time.Hour)) {
		t.Fatalf("no target: state %q attempts %d not_before %v, want pending 0 +1h", r.State, r.Attempts, r.NotBefore)
	}
}

func TestScoreDrop15(t *testing.T) {
	tgt := &script{id: "a", steps: []step{{text: goodReply}}}
	e := newEnv(t, 0, 0, tgt)
	e.addTest(t, "disk-abc123", time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC))
	e.svc.Step(context.Background()) // reviewed at a score of 80
	count := func(trigger string) int {
		n := 0
		for _, r := range e.reviews(t, "disk-abc123") {
			if r.Trigger == trigger {
				n++
			}
		}
		return n
	}
	// A recent review of any trigger blocks a score_drop review.
	e.svc.OnScore("host1", "disk-abc123", 40, e.clk.Now())
	if count("score_drop") != 0 {
		t.Fatal("a drop right after a test review queued a review")
	}
	e.clk.Set(e.clk.Now().Add(8 * 24 * time.Hour))
	now := e.clk.Now()
	e.svc.OnScore("host1", "disk-abc123", 66, now) // drop of 14
	if count("score_drop") != 0 {
		t.Fatal("a drop of 14 queued a review")
	}
	e.svc.OnScore("host1", "disk-abc123", 65, now) // drop of 15
	if count("score_drop") != 1 {
		t.Fatalf("a drop of 15 queued %d reviews, want 1", count("score_drop"))
	}
	e.svc.Step(context.Background())
	e.svc.OnScore("host1", "disk-abc123", 40, now.Add(24*time.Hour))
	if count("score_drop") != 1 {
		t.Fatalf("a second drop within 7 days queued a review (%d)", count("score_drop"))
	}
	e.clk.Set(now.Add(8 * 24 * time.Hour))
	e.svc.OnScore("host1", "disk-abc123", 40, e.clk.Now())
	if count("score_drop") != 2 {
		t.Fatalf("a drop after 7 days queued %d reviews in total, want 2", count("score_drop"))
	}
}

// The score at the last review is stored with the review, so a new service
// still knows it, and a disk that was never reviewed has no baseline.
func TestScoreBaselineSurvivesRestart(t *testing.T) {
	tgt := &script{id: "a", steps: []step{{text: goodReply}}}
	e := newEnv(t, 0, 0, tgt)
	e.svc.OnScore("host1", "disk-abc123", 10, e.clk.Now())
	if len(e.reviews(t, "disk-abc123")) != 0 {
		t.Fatal("a never-reviewed disk queued a review")
	}
	e.addTest(t, "disk-abc123", time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC))
	e.svc.Step(context.Background())
	if r := e.reviews(t, "disk-abc123")[0]; r.Score == nil || *r.Score != 80 {
		t.Fatalf("review score = %v, want 80", r.Score)
	}
	e.clk.Set(e.clk.Now().Add(8 * 24 * time.Hour))
	svc2 := &Service{Store: e.db, Router: e.rt, Now: e.clk.Now}
	svc2.OnScore("host1", "disk-abc123", 60, e.clk.Now())
	if len(e.reviews(t, "disk-abc123")) != 2 {
		t.Fatal("the restarted service did not see the old baseline")
	}
}

// A review that did not finish leaves no baseline behind.
func TestScoreOnlyOnDone(t *testing.T) {
	tgt := &script{id: "a", steps: []step{{err: errors.New("boom")}}}
	e := newEnv(t, 0, 0, tgt)
	e.addTest(t, "disk-abc123", time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC))
	e.svc.Step(context.Background())
	if r := e.reviews(t, "disk-abc123")[0]; r.Score != nil {
		t.Fatalf("a pending review has score %d", *r.Score)
	}
}

func TestResumeAfterRestart(t *testing.T) {
	tgt := &script{id: "a", steps: []step{{text: goodReply}}}
	e := newEnv(t, 0, 0, tgt)
	e.addTest(t, "disk-abc123", time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC))
	id, err := e.svc.Manual("disk-abc123", "admin")
	if err != nil || id == 0 {
		t.Fatalf("Manual = %d, %v", id, err)
	}
	// A new service on the same store, as after a restart.
	svc2 := &Service{Store: e.db, Router: e.rt, Now: e.clk.Now, Poll: 5 * time.Millisecond, Gather: e.svc.Gather, Model: e.svc.Model}
	for svc2.Step(context.Background()) {
	}
	for _, r := range e.reviews(t, "disk-abc123") {
		if r.State != "done" {
			t.Fatalf("review %d is %q after the restart, want done", r.ID, r.State)
		}
	}
	if tgt.count() != 2 {
		t.Fatalf("target ran %d times, want 2", tgt.count())
	}
	m, _ := e.db.SmartReviews("disk-abc123", 0)
	found := false
	for _, r := range m {
		found = found || (r.ID == id && r.Trigger == "manual")
	}
	if !found {
		t.Error("manual review not stored with trigger manual")
	}
}

func TestSpendTaskSmartReview(t *testing.T) {
	tgt := &script{id: "a", steps: []step{{text: goodReply}}, cost: 0.02}
	e := newEnv(t, 0, 0, tgt)
	e.addTest(t, "disk-abc123", time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC))
	e.svc.Step(context.Background())
	day := e.clk.Now().Format("2006-01-02")
	total, byTask, err := e.db.SpendDay(day, "a")
	if err != nil || total != 0.02 || byTask["smart-review"] != 0.02 {
		t.Fatalf("spend = %v %v %v, want USD 0.02 under smart-review", total, byTask, err)
	}
	r := e.reviews(t, "disk-abc123")[0]
	if r.CostUSD != 0.02 || r.Tokens != 1200 || r.Target != "a" || r.Verdict != "watch" {
		t.Fatalf("review = cost %v tokens %d target %q verdict %q", r.CostUSD, r.Tokens, r.Target, r.Verdict)
	}
}

func TestGateStatusesRetriedLater(t *testing.T) {
	for name, tgt := range map[string]*script{
		"usage-limit": {id: "a", steps: []step{{status: "usage-limit", text: "limit"}}},
		"timeout":     {id: "a", wait: true},
	} {
		e := newEnv(t, 0, 0, tgt)
		e.rt.Set(ai.Routing{
			Targets: []ai.Entry{{Target: tgt, Cfg: ai.TargetConfig{ID: "a", Type: ai.TypeAnthropic, Enabled: true, Timeout: 30 * time.Millisecond}}},
			Tasks:   map[string][]string{Task: {"a"}},
		})
		e.addTest(t, "disk-abc123", time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC))
		start := e.clk.Now()
		e.svc.Step(context.Background())
		r := e.reviews(t, "disk-abc123")[0]
		if r.State != "pending" || r.Attempts != 1 || !r.NotBefore.Equal(start.Add(time.Hour)) {
			t.Fatalf("%s: state %q attempts %d not_before %v, want pending 1 +1h", name, r.State, r.Attempts, r.NotBefore)
		}
		if e.svc.Step(context.Background()) {
			t.Fatalf("%s: retried at once", name)
		}
	}
}

func TestInterruptedReviewFinishedByNewService(t *testing.T) {
	tgt := &script{id: "a", wait: true}
	e := newEnv(t, 0, 0, tgt)
	e.addTest(t, "disk-abc123", time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC))
	start := e.clk.Now()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.svc.Step(ctx); close(done) }()
	for tgt.count() == 0 && atomic.LoadInt32(&tgt.cur) == 0 {
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	r := e.reviews(t, "disk-abc123")[0]
	if r.State != "pending" || r.Attempts != 0 {
		t.Fatalf("interrupted review: state %q attempts %d, want pending 0", r.State, r.Attempts)
	}
	good := &script{id: "a", steps: []step{{text: goodReply}}}
	e.rt.Set(ai.Routing{
		Targets: []ai.Entry{{Target: good, Cfg: ai.TargetConfig{ID: "a", Type: ai.TypeAnthropic, Enabled: true}}},
		Tasks:   map[string][]string{Task: {"a"}},
	})
	svc2 := &Service{Store: e.db, Router: e.rt, Now: e.clk.Now, Gather: e.svc.Gather}
	if svc2.Step(context.Background()) {
		t.Fatal("the claimed review was offered again at once")
	}
	e.clk.Set(start.Add(time.Hour))
	svc2.Step(context.Background())
	if r := e.reviews(t, "disk-abc123")[0]; r.State != "done" {
		t.Fatalf("after the claim passed: %q, want done", r.State)
	}
}

func TestMixedCappedAndFailedIsTargetError(t *testing.T) {
	db := openStore(t)
	clk := &clock{t: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)}
	capped := &script{id: "a", steps: []step{{text: goodReply}}}
	bad := &script{id: "b", steps: []step{{err: errors.New("boom")}}}
	if err := db.AddSpend(clk.Now().Format("2006-01-02"), "a", Task, 4.95, 0, 0); err != nil {
		t.Fatal(err)
	}
	rt := ai.NewRouter(db)
	rt.Now = clk.Now
	rt.CapShare = func(string) float64 { return 0.5 }
	rt.Estimate = func(ai.TargetConfig) float64 { return 0.1 }
	rt.Set(ai.Routing{
		Targets: []ai.Entry{
			{Target: capped, Cfg: ai.TargetConfig{ID: "a", Type: ai.TypeAnthropic, Enabled: true, DailyCapUSD: 10}},
			{Target: bad, Cfg: ai.TargetConfig{ID: "b", Type: ai.TypeAnthropic, Enabled: true}},
		},
		Tasks: map[string][]string{Task: {"a", "b"}},
	})
	e := &env{db: db, clk: clk, svc: &Service{Store: db, Router: rt, Now: clk.Now}}
	e.addTest(t, "disk-abc123", time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC))
	e.svc.Step(context.Background())
	r := e.reviews(t, "disk-abc123")[0]
	if r.State != "pending" || r.Attempts != 1 || !r.NotBefore.Equal(clk.Now().Add(time.Hour)) {
		t.Fatalf("mixed: state %q attempts %d not_before %v, want pending 1 +1h", r.State, r.Attempts, r.NotBefore)
	}
}

func TestCostAddsUpAcrossAttempts(t *testing.T) {
	tgt := &script{id: "a", cost: 0.02, steps: []step{{text: "bad reply"}, {err: errors.New("boom")}, {text: goodReply}}}
	e := newEnv(t, 0, 0, tgt)
	e.addTest(t, "disk-abc123", time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC))
	start := e.clk.Now()
	e.svc.Step(context.Background()) // paid bad reply, then the retry errors
	e.clk.Set(start.Add(time.Hour))
	e.svc.Step(context.Background()) // good reply
	r := e.reviews(t, "disk-abc123")[0]
	if r.State != "done" || r.CostUSD != 0.04 || r.Tokens != 2400 {
		t.Fatalf("review = %q cost %v tokens %d, want done 0.04 2400", r.State, r.CostUSD, r.Tokens)
	}
}

// A review whose outcome cannot be written is not run in a loop.
type failingFinish struct{ Store }

func (failingFinish) FinishReview(int64, store.ReviewOutcome) error { return errors.New("disk full") }

func TestUnstoredOutcomeDoesNotLoop(t *testing.T) {
	tgt := &script{id: "a", steps: []step{{text: goodReply}}}
	e := newEnv(t, 0, 0, tgt)
	e.svc.Store = failingFinish{e.db}
	e.addTest(t, "disk-abc123", time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC))
	if e.svc.Step(context.Background()) {
		t.Fatal("Step reported success though the outcome was not stored")
	}
	if e.svc.Step(context.Background()) || tgt.count() != 1 {
		t.Fatalf("the review ran again at once (%d runs)", tgt.count())
	}
}

func TestBundleFillsFirmwareAndArrayFromPayload(t *testing.T) {
	tgt := &script{id: "a", steps: []step{{text: goodReply}}}
	e := newEnv(t, 0, 0, tgt)
	payload := `{"smartctl":{"firmware_version":"FW12"},"arrays":[{"name":"md0","level":"raid1","state":"degraded","sync_action":"resync","members":[{"device":"sdb","serial":"XYZ789"}]}]}`
	id, _, _ := e.db.InsertSmartTest(store.SmartTest{Node: "host1", Component: "disk-abc123", Serial: "ABC123", Type: "long",
		StartedAt: time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC), EndedAt: time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC), Result: "passed", Payload: []byte(payload)})
	e.db.EnqueueReview(store.SmartReview{TestID: &id, Node: "host1", Component: "disk-abc123", Trigger: "test", CreatedAt: e.clk.Now()})
	e.svc.Step(context.Background())
	b := tgt.lastReq.Fields["bundle"].(string)
	for _, want := range []string{"FW12", "md0 (level raid1, state degraded, sync action resync)", "XYZ789"} {
		if !strings.Contains(b, want) {
			t.Errorf("bundle lacks %q:\n%s", want, b)
		}
	}
}

func TestOnFinishedHookGetsDoneAndFailed(t *testing.T) {
	tgt := &script{id: "a", steps: []step{{text: goodReply}, {text: "not json"}, {text: "not json"}}}
	e := newEnv(t, 0, 0, tgt)
	var got []store.SmartReview
	e.svc.OnFinished = func(r store.SmartReview) { got = append(got, r) }
	e.addTest(t, "disk-abc123", time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC))
	e.addTest(t, "disk-abc123", time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC))
	e.svc.Step(context.Background())
	e.svc.Step(context.Background())
	if len(got) != 2 || got[0].State != "done" || got[0].Verdict == "" || got[0].Node != "host1" || got[1].State != "failed" || got[1].Component != "disk-abc123" {
		t.Fatalf("hook calls %+v", got)
	}
}

// A review asked for after the test's own review failed retries that review,
// linked to the test, instead of queueing an unlinked one.
func TestManualRetriesFailedTestReview(t *testing.T) {
	tgt := &script{id: "a", steps: []step{{text: "not json"}, {text: "not json"}, {text: goodReply}}}
	e := newEnv(t, 0, 0, tgt)
	tid := e.addTest(t, "disk-abc123", time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC))
	e.svc.Step(context.Background())
	revs, _ := e.db.SmartReviews("disk-abc123", 0)
	if len(revs) != 1 || revs[0].State != "failed" {
		t.Fatalf("setup: %+v", revs)
	}
	id, err := e.svc.Manual("disk-abc123", "admin")
	if err != nil || id != revs[0].ID {
		t.Fatalf("manual = %d %v, want the failed review %d", id, err, revs[0].ID)
	}
	e.svc.Step(context.Background())
	revs, _ = e.db.SmartReviews("disk-abc123", 0)
	if len(revs) != 1 || revs[0].State != "done" || revs[0].TestID == nil || *revs[0].TestID != tid {
		t.Fatalf("after retry: %+v", revs)
	}
	// With a done review of the newest test, a request is an ordinary manual review.
	id2, err := e.svc.Manual("disk-abc123", "admin")
	if err != nil || id2 == id {
		t.Fatalf("second manual = %d %v", id2, err)
	}
	r, _, _ := e.db.LatestReview("disk-abc123")
	if r.ID != id2 || r.TestID != nil || r.Trigger != TriggerManual {
		t.Fatalf("plain manual review %+v", r)
	}
}

// A judged long test with no review at all gets a manual review linked to it.
func TestManualLinksUnreviewedTest(t *testing.T) {
	tgt := &script{id: "a", steps: []step{{text: goodReply}}}
	e := newEnv(t, 0, 0, tgt)
	tid, _, err := e.db.InsertSmartTest(store.SmartTest{Node: "host1", Component: "disk-abc123", Serial: "ABC123", Device: "sda", Type: "long", RunID: "r",
		StartedAt: time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC), EndedAt: time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC), Result: "passed"})
	if err != nil {
		t.Fatal(err)
	}
	id, err := e.svc.Manual("disk-abc123", "admin")
	if err != nil {
		t.Fatal(err)
	}
	r, _, _ := e.db.LatestReview("disk-abc123")
	if r.ID != id || r.TestID == nil || *r.TestID != tid || r.Trigger != TriggerManual {
		t.Fatalf("review %+v", r)
	}
}
