package channels_test

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

// rig is an engine on a real store with a fake clock. Rules raise and clear
// at once, so a value fed is an issue opened or recovered.
type rig struct {
	t    *testing.T
	now  time.Time
	path string
	st   *state.State
	db   *store.Store
	eng  *engine.Engine
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{t: t, now: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)}
	r.path = filepath.Join(t.TempDir(), "p.db")
	r.open()
	rs, _ := r.eng.Rules()
	for _, x := range rs {
		if err := r.eng.DeleteRule(x.ID); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func (r *rig) clock() time.Time { return r.now }

func (r *rig) open() {
	db, err := store.Open(r.path)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { db.Close() })
	r.db = db
	if r.st == nil {
		r.st = state.New(r.clock, time.Hour)
	}
	r.eng = engine.New(db, r.st, r.clock, time.Hour, nil)
	if err := r.eng.Load(); err != nil {
		r.t.Fatal(err)
	}
}

// restart closes the store and opens it again, as a process restart does.
func (r *rig) restart() {
	r.db.Close()
	r.open()
}

func (r *rig) rule(name, sev, track string, routes engine.Routes) engine.Rule {
	r.t.Helper()
	x, err := r.eng.CreateRule(engine.Rule{Name: name, Type: engine.TypeThreshold, Selector: engine.Selector{Node: "*", Key: name},
		Raise: "[VALUE] > 90", RaiseFor: "0s", Clear: "[VALUE] < 80", ClearFor: "0s", Severity: sev, Track: track, Routes: routes, Enabled: true})
	if err != nil {
		r.t.Fatal(err)
	}
	return x
}

func (r *rig) feed(node, key, v string) {
	r.st.EnsureNode(node, "host", "t")
	r.st.SetNodeInfo(node, strings.ToUpper(node), "", "t")
	r.st.SetItemMeta(node, key, "t", state.Meta{Name: key, Unit: "%", Kind: state.KindNumber})
	r.st.Observe(state.Observation{Node: node, Key: key, Source: "t", Raw: v, At: r.now})
	r.eng.Evaluate()
}

func (r *rig) advance(d time.Duration) {
	r.now = r.now.Add(d)
	r.eng.Evaluate()
}

func (r *rig) issues() []engine.Issue {
	ps, err := r.eng.Issues(true)
	if err != nil {
		r.t.Fatal(err)
	}
	return ps
}

// fake records deliveries; it fails while fail > 0, or always with err.
type fake struct {
	mu      sync.Mutex
	sent    []channels.Delivery
	tries   int
	fail    int
	err     error
	tracked bool
	block   chan struct{}
}

