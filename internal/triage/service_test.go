package triage

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

// fakeClock drives Now and the per-target deadlines.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []fakeTimer
}

type fakeTimer struct {
	at     time.Time
	cancel context.CancelCauseFunc
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) WithTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	cctx, cancel := context.WithCancelCause(ctx)
	c.mu.Lock()
	c.timers = append(c.timers, fakeTimer{at: c.now.Add(d), cancel: cancel})
	c.mu.Unlock()
	return cctx, func() { cancel(context.Canceled) }
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	var due []fakeTimer
	keep := c.timers[:0]
	for _, t := range c.timers {
		if !t.at.After(c.now) {
			due = append(due, t)
		} else {
			keep = append(keep, t)
		}
	}
	c.timers = keep
	c.mu.Unlock()
	for _, t := range due {
		t.cancel(context.DeadlineExceeded)
	}
}

func (c *fakeClock) pending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.timers)
}

// fakeEngine keeps issues and their events; it is also the store.
type fakeEngine struct {
	*fakeIssues
	mu     sync.Mutex
	events []channels.Event
	cursor int64
	spend  map[string]float64
	clock  *fakeClock
}

func newFakeEngine(t *testing.T, clock *fakeClock) (*fakeEngine, *Builder) {
	b, fp, _ := fixture(t)
	fe := &fakeEngine{fakeIssues: fp, spend: map[string]float64{}, clock: clock}
	b.Src.Issues = fe
	return fe, b
}

func (f *fakeEngine) Issue(id int64) (engine.Issue, error) {
	p, err := f.fakeIssues.Issue(id)
	if err != nil {
		return p, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, e := range f.events {
		if e.IssueID == id {
			p.Events = append(p.Events, e.Event)
		}
	}
	p.Triage = engine.TriageStateOf(p.Events)
	return p, nil
}

func (f *fakeEngine) AddNote(id int64, kind, who, text string) error {
	if _, ok := f.ps[id]; !ok {
		return engine.ErrNotFound
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, channels.Event{ID: int64(len(f.events) + 1), IssueID: id,
		Event: engine.Event{At: f.clock.Now(), Kind: kind, Who: who, Text: text}})
	return nil
}

func (f *fakeEngine) Subscribe() (<-chan struct{}, func()) { return make(chan struct{}), func() {} }

func (f *fakeEngine) TriageCursor() (int64, error) { return f.cursor, nil }
func (f *fakeEngine) SetTriageCursor(id int64) error {
	f.cursor = id
	return nil
}
func (f *fakeEngine) EventsAfter(after int64, limit int) ([]channels.Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []channels.Event
	for _, e := range f.events {
		if e.ID > after {
			out = append(out, e)
		}
	}
	return out, nil
}
func (f *fakeEngine) AddSpend(day, target, task string, usd float64, tokensIn, tokensOut int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.spend[day+"|"+target] += usd
	return nil
}
func (f *fakeEngine) SpendDay(day, target string) (float64, map[string]float64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.spend[day+"|"+target], nil, nil
}
func (f *fakeEngine) ThinkingIssues() ([]int64, error) {
	p, _ := f.Issue(7)
	if p.Triage == engine.TriageThinking {
		return []int64{7}, nil
	}
	return nil, nil
}

func (f *fakeEngine) last() channels.Event {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.events[len(f.events)-1]
}

func (f *fakeEngine) kinds() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, e := range f.events {
		out = append(out, e.Kind+"/"+e.Who)
	}
	return out
}

// fakeTarget answers with text, fails with err, or blocks until its
// context ends.
type fakeTarget struct {
	name  string
	text  string
	err   error
	block bool
	cost  float64
	mu    sync.Mutex
	reqs  []Request
}

func (t *fakeTarget) Name() string { return t.name }
func (t *fakeTarget) Run(ctx context.Context, req Request) (Answer, error) {
	t.mu.Lock()
	t.reqs = append(t.reqs, req)
	t.mu.Unlock()
	if t.block {
		<-ctx.Done()
		return Answer{}, ctx.Err()
	}
	if t.err != nil {
		return Answer{CostUSD: t.cost}, t.err
	}
	return Answer{Text: t.text, CostUSD: t.cost}, nil
}

func (t *fakeTarget) calls() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.reqs)
}

func newService(t *testing.T, targets ...*fakeTarget) (*Service, *fakeEngine, *fakeClock) {
	clock := &fakeClock{now: t0}
	fe, b := newFakeEngine(t, clock)
	s := &Service{Engine: fe, Store: fe, Builder: b, MinInterval: 5 * time.Minute, Now: clock.Now, WithTimeout: clock.WithTimeout}
	for _, ft := range targets {
		s.Targets = append(s.Targets, TargetSpec{Target: ft, Timeout: 5 * time.Minute})
	}
	return s, fe, clock
}

