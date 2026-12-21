package gate_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/gate"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

// The acceptance replay drives the real store, engine, outbox (a paging
// channel tg, mq and a vault channel) and the gate worker with the real AI
// router on one fake clock. The AI target is a fixture that reads the bundle:
// it tests that the bundle carries what a decision needs, not a model.

// stale keeps items fresh across the replay: the fixtures publish each value
// once, as a review or a sensor that does not change would.
const stale = 30 * 24 * time.Hour

// tick is the outbox's dispatch interval; busyFor is how long the rig ticks
// at that pace after a delivery was written.
// zone is the owner's zone in December, UTC+1: the daily late review runs at
// 07:30 there, 06:30 UTC.
var zone = time.FixedZone("UTC+1", 3600)

const (
	tick    = 5 * time.Second
	busyFor = 3 * time.Minute
)

// sink is a channel that records what it is sent.
type sink struct {
	mu      sync.Mutex
	sent    []channels.Delivery
	at      []time.Time // when each delivery was sent
	now     func() time.Time
	tracked bool
}

func (s *sink) Send(_ context.Context, d channels.Delivery) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = append(s.sent, d)
	if s.now != nil {
		s.at = append(s.at, s.now())
	}
	return nil
}

// linesAt lists the deliveries of an issue sent at t as "kind: gate line",
// the line as the page shows it at t.
func (s *sink) linesAt(issueID int64, t time.Time) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for i, d := range s.sent {
		if d.Issue.ID == issueID && i < len(s.at) && s.at[i].Equal(t) {
			out = append(out, d.Kind+": "+channels.GateLine(d.Gate, t))
		}
	}
	return out
}

func (s *sink) TrackedOnly() bool { return s.tracked }

func (s *sink) all() []channels.Delivery {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]channels.Delivery(nil), s.sent...)
}

// count is how many deliveries of a kind the sink got.
func (s *sink) count(kind string) int {
	n := 0
	for _, d := range s.all() {
		if d.Kind == kind {
			n++
		}
	}
	return n
}

// holds counts the hold thread events the sink got, by text.
func (s *sink) holds() map[string]int {
	out := map[string]int{}
	for _, d := range s.all() {
		if d.Kind == engine.EvGateHold {
			out[d.Event.Text]++
		}
	}
	return out
}

// request is one AI request the fixture target answered.
type request struct {
	at     time.Time
	events []int64
	bundle string
	answer map[int64]fixtureAnswer
	// late is true for a late review request (its events are hold
	// decision ids).
	late bool
}

type fixtureAnswer struct {
	Event      int64  `json:"event"`
	Decision   string `json:"decision"`
	Reason     string `json:"reason"`
	Confidence string `json:"confidence"`
}

// fixture is the AI target of the replay.
type fixture struct {
	now      func() time.Time
	smartErr string
	smartWhy string
	burstWhy string // with %d for the first event of the burst
	// holdAll answers hold to every gate request; lateVerdict is the answer
	// to every late review (late_page or hold_ok).
	holdAll     bool
	notifyAll   bool
	lateVerdict string
	// problems are bundles that lack what a decision needs.
	problems []string

	mu   sync.Mutex
	reqs []request
}

func (f *fixture) ID() string          { return "runner" }
func (f *fixture) Type() string        { return ai.TypeSSHAgent }
func (f *fixture) AnswersInCall() bool { return true }

// requests lists the gate requests; lates the late review requests.
func (f *fixture) requests() []request { return f.of(false) }
func (f *fixture) lates() []request    { return f.of(true) }

func (f *fixture) of(late bool) []request {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []request
	for _, q := range f.reqs {
		if q.late == late {
			out = append(out, q)
		}
	}
	return out
}

// lateRun answers a late review: the same verdict for every hold.
func (f *fixture) lateRun(req ai.Request) (ai.Answer, error) {
	ids, _ := req.Fields["events"].([]int64)
	var out []map[string]any
	for _, id := range ids {
		out = append(out, map[string]any{"event": id, "decision": f.lateVerdict, "reason": "fixture late review: " + f.lateVerdict})
	}
	b, _ := json.Marshal(out)
	f.mu.Lock()
	f.reqs = append(f.reqs, request{at: f.now(), events: append([]int64(nil), ids...), late: true})
	f.mu.Unlock()
	return ai.Answer{Status: ai.StatusOK, Text: string(b)}, nil
}

// failing is a target whose every run fails at once.
type failing struct {
	id    string
	mu    sync.Mutex
	calls int
}

func (f *failing) ID() string          { return f.id }
func (f *failing) Type() string        { return ai.TypeSSHAgent }
func (f *failing) AnswersInCall() bool { return true }
func (f *failing) Run(context.Context, ai.Request) (ai.Answer, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	return ai.Answer{}, fmt.Errorf("%s: target down", f.id)
}

var (
	reSection = regexp.MustCompile(`(?m)^## `)
	reEvent   = regexp.MustCompile(`^Event (\d+)\n`)
	reIssue   = regexp.MustCompile(`(?m)^- issue L\d+ ".*", node (\S+), item (\S*),`)
	reRule    = regexp.MustCompile(`(?m)^- rule (\d+) "`)
	reAttrs   = regexp.MustCompile(`(?m)^- item \S+ value \S+, attributes (.*)$`)
	reRelated = regexp.MustCompile(`(?m)^- L\d+ ".*" node \S+, (\w+), \w+; (.*)$`)
)

type section struct {
	event       int64
	node, item  string
	rule        int64
	attrs       string
	isEvent     bool
	related     bool
	relatedText string
}