func (f *fake) Send(ctx context.Context, d channels.Delivery) error {
	if f.block != nil {
		select {
		case <-f.block:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tries++
	if f.err != nil {
		return f.err
	}
	if f.fail > 0 {
		f.fail--
		return errors.New("channel down")
	}
	f.sent = append(f.sent, d)
	return nil
}

func (f *fake) TrackedOnly() bool { return f.tracked }

func (f *fake) kinds() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var k []string
	for _, d := range f.sent {
		k = append(k, d.Kind)
	}
	return strings.Join(k, ",")
}

func (r *rig) outbox(specs ...channels.Spec) *channels.Outbox {
	r.t.Helper()
	o, err := channels.New(r.db, specs, "https://panopticon.example", channels.DefaultBackoff(), r.clock, nil)
	if err != nil {
		r.t.Fatal(err)
	}
	return o
}

func spec(id string, ch channels.Channel, enabled bool, events ...string) channels.Spec {
	return channels.Spec{ID: id, Type: "fake", Enabled: enabled, Events: events, Channel: ch}
}

// step dispatches and delivers every channel once.
func step(t *testing.T, o *channels.Outbox, ids ...string) {
	t.Helper()
	if err := o.Dispatch(); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if _, err := o.DeliverDue(context.Background(), id); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRoutingDefaultsAndRuleRoutes(t *testing.T) {
	r := newRig(t)
	page, all, off := &fake{}, &fake{}, &fake{}
	o := r.outbox(spec("page", page, true, "raised", "worse"), spec("all", all, true, "all"), spec("off", off, false, "all"))
	r.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	r.rule("temp", engine.SevWarning, engine.TrackNever, engine.Routes{"raised": {"all"}, "recovered": {"page"}})

	r.feed("a", "disk", "95")
	r.feed("a", "temp", "95")
	step(t, o, "page", "all", "off")
	r.feed("a", "disk", "50")
	r.feed("a", "temp", "50")
	step(t, o, "page", "all", "off")

	// disk: page gets raised only; all gets raised and recovered.
	// temp: raised goes to all only, recovered to page only.
	if got := page.kinds(); got != "raised,recovered" {
		t.Errorf("page got %s", got)
	}
	if got := all.kinds(); got != "raised,raised,recovered" {
		t.Errorf("all got %s", got)
	}
	if got := off.kinds(); got != "" {
		t.Errorf("a disabled channel got %s", got)
	}
	d := page.sent[0]
	if d.Issue.Title == "" || d.Link != "https://panopticon.example/#/issues/L1" || d.Rule != "disk" || d.Event.ID == 0 {
		t.Errorf("delivery %+v", d)
	}
}

func TestHistoryBeforeTheOutboxIsNotSent(t *testing.T) {
	r := newRig(t)
	r.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	r.feed("a", "disk", "95") // raised before the outbox exists
	ch := &fake{}
	o := r.outbox(spec("all", ch, true, "all"))
	step(t, o, "all")
	if ch.kinds() != "" {
		t.Fatalf("history sent: %s", ch.kinds())
	}
	r.feed("a", "disk", "50")
	step(t, o, "all")
	if ch.kinds() != "recovered" {
		t.Fatalf("got %s", ch.kinds())
	}
}

func records(t *testing.T, o *channels.Outbox, id int64) []channels.Record {
	t.Helper()
	rs, err := o.Deliveries(id)
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

func TestRetryBackoffThroughTheWait(t *testing.T) {
	r := newRig(t)
	r.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	ch := &fake{fail: 2}
	o := r.outbox(spec("all", ch, true, "all"))
	r.feed("a", "disk", "95")
	step(t, o, "all")

	rec := records(t, o, 1)[0]
	if rec.Status != channels.StatusPending || len(rec.Attempts) != 1 || rec.Attempts[0].OK || !rec.NextAt.Equal(r.now.Add(30*time.Second)) {
		t.Fatalf("after one failure: %+v", rec)
	}
	r.advance(29 * time.Second)
	step(t, o, "all")
	if ch.tries != 1 {
		t.Fatalf("retried before the backoff ended: %d tries", ch.tries)
	}
	r.advance(time.Second)
	step(t, o, "all")
	rec = records(t, o, 1)[0]
	if ch.tries != 2 || !rec.NextAt.Equal(r.now.Add(60*time.Second)) {
		t.Fatalf("second failure: tries %d, %+v", ch.tries, rec)
	}
	r.advance(59 * time.Second)
	step(t, o, "all")
	if ch.tries != 2 {
		t.Fatalf("retried before the doubled backoff ended")
	}
	r.advance(time.Second)
	step(t, o, "all")
	rec = records(t, o, 1)[0]
	if rec.Status != channels.StatusSent || len(rec.Attempts) != 3 || !rec.Attempts[2].OK || rec.Attempts[1].Error != "channel down" {
		t.Fatalf("after success: %+v", rec)
	}
	if len(ch.sent) != 1 || ch.sent[0].Attempt != 3 {
		t.Fatalf("sent %+v", ch.sent)
	}
}

func TestBackoffCapsAndGivesUp(t *testing.T) {
	b := channels.Backoff{Base: 30 * time.Second, Max: 5 * time.Minute, MaxAttempts: 3}
	for n, want := range map[int]time.Duration{1: 30 * time.Second, 2: time.Minute, 4: 4 * time.Minute, 5: 5 * time.Minute, 30: 5 * time.Minute} {
		if got := b.Delay(n); got != want {
			t.Errorf("Delay(%d) = %s, want %s", n, got, want)
		}
	}
	r := newRig(t)
	r.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	ch := &fake{err: errors.New("refused")}
	o, err := channels.New(r.db, []channels.Spec{spec("all", ch, true, "all")}, "", b, r.clock, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.feed("a", "disk", "95")
	step(t, o, "all")
	r.advance(30 * time.Second)
	step(t, o, "all")
	r.advance(time.Minute)
	step(t, o, "all")
	r.advance(time.Hour)
	step(t, o, "all")
	rec := records(t, o, 1)[0]
	if ch.tries != 3 || rec.Status != channels.StatusFailed || len(rec.Attempts) != 3 || rec.LastError != "refused" {
		t.Fatalf("tries %d, %+v", ch.tries, rec)
	}
}

func TestPermanentErrorFailsAtOnce(t *testing.T) {
	r := newRig(t)
	r.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	ch := &fake{err: channels.Permanent(errors.New("chat not found"))}
	o := r.outbox(spec("all", ch, true, "all"))
	r.feed("a", "disk", "95")
	step(t, o, "all")
	if rec := records(t, o, 1)[0]; rec.Status != channels.StatusFailed || ch.tries != 1 {
		t.Fatalf("%+v", rec)
	}
}

func TestRestartResumesPendingDeliveries(t *testing.T) {
	r := newRig(t)
	r.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	ch := &fake{fail: 1}
	o := r.outbox(spec("all", ch, true, "all"))
	r.feed("a", "disk", "95")
	step(t, o, "all")
	if ch.tries != 1 {
		t.Fatal("not tried")
	}

	r.restart()
	ch2 := &fake{}
	o = r.outbox(spec("all", ch2, true, "all"))
	step(t, o, "all")
	if len(ch2.sent) != 0 {
		t.Fatal("resent before its backoff ended")
	}
	r.advance(30 * time.Second)
	step(t, o, "all")
	if ch2.kinds() != "raised" {
		t.Fatalf("after restart got %q", ch2.kinds())
	}
	// The cursor survived too: nothing is queued twice.
	r.advance(time.Hour)
	step(t, o, "all")
	if ch2.kinds() != "raised" {
		t.Fatalf("queued twice: %q", ch2.kinds())
	}
}

func TestDeliveriesKeepOrderPerIssue(t *testing.T) {
	r := newRig(t)
	r.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	ch := &fake{fail: 1}
	o := r.outbox(spec("all", ch, true, "all"))
	r.feed("a", "disk", "95")
	r.feed("a", "disk", "50") // raised and recovered on issue 1
	step(t, o, "all")
	if ch.kinds() != "" {
		t.Fatalf("recovered went out before raised: %s", ch.kinds())
	}
	r.feed("b", "disk", "95") // issue 2 is not held up by issue 1
	step(t, o, "all")
	if ch.kinds() != "raised" || ch.sent[0].Issue.ID != 2 {
		t.Fatalf("got %s", ch.kinds())
	}
	r.advance(30 * time.Second)
	step(t, o, "all")
	if ch.kinds() != "raised,raised,recovered" {
		t.Fatalf("got %s", ch.kinds())
	}
}

func TestHangingChannelDoesNotBlockEngineOrOthers(t *testing.T) {
	r := newRig(t)
	r.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	hang := &fake{block: make(chan struct{})}
	ok := &fake{}
	o := r.outbox(spec("hang", hang, true, "all"), spec("ok", ok, true, "all"))
	r.feed("a", "disk", "95")
	if err := o.Dispatch(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { o.DeliverDue(ctx, "hang"); close(done) }()
	// While "hang" waits, the engine keeps evaluating and the other
	// channel delivers.
	r.feed("a", "disk", "50")
	step(t, o, "ok")
	if ok.kinds() != "raised,recovered" {
		t.Fatalf("ok got %s", ok.kinds())
	}
	if ps := r.issues(); len(ps) != 1 || ps[0].State != engine.StateResolved {
		t.Fatalf("engine stuck: %+v", ps)
	}
	cancel()
	<-done
}

func TestTrackingDecisions(t *testing.T) {
	r := newRig(t)
	vault := &fake{tracked: true}
	o := r.outbox(spec("vault", vault, true, "all"))
	r.rule("lasting", engine.SevWarning, engine.TrackLasting, nil)
	r.rule("crit", engine.SevCritical, engine.TrackLasting, nil)
	r.rule("always", engine.SevWarning, engine.TrackAlways, nil)
	r.rule("never", engine.SevCritical, engine.TrackNever, nil)

	r.feed("a", "lasting", "95")
	r.feed("a", "crit", "95")
	r.feed("a", "always", "95")
	r.feed("a", "never", "95")
	step(t, o, "vault")
	tracked := func() map[string]channels.Delivery {
		m := map[string]channels.Delivery{}
		for _, d := range vault.sent {
			if d.Kind == channels.KindTracked {
				m[d.Rule] = d
			}
		}
		return m
	}
	if got := tracked(); len(got) != 1 || got["always"].Issue.ID == 0 {
		t.Fatalf("tracked at once: %v", got)
	}

	// Lasting and critical: not at 9m59s, yes at exactly the grace.
	r.advance(10*time.Minute - time.Second)
	step(t, o, "vault")
	if _, ok := tracked()["lasting"]; ok {
		t.Fatal("tracked before the grace")
	}
	r.advance(time.Second)
	step(t, o, "vault")
	if _, ok := tracked()["lasting"]; !ok {
		t.Fatal("not tracked at the grace")
	}
	if d := tracked()["crit"]; d.Issue.ID == 0 || len(d.Thread) != 1 || d.Thread[0].Kind != engine.EvRaised {
		t.Fatalf("critical after the grace: %+v", d)
	}
	if _, ok := tracked()["never"]; ok {
		t.Fatal("track: never was tracked")
	}
	// Once tracked, every event goes to the vault.
	r.feed("a", "lasting", "50")
	step(t, o, "vault")
	if k := vault.kinds(); !strings.HasSuffix(k, "tracked,recovered") {
		t.Fatalf("vault got %s", k)
	}
}

func TestTrackingRecurrenceAndReopen(t *testing.T) {
	r := newRig(t)
	vault := &fake{tracked: true}
	o := r.outbox(spec("vault", vault, true, "all"))
	r.rule("disk", engine.SevWarning, engine.TrackLasting, nil)
	flap := func() {
		r.feed("a", "disk", "95")
		r.advance(9 * time.Minute)
		r.feed("a", "disk", "50")
		step(t, o, "vault")
	}
	flap() // 1
	r.advance(3 * 24 * time.Hour)
	flap() // 2, within 7 days
	if len(vault.sent) != 0 {
		t.Fatalf("short blips tracked: %s", vault.kinds())
	}
	r.advance(3 * 24 * time.Hour)
	flap() // 3 in 7 days: tracked
	if vault.kinds() != "tracked" || vault.sent[0].Issue.ID != 3 || len(vault.sent[0].Thread) != 2 {
		t.Fatalf("third recurrence: %s %+v", vault.kinds(), vault.sent)
	}

	// A reopen within 24 h of the tracked issue's recovery appends to it.
	r.advance(23 * time.Hour)
	r.feed("a", "disk", "95")
	step(t, o, "vault")
	last := vault.sent[len(vault.sent)-1]
	if last.Kind != channels.KindTracked || last.Issue.ID != 4 || last.ReopenOf != 3 {
		t.Fatalf("reopen: %+v", last)
	}

	// After more than 24 h it is a new issue; a fourth in 7 days is
	// tracked as recurring, not as a reopen.
	r.feed("a", "disk", "50")
	r.advance(25 * time.Hour)
	r.feed("a", "disk", "95")
	step(t, o, "vault")
	last = vault.sent[len(vault.sent)-1]
	if last.Issue.ID != 5 || last.ReopenOf != 0 || last.Kind != channels.KindTracked {
		t.Fatalf("after 25 h: %+v", last)
	}
}

func TestRecurrenceOutsideSevenDaysIsNotTracked(t *testing.T) {
	r := newRig(t)
	vault := &fake{tracked: true}
	o := r.outbox(spec("vault", vault, true, "all"))
	r.rule("disk", engine.SevWarning, engine.TrackLasting, nil)
	for i := 0; i < 3; i++ {
		r.feed("a", "disk", "95")
		r.advance(time.Minute)
		r.feed("a", "disk", "50")
		step(t, o, "vault")
		r.advance(4 * 24 * time.Hour)
	}
	if len(vault.sent) != 0 {
		t.Fatalf("three in twelve days tracked: %s", vault.kinds())
	}
}

func TestTestMessage(t *testing.T) {
	r := newRig(t)
	ch := &fake{}
	o := r.outbox(spec("all", ch, false, "all"))
	if err := o.Test(context.Background(), "all"); err != nil {
		t.Fatal(err)
	}
	if ch.kinds() != channels.KindTest {
		t.Fatalf("got %s", ch.kinds())
	}
	if err := o.Test(context.Background(), "nope"); !errors.Is(err, channels.ErrUnknownChannel) {
		t.Fatalf("unknown: %v", err)
	}
	if rs := records(t, o, 0); len(rs) != 0 {
		t.Fatal("test message stored")
	}
}

func TestSnoozedOrIgnoredIssueDoesNotPage(t *testing.T) {
	r := newRig(t)
	r.eng.CreateRule(engine.Rule{Name: "disk", Type: engine.TypeThreshold, Selector: engine.Selector{Node: "*", Key: "disk"},
		Raise: "[VALUE] > 90", RaiseFor: "0s", Clear: "[VALUE] < 80", ClearFor: "0s", Worse: "[VALUE] > 95", WorseFor: "0s",
		Severity: engine.SevWarning, Track: engine.TrackNever, Enabled: true})
	page, all := &fake{}, &fake{}
	ps := spec("page", page, true, "all")
	ps.Pages = true
	o := r.outbox(ps, spec("all", all, true, "all"))
	r.feed("a", "disk", "92")
	step(t, o, "page", "all")
	if _, err := r.eng.Decide(1, "snooze", r.now.Add(48*time.Hour), "me"); err != nil {
		t.Fatal(err)
	}
	r.feed("a", "disk", "97") // worse while snoozed
	step(t, o, "page", "all")
	r.feed("a", "disk", "50")
	step(t, o, "page", "all")
	if got := page.kinds(); got != "raised,decision,recovered" {
		t.Errorf("paging channel got %s", got)
	}
	if got := all.kinds(); got != "raised,decision,worse,recovered" {
		t.Errorf("other channel got %s", got)
	}
}

// newVault is a rig with an outbox whose vault channel takes tracked issues.
func newVault(t *testing.T) (*rig, *channels.Outbox, *fake) {
	t.Helper()
	r := newRig(t)
	vault := &fake{tracked: true}
	o := r.outbox(spec("vault", vault, true, "all"))
	return r, o, vault
}

func trackedIDs(vault *fake) []int64 {
	vault.mu.Lock()
	defer vault.mu.Unlock()
	var ids []int64
	for _, d := range vault.sent {
		if d.Kind == channels.KindTracked {
			ids = append(ids, d.Issue.ID)
		}
	}
	return ids
}

func TestNoteAfterGrace(t *testing.T) {
	r, o, vault := newVault(t)
	r.rule("disk", engine.SevWarning, engine.TrackLasting, nil)
	r.feed("a", "disk", "95")
	step(t, o, "vault")
	r.advance(9*time.Minute + 59*time.Second)
	step(t, o, "vault")
	if len(trackedIDs(vault)) != 0 {
		t.Fatal("tracked before the grace")
	}
	r.advance(time.Second)
	ts, err := o.PlanTracks(r.now)
	if err != nil || len(ts) != 1 || ts[0].Reason != channels.ReasonLasting {
		t.Fatalf("plan %+v %v", ts, err)
	}
	step(t, o, "vault")
	if got := trackedIDs(vault); len(got) != 1 {
		t.Fatalf("tracked %v", got)
	}
}

func TestBlipLeavesNoNote(t *testing.T) {
	r, o, vault := newVault(t)
	r.rule("disk", engine.SevWarning, engine.TrackLasting, nil)
	r.feed("a", "disk", "95")
	r.advance(9*time.Minute + 59*time.Second)
	r.feed("a", "disk", "50")
	step(t, o, "vault")
	r.advance(24 * time.Hour)
	step(t, o, "vault")
	if len(trackedIDs(vault)) != 0 || strings.Contains(vault.kinds(), "tracked") {
		t.Fatalf("blip noted: %s", vault.kinds())
	}
	if ts, _ := o.PlanTracks(r.now); len(ts) != 0 {
		t.Fatalf("plan %+v", ts)
	}
}

func TestResolvedAfterGraceGetsNote(t *testing.T) {
	r, o, vault := newVault(t)
	r.rule("disk", engine.SevWarning, engine.TrackLasting, nil)
	r.feed("a", "disk", "95")
	r.advance(10 * time.Minute)
	r.feed("a", "disk", "50")
	r.advance(2 * time.Minute)
	if ts, err := o.PlanTracks(r.now); err != nil || len(ts) != 1 || ts[0].Reason != channels.ReasonLasting {
		t.Fatalf("plan %+v %v", ts, err)
	}
	step(t, o, "vault")
	if got := trackedIDs(vault); len(got) != 1 {
		t.Fatalf("tracked %v (%s)", got, vault.kinds())
	}
}

func TestResolvedIssueNotNotedByLaterEvent(t *testing.T) {
	r, o, vault := newVault(t)
	r.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	r.feed("a", "disk", "95")
	r.advance(30 * time.Minute)
	r.feed("a", "disk", "50")
	step(t, o, "vault")
	if len(trackedIDs(vault)) != 0 {
		t.Fatal("tracked by a never rule")
	}
	// Same history under a lasting rule, but the dispatcher already passed
	// the resolve event without noting (rule changed afterwards).
	rules, _ := r.eng.Rules()
	if _, err := r.eng.PatchRule(rules[0].ID, func(ru *engine.Rule) error { ru.Track = engine.TrackLasting; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := r.eng.AddNote(r.issues()[0].ID, engine.EvComment, "me", "later note"); err != nil {
		t.Fatal(err)
	}
	step(t, o, "vault")
	if len(trackedIDs(vault)) != 0 {
		t.Fatalf("resolved issue noted by a later event: %s", vault.kinds())
	}
	if ts, _ := o.PlanTracks(r.now); len(ts) != 0 {
		t.Fatalf("plan %+v", ts)
	}
}

func TestCriticalWaitsForGrace(t *testing.T) {
	r, o, vault := newVault(t)
	r.rule("disk", engine.SevCritical, engine.TrackLasting, nil)
	r.feed("a", "disk", "95")
	r.advance(5 * time.Minute)
	step(t, o, "vault")
	if len(trackedIDs(vault)) != 0 {
		t.Fatal("critical tracked at 5m")
	}
	r.advance(5 * time.Minute)
	step(t, o, "vault")
	if len(trackedIDs(vault)) != 1 {
		t.Fatal("critical not tracked at 10m")
	}
}

func TestThirdOpeningAtOnce(t *testing.T) {
	r, o, vault := newVault(t)
	r.rule("disk", engine.SevWarning, engine.TrackLasting, nil)
	for i := 0; i < 2; i++ {
		r.feed("a", "disk", "95")
		r.advance(time.Minute)
		r.feed("a", "disk", "50")
		step(t, o, "vault")
		r.advance(time.Hour)
	}
	if len(trackedIDs(vault)) != 0 {
		t.Fatal("tracked early")
	}
	r.feed("a", "disk", "95")
	ts, err := o.PlanTracks(r.now)
	if err != nil || len(ts) != 1 || ts[0].Reason != channels.ReasonRecurring || ts[0].IssueID != 3 {
		t.Fatalf("plan %+v %v", ts, err)
	}
	step(t, o, "vault")
	if got := trackedIDs(vault); len(got) != 1 || got[0] != 3 {
		t.Fatalf("tracked %v", got)
	}
}

func TestInformationalNeverNoted(t *testing.T) {
	r, o, vault := newVault(t)
	x := r.rule("info", engine.SevWarning, engine.TrackLasting, nil)
	if _, err := r.eng.PatchRule(x.ID, func(ru *engine.Rule) error { ru.Informational = true; return nil }); err != nil {
		t.Fatal(err)
	}
	r.feed("a", "info", "95")
	r.advance(2 * time.Hour)
	step(t, o, "vault")
	if len(r.issues()) != 1 || len(trackedIDs(vault)) != 0 {
		t.Fatalf("issues %d, vault %s", len(r.issues()), vault.kinds())
	}
}

func TestBackfillInLocalIDOrder(t *testing.T) {
	r, o, vault := newVault(t)
	keys := make([]string, 13)
	for i := 1; i <= 12; i++ {
		keys[i] = "k" + strconv.Itoa(i)
		r.rule(keys[i], engine.SevWarning, engine.TrackLasting, nil)
		r.feed("a", keys[i], "95")
	}
	step(t, o, "vault")
	r.advance(time.Minute)
	for i := 1; i <= 12; i++ {
		if i != 3 && i != 8 && i != 12 {
			r.feed("a", keys[i], "50")
		}
	}
	step(t, o, "vault")
	r.advance(2 * time.Hour)
	ts, err := o.PlanTracks(r.now)
	if err != nil || len(ts) != 3 || ts[0].IssueID != 3 || ts[1].IssueID != 8 || ts[2].IssueID != 12 {
		t.Fatalf("plan %+v %v", ts, err)
	}
	step(t, o, "vault")
	if got := trackedIDs(vault); len(got) != 3 {
		t.Fatalf("tracked %v", got)
	}
}

func TestPlanTracksStoresNothing(t *testing.T) {
	r, o, vault := newVault(t)
	r.rule("disk", engine.SevWarning, engine.TrackAlways, nil)
	r.feed("a", "disk", "95")
	cursor, err := r.db.OutboxCursor()
	if err != nil {
		t.Fatal(err)
	}
	dsBefore, err := r.db.Deliveries(1)
	if err != nil {
		t.Fatal(err)
	}
	ts, err := o.PlanTracks(r.now)
	if err != nil || len(ts) != 1 || ts[0].IssueID != 1 {
		t.Fatalf("plan %+v %v", ts, err)
	}
	if c, err := r.db.OutboxCursor(); err != nil || c != cursor {
		t.Fatalf("cursor %d -> %d (%v)", cursor, c, err)
	}
	if ds, err := r.db.Deliveries(1); err != nil || !reflect.DeepEqual(ds, dsBefore) {
		t.Fatalf("deliveries %+v -> %+v (%v)", dsBefore, ds, err)
	}
	if m, err := r.db.TrackedAmong([]int64{1}); err != nil || len(m) != 0 {
		t.Fatalf("tracked rows %v %v", m, err)
	}
	if len(vault.sent) != 0 {
		t.Fatal("PlanTracks delivered")
	}
	step(t, o, "vault")
	var planned []int64
	for _, tr := range ts {
		planned = append(planned, tr.IssueID)
	}
	if got := trackedIDs(vault); !reflect.DeepEqual(got, planned) {
		t.Fatalf("tracked %v, planned %v", got, planned)
	}
}

func TestRuleChangedNeverPages(t *testing.T) {
	p := newParity(t)
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.feed("a", "disk", "95")
	p.step()
	ps := p.issues()
	if len(ps) != 1 {
		t.Fatalf("issues = %d", len(ps))
	}
	if err := p.eng.AddNote(ps[0].ID, engine.EvRuleChanged, "alex", "Limit for a changed"); err != nil {
		t.Fatal(err)
	}
	p.step()
	if got := p.tg.kinds(); got != "raised" {
		t.Errorf("paging got %q, want only raised", got)
	}
	if got := p.mq.kinds(); got != "raised,"+engine.EvRuleChanged {
		t.Errorf("mqtt got %q", got)
	}
}

func TestRouteSummary(t *testing.T) {
	r := newRig(t)
	o := r.outbox(
		spec("mqtt", &fake{}, true, "all"),
		spec("vault", &fake{}, true, "all"),
		spec("page", &fake{}, true, "raised", "worse"),
		spec("off", &fake{}, false, "all"),
	)
	rule := r.rule("disk", engine.SevWarning, engine.TrackNever, engine.Routes{"reminder": {"vault"}})
	got := o.RouteSummary(rule)
	want := map[string][]string{
		"raised":    {"mqtt", "vault", "page"},
		"worse":     {"mqtt", "vault", "page"},
		"reminder":  {"vault"},
		"recovered": {"mqtt", "vault"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("routes = %v, want %v", got, want)
	}
	if got := (*channels.Outbox)(nil).RouteSummary(rule); len(got) != 4 || got["reminder"] == nil {
		t.Fatalf("nil outbox = %v", got)
	}
}

// A rule change that closes an open issue reaches the channels that take
// recovered, as a normal recovery.
func TestRuleChangeCloseIsDelivered(t *testing.T) {
	p := newParity(t)
	rule := p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.feed("a", "disk", "85")
	p.feed("a", "disk", "95")
	p.step()
	if _, err := p.eng.PatchRuleBy(rule.ID, "alex", func(ru *engine.Rule) error { ru.Raise = "[VALUE] > 99"; return nil }); err != nil {
		t.Fatal(err)
	}
	p.step()
	if got := p.mq.kinds(); got != "raised,recovered" {
		t.Fatalf("mqtt got %q, want the raise then the recovery", got)
	}
	ps := p.issues()
	if len(ps) != 1 || ps[0].State != engine.StateResolved {
		t.Fatalf("issues = %+v", ps)
	}
	if ev := ps[0].Events[len(ps[0].Events)-1]; ev.Who != "alex" {
		t.Fatalf("who = %q", ev.Who)
	}
}

func TestReportedNeverReachesPagingChannels(t *testing.T) {
	r := newRig(t)
	tg, hook, vault, mq := &fake{}, &fake{}, &fake{}, &fake{}
	o := r.outbox(
		channels.Spec{ID: "tg", Type: "telegram", Enabled: true, Events: []string{"all"}, Channel: tg},
		channels.Spec{ID: "hook", Type: "webhook", Enabled: true, Events: []string{"all"}, Channel: hook},
		channels.Spec{ID: "vault", Type: "vault", Enabled: true, Events: []string{"all"}, Channel: vault},
		channels.Spec{ID: "mq", Type: "mqtt", Enabled: true, Events: []string{"all"}, Channel: mq},
	)
	// A rule that routes every routable kind to every channel.
	routes := engine.Routes{}
	for _, k := range engine.RouteKinds {
		routes[k] = []string{"tg", "hook", "vault", "mq"}
	}
	r.rule("disk", engine.SevWarning, engine.TrackNever, routes)
	r.feed("a", "disk", "95")
	step(t, o, "tg", "hook", "vault", "mq")
	ps := r.issues()
	if len(ps) != 1 {
		t.Fatalf("issues %d", len(ps))
	}
	if err := r.eng.AddNote(ps[0].ID, engine.EvReported, "source", "new text"); err != nil {
		t.Fatal(err)
	}
	step(t, o, "tg", "hook", "vault", "mq")
	for name, f := range map[string]*fake{"tg": tg, "hook": hook} {
		if got := f.kinds(); got != "raised" {
			t.Errorf("%s got %q, want only raised", name, got)
		}
	}
	for name, f := range map[string]*fake{"vault": vault, "mq": mq} {
		if got := f.kinds(); got != "raised,"+engine.EvReported {
			t.Errorf("%s got %q", name, got)
		}
	}
}

func TestGateHoldEventNeverReachesPagingChannels(t *testing.T) {
	r := newRig(t)
	tg, hook, vault, mq := &fake{}, &fake{}, &fake{}, &fake{}
	o := r.outbox(
		channels.Spec{ID: "tg", Type: "telegram", Enabled: true, Events: []string{"all"}, Channel: tg},
		channels.Spec{ID: "hook", Type: "webhook", Enabled: true, Events: []string{"all"}, Channel: hook},
		channels.Spec{ID: "vault", Type: "vault", Enabled: true, Events: []string{"all"}, Channel: vault},
		channels.Spec{ID: "mq", Type: "mqtt", Enabled: true, Events: []string{"all"}, Channel: mq},
	)
	routes := engine.Routes{}
	for _, k := range engine.RouteKinds {
		routes[k] = []string{"tg", "hook", "vault", "mq"}
	}
	r.rule("disk", engine.SevWarning, engine.TrackNever, routes)
	r.feed("a", "disk", "95")
	step(t, o, "tg", "hook", "vault", "mq")
	ps := r.issues()
	if len(ps) != 1 {
		t.Fatalf("issues %d", len(ps))
	}
	if err := r.eng.AddNote(ps[0].ID, engine.EvGateHold, "gate", "Held: review tooling failure"); err != nil {
		t.Fatal(err)
	}
	step(t, o, "tg", "hook", "vault", "mq")
	for name, f := range map[string]*fake{"tg": tg, "hook": hook} {
		if got := f.kinds(); got != "raised" {
			t.Errorf("%s got %q, want only raised", name, got)
		}
	}
	for name, f := range map[string]*fake{"vault": vault, "mq": mq} {
		if got := f.kinds(); got != "raised,"+engine.EvGateHold {
			t.Errorf("%s got %q", name, got)
		}
	}
	if !channels.KnownEvent(engine.EvGateHold) {
		t.Error("gate_hold is not a known channel event")
	}
}
