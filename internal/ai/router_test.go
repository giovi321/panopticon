package ai

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func init() {
	RegisterTask(TaskSmartReview, TaskOptions{NeedsAnswerInCall: true, CapShareKey: "ai.tasks.smart-review.cap_share"})
}

type memSpend struct {
	mu    sync.Mutex
	spent map[string]map[string]float64
	runs  []string
}

func newSpend() *memSpend { return &memSpend{spent: map[string]map[string]float64{}} }

func (m *memSpend) set(target, task string, usd float64) {
	if m.spent[target] == nil {
		m.spent[target] = map[string]float64{}
	}
	m.spent[target][task] = usd
}

func (m *memSpend) AddSpend(_, target, task string, usd float64, _, _ int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.spent[target] == nil {
		m.spent[target] = map[string]float64{}
	}
	m.spent[target][task] += usd
	m.runs = append(m.runs, target+"/"+task)
	return nil
}

func (m *memSpend) SpendDay(_, target string) (float64, map[string]float64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out, total := map[string]float64{}, 0.0
	for k, v := range m.spent[target] {
		out[k] = v
		total += v
	}
	return total, out, nil
}

type fakeTarget struct {
	id     string
	inCall bool
	ans    Answer
	err    error
	runs   int
}

func (f *fakeTarget) ID() string          { return f.id }
func (f *fakeTarget) Type() string        { return TypeAnthropic }
func (f *fakeTarget) AnswersInCall() bool { return f.inCall }
func (f *fakeTarget) Run(context.Context, Request) (Answer, error) {
	f.runs++
	return f.ans, f.err
}

func ok(text string, cost float64) Answer {
	return Answer{Status: StatusOK, Text: text, CostUSD: &cost}
}

func entry(f *fakeTarget, cap float64) Entry {
	return Entry{Target: f, Cfg: TargetConfig{ID: f.id, Type: TypeAnthropic, Enabled: true, DailyCapUSD: cap}}
}

func newRouter(sp *memSpend, share float64, es ...Entry) (*Router, map[string][]string) {
	r := NewRouter(sp)
	r.Now = func() time.Time { return time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC) }
	r.CapShare = func(string) float64 { return share }
	var ids []string
	for _, e := range es {
		ids = append(ids, e.Cfg.ID)
	}
	tasks := map[string][]string{TaskTriage: ids, TaskSmartReview: ids}
	r.Set(Routing{Targets: es, Tasks: tasks})
	return r, tasks
}

func TestRouterFallsThrough(t *testing.T) {
	for name, first := range map[string]error{
		"refused": &StatusError{Status: StatusRefused},
		"busy":    &StatusError{Status: StatusBusy},
		"error":   errors.New("boom"),
	} {
		a := &fakeTarget{id: "a", inCall: true, err: first}
		b := &fakeTarget{id: "b", inCall: true, ans: ok("done", 0.25)}
		sp := newSpend()
		r, _ := newRouter(sp, 0, entry(a, 0), entry(b, 0))
		ans, id, err := r.Run(context.Background(), TaskTriage, Request{Kind: KindTriage})
		if err != nil || id != "b" || ans.Text != "done" {
			t.Fatalf("%s: got %q %q %v", name, ans.Text, id, err)
		}
		if len(sp.runs) != 2 {
			t.Errorf("%s: spend recorded for %v, want both runs (error or not)", name, sp.runs)
		}
		if sp.spent["b"][TaskTriage] != 0.25 {
			t.Errorf("%s: spend of b = %v", name, sp.spent["b"])
		}
	}
}

func TestRouterAllFailListsReasons(t *testing.T) {
	a := &fakeTarget{id: "a", inCall: true, err: errors.New("down")}
	r, _ := newRouter(newSpend(), 0, entry(a, 0))
	_, _, err := r.Run(context.Background(), TaskTriage, Request{})
	var re *RunError
	if !errors.As(err, &re) || re.Error() != "a: down" {
		t.Fatalf("err = %v", err)
	}
	if _, _, err := NewRouter(newSpend()).Run(context.Background(), TaskTriage, Request{}); !errors.Is(err, ErrNoTargets) {
		t.Errorf("no routing: %v", err)
	}
}

