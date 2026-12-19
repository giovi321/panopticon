package integrations_test

import (
	"bytes"
	"context"
	"errors"
	"github.com/giovi321/panopticon/internal/bindings"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/topo"
)

// fake is a poll type whose objects and failures the test sets per
// instance through script.
type fakeType struct{ id, mode string }

type script struct {
	mu        sync.Mutex
	objects   []string
	fail      bool
	runs      int
	connected bool
	drop      chan struct{}
	avail     map[string]bool
	// fallback, when set, is the node Run puts an item of an unbound
	// object on through the sink's WithFallback.
	fallback string
}

var (
	scriptsMu sync.Mutex
	scripts   = map[string]*script{}
)

func scriptOf(id string) *script {
	scriptsMu.Lock()
	defer scriptsMu.Unlock()
	s, ok := scripts[id]
	if !ok {
		s = &script{drop: make(chan struct{}, 1)}
		scripts[id] = s
	}
	return s
}

func (s *script) set(objects []string, fail bool) {
	s.mu.Lock()
	s.objects, s.fail = objects, fail
	s.mu.Unlock()
}

// Health reports whether the fake connection is up.
func (s *script) Health() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.connected
}

func (s *script) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.runs
}

func init() {
	integrations.Register(fakeType{id: "fake", mode: integrations.ModePoll})
	integrations.Register(fakeType{id: "fakepush", mode: integrations.ModePush})
}

func (f fakeType) Manifest() integrations.Manifest {
	return integrations.Manifest{ID: f.id, Name: "Fake " + f.mode, Version: "0.1", Mode: f.mode, KeyPrefix: "fk",
		SchemaVersion: 1, Interval: time.Minute, AutoAdd: true, Merge: true}
}

func (fakeType) Schema() integrations.Schema {
	return integrations.Schema{URLField: "url", Fields: []integrations.Field{
		{Key: "url", Label: "Address", Type: integrations.FieldURL, Required: true},
		{Key: "token", Label: "Token", Type: integrations.FieldSecret},
	}}
}

func (fakeType) Validate(cfg integrations.Config) error { return nil }

func (fakeType) Test(ctx context.Context, cfg integrations.Config, env integrations.Env) integrations.TestResult {
	return integrations.TestResult{OK: true, Summary: "answered with token " + env.Secrets["token"]}
}

func (f fakeType) New(cfg integrations.Config, env integrations.Env) (integrations.Instance, error) {
	return &fakeInst{env: env, s: scriptOf(env.ID), push: f.mode == integrations.ModePush}, nil
}

type fakeInst struct {
	env  integrations.Env
	s    *script
	push bool
}

func (i *fakeInst) Run(ctx context.Context, sink integrations.Sink) error {
	i.s.mu.Lock()
	i.s.runs++
	objects, fail, avail, fallback := append([]string(nil), i.s.objects...), i.s.fail, i.s.avail, i.s.fallback
	i.s.mu.Unlock()
	if fail {
		return errors.New("refused")
	}
	now := i.env.Clock.Now()
	for _, o := range objects {
		sink.Node(integrations.ExtNode{Ext: "x-" + o, Name: o, Kind: "device", Tags: []string{"fake"}})
		sink.Item(integrations.ExtValue{Node: "x-" + o, Key: "temp", Name: "Temperature", Unit: "°C", Raw: "21.5", At: now})
		if up, ok := avail[o]; ok {
			sink.Availability("x-"+o, up)
		}
	}
	if fs, ok := sink.(interface {
		WithFallback(string) integrations.Sink
	}); ok && fallback != "" {
		fs.WithFallback(fallback).Item(integrations.ExtValue{Node: "ghost", Key: "x/failing", Raw: "true", At: now})
	}
	sink.Complete("", now)
	if !i.push {
		return nil
	}
	i.s.mu.Lock()
	i.s.connected = true
	i.s.mu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-i.s.drop:
		i.s.mu.Lock()
		i.s.connected = false
		i.s.mu.Unlock()
		return errors.New("connection dropped")
	}
}

func (i *fakeInst) Discover(ctx context.Context) (integrations.Inventory, error) {
	return integrations.Inventory{}, nil
}

func (i *fakeInst) Health() integrations.InstanceHealth {
	i.s.mu.Lock()
	defer i.s.mu.Unlock()
	return integrations.InstanceHealth{Connected: i.s.connected}
}

func (i *fakeInst) Close(ctx context.Context) error { return nil }

type rig struct {
	t      *testing.T
	clk    *integrations.FakeClock
	st     *state.State
	db     *store.Store
	mp     *topo.Map
	m      *integrations.Manager
	cancel context.CancelFunc
	logs   *syncWriter
	env    map[string]string
}

var t0 = time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