// Run answers from the bundle alone:
//   - an event whose item carries the review error, with an open issue of
//     the same rule in the related list, is held as a tooling failure
//   - of several events of one rule on one node in the batch, the first
//     pages and the others are held as the same cause
//   - anything else pages
func (f *fixture) Run(_ context.Context, req ai.Request) (ai.Answer, error) {
	if req.Fields["mode"] == "late_review" {
		return f.lateRun(req)
	}
	bundle, _ := req.Fields["bundle"].(string)
	ids, _ := req.Fields["events"].([]int64)
	var secs []section
	var related []section
	for _, part := range reSection.Split(bundle, -1) {
		if m := reEvent.FindStringSubmatch(part); m != nil {
			s := section{isEvent: true}
			s.event, _ = strconv.ParseInt(m[1], 10, 64)
			if m := reIssue.FindStringSubmatch(part); m != nil {
				s.node, s.item = m[1], m[2]
			}
			if m := reRule.FindStringSubmatch(part); m != nil {
				s.rule, _ = strconv.ParseInt(m[1], 10, 64)
			}
			if m := reAttrs.FindStringSubmatch(part); m != nil {
				s.attrs = m[1]
			}
			if s.rule == 0 || s.node == "" {
				f.mu.Lock()
				f.problems = append(f.problems, fmt.Sprintf("event %d: the bundle shows no rule or node", s.event))
				f.mu.Unlock()
			}
			secs = append(secs, s)
		}
		if strings.HasPrefix(part, "Related issues") {
			for _, m := range reRelated.FindAllStringSubmatch(part, -1) {
				related = append(related, section{related: true, relatedText: m[1] + "|" + m[2]})
			}
		}
	}
	// The related list names "same rule" without the rule id, so it counts
	// as a sibling of an event only when every event of the request is of
	// one rule (one event per request in scenario 1).
	rules := map[int64]bool{}
	for _, s := range secs {
		rules[s.rule] = true
	}
	openSibling := false
	for _, r := range related {
		st, why, _ := strings.Cut(r.relatedText, "|")
		openSibling = openSibling || (len(rules) == 1 && st == engine.StateOpen && strings.Contains(why, "same rule"))
	}
	first := map[string]int64{}
	size := map[string]int{}
	for _, s := range secs {
		k := fmt.Sprintf("%d|%s", s.rule, s.node)
		size[k]++
		if first[k] == 0 || s.event < first[k] {
			first[k] = s.event
		}
	}
	answers := map[int64]fixtureAnswer{}
	var out []fixtureAnswer
	for _, s := range secs {
		a := fixtureAnswer{Event: s.event, Decision: "notify", Reason: "nothing related in the bundle", Confidence: "high"}
		k := fmt.Sprintf("%d|%s", s.rule, s.node)
		switch {
		case f.notifyAll:
			a.Reason = "fixture notifies everything"
		case f.holdAll:
			a.Decision, a.Reason = "hold", "fixture holds everything"
		case f.smartErr != "" && strings.Contains(s.attrs, f.smartErr) && openSibling:
			a.Decision, a.Reason = "hold", f.smartWhy
		case size[k] > 1 && s.event != first[k]:
			a.Decision, a.Reason = "hold", fmt.Sprintf(f.burstWhy, first[k])
		case size[k] > 1:
			a.Reason = "first of a burst of one rule on one node"
		}
		answers[s.event] = a
		out = append(out, a)
	}
	b, _ := json.Marshal(out)
	f.mu.Lock()
	f.reqs = append(f.reqs, request{at: f.now(), events: append([]int64(nil), ids...), bundle: bundle, answer: answers})
	f.mu.Unlock()
	return ai.Answer{Status: ai.StatusOK, Text: string(b)}, nil
}

// replay is the rig: one clock for the engine, the outbox and the worker.
type replay struct {
	t      *testing.T
	now    time.Time
	st     *state.State
	db     *store.Store
	eng    *engine.Engine
	o      *channels.Outbox
	svc    *gate.Service
	bs     *gate.Backstops
	fix    *fixture
	tg     *sink
	mq     *sink
	vault  *sink
	cfg    config.Config
	busyTo time.Time
	// noWorker leaves the gate worker stopped: only the outbox's release at
	// the deadline sends gated rows.
	noWorker bool
	// seen is how many deliveries mq had at the last tick.
	seen int
}

func (r *replay) clock() time.Time { return r.now }