func TestRouterDeferred(t *testing.T) {
	a := &fakeTarget{id: "a", err: ErrDeferred}
	b := &fakeTarget{id: "b", inCall: true, ans: ok("x", 0)}
	r, _ := newRouter(newSpend(), 0, entry(a, 0), entry(b, 0))
	_, id, err := r.Run(context.Background(), TaskTriage, Request{})
	if !errors.Is(err, ErrDeferred) || id != "a" || b.runs != 0 {
		t.Fatalf("id %q err %v b ran %d", id, err, b.runs)
	}
	// smart-review needs the answer in the call: the deferred target is skipped.
	_, id, err = r.Run(context.Background(), TaskSmartReview, Request{})
	if err != nil || id != "b" {
		t.Fatalf("smart-review: %q %v", id, err)
	}
	if got := r.TaskTargets(TaskSmartReview); len(got) != 1 || got[0] != "b" {
		t.Errorf("TaskTargets smart-review = %v", got)
	}
	if got := r.TaskTargets(TaskTriage); len(got) != 2 {
		t.Errorf("TaskTargets triage = %v", got)
	}
}

// Two tasks spend on one target on one day: the cap is checked against the sum.
func TestCapSummedAcrossTasks(t *testing.T) {
	sp := newSpend()
	sp.set("a", TaskTriage, 1.5)
	sp.set("a", TaskSmartReview, 0.5)
	a := &fakeTarget{id: "a", inCall: true, ans: ok("x", 0.1)}
	b := &fakeTarget{id: "b", inCall: true, ans: ok("from b", 0)}
	r, _ := newRouter(sp, 0, entry(a, 2.0), entry(b, 0))
	for _, task := range []string{TaskTriage, TaskSmartReview} {
		_, id, err := r.Run(context.Background(), task, Request{})
		if err != nil || id != "b" {
			t.Fatalf("%s: ran on %q (%v), want b", task, id, err)
		}
	}
	if a.runs != 0 {
		t.Errorf("target over its cap was started %d times", a.runs)
	}
}

// A run that would carry the day past the cap is not started.
func TestCapEstimateStopsRun(t *testing.T) {
	sp := newSpend()
	sp.set("a", TaskTriage, 1.5)
	a := &fakeTarget{id: "a", inCall: true, ans: ok("x", 0)}
	e := entry(a, 2.0)
	e.Cfg.API = &APIConfig{TokensPerRun: 100000, InUSDPerMTok: 5, OutUSDPerMTok: 25} // up to USD 2.50 a run
	r, _ := newRouter(sp, 0, e)
	if _, _, err := r.Run(context.Background(), TaskTriage, Request{}); err == nil || a.runs != 0 {
		t.Fatalf("started a run that could pass the cap: err %v runs %d", err, a.runs)
	}
	e.Cfg.API.TokensPerRun = 10000 // up to USD 0.25
	r, _ = newRouter(sp, 0, e)
	if _, _, err := r.Run(context.Background(), TaskTriage, Request{}); err != nil {
		t.Fatalf("run within the cap refused: %v", err)
	}
}

func TestCapShare(t *testing.T) {
	sp := newSpend()
	sp.set("a", TaskSmartReview, 1.0)
	a := &fakeTarget{id: "a", inCall: true, ans: ok("x", 0)}
	b := &fakeTarget{id: "b", inCall: true, ans: ok("from b", 0)}
	r, _ := newRouter(sp, 0.5, entry(a, 2.0), entry(b, 0))
	if _, id, err := r.Run(context.Background(), TaskSmartReview, Request{}); err != nil || id != "b" {
		t.Fatalf("smart-review ran on %q (%v), want b", id, err)
	}
	if _, id, err := r.Run(context.Background(), TaskTriage, Request{}); err != nil || id != "a" {
		t.Fatalf("triage ran on %q (%v), want a (its share is not capped)", id, err)
	}
}