func newRig(t *testing.T, file ...integrations.FileInstance) *rig {
	t.Helper()
	r := &rig{t: t, clk: integrations.NewFakeClock(t0), logs: &syncWriter{}, env: map[string]string{}}
	scriptsMu.Lock()
	scripts = map[string]*script{} // each test starts with fresh fakes
	scriptsMu.Unlock()
	r.st = state.New(r.clk.Now, 5*time.Minute)
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	r.db = db
	r.mp, err = topo.New(db, r.st, r.clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	eng := engine.New(db, r.st, r.clk.Now, 5*time.Minute, nil)
	eng.SetDeps(r.mp, engine.DefaultSettle)
	if err := eng.Load(); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(r.logs, nil))
	r.m = integrations.New(integrations.Options{Repo: db, State: r.st, Map: r.mp, Clock: r.clk, Log: log, File: file,
		Forget: func(id string) error {
			if err := eng.ForgetNode(id, db.DeleteNode); err != nil {
				return err
			}
			r.mp.NodeForgotten(id)
			return nil
		},
		Secrets: &integrations.Secrets{Getenv: func(k string) string { return r.env[k] }},
		Jitter:  func(time.Duration) time.Duration { return 0 }})
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	if err := r.m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		r.m.Wait()
	})
	return r
}

type syncWriter struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncWriter) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// settle waits until n goroutines wait on the clock: the sweep plus each
// running supervisor.
func (r *rig) settle(n int) {
	r.t.Helper()
	if !r.clk.WaitForWaiters(n, 5*time.Second) {
		r.t.Fatalf("waiters %d, want %d", r.clk.Waiters(), n)
	}
}

// advance moves the clock and waits for the n waiters to be back.
func (r *rig) advance(d time.Duration, n int) {
	r.t.Helper()
	r.clk.Advance(d)
	r.settle(n)
}

func (r *rig) create(id string, cfg integrations.Config) integrations.View {
	r.t.Helper()
	v, err := r.m.Create(integrations.Input{ID: id, Type: "fake", Config: cfg}, "tester")
	if err != nil {
		r.t.Fatal(err)
	}
	return v
}

func health(t *testing.T, m *integrations.Manager, id string) integrations.Health {
	t.Helper()
	v, err := m.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return v.Health
}

func TestPollLifecycleAndHealth(t *testing.T) {
	r := newRig(t)
	s := scriptOf("life")
	s.set([]string{"Sensor A", "Sensor B"}, false)
	r.create("life", integrations.Config{"url": "http://hub.lan"})
	r.settle(2)
	if s.count() != 1 {
		t.Fatalf("runs %d", s.count())
	}
	n, ok := r.st.Node("sensor-a")
	if !ok || n.Name != "Sensor A" || n.Kind != "device" || n.Source != "integration:life" || len(n.Tags) != 1 {
		t.Fatalf("node %+v %v", n, ok)
	}
	items := r.st.Items("sensor-a")
	if len(items) != 1 || items[0].Key != "fk/temp" || items[0].Unit != "°C" || items[0].Source != "integration:life" {
		t.Fatalf("items %+v", items)
	}
	h := health(t, r.m, "life")
	if h.Status != integrations.StatusOK || h.Nodes != 2 || h.Items != 2 || !h.LastOKAt.Equal(t0) {
		t.Fatalf("health %+v", h)
	}

	// One interval later it polls again.
	r.advance(time.Minute, 2)
	if s.count() != 2 {
		t.Fatalf("runs %d", s.count())
	}

	// The source fails: degraded at once, retried after 30 s, 60 s, 120 s;
	// error once three intervals pass without a success.
	s.set([]string{"Sensor A", "Sensor B"}, true)
	r.advance(time.Minute, 2)
	h = health(t, r.m, "life")
	if h.Status != integrations.StatusDegraded || h.LastError != "refused" {
		t.Fatalf("after one failure %+v", h)
	}
	r.advance(30*time.Second, 2)
	r.advance(60*time.Second, 2)
	if h = health(t, r.m, "life"); h.Status != integrations.StatusDegraded {
		t.Fatalf("2.5 intervals without success: %+v", h)
	}
	r.advance(120*time.Second, 2)
	h = health(t, r.m, "life")
	if h.Status != integrations.StatusError || !strings.Contains(h.Detail, "no successful poll") {
		t.Fatalf("after 3 intervals %+v", h)
	}
	if len(h.Errors) != 4 {
		t.Fatalf("errors %d", len(h.Errors))
	}

	// It recovers on the next retry (backoff 240 s).
	s.set([]string{"Sensor A", "Sensor B"}, false)
	r.advance(240*time.Second, 2)
	if h = health(t, r.m, "life"); h.Status != integrations.StatusOK {
		t.Fatalf("recovered %+v", h)
	}

	// The last success and error survive a restart of the manager.
	recs, _ := r.db.Integrations()
	if recs[0].LastError != "refused" || recs[0].LastOKAt.IsZero() {
		t.Fatalf("stored health %+v", recs[0])
	}

	// Disabling stops the supervisor.
	off := false
	if _, err := r.m.Update("life", integrations.Patch{Enabled: &off}, "tester"); err != nil {
		t.Fatal(err)
	}
	if h = health(t, r.m, "life"); h.Status != integrations.StatusDisabled {
		t.Fatalf("disabled %+v", h)
	}
	before := s.count()
	r.clk.Advance(10 * time.Minute)
	r.settle(1)
	if s.count() != before {
		t.Fatal("a disabled instance ran")
	}
}