func ask(t *testing.T, s *Service, q string) {
	t.Helper()
	if err := s.Ask(7, q, "me"); err != nil {
		t.Fatal(err)
	}
	if err := s.Poll(); err != nil {
		t.Fatal(err)
	}
}

func TestFallbackOrder(t *testing.T) {
	a := &fakeTarget{name: "claudecode", err: errors.New("gate status usage-limit: limit reached"), cost: 0}
	b := &fakeTarget{name: "claudeapi", text: "known #212", cost: 0.4}
	s, fe, _ := newService(t, a, b)
	ask(t, s, "is this #212?")
	s.Wait()
	want := "triage_requested/me triage_started/core agent_note/claudeapi"
	if got := strings.Join(fe.kinds(), " "); got != want {
		t.Fatalf("events %s, want %s", got, want)
	}
	if a.calls() != 1 || b.calls() != 1 || a.reqs[0].Session != b.reqs[0].Session || b.reqs[0].Question != "is this #212?" {
		t.Errorf("calls %d %d, reqs %+v", a.calls(), b.calls(), b.reqs)
	}
	if fe.last().Text != "known #212" {
		t.Errorf("note %q", fe.last().Text)
	}
	if !strings.Contains(fe.events[1].Text, "Sent to triage: claudecode, then claudeapi. Question: is this #212?") {
		t.Errorf("start text %q", fe.events[1].Text)
	}
	if spent, _, _ := fe.SpendDay("2026-12-07", "claudeapi"); spent != 0.4 {
		t.Errorf("spend %f", spent)
	}
	p, _ := fe.Issue(7)
	if p.Triage != engine.TriageAnswered {
		t.Errorf("triage state %s", p.Triage)
	}
}

func TestAllTargetsFail(t *testing.T) {
	a := &fakeTarget{name: "claudecode", err: errors.New("ssh: connection refused")}
	b := &fakeTarget{name: "claudeapi", err: errors.New("claude api: status 529")}
	s, fe, _ := newService(t, a, b)
	ask(t, s, "")
	s.Wait()
	last := fe.last()
	if last.Kind != engine.EvTriageFailed || !strings.Contains(last.Text, "claudecode: ssh: connection refused; claudeapi: claude api: status 529") {
		t.Fatalf("last %+v", last)
	}
	p, _ := fe.Issue(7)
	if p.Triage != engine.TriageFailed || p.State != "open" {
		t.Errorf("triage %s, state %s: only the triage state may change", p.Triage, p.State)
	}
}

func TestTargetTimeout(t *testing.T) {
	a := &fakeTarget{name: "claudecode", block: true}
	b := &fakeTarget{name: "claudeapi", text: "answer"}
	s, fe, clock := newService(t, a, b)
	ask(t, s, "")
	for i := 0; clock.pending() == 0; i++ {
		if i > 1000 {
			t.Fatal("no deadline set")
		}
		time.Sleep(time.Millisecond) // waiting for the run goroutine to reach the target
	}
	p, _ := fe.Issue(7)
	if p.Triage != engine.TriageThinking {
		t.Fatalf("state %s while the first target runs", p.Triage)
	}
	clock.Advance(4*time.Minute + 59*time.Second)
	if b.calls() != 0 {
		t.Fatal("fell back before the timeout")
	}
	clock.Advance(time.Second)
	s.Wait()
	if b.calls() != 1 || fe.last().Kind != engine.EvAgentNote {
		t.Fatalf("events %v", fe.kinds())
	}
}

func TestTimeoutRecordedWhenAllFail(t *testing.T) {
	a := &fakeTarget{name: "claudecode", block: true}
	s, fe, clock := newService(t, a)
	ask(t, s, "")
	for clock.pending() == 0 {
		time.Sleep(time.Millisecond) // waiting for the run goroutine
	}
	clock.Advance(5 * time.Minute)
	s.Wait()
	if l := fe.last(); l.Kind != engine.EvTriageFailed || !strings.Contains(l.Text, "claudecode: timed out after 5m0s") {
		t.Fatalf("last %+v", l)
	}
}