func newReplay(t *testing.T, start time.Time) *replay {
	t.Helper()
	r := &replay{t: t, now: start, tg: &sink{}, mq: &sink{}, vault: &sink{tracked: true}}
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	r.db = db
	r.tg.now, r.mq.now, r.vault.now = r.clock, r.clock, r.clock
	r.st = state.New(r.clock, stale)
	r.eng = engine.New(db, r.st, r.clock, stale, nil)
	if err := r.eng.Load(); err != nil {
		t.Fatal(err)
	}
	rs, _ := r.eng.Rules()
	for _, x := range rs {
		if err := r.eng.DeleteRule(x.ID); err != nil {
			t.Fatal(err)
		}
	}
	r.o, err = channels.New(db, []channels.Spec{
		{ID: "tg", Type: "telegram", Enabled: true, Events: []string{"all"}, Channel: r.tg},
		{ID: "mq", Type: "mqtt", Enabled: true, Events: []string{"all"}, Channel: r.mq},
		{ID: "vault", Type: "vault", Enabled: true, Events: []string{"all"}, Channel: r.vault},
	}, "https://panopticon.example", channels.DefaultBackoff(), r.clock, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.o.SetZone(zone)

	// The default gate settings, switched on: 30 s batch window, 150 s
	// timeout, 60 s for availability rules.
	r.cfg = config.Default()
	r.cfg.Gate.Enabled = true
	r.o.SetGate(channels.GateConfigFrom(r.cfg.Gate))
	r.o.SetOnHold(func(id int64, text string) {
		if err := r.eng.AddNote(id, engine.EvGateHold, "gate", text); err != nil {
			t.Error(err)
		}
	})

	r.fix = &fixture{now: r.clock}
	router := ai.NewRouter(nil)
	router.Now = r.clock
	router.Set(ai.Routing{Targets: []ai.Entry{{Target: r.fix, Cfg: ai.TargetConfig{ID: "runner", Type: ai.TypeSSHAgent, Enabled: true, Timeout: 5 * time.Minute}}},
		Tasks: map[string][]string{ai.TaskNotifyGate: {"runner"}}})
	r.svc = &gate.Service{Store: db, Router: router, Now: r.clock,
		Config: func() gate.Config { c := gate.ConfigOf(r.cfg); c.Zone = zone; return c },
		Notes:  func(id int64, text string) error { return r.eng.AddNote(id, engine.EvGateHold, "gate", text) },
		Item: func(node, key string) (state.Item, bool) {
			for _, it := range r.st.Items(node) {
				if it.Key == key {
					return it, true
				}
			}
			return state.Item{}, false
		}}
	r.o.SetOnGated(r.svc.Poke)
	t.Cleanup(func() {
		r.fix.mu.Lock()
		defer r.fix.mu.Unlock()
		for _, p := range r.fix.problems {
			t.Error(p)
		}
	})
	r.bs = &gate.Backstops{Svc: r.svc, Store: db, Notices: r.o, Config: r.svc.Config, Now: r.clock}
	return r
}

// failTargets replaces the fixture by two targets that fail, the runner
// first and the API fallback second.
func (r *replay) failTargets() (*failing, *failing) {
	run, api := &failing{id: "runner"}, &failing{id: "api"}
	router := ai.NewRouter(nil)
	router.Now = r.clock
	router.Set(ai.Routing{Targets: []ai.Entry{
		{Target: run, Cfg: ai.TargetConfig{ID: "runner", Type: ai.TypeSSHAgent, Enabled: true, Timeout: 5 * time.Minute}},
		{Target: api, Cfg: ai.TargetConfig{ID: "api", Type: ai.TypeSSHAgent, Enabled: true, Timeout: 5 * time.Minute}}},
		Tasks: map[string][]string{ai.TaskNotifyGate: {"runner", "api"}}})
	r.svc.Router = router
	return run, api
}

// work is one pass at the current time: the engine, a dispatch, the gate
// worker, then every channel's due deliveries.
func (r *replay) work() {
	r.t.Helper()
	r.eng.Evaluate()
	if err := r.o.Dispatch(); err != nil {
		r.t.Fatal(err)
	}
	if !r.noWorker {
		r.svc.Step(context.Background())
	}
	if r.bs != nil {
		r.bs.Tick(context.Background())
		if err := r.o.Dispatch(); err != nil {
			r.t.Fatal(err)
		}
	}
	for _, id := range []string{"tg", "mq", "vault"} {
		if _, err := r.o.DeliverDue(context.Background(), id); err != nil {
			r.t.Fatal(err)
		}
	}
	if n := len(r.mq.all()); n != r.seen {
		r.seen = n
		r.busyTo = r.now.Add(busyFor)
	}
}

// busy reports whether something waits for the gate or was just written:
// then the rig ticks every dispatch interval.
func (r *replay) busy() bool {
	gated, err := r.db.GatedDue(r.now, 0)
	if err != nil {
		r.t.Fatal(err)
	}
	return len(gated) > 0 || r.now.Before(r.busyTo)
}

// nextReminder is the earliest 24 h reminder due after now.
func (r *replay) nextReminder() time.Time {
	var next time.Time
	for _, is := range r.issues(false) {
		if is.State != engine.StateOpen {
			continue
		}
		due := is.Opened.Add(engine.ReminderEvery)
		for !due.After(r.now) {
			due = due.Add(engine.ReminderEvery)
		}
		if next.IsZero() || due.Before(next) {
			next = due
		}
	}
	return next
}

// nextBackstop is the next time a backstop is due: the daily late review
// (07:30 in the zone), the hourly critical pass, or the maximum hold of a
// held issue.
func (r *replay) nextBackstop() time.Time {
	r.t.Helper()
	cfg := r.svc.Config()
	var next time.Time
	take := func(t time.Time) {
		if t.After(r.now) && (next.IsZero() || t.Before(next)) {
			next = t
		}
	}
	n := r.now.In(cfg.Zone)
	daily := time.Date(n.Year(), n.Month(), n.Day(), 7, 30, 0, 0, cfg.Zone)
	if !daily.After(r.now) {
		daily = daily.AddDate(0, 0, 1)
	}
	take(daily)
	if v, ok, err := r.db.Meta(gate.MetaLateCriticalLast); err == nil && ok && v != "" {
		if ms, err := strconv.ParseInt(v, 10, 64); err == nil {
			take(time.UnixMilli(ms).Add(cfg.LateCriticalEvery))
		}
	}
	held, err := r.db.HeldOpen(r.now)
	if err != nil {
		r.t.Fatal(err)
	}
	for _, h := range held {
		limit := cfg.MaxHold
		if h.Severity == engine.SevCritical {
			limit = cfg.MaxHoldCritical
		}
		take(h.FirstHoldAt.Add(limit))
	}
	return next
}

// runTo advances the clock to t: every dispatch tick while busy, else
// straight to the next reminder or to t.
func (r *replay) runTo(t time.Time) {
	r.t.Helper()
	for r.now.Before(t) {
		next := t
		if r.busy() {
			if n := r.now.Add(tick); n.Before(next) {
				next = n
			}
		} else {
			if rem := r.nextReminder(); !rem.IsZero() && rem.Before(next) {
				next = rem
			}
			if b := r.nextBackstop(); !b.IsZero() && b.Before(next) {
				next = b
			}
		}
		r.now = next
		r.work()
	}
}

// settle runs dispatch ticks until nothing waits.
func (r *replay) settle() {
	r.t.Helper()
	for i := 0; r.busy(); i++ {
		if i > 1000 {
			r.t.Fatal("the replay never settled")
		}
		r.runTo(r.now.Add(tick))
	}
}

// observe publishes a value with its attributes at the current time.
func (r *replay) observe(node, key, name, unit, v string, attrs any) {
	r.t.Helper()
	r.st.EnsureNode(node, "host", "t")
	r.st.SetNodeInfo(node, strings.ToUpper(node), "", "t")
	r.st.SetItemMeta(node, key, "t", state.Meta{Name: name, Unit: unit, Kind: state.KindNumber})
	r.st.Observe(state.Observation{Node: node, Key: key, Source: "t", Raw: v, At: r.now})
	if attrs != nil {
		b, _ := json.Marshal(attrs)
		if !r.st.SetItemAttributes(node, key, "t", b) {
			r.t.Fatalf("attributes of %s %s refused", node, key)
		}
	}
}

func (r *replay) issues(all bool) []engine.Issue {
	r.t.Helper()
	ps, err := r.eng.Issues(all)
	if err != nil {
		r.t.Fatal(err)
	}
	return ps
}

// issueOf is the issue of a node's item.
func (r *replay) issueOf(node, key string) engine.Issue {
	r.t.Helper()
	for _, is := range r.issues(true) {
		if is.Node == node && is.ItemKey == key {
			full, err := r.eng.Issue(is.ID)
			if err != nil {
				r.t.Fatal(err)
			}
			return full
		}
	}
	r.t.Fatalf("no issue on %s %s", node, key)
	return engine.Issue{}
}

// eventOf is the id of an issue's first event of a kind.
func (r *replay) eventOf(is engine.Issue, kind string) int64 {
	r.t.Helper()
	evs, err := r.db.EventsOf(is.ID, math.MaxInt64)
	if err != nil {
		r.t.Fatal(err)
	}
	for _, e := range evs {
		if e.Kind == kind {
			return e.ID
		}
	}
	return 0
}

func (r *replay) decisions(f channels.GateFilter) []channels.GateDecision {
	r.t.Helper()
	f.Limit = 1000
	ds, err := r.db.GateDecisions(f)
	if err != nil {
		r.t.Fatal(err)
	}
	return ds
}

// sent lists what a sink got as "kind issue", in order.
func sent(s *sink, name map[int64]string) []string {
	var out []string
	for _, d := range s.all() {
		out = append(out, d.Kind+" "+name[d.Issue.ID])
	}
	return out
}

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func readFixture(t *testing.T, name string, v any) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatal(err)
	}
}

type smartFixture struct {
	Rule        string         `json:"rule"`
	Error       string         `json:"error"`
	FailedAttrs map[string]any `json:"failed_attrs"`
	Issues      []struct {
		Name           string `json:"name"`
		Node           string `json:"node"`
		Disk           string `json:"disk"`
		Raised         string `json:"raised"`
		Recovered      string `json:"recovered"`
		RecoveredValue string `json:"recovered_value"`
	} `json:"issues"`
	Reminders struct {
		Issue string   `json:"issue"`
		At    []string `json:"at"`
	} `json:"reminders"`
	HoldReason   string   `json:"hold_reason"`
	LateReview   string   `json:"late_review"`
	LateReviewed []string `json:"late_reviewed"`
}

// action is one timed change of the replay.
type action struct {
	at  time.Time
	run func()
}

func runActions(r *replay, acts []action) {
	sort.SliceStable(acts, func(i, j int) bool { return acts[i].at.Before(acts[j].at) })
	for _, a := range acts {
		r.runTo(a.at)
		a.run()
		r.work()
	}
	r.settle()
}