func TestPushHealth(t *testing.T) {
	r := newRig(t)
	s := scriptOf("push")
	s.set([]string{"Gate"}, false)
	if _, err := r.m.Create(integrations.Input{ID: "push", Type: "fakepush", Config: integrations.Config{"url": "http://hub.lan"}}, "tester"); err != nil {
		t.Fatal(err)
	}
	// Waiters: the sweep and the health sampler while Run blocks.
	r.settle(2)
	if h := health(t, r.m, "push"); h.Status != integrations.StatusStarting && h.Status != integrations.StatusOK {
		t.Fatalf("a connection coming up %+v", h)
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if scriptOf("push").Health() {
			break
		}
	}
	r.advance(15*time.Second, 2)
	if h := health(t, r.m, "push"); h.Status != integrations.StatusOK {
		t.Fatalf("connected %+v", h)
	}
	// The connection drops: reconnecting, then error after 2 min down.
	s.drop <- struct{}{}
	deadline := time.Now().Add(5 * time.Second)
	for health(t, r.m, "push").Status == integrations.StatusOK && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	r.settle(2) // sweep + backoff wait
	if h := health(t, r.m, "push"); h.Status != integrations.StatusDegraded || h.Detail != "reconnecting" {
		t.Fatalf("dropped %+v", h)
	}
	s.set([]string{"Gate"}, true) // reconnects fail
	r.advance(30*time.Second, 2)
	r.advance(60*time.Second, 2)
	if h := health(t, r.m, "push"); h.Status != integrations.StatusDegraded {
		t.Fatalf("90 s down %+v", h)
	}
	r.advance(120*time.Second, 2)
	if h := health(t, r.m, "push"); h.Status != integrations.StatusError || !strings.Contains(h.Detail, "disconnected for") {
		t.Fatalf("down past 2 min %+v", h)
	}
}

func TestGoneAndForgetAfterSevenDays(t *testing.T) {
	r := newRig(t)
	s := scriptOf("gone")
	s.set([]string{"keep", "drop", "edited"}, false)
	r.create("gone", integrations.Config{"url": "http://hub.lan"})
	r.settle(2)
	// A position dragged on the map is a manual edit.
	x, y := 10.0, 20.0
	n, _ := r.st.Node("edited")
	n.X, n.Y = &x, &y
	r.st.PutNode(n)

	s.set([]string{"keep"}, false)
	r.advance(time.Minute, 2)
	bs, _ := r.m.Bindings("gone")
	states := map[string]string{}
	for _, b := range bs {
		states[b.Ext] = b.State
	}
	if states["x-keep"] != integrations.BindActive || states["x-drop"] != integrations.BindGone || states["x-edited"] != integrations.BindGone {
		t.Fatalf("states %v", states)
	}
	// Just under 7 days: still there.
	r.advance(7*24*time.Hour-2*time.Minute, 2)
	r.m.Sweep()
	if _, ok := r.st.Node("drop"); !ok {
		t.Fatal("forgotten before 7 days")
	}
	r.advance(2*time.Minute, 2)
	r.m.Sweep()
	if _, ok := r.st.Node("drop"); ok {
		t.Fatal("gone node not forgotten after 7 days")
	}
	kept, ok := r.st.Node("edited")
	if !ok || kept.Origin != state.OriginManual {
		t.Fatalf("edited node %+v %v: must be kept as manual", kept, ok)
	}
	if _, ok := r.st.Node("keep"); !ok {
		t.Fatal("live node forgotten")
	}
	bs, _ = r.m.Bindings("gone")
	if len(bs) != 1 || bs[0].Ext != "x-keep" {
		t.Fatalf("bindings left %+v", bs)
	}

	// An object that comes back keeps its node.
	s.set([]string{"keep", "drop"}, false)
	r.advance(time.Minute, 2)
	if _, ok := r.st.Node("drop"); !ok {
		t.Fatal("returning object has no node")
	}
}

func TestComebackBeforeForgetKeepsNode(t *testing.T) {
	r := newRig(t)
	s := scriptOf("back")
	s.set([]string{"a"}, false)
	r.create("back", integrations.Config{"url": "http://hub.lan"})
	r.settle(2)
	s.set(nil, false)
	r.advance(time.Minute, 2)
	s.set([]string{"a"}, false)
	r.advance(time.Minute, 2)
	bs, _ := r.m.Bindings("back")
	if bs[0].State != integrations.BindActive || !bs[0].GoneSince.IsZero() || bs[0].NodeID != "a" {
		t.Fatalf("binding %+v", bs[0])
	}
}

func TestForgetNeverZero(t *testing.T) {
	r := newRig(t)
	s := scriptOf("never")
	s.set([]string{"n1"}, false)
	r.create("never", integrations.Config{"url": "http://hub.lan", "forget_after": "0s"})
	r.settle(2)
	s.set(nil, false)
	r.advance(time.Minute, 2)
	r.advance(30*24*time.Hour, 2)
	r.m.Sweep()
	if _, ok := r.st.Node("n1"); !ok {
		t.Fatal("forget_after 0 forgot")
	}
}