func TestRateLimitAndBusy(t *testing.T) {
	a := &fakeTarget{name: "claudecode", block: true}
	s, _, clock := newService(t, a)
	ask(t, s, "")
	if err := s.Ask(7, "", "me"); !errors.Is(err, ErrBusy) {
		t.Errorf("while running: %v", err)
	}
	for clock.pending() == 0 {
		time.Sleep(time.Millisecond) // waiting for the run goroutine
	}
	clock.Advance(time.Minute)
	clock.Advance(4 * time.Minute) // the deadline ends the run at 5 min
	s.Wait()
	s2, fe2, clock2 := newService(t, &fakeTarget{name: "claudecode", text: "ok"})
	ask(t, s2, "")
	s2.Wait()
	clock2.Advance(4 * time.Minute)
	var soon TooSoonError
	if err := s2.Ask(7, "", "me"); !errors.As(err, &soon) || soon.RetryAfter != time.Minute {
		t.Fatalf("too soon: %v", err)
	}
	// A vault request inside the interval is answered, not run.
	fe2.AddNote(7, engine.EvTriageRequested, "vault", "@agent again")
	s2.Poll()
	if l := fe2.last(); l.Kind != engine.EvComment || !strings.Contains(l.Text, "Triage not started") {
		t.Errorf("vault request too soon: %+v", l)
	}
	clock2.Advance(time.Minute)
	if err := s2.Ask(7, "", "me"); err != nil {
		t.Errorf("after the interval: %v", err)
	}
	_ = clock
}

func TestVaultRequestQuestion(t *testing.T) {
	a := &fakeTarget{name: "claudecode", text: "ok"}
	s, fe, _ := newService(t, a)
	fe.AddNote(7, engine.EvTriageRequested, "vault", "why is md0 degraded? @agent")
	s.Poll()
	s.Wait()
	if a.calls() != 1 || a.reqs[0].Question != "why is md0 degraded?" {
		t.Fatalf("reqs %+v", a.reqs)
	}
	if !strings.Contains(a.reqs[0].Bundle.Text, "why is md0 degraded?") {
		t.Error("question not in the bundle")
	}
	for in, want := range map[string]string{"triage": "", "triage check sdb": "check sdb", "@agent: look": "look", AskPrefix + ": q": "q", AskPrefix: ""} {
		if got := questionOf(channels.Event{Event: engine.Event{Text: in}}); got != want {
			t.Errorf("questionOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOnOpenAndRuleSettings(t *testing.T) {
	a := &fakeTarget{name: "claudecode", text: "ok"}
	s, fe, _ := newService(t, a)
	fe.AddNote(7, engine.EvRaised, "core", "Raised: x") // rule 4 says on_open
	s.Poll()
	s.Wait()
	if a.calls() != 1 {
		t.Fatalf("on_open: %d calls", a.calls())
	}
	fe.rules[0].Triage = engine.TriageOnRequest
	fe.AddNote(7, engine.EvRaised, "core", "Raised: y")
	s.MinInterval = 0
	s.Poll()
	s.Wait()
	if a.calls() != 1 {
		t.Fatalf("on_request ran on open")
	}
	fe.rules[0].Triage = engine.TriageOff
	if err := s.Ask(7, "", "me"); !errors.Is(err, ErrOff) {
		t.Errorf("off: %v", err)
	}
}

func TestDailyCapSkipsTarget(t *testing.T) {
	a := &fakeTarget{name: "claudecode", text: "a"}
	b := &fakeTarget{name: "claudeapi", text: "b"}
	s, fe, _ := newService(t, a, b)
	s.Targets[0].DailyCapUSD = 1
	fe.AddSpend("2026-12-07", "claudecode", "triage", 1.2, 0, 0)
	ask(t, s, "")
	s.Wait()
	if a.calls() != 0 || b.calls() != 1 || fe.last().Who != "claudeapi" {
		t.Fatalf("calls %d %d, last %+v", a.calls(), b.calls(), fe.last())
	}
}

func TestNoTargetsAndRecover(t *testing.T) {
	s, fe, _ := newService(t)
	if err := s.Ask(7, "", "me"); !errors.Is(err, ErrNoTargets) {
		t.Errorf("no targets: %v", err)
	}
	fe.AddNote(7, engine.EvTriageStarted, "core", "Sent to triage: claudecode")
	if err := s.Recover(); err != nil {
		t.Fatal(err)
	}
	if l := fe.last(); l.Kind != engine.EvTriageFailed || !strings.Contains(l.Text, "restart") {
		t.Errorf("recover: %+v", l)
	}
	if ids, _ := fe.ThinkingIssues(); len(ids) != 0 {
		t.Errorf("still thinking: %v", ids)
	}
}

func TestDeferredLeavesThinking(t *testing.T) {
	a := &fakeTarget{name: "webhook", err: ErrDeferred}
	s, fe, _ := newService(t, a)
	ask(t, s, "")
	s.Wait()
	p, _ := fe.Issue(7)
	if p.Triage != engine.TriageThinking {
		t.Errorf("deferred: %s (%v)", p.Triage, fe.kinds())
	}
}