// Scenario 1: the December SMART review failures. Nine raises of the seeded
// rule "SMART review failed", one on 12-16 and eight on 12-20 while the first
// is still open, all caused by the review runner refusing the command.
func TestAcceptanceSmartReviewFailures(t *testing.T) {
	var fx smartFixture
	readFixture(t, "smart-2026-12.json", &fx)
	r := newReplay(t, mustTime(t, fx.Issues[0].Raised).Add(-time.Hour))
	r.fix.smartErr, r.fix.smartWhy = fx.Error, fx.HoldReason
	r.fix.lateVerdict = gate.LateHoldOK

	// The rule as seeded, with its seeded routes (none): the live system's
	// route override is not part of the replay (plan gap G13).
	var seeded engine.Rule
	for _, x := range engine.SmartRules() {
		if x.Name == fx.Rule {
			seeded = x
		}
	}
	if seeded.Name == "" {
		t.Fatalf("no seeded rule %q", fx.Rule)
	}
	rule, err := r.eng.CreateRule(seeded)
	if err != nil {
		t.Fatal(err)
	}
	if rule.Severity != engine.SevWarning || rule.Triage != engine.TriageOff || len(rule.Routes) != 0 {
		t.Fatalf("seeded rule %+v", rule)
	}

	key := func(disk string) string { return "disk-" + disk + "/smart_verdict" }
	var acts []action
	for _, is := range fx.Issues {
		is := is
		acts = append(acts, action{mustTime(t, is.Raised), func() {
			r.observe(is.Node, key(is.Disk), "Disk "+is.Disk+" SMART verdict", "", "-1", fx.FailedAttrs)
		}})
		acts = append(acts, action{mustTime(t, is.Recovered), func() {
			r.observe(is.Node, key(is.Disk), "Disk "+is.Disk+" SMART verdict", "", is.RecoveredValue,
				map[string]any{"verdict": "reviewed", "summary": "review done"})
		}})
	}

	// The first raise: nothing is asked one tick before the 30 s batch
	// window, the request goes at the window, and the page right after.
	first := fx.Issues[0]
	firstAt := mustTime(t, first.Raised)
	r.runTo(firstAt)
	acts[0].run()
	r.work()
	r.runTo(firstAt.Add(r.cfg.Gate.BatchWindow.Duration - tick))
	if n := len(r.fix.requests()); n != 0 || r.tg.count(engine.EvRaised) != 0 {
		t.Fatalf("one tick before the batch window: %d requests, tg %d", n, len(r.tg.all()))
	}
	r.runTo(firstAt.Add(r.cfg.Gate.BatchWindow.Duration))
	if n := len(r.fix.requests()); n != 1 || r.tg.count(engine.EvRaised) != 1 {
		t.Fatalf("at the batch window: %d requests, tg %d", len(r.fix.requests()), len(r.tg.all()))
	}
	runActions(r, acts[1:])

	name := map[int64]string{}
	byName := map[string]engine.Issue{}
	for _, is := range fx.Issues {
		x := r.issueOf(is.Node, key(is.Disk))
		name[x.ID], byName[is.Name] = is.Name, x
		if x.State != engine.StateResolved {
			t.Errorf("%s is %s at the end", is.Name, x.State)
		}
	}
	s1 := byName[fx.Reminders.Issue]

	// 1. Nine raises judged by the AI, one request each at the end of its
	// batch window: one notify (the first), eight holds.
	reqs := r.fix.requests()
	if len(reqs) != len(fx.Issues) {
		t.Fatalf("%d AI requests, want %d (one per raise)", len(reqs), len(fx.Issues))
	}
	for i, is := range fx.Issues {
		x := byName[is.Name]
		ev := r.eventOf(x, engine.EvRaised)
		q := reqs[i]
		if len(q.events) != 1 || q.events[0] != ev {
			t.Errorf("request %d asked %v, want the raise of %s (%d)", i, q.events, is.Name, ev)
		}
		if want := mustTime(t, is.Raised).Add(r.cfg.Gate.BatchWindow.Duration); !q.at.Equal(want) {
			t.Errorf("%s asked at %s, want %s", is.Name, q.at.Format(time.RFC3339), want.Format(time.RFC3339))
		}
		if !strings.Contains(q.bundle, fx.Error) {
			t.Errorf("the bundle of %s lacks the review error", is.Name)
		}
	}
	aiDec := r.decisions(channels.GateFilter{Source: channels.GateSourceAI})
	var notified, held []string
	for _, d := range aiDec {
		switch d.Decision {
		case channels.GateNotify:
			notified = append(notified, name[d.IssueID])
		case channels.GateHold:
			held = append(held, name[d.IssueID])
			if d.Reason != fx.HoldReason {
				t.Errorf("hold of %s: reason %q", name[d.IssueID], d.Reason)
			}
		}
		if !d.Applied {
			t.Errorf("decision %d on %s moved nothing", d.ID, name[d.IssueID])
		}
	}
	if len(notified) != 1 || notified[0] != "s1" || len(held) != 8 {
		t.Errorf("AI decisions: notified %v, held %v; want s1 and the eight others", notified, held)
	}
	if fo := r.decisions(channels.GateFilter{Source: channels.GateSourceFailOpen}); len(fo) != 0 {
		t.Errorf("%d fail-open decisions: %+v", len(fo), fo)
	}

	// 2. tg pages raised s1, its three reminders and its recovery; nothing of
	// the other eight, recoveries included (decision 337). Reminders of the
	// notified issue follow the page with no AI request (gap G2 as built).
	want := []string{"raised s1", "reminder s1", "reminder s1", "reminder s1", "recovered s1"}
	if got := sent(r.tg, name); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("tg got %v, want %v", got, want)
	}
	var reminderAt []string
	for _, e := range s1.Events {
		if e.Kind == engine.EvReminder {
			reminderAt = append(reminderAt, e.At.UTC().Format(time.RFC3339))
		}
	}
	if strings.Join(reminderAt, ",") != strings.Join(fx.Reminders.At, ",") {
		t.Errorf("reminders of s1 at %v, want %v", reminderAt, fx.Reminders.At)
	}
	follow := r.decisions(channels.GateFilter{IssueID: s1.ID, Source: channels.GateSourceFollow})
	reasons := map[string]int{}
	for _, d := range follow {
		reasons[d.Reason]++
	}
	if reasons["reminder of a paged issue"] != 3 || reasons["follows the page of the issue"] != 1 || len(follow) != 4 {
		t.Errorf("follow decisions of s1: %v", reasons)
	}
	for nm, x := range byName {
		if nm == "s1" {
			continue
		}
		rs, err := r.db.Deliveries(x.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rs {
			if row.Channel == "tg" && row.Status != channels.StatusHeld {
				t.Errorf("%s: tg %s row is %s, want held", nm, row.Kind, row.Status)
			}
		}
	}

	// 3. mq gets every event, the eight hold thread events included; the
	// vault gets each issue's note with its thread (holds included) and the
	// events after it.
	if got := r.mq.count(engine.EvRaised); got != 9 {
		t.Errorf("mq raised %d", got)
	}
	if got := r.mq.count(engine.EvRecovered); got != 9 {
		t.Errorf("mq recovered %d", got)
	}
	if got := r.mq.count(engine.EvReminder); got != 3 {
		t.Errorf("mq reminder %d", got)
	}
	// Each held issue writes two hold thread events: its raise and its
	// recovery, held as the recovery of a held issue (decision 337).
	if got := r.mq.holds(); got["Held: "+fx.HoldReason] != 8 || got["Held: recovery of a held issue"] != 8 || len(got) != 2 {
		t.Errorf("mq hold events %v, want 8 of each", got)
	}
	notes := map[string]channels.Delivery{}
	for _, d := range r.vault.all() {
		if d.Kind == channels.KindTracked {
			notes[name[d.Issue.ID]] = d
		}
	}
	if len(notes) != 9 || r.vault.count(engine.EvRecovered) != 9 {
		t.Errorf("vault: %d notes, %d recoveries; want 9 and 9", len(notes), r.vault.count(engine.EvRecovered))
	}

	// 4. Each held issue has the thread event "Held: <reason>", in its vault
	// note's thread as well.
	for nm, x := range byName {
		if nm == "s1" {
			continue
		}
		n := 0
		for _, e := range x.Events {
			if e.Kind == engine.EvGateHold && e.Text == "Held: "+fx.HoldReason {
				n++
			}
		}
		if n != 1 {
			t.Errorf("%s has %d hold thread events with the AI's reason", nm, n)
		}
		found := false
		for _, e := range notes[nm].Thread {
			found = found || e.Kind == engine.EvGateHold
		}
		if !found {
			t.Errorf("the vault note of %s has no hold event", nm)
		}
	}
	for _, e := range s1.Events {
		if e.Kind == engine.EvGateHold {
			t.Errorf("s1 was held: %+v", e)
		}
	}

	// 5. The daily late review at 07:30 local on 12-20 (06:30 UTC) reads the
	// four issues held by then and answers hold_ok: one ai_review verdict per
	// hold, no page. The daily runs of 12-17 to 12-19 had nothing to read.
	lates := r.fix.lates()
	if len(lates) != 1 {
		t.Fatalf("%d late review requests, want 1", len(lates))
	}
	if want := mustTime(t, fx.LateReview); !lates[0].at.Equal(want) {
		t.Errorf("late review at %s, want %s", lates[0].at.Format(time.RFC3339), want.Format(time.RFC3339))
	}
	var reviewed []string
	for _, id := range lates[0].events {
		d, ok, err := r.db.GateDecision(id)
		if err != nil || !ok {
			t.Fatalf("decision %d: %v %v", id, ok, err)
		}
		reviewed = append(reviewed, name[d.IssueID])
		fs, err := r.db.GateFeedbackOf(id)
		if err != nil {
			t.Fatal(err)
		}
		if len(fs) != 1 || fs[0].Origin != channels.FeedbackAIReview || fs[0].Verdict != channels.VerdictOKHold {
			t.Errorf("feedback of the hold of %s: %+v", name[d.IssueID], fs)
		}
	}
	sort.Strings(reviewed)
	if strings.Join(reviewed, ",") != strings.Join(fx.LateReviewed, ",") {
		t.Errorf("late review read %v, want %v", reviewed, fx.LateReviewed)
	}
}