func TestInboxWhenAutoAddOff(t *testing.T) {
	r := newRig(t)
	s := scriptOf("inbox")
	s.set([]string{"Plug 1"}, false)
	r.create("inbox", integrations.Config{"url": "http://hub.lan", "auto_add": "none"})
	r.settle(2)
	if _, ok := r.st.Node("plug-1"); ok {
		t.Fatal("node created with auto_add none")
	}
	bs, _ := r.m.Bindings("inbox")
	if len(bs) != 1 || bs[0].State != integrations.BindProposed || bs[0].ProposedNode != "plug-1" || bs[0].Proposal != integrations.ProposeNew {
		t.Fatalf("binding %+v", bs)
	}
	if h := health(t, r.m, "inbox"); h.Proposed != 1 || h.Items != 0 {
		t.Fatalf("health %+v", h)
	}
	if _, err := r.m.Decide("inbox", []integrations.Decision{{Ext: "x-Plug 1", Action: "accept"}}, "tester"); err != nil {
		t.Fatal(err)
	}
	r.advance(time.Minute, 2)
	if _, ok := r.st.Node("plug-1"); !ok {
		t.Fatal("accepted object has no node")
	}
	if len(r.st.Items("plug-1")) != 1 {
		t.Fatal("no item after accept")
	}
}

func TestNameMatchBindsExistingNodeAndMapWins(t *testing.T) {
	r := newRig(t)
	// A node from the agent with a name edited on the map.
	r.st.EnsureNode("wren", "vm", "server-status")
	n, _ := r.st.Node("wren")
	n.Name = "Home Assistant VM"
	r.st.PutNode(n)
	s := scriptOf("match")
	s.set([]string{"WREN"}, false)
	r.create("match", integrations.Config{"url": "http://hub.lan"})
	r.settle(2)
	got, _ := r.st.Node("wren")
	if got.Name != "Home Assistant VM" || got.Kind != "vm" || got.Source != "server-status" {
		t.Fatalf("node %+v: the map and the agent win", got)
	}
	if len(r.st.Items("wren")) != 1 {
		t.Fatal("no integration item on the matched node")
	}
}

func TestAvailabilityPrecedence(t *testing.T) {
	r := newRig(t)
	s := scriptOf("avail")
	s.set([]string{"vm1", "dev1"}, false)
	s.avail = map[string]bool{"vm1": false, "dev1": false}
	// vm1 has an agent that reported online just now.
	r.st.EnsureNode("vm1", "vm", "server-status")
	r.st.Observe(state.Observation{Node: "vm1", Key: "cpu", Source: "server-status", Raw: "3", At: t0})
	r.st.SetAvailability("vm1", "server-status", true)
	r.create("avail", integrations.Config{"url": "http://hub.lan"})
	r.settle(2)
	if n, _ := r.st.Node("vm1"); n.Availability != "online" {
		t.Fatalf("integration overrode the agent: %+v", n)
	}
	if n, _ := r.st.Node("dev1"); n.Availability != "offline" {
		t.Fatalf("integration-only node: %+v", n)
	}
	// Past the agent's stale time the integration takes over.
	r.advance(5*time.Minute, 2)
	if n, _ := r.st.Node("vm1"); n.Availability != "offline" {
		t.Fatalf("after the agent went quiet: %+v", n)
	}
}

// An instance of a config file is stored as one made in the UI: it can be
// edited and deleted.
func TestFileInstancesAreOrdinary(t *testing.T) {
	r := newRig(t, integrations.FileInstance{ID: "fromfile", Type: "fake", Name: "From file", Enabled: true,
		Config: integrations.Config{"url": "http://hub.lan", "token": "env:PANOPTICON_INT_T"}})
	v, err := r.m.Get("fromfile")
	if err != nil || v.ManagedBy != integrations.ManagedUI || v.SecretHosts["token"] != "hub.lan" {
		t.Fatalf("%+v %v", v, err)
	}
	// The secret variable is not set: the instance is in error and says which.
	h := v.Health
	if h.Status != integrations.StatusError || !strings.Contains(h.Detail, "PANOPTICON_INT_T") {
		t.Fatalf("health %+v", h)
	}
	name := "x"
	if _, err := r.m.Update("fromfile", integrations.Patch{Name: &name}, "tester"); err != nil {
		t.Fatalf("update: %v", err)
	}
	if _, err := r.m.Create(integrations.Input{ID: "fromfile", Type: "fake", Config: integrations.Config{"url": "http://a.lan"}}, "t"); !errors.Is(err, integrations.ErrConflict) {
		t.Fatalf("create over a taken id: %v", err)
	}
	if err := r.m.Delete("fromfile", false, "tester"); err != nil {
		t.Fatalf("delete: %v", err)
	}
}