func TestCapSpendUnreadableSkips(t *testing.T) {
	a := &fakeTarget{id: "a", inCall: true, ans: ok("x", 0)}
	r, _ := newRouter(newSpend(), 0, entry(a, 2.0))
	r.Store = failingSpend{}
	if _, _, err := r.Run(context.Background(), TaskTriage, Request{}); err == nil || a.runs != 0 {
		t.Fatalf("a capped target ran without a readable spend: %v", err)
	}
}

type failingSpend struct{}

func (failingSpend) AddSpend(string, string, string, float64, int64, int64) error { return nil }
func (failingSpend) SpendDay(string, string) (float64, map[string]float64, error) {
	return 0, nil, errors.New("db down")
}

type gateTarget struct {
	id      string
	started chan struct{}
	release chan struct{}
	mu      sync.Mutex
	runs    int
}

func (g *gateTarget) ID() string          { return g.id }
func (g *gateTarget) Type() string        { return TypeAnthropic }
func (g *gateTarget) AnswersInCall() bool { return true }
func (g *gateTarget) Run(context.Context, Request) (Answer, error) {
	g.mu.Lock()
	g.runs++
	g.mu.Unlock()
	g.started <- struct{}{}
	<-g.release
	return ok("from "+g.id, 0.3), nil
}

// Runs that start together cannot all pass a cap that has room for one.
func TestCapConcurrentRunsReserve(t *testing.T) {
	sp := newSpend()
	sp.set("a", TaskTriage, 1.5)
	a := &gateTarget{id: "a", started: make(chan struct{}, 4), release: make(chan struct{})}
	b := &fakeTarget{id: "b", inCall: true, ans: ok("from b", 0)}
	r, _ := newRouter(sp, 0, Entry{Target: a, Cfg: TargetConfig{ID: "a", Type: TypeAnthropic, Enabled: true, DailyCapUSD: 2.0}}, entry(b, 0))
	r.Estimate = func(c TargetConfig) float64 {
		if c.ID == "a" {
			return 0.3
		}
		return 0
	}
	var wg sync.WaitGroup
	ids := make(chan string, 2)
	run := func() {
		defer wg.Done()
		_, id, err := r.Run(context.Background(), TaskTriage, Request{})
		if err != nil {
			t.Error(err)
		}
		ids <- id
	}
	wg.Add(2)
	go run()
	<-a.started // the first run holds its reservation
	go run()
	// The second run cannot pass the cap and falls to b without waiting for a.
	if id := <-ids; id != "b" {
		t.Fatalf("second concurrent run went to %q, want b", id)
	}
	close(a.release)
	wg.Wait()
	if id := <-ids; id != "a" {
		t.Errorf("first run went to %q", id)
	}
	if a.runs != 1 {
		t.Errorf("a ran %d times", a.runs)
	}
	// The reservation is gone: the spend now holds the run and nothing is reserved.
	if total, _, _ := sp.SpendDay("", "a"); total != 1.8 {
		t.Errorf("spend of a = %v", total)
	}
	r.mu.Lock()
	left := r.reserved["a"]
	r.mu.Unlock()
	if left > 1e-9 || left < -1e-9 {
		t.Errorf("reservation left over: %v", left)
	}
}

// A refused answer with no error moves to the next target too.
func TestRouterFallsThroughOnRefusedAnswer(t *testing.T) {
	a := &fakeTarget{id: "a", inCall: true, ans: Answer{Status: StatusRefused}}
	b := &fakeTarget{id: "b", inCall: true, ans: ok("done", 0)}
	r, _ := newRouter(newSpend(), 0, entry(a, 0), entry(b, 0))
	if _, id, err := r.Run(context.Background(), TaskTriage, Request{}); err != nil || id != "b" {
		t.Fatalf("%q %v", id, err)
	}
}