type burstFixture struct {
	Rule struct {
		Name, Key, Raise, Clear, Severity, Track string
		RaiseFor                                 string `json:"raise_for"`
		ClearFor                                 string `json:"clear_for"`
	} `json:"rule"`
	Node    string `json:"node"`
	HotFrom string `json:"hot_from"`
	Raised  string `json:"raised"`
	Sensors []struct {
		Key       string `json:"key"`
		Name      string `json:"name"`
		Hot       string `json:"hot"`
		Cool      string `json:"cool"`
		CoolFrom  string `json:"cool_from"`
		Recovered string `json:"recovered"`
	} `json:"sensors"`
	HoldReason string `json:"hold_reason"`
}

// Scenario 3: five raises of "Host temperature high" (package and four
// cores, one rule, one node) in the same second during a daily backup. The
// product guarantee is one request that judges all five together. The burst
// fixture answers one page. A fixture that notifies everything still gets one
// page: the burst cap (one page per rule and node in 15 minutes by default)
// lets the first out and lists the other four in it.
func TestAcceptanceTemperatureBurst(t *testing.T) {
	t.Run("AI holds the burst", func(t *testing.T) { burst(t, false) })
	t.Run("AI notifies all", func(t *testing.T) { burst(t, true) })
}

func burst(t *testing.T, notifyAll bool) {
	var fx burstFixture
	readFixture(t, "temp-burst-2026-12.json", &fx)
	hotFrom, raisedAt := mustTime(t, fx.HotFrom), mustTime(t, fx.Raised)
	r := newReplay(t, hotFrom.Add(-time.Minute))
	r.fix.burstWhy = fx.HoldReason
	r.fix.notifyAll = notifyAll
	pages := 1
	rule, err := r.eng.CreateRule(engine.Rule{Name: fx.Rule.Name, Type: engine.TypeThreshold,
		Selector: engine.Selector{Node: "*", Key: fx.Rule.Key, Kinds: []string{"host"}},
		Raise:    fx.Rule.Raise, RaiseFor: fx.Rule.RaiseFor, Clear: fx.Rule.Clear, ClearFor: fx.Rule.ClearFor,
		Severity: fx.Rule.Severity, Track: fx.Rule.Track, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}

	acts := []action{{hotFrom, func() {
		for _, s := range fx.Sensors {
			r.observe(fx.Node, s.Key, s.Name, "C", s.Hot, nil)
		}
	}}, {raisedAt, func() {}}}
	for _, s := range fx.Sensors {
		s := s
		acts = append(acts, action{mustTime(t, s.CoolFrom), func() { r.observe(fx.Node, s.Key, s.Name, "C", s.Cool, nil) }},
			action{mustTime(t, s.Recovered), func() {}})
	}
	sort.SliceStable(acts, func(i, j int) bool { return acts[i].at.Before(acts[j].at) })
	// Up to the raise, then one tick before the batch window and at it.
	for _, a := range acts[:2] {
		r.runTo(a.at)
		a.run()
		r.work()
	}
	if n := len(r.issues(false)); n != len(fx.Sensors) {
		t.Fatalf("%d issues at %s, want %d raised in one evaluation", n, raisedAt.Format(time.RFC3339Nano), len(fx.Sensors))
	}
	r.runTo(raisedAt.Add(r.cfg.Gate.BatchWindow.Duration - tick))
	if n := len(r.fix.requests()); n != 0 || len(r.tg.all()) != 0 {
		t.Fatalf("one tick before the batch window: %d requests, tg %d", n, len(r.tg.all()))
	}
	r.runTo(raisedAt.Add(r.cfg.Gate.BatchWindow.Duration))
	if got := r.tg.count(engine.EvRaised); got != pages {
		t.Errorf("tg got %d raised pages at the batch window, want %d", got, pages)
	}
	runActions(r, acts[2:])

	name := map[int64]string{}
	var raises []int64
	for _, s := range fx.Sensors {
		x := r.issueOf(fx.Node, s.Key)
		name[x.ID] = s.Name
		raises = append(raises, r.eventOf(x, engine.EvRaised))
		if x.State != engine.StateResolved {
			t.Errorf("%s is %s at the end", s.Name, x.State)
		}
	}
	sort.Slice(raises, func(i, j int) bool { return raises[i] < raises[j] })

	// One request judged the five raises together.
	reqs := r.fix.requests()
	if len(reqs) != 1 {
		t.Fatalf("%d AI requests, want 1 for the burst", len(reqs))
	}
	got := append([]int64(nil), reqs[0].events...)
	sort.Slice(got, func(i, j int) bool { return got[i] < got[j] })
	if fmt.Sprint(got) != fmt.Sprint(raises) {
		t.Errorf("the request asked %v, want the five raises %v", got, raises)
	}
	if want := raisedAt.Add(r.cfg.Gate.BatchWindow.Duration); !reqs[0].at.Equal(want) {
		t.Errorf("asked at %s, want %s", reqs[0].at.Format(time.RFC3339Nano), want.Format(time.RFC3339Nano))
	}

	if notifyAll {
		if n := len(r.decisions(channels.GateFilter{Source: channels.GateSourceAI, Decision: channels.GateNotify, RuleID: rule.ID})); n != 5 {
			t.Errorf("%d AI notify decisions, want 5", n)
		}
		// One raised page names the other four; its recovery pages, the
		// four listed issues recover silently, and no follow-up is due.
		got := sent(r.tg, name)
		if r.tg.count(engine.EvRaised) != 1 || r.tg.count(engine.EvRecovered) != 1 || len(got) != 2 || got[0] != strings.Replace(got[1], "recovered", "raised", 1) {
			t.Errorf("tg got %v, want one raise listing four and its recovery", got)
		}
		var page channels.Delivery
		for _, d := range r.tg.all() {
			if d.Kind == engine.EvRaised {
				page = d
			}
		}
		if b := page.Burst; b == nil || b.More != 4 || len(b.Lines) != 4 {
			t.Fatalf("burst note %+v, want the other four", page.Burst)
		}
		listed := map[string]bool{}
		for _, l := range page.Burst.Lines {
			listed[name[l.IssueID]] = true
			if ds, err := r.db.Deliveries(l.IssueID); err != nil {
				t.Fatal(err)
			} else {
				for _, d := range ds {
					if d.Channel == "tg" && d.Status != channels.StatusCovered {
						t.Errorf("%s: tg %s %s, want covered", name[l.IssueID], d.Kind, d.Status)
					}
				}
			}
		}
		for _, s := range fx.Sensors {
			if s.Name != name[page.Issue.ID] && !listed[s.Name] {
				t.Errorf("the page does not name %s", s.Name)
			}
		}
		if txt := channels.TelegramText(page); !strings.Contains(txt, "and 4 more from the same rule on this node: ") {
			t.Errorf("telegram text %q", txt)
		}
		if n := r.tg.count(channels.KindBurstSummary); n != 0 {
			t.Errorf("%d follow-ups, want none: every capped page was listed", n)
		}
		if got := r.mq.holds(); len(got) != 0 {
			t.Errorf("hold events %v with every event notified", got)
		}
		if r.mq.count(engine.EvRaised) != 5 || r.mq.count(engine.EvRecovered) != 5 {
			t.Errorf("mq got %v, want every raise and recovery", sent(r.mq, name))
		}
		return
	}

	// The first raise pages; the other four are held as the same cause.
	aiDec := r.decisions(channels.GateFilter{Source: channels.GateSourceAI, RuleID: rule.ID})
	notify, hold := 0, 0
	for _, d := range aiDec {
		switch {
		case d.Decision == channels.GateNotify && d.EventID == raises[0]:
			notify++
		case d.Decision == channels.GateHold && d.Reason == fmt.Sprintf(fx.HoldReason, raises[0]):
			hold++
		default:
			t.Errorf("unexpected decision %s %q on %s", d.Decision, d.Reason, name[d.IssueID])
		}
	}
	if notify != 1 || hold != 4 {
		t.Errorf("decisions: %d notify, %d hold; want 1 and 4", notify, hold)
	}

	// Exactly one raised page; the only other page is the recovery of the
	// paged issue. The held four recover silently.
	got1 := sent(r.tg, name)
	if r.tg.count(engine.EvRaised) != 1 || r.tg.count(engine.EvRecovered) != 1 || len(got1) != 2 || got1[0] != strings.Replace(got1[1], "recovered", "raised", 1) {
		t.Errorf("tg got %v, want one raise and its recovery", got1)
	}
	if got := r.mq.holds(); got["Held: "+fmt.Sprintf(fx.HoldReason, raises[0])] != 4 || got["Held: recovery of a held issue"] != 4 || len(got) != 2 {
		t.Errorf("mq hold events %v, want 4 raises and 4 recoveries", got)
	}
}

type backstopFixture struct {
	Start      string `json:"start"`
	ReplaceNow struct {
		Name, Node, Disk, Value, At string
	} `json:"replace_now"`
	ReplaceWarning struct {
		Name, Node, Disk, Value, At string
	} `json:"replace_warning"`
	HostDown struct {
		Name, Node, At string
	} `json:"host_down"`
}

// backstopReplay is the scenario 2 rig: the seeded rule "SMART replace
// verdict", a critical availability rule, and the three raises.
type backstopReplay struct {
	*replay
	fx                    backstopFixture
	now3, now2, down      time.Time
	acts                  []action
	issue3, issue2, issDn func() engine.Issue
}

func newBackstopReplay(t *testing.T) *backstopReplay {
	t.Helper()
	var fx backstopFixture
	readFixture(t, "backstops-2026-12.json", &fx)
	b := &backstopReplay{replay: newReplay(t, mustTime(t, fx.Start)), fx: fx}
	b.fix.holdAll = true
	for _, x := range engine.SmartRules() {
		if x.Name == "SMART replace verdict" {
			if _, err := b.eng.CreateRule(x); err != nil {
				t.Fatal(err)
			}
		}
	}
	// The seeded availability rule: critical, raised 2 min after the host
	// goes down.
	var unreachable engine.Rule
	for _, x := range engine.DefaultRules() {
		if x.Name == "Machine unreachable" {
			unreachable = x
		}
	}
	if unreachable.Name == "" || unreachable.Severity != engine.SevCritical {
		t.Fatalf("seeded availability rule %+v", unreachable)
	}
	if _, err := b.eng.CreateRule(unreachable); err != nil {
		t.Fatal(err)
	}
	b.st.EnsureNode(fx.HostDown.Node, "host", "t")
	b.st.SetNodeInfo(fx.HostDown.Node, strings.ToUpper(fx.HostDown.Node), "", "t")
	b.st.SetAvailability(fx.HostDown.Node, "t", true)
	b.now3, b.now2, b.down = mustTime(t, fx.ReplaceNow.At), mustTime(t, fx.ReplaceWarning.At), mustTime(t, fx.HostDown.At)
	key := func(d string) string { return "disk-" + d + "/smart_verdict" }
	attrs := map[string]any{"verdict": "replace", "summary": "reallocated sectors growing"}
	b.acts = []action{
		{b.now3, func() {
			b.observe(fx.ReplaceNow.Node, key(fx.ReplaceNow.Disk), "Disk "+fx.ReplaceNow.Disk+" SMART verdict", "", fx.ReplaceNow.Value, attrs)
		}},
		{b.down.Add(-raiseFor(t, unreachable)), func() { b.st.SetAvailability(fx.HostDown.Node, "t", false) }},
		{b.down, func() {}},
		{b.now2, func() {
			b.observe(fx.ReplaceWarning.Node, key(fx.ReplaceWarning.Disk), "Disk "+fx.ReplaceWarning.Disk+" SMART verdict", "", fx.ReplaceWarning.Value, attrs)
		}},
	}
	b.issue3 = func() engine.Issue { return b.issueOf(fx.ReplaceNow.Node, key(fx.ReplaceNow.Disk)) }
	b.issue2 = func() engine.Issue { return b.issueOf(fx.ReplaceWarning.Node, key(fx.ReplaceWarning.Disk)) }
	b.issDn = func() engine.Issue {
		for _, is := range b.issues(true) {
			if is.Node == fx.HostDown.Node {
				return is
			}
		}
		t.Fatalf("no issue on %s", fx.HostDown.Node)
		return engine.Issue{}
	}
	// The service starts here: the first backstop tick starts the hourly
	// critical cadence.
	b.work()
	return b
}

func raiseFor(t *testing.T, r engine.Rule) time.Duration {
	t.Helper()
	d, err := time.ParseDuration(r.RaiseFor)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// kindsOf lists the kinds tg sent for an issue, in order.
func (b *backstopReplay) kindsOf(is engine.Issue) string {
	var k []string
	for _, d := range b.tg.all() {
		if d.Issue.ID == is.ID {
			k = append(k, d.Kind)
		}
	}
	return strings.Join(k, ",")
}

// play runs the actions up to and including the one at t.
func (b *backstopReplay) play(t time.Time) {
	for len(b.acts) > 0 && !b.acts[0].at.After(t) {
		a := b.acts[0]
		b.acts = b.acts[1:]
		b.runTo(a.at)
		a.run()
		b.work()
	}
}

// pages is how many tg deliveries an issue got.
func (b *backstopReplay) pages(is engine.Issue) int {
	n := 0
	for _, d := range b.tg.all() {
		if d.Issue.ID == is.ID {
			n++
		}
	}
	return n
}

// pagedAt checks that the issue is not paged one dispatch tick before at,
// and that at at tg gets exactly the pages want ("kind: gate line"), which
// are then all the issue's pages.
func (b *backstopReplay) pagedAt(what string, is func() engine.Issue, at time.Time, want ...string) {
	b.t.Helper()
	b.runTo(at.Add(-tick))
	if n := b.pages(is()); n != 0 {
		b.t.Errorf("%s paged %d times by %s, one tick before %s", what, n, b.now.Format(time.RFC3339), at.Format(time.RFC3339))
	}
	b.runTo(at)
	b.linesAre(what, is(), at, want...)
}

// linesAre checks the pages of an issue sent at at, and that it has no
// other page.
func (b *backstopReplay) linesAre(what string, is engine.Issue, at time.Time, want ...string) {
	b.t.Helper()
	got := b.tg.linesAt(is.ID, at)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		b.t.Errorf("%s at %s: tg got\n  %s\nwant\n  %s", what, at.Format(time.RFC3339), strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
	if n := b.pages(is); n != len(want) {
		b.t.Errorf("%s: %d pages in all by %s, want %d", what, n, b.now.Format(time.RFC3339), len(want))
	}
}

// superseded counts the issue's tg rows a release marked superseded.
func (b *backstopReplay) superseded(is engine.Issue) int {
	b.t.Helper()
	rs, err := b.db.Deliveries(is.ID)
	if err != nil {
		b.t.Fatal(err)
	}
	n := 0
	for _, r := range rs {
		if r.Channel == "tg" && r.Status == channels.StatusSuperseded {
			n++
		}
	}
	return n
}

// heldAt is when the issue's first applied hold was made.
func (b *backstopReplay) heldAt(is engine.Issue) time.Time {
	b.t.Helper()
	ds := b.decisions(channels.GateFilter{IssueID: is.ID, Decision: channels.GateHold})
	var first time.Time
	for _, d := range ds {
		if d.Applied && (first.IsZero() || d.Created.Before(first)) {
			first = d.Created
		}
	}
	if first.IsZero() {
		b.t.Fatalf("issue %d was never held", is.ID)
	}
	return first
}

// Scenario 2: the backstops (decision 333). The gate's AI holds everything.
// A replace verdict at 3 (raised, then worse one evaluation (5 s) later in
// the same batch window, so the issue is critical), a
// critical host-down and a replace verdict at 2 (warning).
func TestAcceptanceBackstops(t *testing.T) {
	// The late review answers late_page: critical issues page at the next
	// hourly critical pass (cadence from the start, 11:30 UTC), the warning
	// one at the next daily run, 07:30 local.
	t.Run("late page", func(t *testing.T) {
		b := newBackstopReplay(t)
		b.fix.lateVerdict = gate.LatePage
		cfg := b.svc.Config()
		b.play(b.down)
		b.runTo(b.down.Add(time.Minute))
		if b.pages(b.issue3()) != 0 || b.pages(b.issDn()) != 0 {
			t.Fatalf("tg got %v before any late review", sent(b.tg, nil))
		}
		if b.issue3().Severity != engine.SevCritical {
			t.Errorf("replace verdict at 3 is %s, want critical after its worse", b.issue3().Severity)
		}
		pass := mustTime(t, b.fx.Start).Add(cfg.LateCriticalEvery)
		for pass.Before(b.heldAt(b.issDn())) {
			pass = pass.Add(cfg.LateCriticalEvery)
		}
		if pass.Sub(b.heldAt(b.issDn())) > cfg.LateCriticalEvery || pass.After(mustTime(t, "2026-12-20T13:00:00Z")) {
			t.Errorf("hourly pass at %s is more than an hour after the hold", pass.Format(time.RFC3339))
		}
		b.runTo(pass.Add(-tick))
		if b.pages(b.issDn()) != 0 || b.pages(b.issue3()) != 0 {
			t.Errorf("paged one tick before the critical pass: %v", sent(b.tg, nil))
		}
		b.runTo(pass)
		// One page per issue: the newest released row, the older one
		// superseded. Hold times show in UTC+1.
		b.linesAre("host down", b.issDn(), pass,
			"raised: Late page: held at 13:00 because fixture holds everything; now: fixture late review: late_page")
		b.linesAre("replace verdict at 3", b.issue3(), pass,
			"worse: Late page: held at 12:47 because fixture holds everything; now: fixture late review: late_page (covers 2 held events)")
		if n := b.superseded(b.issue3()); n != 1 {
			t.Errorf("replace verdict at 3: %d superseded rows, want 1 (its raise)", n)
		}
		b.play(b.now2)
		b.runTo(b.now2.Add(time.Hour + 5*time.Minute))
		if n := b.pages(b.issue2()); n != 0 {
			t.Errorf("the warning hold was paged %d times by an hourly pass", n)
		}
		daily := mustTime(t, "2026-12-21T06:30:00Z") // 07:30 UTC+1
		b.pagedAt("replace verdict at 2", b.issue2, daily,
			"raised: Late page: held at 20 Dec 13:46 because fixture holds everything; now: fixture late review: late_page")
		for _, d := range b.decisions(channels.GateFilter{Source: channels.GateSourceLateReview}) {
			if d.Decision != channels.GateNotify || d.Supersedes == 0 {
				t.Errorf("late page decision %+v", d)
			}
		}
		if n := len(b.decisions(channels.GateFilter{Source: channels.GateSourceMaxHold})); n != 0 {
			t.Errorf("%d max hold decisions with the late review paging", n)
		}
	})

	// The late review answers hold_ok: the maximum holds page, 12 h after
	// the first hold for critical issues and 72 h for the warning one.
	t.Run("hold ok", func(t *testing.T) {
		b := newBackstopReplay(t)
		b.fix.lateVerdict = gate.LateHoldOK
		cfg := b.svc.Config()
		if cfg.MaxHoldCritical != 12*time.Hour || cfg.MaxHold != 72*time.Hour {
			t.Fatalf("max holds %s and %s", cfg.MaxHoldCritical, cfg.MaxHold)
		}
		b.play(b.now2)
		b.runTo(b.now2.Add(time.Minute))
		r3, down, r2 := b.heldAt(b.issue3()), b.heldAt(b.issDn()), b.heldAt(b.issue2())
		if want := b.down; !down.Equal(want) {
			t.Errorf("host down held at %s, want %s (availability: no batch window)", down.Format(time.RFC3339), want.Format(time.RFC3339))
		}
		b.pagedAt("replace verdict at 3", b.issue3, r3.Add(cfg.MaxHoldCritical),
			"worse: Late page: held 12 h and still open (covers 2 held events)")
		b.pagedAt("host down", b.issDn, down.Add(cfg.MaxHoldCritical),
			"raised: Late page: held 12 h and still open")
		if got := down.Add(cfg.MaxHoldCritical); !got.Equal(mustTime(t, "2026-12-21T00:00:00Z")) {
			t.Errorf("host down max hold at %s", got.Format(time.RFC3339))
		}
		b.pagedAt("replace verdict at 2", b.issue2, r2.Add(cfg.MaxHold),
			"reminder: Late page: held 72 h and still open (covers 4 held events)")
		for what, c := range map[string]struct {
			is   engine.Issue
			want int
		}{"replace verdict at 3": {b.issue3(), 1}, "host down": {b.issDn(), 0}, "replace verdict at 2": {b.issue2(), 3}} {
			if n := b.superseded(c.is); n != c.want {
				t.Errorf("%s: %d superseded rows, want %d", what, n, c.want)
			}
		}
		// One cap per issue: every max hold decision of an issue is made at
		// its cap time, one per hold of the stretch it releases (replace
		// verdict at 3: raised and worse; host down: raised; replace verdict
		// at 2: raised and the three reminders held before its cap).
		caps := map[int64][]time.Time{}
		for _, d := range b.decisions(channels.GateFilter{Source: channels.GateSourceMaxHold}) {
			caps[d.IssueID] = append(caps[d.IssueID], d.Created)
		}
		for what, c := range map[string]struct {
			is    engine.Issue
			want  time.Time
			holds int
		}{"replace verdict at 3": {b.issue3(), r3.Add(cfg.MaxHoldCritical), 2}, "host down": {b.issDn(), down.Add(cfg.MaxHoldCritical), 1},
			"replace verdict at 2": {b.issue2(), r2.Add(cfg.MaxHold), 4}} {
			got := caps[c.is.ID]
			if len(got) != c.holds {
				t.Errorf("%s: %d max hold decisions, want %d", what, len(got), c.holds)
			}
			for _, at := range got {
				if !at.Equal(c.want) {
					t.Errorf("%s: max hold decision at %s, want only %s", what, at.Format(time.RFC3339), c.want.Format(time.RFC3339))
				}
			}
		}
		// After its cap the issue counts as paged: each later reminder pages
		// at once, following the page, with no AI request.
		is3 := b.issue3()
		evs, err := b.db.EventsOf(is3.ID, math.MaxInt64)
		if err != nil {
			t.Fatal(err)
		}
		asked := map[int64]bool{}
		for _, q := range b.fix.requests() {
			for _, id := range q.events {
				asked[id] = true
			}
		}
		onTG := map[int64]bool{}
		for _, d := range b.tg.all() {
			onTG[d.Event.ID] = true
		}
		after := 0
		for _, e := range evs {
			if e.Kind != engine.EvReminder || !e.At.After(r3.Add(cfg.MaxHoldCritical)) {
				continue
			}
			after++
			ds := b.decisions(channels.GateFilter{IssueID: is3.ID})
			var d channels.GateDecision
			for _, x := range ds {
				if x.EventID == e.ID {
					d = x
				}
			}
			if d.Source != channels.GateSourceFollow || d.Decision != channels.GateNotify || asked[e.ID] || !onTG[e.ID] {
				t.Errorf("reminder %d at %s after the cap: decision %s/%s, asked %v, paged %v", e.ID, e.At.Format(time.RFC3339),
					d.Source, d.Decision, asked[e.ID], onTG[e.ID])
			}
		}
		if after == 0 {
			t.Error("no reminder of the replace verdict at 3 after its cap")
		}
		if n := len(b.decisions(channels.GateFilter{Source: channels.GateSourceLateReview})); n != 0 {
			t.Errorf("%d late pages with every review answering hold_ok", n)
		}
		if len(b.fix.lates()) == 0 {
			t.Error("no late review ran")
		}
	})

	// Both targets fail: the gate fails open as soon as the error is known,
	// at the end of the batch window (30 s; availability 0 s).
	t.Run("targets fail", func(t *testing.T) {
		b := newBackstopReplay(t)
		run, api := b.failTargets()
		b.play(b.now3)
		failed := "Gate: not decided (the gate failed: runner: runner: target down; api: api: target down), sent anyway"
		b.pagedAt("replace verdict at 3", b.issue3, b.now3.Add(b.cfg.Gate.BatchWindow.Duration), "raised: "+failed, "worse: "+failed)
		b.play(b.down)
		if !b.now.Equal(b.down) {
			t.Fatalf("now %s, want the raise %s", b.now.Format(time.RFC3339), b.down.Format(time.RFC3339))
		}
		b.linesAre("host down", b.issDn(), b.down, "raised: "+failed)
		if run.calls == 0 || run.calls != api.calls {
			t.Errorf("runner tried %d times, API %d; want both on every request", run.calls, api.calls)
		}
		for _, d := range b.decisions(channels.GateFilter{}) {
			if d.Decision == channels.GateHold {
				t.Errorf("a hold with both targets down: %+v", d)
			}
		}
		if n := len(b.decisions(channels.GateFilter{Source: channels.GateSourceFailOpen})); n == 0 {
			t.Error("no fail-open decisions")
		}
	})

	// The gate worker is stopped: the outbox releases every gated row at its
	// deadline, 60 s for availability and 150 s for the rest.
	t.Run("worker stopped", func(t *testing.T) {
		b := newBackstopReplay(t)
		b.noWorker = true
		b.play(b.now3)
		b.pagedAt("replace verdict at 3", b.issue3, b.now3.Add(b.cfg.Gate.Timeout.Duration),
			"raised: Gate: not decided (gate did not decide within 2m30s), sent anyway")
		b.play(b.down)
		b.pagedAt("host down", b.issDn, b.down.Add(b.cfg.Gate.Availability.Timeout.Duration),
			"raised: Gate: not decided (gate did not decide within 1m0s), sent anyway")
		if got := b.kindsOf(b.issue3()); got != "raised,worse" {
			t.Errorf("tg got %q for the replace verdict at 3, want raised,worse", got)
		}
		if n := len(b.fix.requests()); n != 0 {
			t.Errorf("%d gate requests with the worker stopped", n)
		}
	})
}