// An instance an earlier version stored as managed by the config file stays,
// as an ordinary instance.
func TestOldFileInstanceBecomesOrdinary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.PutIntegration(integrations.Record{ID: "old", Type: "fake", Name: "Old", Enabled: true, Config: integrations.Config{"url": "http://a.lan"},
		SchemaVersion: 1, ManagedBy: "file", CreatedAt: t0, UpdatedAt: t0})
	st := state.New(func() time.Time { return t0 }, time.Minute)
	mp, _ := topo.New(db, st, func() time.Time { return t0 })
	m := integrations.New(integrations.Options{Repo: db, State: st, Map: mp, Clock: integrations.NewFakeClock(t0)})
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); m.Wait() }()
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if l := m.List(); len(l) != 1 || l[0].ManagedBy != integrations.ManagedUI {
		t.Fatalf("instances: %+v", l)
	}
}

func TestFileInstanceBadConfigStops(t *testing.T) {
	db, _ := store.Open(filepath.Join(t.TempDir(), "p.db"))
	defer db.Close()
	st := state.New(func() time.Time { return t0 }, time.Minute)
	for _, f := range []integrations.FileInstance{
		{ID: "a", Type: "nosuch", Config: integrations.Config{}},
		{ID: "b", Type: "fake", Config: integrations.Config{}},                                       // url missing
		{ID: "c", Type: "fake", Config: integrations.Config{"url": "http://a", "token": "env:HOME"}}, // outside the prefix
		{ID: "Bad Id", Type: "fake", Config: integrations.Config{"url": "http://a"}},
	} {
		m := integrations.New(integrations.Options{Repo: db, State: st, Clock: integrations.NewFakeClock(t0), File: []integrations.FileInstance{f}})
		if err := m.Start(context.Background()); err == nil {
			t.Errorf("%s: started", f.ID)
		}
	}
}

func TestSecretBindingOnUpdate(t *testing.T) {
	r := newRig(t)
	r.env["PANOPTICON_INT_T"] = "s3cret-value"
	scriptOf("sec").set([]string{"a"}, false)
	v := r.create("sec", integrations.Config{"url": "http://hub.lan:8123", "token": "env:PANOPTICON_INT_T"})
	if v.SecretHosts["token"] != "hub.lan:8123" {
		t.Fatalf("bound %v", v.SecretHosts)
	}
	r.settle(2)
	_, err := r.m.Update("sec", integrations.Patch{Config: integrations.Config{"url": "http://elsewhere.lan:8123"}}, "tester")
	if !errors.Is(err, integrations.ErrInvalid) || !strings.Contains(err.Error(), "select the secret again") {
		t.Fatalf("host change without the secret: %v", err)
	}
	v, err = r.m.Update("sec", integrations.Patch{Config: integrations.Config{"url": "http://elsewhere.lan:8123", "token": "env:PANOPTICON_INT_T"}}, "tester")
	if err != nil || v.SecretHosts["token"] != "elsewhere.lan:8123" || len(v.Reselect) != 0 {
		t.Fatalf("%+v %v", v, err)
	}
	// Never a value in a view, nor in the log.
	for _, view := range r.m.List() {
		for _, val := range view.Config {
			if s, ok := val.(string); ok && strings.Contains(s, "s3cret") {
				t.Fatal("secret value in a view")
			}
		}
	}
	if strings.Contains(r.logs.String(), "s3cret") {
		t.Fatal("secret value in the log")
	}
}

func TestTestConnectionRateLimitAndRedaction(t *testing.T) {
	r := newRig(t)
	r.env["PANOPTICON_INT_T"] = "s3cret-value"
	in := integrations.Input{Type: "fake", Config: integrations.Config{"url": "http://hub.lan", "token": "env:PANOPTICON_INT_T"}}
	res, err := r.m.Test(context.Background(), in, "user:a")
	if err != nil || !res.OK {
		t.Fatalf("%+v %v", res, err)
	}
	if strings.Contains(res.Summary, "s3cret") {
		t.Fatalf("secret value in the answer: %q", res.Summary)
	}
	if _, err := r.m.Test(context.Background(), in, "user:a"); !errors.Is(err, integrations.ErrRateLimited) {
		t.Fatalf("second test within 5 s: %v", err)
	}
	if _, err := r.m.Test(context.Background(), in, "user:b"); err != nil {
		t.Fatalf("another user: %v", err)
	}
	r.clk.Advance(5 * time.Second)
	if _, err := r.m.Test(context.Background(), in, "user:a"); err != nil {
		t.Fatalf("after 5 s: %v", err)
	}
	r.clk.Advance(5 * time.Second)
	// A refused reference does not reach the type.
	bad := integrations.Input{Type: "fake", Config: integrations.Config{"url": "http://hub.lan", "token": "env:PANOPTICON_MQTT_PASSWORD"}}
	if _, err := r.m.Test(context.Background(), bad, "user:a"); !errors.Is(err, integrations.ErrInvalid) {
		t.Fatalf("env outside the prefix: %v", err)
	}
}