// A run in flight counts against the task's share of the daily cap.
func TestCapShareCountsReservationInFlight(t *testing.T) {
	sp := newSpend()
	a := &gateTarget{id: "a", started: make(chan struct{}, 4), release: make(chan struct{})}
	b := &fakeTarget{id: "b", inCall: true, ans: ok("from b", 0)}
	r, _ := newRouter(sp, 0.5, Entry{Target: a, Cfg: TargetConfig{ID: "a", Type: TypeAnthropic, Enabled: true, DailyCapUSD: 2.0}}, entry(b, 0))
	r.Estimate = func(c TargetConfig) float64 {
		if c.ID == "a" {
			return 0.6
		}
		return 0
	}
	done := make(chan string, 2)
	go func() {
		_, id, _ := r.Run(context.Background(), TaskSmartReview, Request{})
		done <- id
	}()
	<-a.started // 0.6 reserved of the 1.0 share
	_, id, err := r.Run(context.Background(), TaskSmartReview, Request{})
	if err != nil || id != "b" {
		t.Fatalf("second run went to %q (%v), want b: 0.6 in flight plus 0.6 passes the share", id, err)
	}
	close(a.release)
	if got := <-done; got != "a" {
		t.Errorf("first run went to %q", got)
	}
}

// The estimate uses the built-in default price when the target sets none, and
// the reservation it makes holds against runs that start together.
func TestCapConcurrentRunsReserveWithDefaultPrices(t *testing.T) {
	cfg := TargetConfig{ID: "a", Type: TypeAnthropic, Enabled: true, DailyCapUSD: 2.0,
		API: &APIConfig{Model: "claude-opus-5-5", TokensPerRun: 50000}} // 50000 tokens at USD 20 per MTok: USD 1.00
	if got := EstimateRunUSD(cfg); got < 0.999 || got > 1.001 {
		t.Fatalf("estimate with default prices = %v, want 1.0", got)
	}
	sp := newSpend()
	sp.set("a", TaskTriage, 0.6)
	a := &gateTarget{id: "a", started: make(chan struct{}, 4), release: make(chan struct{})}
	b := &fakeTarget{id: "b", inCall: true, ans: ok("from b", 0)}
	r, _ := newRouter(sp, 0, Entry{Target: a, Cfg: cfg}, entry(b, 0))
	var wg sync.WaitGroup
	ids := make(chan string, 2)
	run := func() {
		defer wg.Done()
		_, id, err := r.Run(context.Background(), TaskTriage, Request{})
		if err != nil {
			t.Error(err)
		}
		ids <- id
	}
	wg.Add(2)
	go run()
	<-a.started
	go run()
	if id := <-ids; id != "b" {
		t.Fatalf("second concurrent run went to %q, want b", id)
	}
	close(a.release)
	wg.Wait()
	if a.runs != 1 {
		t.Errorf("a ran %d times, want 1", a.runs)
	}
}

// RunError.Capped is true only when every target was passed over for a cap.
func TestRunErrorCapped(t *testing.T) {
	sp := newSpend()
	sp.set("a", TaskSmartReview, 1.0)
	a := &fakeTarget{id: "a", inCall: true, ans: ok("x", 0)}
	r, _ := newRouter(sp, 0.5, entry(a, 2.0))
	_, _, err := r.Run(context.Background(), TaskSmartReview, Request{})
	var re *RunError
	if !errors.As(err, &re) || !re.Capped {
		t.Fatalf("err = %v, want a RunError with Capped set", err)
	}

	bad := &fakeTarget{id: "b", inCall: true, err: errors.New("boom")}
	r, _ = newRouter(sp, 0.5, entry(a, 2.0), entry(bad, 0))
	_, _, err = r.Run(context.Background(), TaskSmartReview, Request{})
	if !errors.As(err, &re) || re.Capped {
		t.Fatalf("err = %v, want a RunError with Capped unset: one target failed", err)
	}
}