func TestDeleteKeepsOrForgetsNodes(t *testing.T) {
	r := newRig(t)
	scriptOf("del1").set([]string{"k1"}, false)
	scriptOf("del2").set([]string{"f1"}, false)
	r.create("del1", integrations.Config{"url": "http://hub.lan"})
	r.create("del2", integrations.Config{"url": "http://hub.lan"})
	r.settle(3)
	if err := r.m.Delete("del1", false, "tester"); err != nil {
		t.Fatal(err)
	}
	if n, ok := r.st.Node("k1"); !ok || n.Origin != state.OriginManual {
		t.Fatalf("kept node %+v %v", n, ok)
	}
	if err := r.m.Delete("del2", true, "tester"); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.st.Node("f1"); ok {
		t.Fatal("forgotten node still there")
	}
	if len(r.m.List()) != 0 {
		t.Fatal("instances left")
	}
}

func TestExportYAML(t *testing.T) {
	r := newRig(t)
	r.create("exp", integrations.Config{"url": "http://hub.lan", "token": "file:hub_token"})
	b, err := r.m.ExportYAML("")
	if err != nil {
		t.Fatal(err)
	}
	out := string(b)
	for _, want := range []string{"integrations:", "instances:", "id: exp", "type: fake", "token: file:hub_token", "forget_after: 7d"} {
		if !strings.Contains(out, want) {
			t.Errorf("export lacks %q:\n%s", want, out)
		}
	}
	if _, err := r.m.ExportYAML("nosuch"); !errors.Is(err, integrations.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestCreateRefusesBadConfig(t *testing.T) {
	r := newRig(t)
	cases := []integrations.Config{
		{},                                // url missing
		{"url": "ftp://hub.lan"},          // scheme
		{"url": "http://user:pw@hub.lan"}, // credentials in the URL
		{"url": "http://hub.lan", "token": "abc"},  // a value, not a reference
		{"url": "http://hub.lan", "unknown": true}, // not a field
		{"url": "http://hub.lan", "interval": "5s"},
		{"url": "http://hub.lan", "allow_networks": []any{"not-a-cidr"}},
	}
	for _, c := range cases {
		if _, err := r.m.Create(integrations.Input{Type: "fake", Config: c}, "t"); !errors.Is(err, integrations.ErrInvalid) {
			t.Errorf("%v: %v", c, err)
		}
	}
	if _, err := r.m.Create(integrations.Input{Type: "nosuch"}, "t"); !errors.Is(err, integrations.ErrInvalid) {
		t.Error(err)
	}
}

func TestManualNodeMatchIsOnlyProposed(t *testing.T) {
	r := newRig(t)
	// Hand-made nodes: one whose id is the object's slug, one whose name is.
	r.st.PutNode(state.Node{ID: "ups", Name: "ups", Kind: "device"})
	r.st.PutNode(state.Node{ID: "core-switch", Name: "Main switch", Kind: "network"})
	s := scriptOf("hub")
	s.set([]string{"UPS", "Main switch"}, false)
	r.create("hub", integrations.Config{"url": "http://hub.lan", "auto_add": "all", "merge": "auto"})
	r.settle(2)
	bs, _ := r.m.Bindings("hub")
	want := map[string]string{"x-UPS": "ups", "x-Main switch": "core-switch"}
	for _, b := range bs {
		if b.State != integrations.BindProposed || b.ProposedNode != want[b.Ext] || b.Proposal != integrations.ProposeName {
			t.Fatalf("binding %+v: a manual node match must wait for a decision", b)
		}
	}
	if len(bs) != 2 || len(r.st.Items("ups")) != 0 {
		t.Fatalf("bindings %+v, items on ups %d", bs, len(r.st.Items("ups")))
	}
	if _, ok := r.st.Node("main-switch"); ok {
		t.Fatal("a duplicate node was created")
	}
	objs := r.m.Objects()
	if len(objs) != 2 || objs[0].Instance != "hub" || objs[0].InstanceName == "" {
		t.Fatalf("objects %+v", objs)
	}
}

func TestBoundNodeNeverForgotten(t *testing.T) {
	r := newRig(t)
	s := scriptOf("bound")
	s.set([]string{"keep", "drop", "bound"}, false)
	r.create("bound", integrations.Config{"url": "http://hub.lan"})
	r.settle(2)
	// A systemd unit bound to the reported node: a binding counts as an edit.
	if err := r.db.PutNodeBinding(bindings.Row{Node: "bound", Ref: "unit:orion:x.service", State: bindings.RowBound, At: t0}); err != nil {
		t.Fatal(err)
	}
	// A dismissed suggestion is not a binding.
	if err := r.db.PutNodeBinding(bindings.Row{Node: "drop", Ref: "unit:orion:y.service", State: bindings.RowDismissed, At: t0}); err != nil {
		t.Fatal(err)
	}
	s.set([]string{"keep"}, false)
	r.advance(time.Minute, 2)
	r.advance(7*24*time.Hour-2*time.Minute, 2)
	r.m.Sweep()
	for _, id := range []string{"drop", "bound"} {
		if _, ok := r.st.Node(id); !ok {
			t.Fatalf("%s forgotten before 7 days", id)
		}
	}
	r.advance(2*time.Minute, 2)
	r.m.Sweep()
	if _, ok := r.st.Node("drop"); ok {
		t.Fatal("unbound gone node not forgotten after 7 days")
	}
	n, ok := r.st.Node("bound")
	if !ok || n.Origin != state.OriginManual {
		t.Fatalf("bound node %+v %v: must be kept as manual", n, ok)
	}
}

func TestBoundNodeKeptWhenInstanceDeletedWithForget(t *testing.T) {
	r := newRig(t)
	s := scriptOf("del")
	s.set([]string{"plain", "bound"}, false)
	r.create("del", integrations.Config{"url": "http://hub.lan"})
	r.settle(2)
	if err := r.db.PutNodeBinding(bindings.Row{Node: "bound", Ref: "probe:p1", State: bindings.RowBound, At: t0}); err != nil {
		t.Fatal(err)
	}
	if err := r.m.Delete("del", true, "test"); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.st.Node("plain"); ok {
		t.Fatal("unbound node not forgotten")
	}
	if n, ok := r.st.Node("bound"); !ok || n.Origin != state.OriginManual {
		t.Fatalf("bound node %+v %v", n, ok)
	}
}

// Two instances of one type that report the same node keep separate items:
// the first writes "fk/temp", the second "fk/<id>/temp". The second keeps
// its scoped keys after the first is deleted, and a third made then takes
// the free plain keys.
func TestTwoInstancesOfOneTypeKeepSeparateItems(t *testing.T) {
	r := newRig(t)
	scriptOf("one").set([]string{"Sensor A"}, false)
	scriptOf("two").set([]string{"Sensor A"}, false)
	v1 := r.create("one", integrations.Config{"url": "http://one.lan"})
	r.settle(2)
	v2 := r.create("two", integrations.Config{"url": "http://two.lan"})
	r.settle(3)
	if v1.KeyPrefix != "fk/" || v2.KeyPrefix != "fk/two/" {
		t.Fatalf("key prefixes %q %q", v1.KeyPrefix, v2.KeyPrefix)
	}
	got := map[string]string{}
	for _, it := range r.st.Items("sensor-a") {
		got[it.Key] = it.Source
	}
	if len(got) != 2 || got["fk/temp"] != "integration:one" || got["fk/two/temp"] != "integration:two" {
		t.Fatalf("items on sensor-a %v", got)
	}
	recs, _ := r.db.Integrations()
	for _, rec := range recs {
		if rec.ScopedKeys != (rec.ID == "two") {
			t.Fatalf("stored %s scoped %v", rec.ID, rec.ScopedKeys)
		}
	}

	// An edit does not move the keys.
	name := "Renamed"
	if _, err := r.m.Update("two", integrations.Patch{Name: &name}, "t"); err != nil {
		t.Fatal(err)
	}
	if v, _ := r.m.Get("two"); v.KeyPrefix != "fk/two/" {
		t.Fatalf("after rename %q", v.KeyPrefix)
	}
	if err := r.m.Delete("one", false, "t"); err != nil {
		t.Fatal(err)
	}
	if v, _ := r.m.Get("two"); v.KeyPrefix != "fk/two/" {
		t.Fatalf("after deleting the first %q", v.KeyPrefix)
	}
	scriptOf("three").set(nil, false)
	if v := r.create("three", integrations.Config{"url": "http://three.lan"}); v.KeyPrefix != "fk/" {
		t.Fatalf("third %q", v.KeyPrefix)
	}
}

// A config-file instance added next to an existing one of its type gets
// scoped keys, and keeps them across restarts.
func TestFileInstanceScopedKeys(t *testing.T) {
	r := newRig(t,
		integrations.FileInstance{ID: "fa", Type: "fake", Enabled: true, Config: integrations.Config{"url": "http://a.lan"}},
		integrations.FileInstance{ID: "fb", Type: "fake", Enabled: true, Config: integrations.Config{"url": "http://b.lan"}})
	a, _ := r.m.Get("fa")
	b, _ := r.m.Get("fb")
	if a.KeyPrefix != "fk/" || b.KeyPrefix != "fk/fb/" {
		t.Fatalf("key prefixes %q %q", a.KeyPrefix, b.KeyPrefix)
	}
}

func failingFlag(r *rig, node, id string) string {
	for _, it := range r.st.Items(node) {
		if it.Key == integrations.FailingKey(id) {
			return it.Value
		}
	}
	return "missing"
}

func TestFailingFlagFollowsHealth(t *testing.T) {
	r := newRig(t)
	s := scriptOf("flag")
	s.set([]string{"Sensor A"}, false)
	r.create("flag", integrations.Config{"url": "http://hub.lan"})
	r.settle(2)
	own := integrations.InstanceNode("flag")
	if n, ok := r.st.Node(own); !ok || n.Kind != "service" || n.Source != "integration:flag" {
		t.Fatalf("instance node %+v %v", n, ok)
	}
	if v := failingFlag(r, own, "flag"); v != "false" {
		t.Fatalf("healthy flag %q", v)
	}

	// Fails until three intervals pass without a success: error, flag true.
	s.set([]string{"Sensor A"}, true)
	r.advance(time.Minute, 2)
	if v := failingFlag(r, own, "flag"); v != "false" {
		t.Fatalf("degraded flag %q, want false", v)
	}
	r.advance(30*time.Second, 2)
	r.advance(60*time.Second, 2)
	r.advance(120*time.Second, 2)
	if h := health(t, r.m, "flag"); h.Status != integrations.StatusError {
		t.Fatalf("health %+v", h)
	}
	if v := failingFlag(r, own, "flag"); v != "true" {
		t.Fatalf("error flag %q", v)
	}

	// Recovery clears it.
	s.set([]string{"Sensor A"}, false)
	r.advance(240*time.Second, 2)
	if v := failingFlag(r, own, "flag"); v != "false" {
		t.Fatalf("recovered flag %q", v)
	}

	// Failing again, then disabling clears the flag so an issue closes.
	s.set([]string{"Sensor A"}, true)
	r.advance(time.Minute, 2)
	r.advance(30*time.Second, 2)
	r.advance(60*time.Second, 2)
	r.advance(120*time.Second, 2)
	if v := failingFlag(r, own, "flag"); v != "true" {
		t.Fatalf("flag before disable %q", v)
	}
	off := false
	if _, err := r.m.Update("flag", integrations.Patch{Enabled: &off}, "tester"); err != nil {
		t.Fatal(err)
	}
	if v := failingFlag(r, own, "flag"); v != "false" {
		t.Fatalf("disabled flag %q", v)
	}
}

// A rename restarts the instance, and the fallback node of its sink takes
// the new name on the next run. The fallback node is not the instance node,
// so the failing flag cannot rename it.
func TestFallbackNodeFollowsRenameThroughUpdate(t *testing.T) {
	r := newRig(t)
	s := scriptOf("ren")
	s.mu.Lock()
	s.fallback = "ren-fallback"
	s.mu.Unlock()
	if _, err := r.m.Create(integrations.Input{ID: "ren", Type: "fake", Name: "Old name", Config: integrations.Config{"url": "http://hub.lan"}}, "tester"); err != nil {
		t.Fatal(err)
	}
	r.settle(2)
	if n, ok := r.st.Node("ren-fallback"); !ok || n.Name != "Integration Old name" {
		t.Fatalf("before rename: %+v %v", n, ok)
	}
	name := "New name"
	if _, err := r.m.Update("ren", integrations.Patch{Name: &name}, "tester"); err != nil {
		t.Fatal(err)
	}
	// The restarted supervisor runs at once and writes the item again.
	got := ""
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		n, _ := r.st.Node("ren-fallback")
		if got = n.Name; got == "Integration New name" {
			return
		}
	}
	t.Fatalf("after rename: %q", got)
}

func TestFailingFlagOnAttachedNode(t *testing.T) {
	r := newRig(t)
	r.st.EnsureNode("orion", "host", "test")
	s := scriptOf("att")
	s.set([]string{"Sensor A"}, false)
	r.create("att", integrations.Config{"url": "http://hub.lan", "attach_node": "orion"})
	r.settle(2)
	if v := failingFlag(r, "orion", "att"); v != "false" {
		t.Fatalf("flag on the attached node %q", v)
	}
	if _, ok := r.st.Node(integrations.InstanceNode("att")); ok {
		t.Fatal("an instance node was made although the instance is attached")
	}
}

// With FileKeepStored (a config file that is still read) a file instance
// whose id is stored leaves the stored one as it is, an edit in Settings
// included; a new id is still created. Without it the file's version
// replaces the stored one (the import start).
func TestFileKeepStoredLeavesEditedInstance(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.PutIntegration(integrations.Record{ID: "lab", Type: "fake", Name: "Edited", Enabled: true, Config: integrations.Config{"url": "http://edited.lan"},
		SchemaVersion: 1, ManagedBy: integrations.ManagedUI, CreatedAt: t0, UpdatedAt: t0})
	file := []integrations.FileInstance{
		{ID: "lab", Type: "fake", Name: "From file", Enabled: true, Config: integrations.Config{"url": "http://file.lan"}},
		{ID: "new", Type: "fake", Name: "New", Enabled: true, Config: integrations.Config{"url": "http://new.lan"}},
	}
	start := func(keep bool) map[string]integrations.Record {
		st := state.New(func() time.Time { return t0 }, time.Minute)
		mp, _ := topo.New(db, st, func() time.Time { return t0 })
		m := integrations.New(integrations.Options{Repo: db, State: st, Map: mp, Clock: integrations.NewFakeClock(t0), File: file, FileKeepStored: keep})
		ctx, cancel := context.WithCancel(context.Background())
		if err := m.Start(ctx); err != nil {
			t.Fatal(err)
		}
		cancel()
		m.Wait()
		recs, _ := db.Integrations()
		out := map[string]integrations.Record{}
		for _, r := range recs {
			out[r.ID] = r
		}
		return out
	}
	got := start(true)
	if r := got["lab"]; r.Name != "Edited" || r.Config.String("url") != "http://edited.lan" {
		t.Errorf("kept: %+v", r)
	}
	if _, ok := got["new"]; !ok {
		t.Error("a new id was not created")
	}
	got = start(false)
	if r := got["lab"]; r.Name != "From file" || r.Config.String("url") != "http://file.lan" {
		t.Errorf("replaced: %+v", r)
	}
}
