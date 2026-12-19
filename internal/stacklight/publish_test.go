package stacklight

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/brokerref"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
)

type fakePub struct {
	msgs []struct {
		topic, body string
		retained    bool
	}
	fail     bool
	attempts int
}

func (f *fakePub) Publish(topic string, payload []byte, retained bool) error {
	f.attempts++
	if f.fail {
		return errors.New("not connected")
	}
	f.msgs = append(f.msgs, struct {
		topic, body string
		retained    bool
	}{topic, string(payload), retained})
	return nil
}

func (f *fakePub) take() map[string]Payload {
	out := map[string]Payload{}
	for _, m := range f.msgs {
		var p Payload
		if m.body != "" {
			json.Unmarshal([]byte(m.body), &p)
		}
		out[m.topic] = p
	}
	f.msgs = nil
	return out
}

type fakeIssues struct{ ps []engine.Issue }

func (f *fakeIssues) Issues(bool) ([]engine.Issue, error) { return f.ps, nil }

// window is a maintenance window from..until for every node.
type window struct{ from, until time.Time }

func (w window) Muted(_ string, at time.Time) bool { return !at.Before(w.from) && at.Before(w.until) }
func (w window) AnyActive(at time.Time) bool       { return w.Muted("", at) }

func hostsOf(st *state.State) func() []NodeFacts {
	return func() []NodeFacts {
		var out []NodeFacts
		for _, h := range st.Hosts() {
			out = append(out, NodeFacts{ID: h.ID, Name: h.Name, State: h.State})
		}
		return out
	}
}

// The publisher sends every topic once at start, nothing while nothing
// changes, and only the changed topics when the fake clock moves a host
// into stale and into a maintenance window.
func TestPublisherOnChangeWithFakeClock(t *testing.T) {
	t0 := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	now := t0
	clock := func() time.Time { return now }
	st := state.New(clock, 5*time.Minute)
	st.Load([]state.Node{{ID: "orion", Name: "ORION", Kind: "host", Origin: state.OriginReported, Availability: "online", LastSeen: t0}}, nil)
	sv := &Service{Issues: &fakeIssues{}, Nodes: hostsOf(st), Now: clock,
		Maint: window{from: t0.Add(10 * time.Minute), until: t0.Add(20 * time.Minute)}}
	if err := sv.Load(); err != nil {
		t.Fatal(err)
	}
	pub := &fakePub{}
	p := &Publisher{Service: sv, Pub: pub, Prefix: "homelab/"}

	if err := p.Tick(); err != nil {
		t.Fatal(err)
	}
	got := pub.take()
	if len(got) != 2 {
		t.Fatalf("start publishes estate and the host: %v", got)
	}
	est := got["homelab/stacklight/estate"]
	if est.Green != On || est.Red != Off || est.Lamps != 5 || est.V != 1 || est.Scope != "estate" {
		t.Fatalf("estate at start: %+v", est)
	}
	if h := got["homelab/stacklight/orion"]; h.Green != Off || h.Node != "orion" || h.Name != "ORION" {
		t.Fatalf("healthy host stays dark: %+v", h)
	}
	for _, m := range pub.msgs {
		if !m.retained {
			t.Fatal("tower messages are retained")
		}
	}

	now = t0.Add(4 * time.Minute)
	p.Tick()
	if got := pub.take(); len(got) != 0 {
		t.Fatalf("nothing changed, nothing sent: %v", got)
	}

	// Past the stale time: the host turns yellow, the estate loses green.
	now = t0.Add(6 * time.Minute)
	p.Tick()
	got = pub.take()
	if len(got) != 2 || got["homelab/stacklight/orion"].Yellow != On || got["homelab/stacklight/estate"].Green != Off {
		t.Fatalf("stale: %v", got)
	}

	// The window starts: white comes on for both.
	now = t0.Add(10 * time.Minute)
	p.Tick()
	got = pub.take()
	if got["homelab/stacklight/orion"].White != On || got["homelab/stacklight/estate"].White != On {
		t.Fatalf("window: %v", got)
	}

	// A failed publish is retried on the next tick.
	now = t0.Add(20 * time.Minute)
	pub.fail = true
	if err := p.Tick(); err == nil {
		t.Fatal("want the publish error")
	}
	pub.fail = false
	p.Tick()
	if got := pub.take(); got["homelab/stacklight/estate"].White != Off {
		t.Fatalf("retry after failure: %v", got)
	}

	// The host is forgotten: its retained message is cleared.
	st.Forget("orion")
	p.Tick()
	var cleared bool
	for _, m := range pub.msgs {
		if m.topic == "homelab/stacklight/orion" && m.body == "" && m.retained {
			cleared = true
		}
	}
	if !cleared {
		t.Fatalf("forgotten host not cleared: %+v", pub.msgs)
	}
}

// A blinking lamp stops after the acknowledgement, and the change reaches
// the topic.
func TestPublisherAcknowledgementStopsBlink(t *testing.T) {
	t0 := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	now := t0
	prob := engine.Issue{ID: 7, Title: "ORION unreachable", Node: "orion", Severity: "critical", State: "open", Opened: t0,
		Events: []engine.Event{{At: t0, Kind: engine.EvRaised, Who: "core"}}}
	fp := &fakeIssues{ps: []engine.Issue{prob}}
	sv := &Service{Issues: fp, Now: func() time.Time { return now },
		Nodes: func() []NodeFacts { return []NodeFacts{{ID: "orion", Name: "ORION", State: "down"}} }}
	sv.Load()
	pub := &fakePub{}
	p := &Publisher{Service: sv, Pub: pub, Prefix: "homelab"}
	p.Tick()
	got := pub.take()
	if got["homelab/stacklight/orion"].Red != Blink || got["homelab/stacklight/estate"].Red != Blink {
		t.Fatalf("new critical blinks: %v", got)
	}
	now = t0.Add(time.Minute)
	fp.ps[0].AcknowledgedAt = now
	p.Tick()
	got = pub.take()
	if got["homelab/stacklight/orion"].Red != On || got["homelab/stacklight/estate"].Red != On {
		t.Fatalf("acknowledged: %v", got)
	}
}

func TestSettingsChangeAppliesToPayload(t *testing.T) {
	sv := &Service{Nodes: func() []NodeFacts { return nil }}
	sv.Load()
	s := sv.Settings()
	s.Lamps = 3
	if _, err := sv.Put(s); err != nil {
		t.Fatal(err)
	}
	pub := &fakePub{}
	(&Publisher{Service: sv, Pub: pub}).Tick()
	var p Payload
	json.Unmarshal([]byte(pub.msgs[0].body), &p)
	if pub.msgs[0].topic != "homelab/stacklight/estate" || p.Lamps != 3 || p.Blue != "" || p.White != "" {
		t.Fatalf("got %s %+v", pub.msgs[0].topic, p)
	}
	if _, err := sv.Put(Settings{Lamps: 9}); err == nil {
		t.Fatal("invalid settings must be refused")
	}
}

func TestTopicSegment(t *testing.T) {
	if got := TopicSegment("ALPHA/node+#"); got != "alpha_node__" {
		t.Fatal(got)
	}
}

// A burst of many node topics all go out in one tick, and a broker that
// stops answering costs one attempt per tick rather than one per topic.
func TestPublisherBurstAndFailureStopsTick(t *testing.T) {
	t0 := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return t0 }
	var nodes []NodeFacts
	for i := 0; i < 60; i++ {
		id := "node" + string(rune('a'+i%26)) + string(rune('a'+i/26))
		nodes = append(nodes, NodeFacts{ID: id, Name: id, State: "up"})
	}
	sv := &Service{Issues: &fakeIssues{}, Nodes: func() []NodeFacts { return nodes }, Now: clock}
	if err := sv.Load(); err != nil {
		t.Fatal(err)
	}
	pub := &fakePub{}
	p := &Publisher{Service: sv, Pub: pub, Prefix: "homelab"}

	pub.fail = true
	if err := p.Tick(); err == nil {
		t.Fatal("a failing broker must surface an error")
	}
	if pub.attempts != 1 {
		t.Fatalf("a failed tick tries once, got %d", pub.attempts)
	}

	pub.fail = false
	if err := p.Tick(); err != nil {
		t.Fatal(err)
	}
	if got := pub.take(); len(got) != 61 {
		t.Fatalf("retry after failure publishes estate and all nodes, got %d", len(got))
	}
	if err := p.Tick(); err != nil || len(pub.msgs) != 0 {
		t.Fatalf("nothing changed, nothing published: %v %d", err, len(pub.msgs))
	}
}

// Nothing is published before Ready returns, and every topic is published
// once after it.
func TestPublisherWaitsForReady(t *testing.T) {
	t0 := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return t0 }
	st := state.New(clock, 5*time.Minute)
	st.Load([]state.Node{{ID: "orion", Name: "ORION", Kind: "host", Origin: state.OriginReported, Availability: "online", LastSeen: t0}}, nil)
	sv := &Service{Issues: &fakeIssues{}, Nodes: hostsOf(st), Now: clock}
	if err := sv.Load(); err != nil {
		t.Fatal(err)
	}
	pub := &syncPub{}
	release := make(chan struct{})
	entered := make(chan struct{})
	p := &Publisher{Service: sv, Pub: pub, Prefix: "homelab", Ready: func(ctx context.Context) {
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
		}
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { p.Run(ctx, time.Hour); close(done) }()
	<-entered
	time.Sleep(50 * time.Millisecond) // the publisher must stay quiet meanwhile
	if n := pub.count(); n != 0 {
		t.Fatalf("%d publishes before Ready returned", n)
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for pub.count() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := pub.count(); n != 2 {
		t.Fatalf("%d publishes after Ready, want estate and one node", n)
	}
	cancel()
	<-done
}

type syncPub struct {
	mu sync.Mutex
	n  int
}

func (s *syncPub) Publish(string, []byte, bool) error {
	s.mu.Lock()
	s.n++
	s.mu.Unlock()
	return nil
}

func (s *syncPub) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.n
}

// namedPub is a fake connection with a name, to tell brokers apart.
type namedPub struct {
	fakePub
	name string
}

func newPublisherRig(t *testing.T) (*Service, *state.State) {
	t.Helper()
	t0 := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return t0 }
	st := state.New(clock, 5*time.Minute)
	st.Load([]state.Node{{ID: "orion", Name: "ORION", Kind: "host", Origin: state.OriginReported, Availability: "online", LastSeen: t0}}, nil)
	sv := &Service{Issues: &fakeIssues{}, Nodes: hostsOf(st), Now: clock}
	if err := sv.Load(); err != nil {
		t.Fatal(err)
	}
	return sv, st
}

// The towers go to the broker the stack light settings name, asked for at
// every tick; a changed choice publishes everything again on the new broker.
func TestPublisherFollowsTheBrokerSetting(t *testing.T) {
	sv, _ := newPublisherRig(t)
	def, edge := &namedPub{name: "default"}, &namedPub{name: "edge"}
	var asked []string
	p := &Publisher{Service: sv, Prefix: "homelab", PubFor: func(id string) Pub {
		asked = append(asked, id)
		switch id {
		case "edge":
			return edge
		case "":
			return def
		}
		return nil
	}}
	if err := p.Tick(); err != nil {
		t.Fatal(err)
	}
	if len(def.take()) != 2 || len(edge.take()) != 0 {
		t.Fatal("an empty broker setting publishes on the default broker")
	}
	s := sv.Settings()
	s.Broker = "edge"
	if _, err := sv.Put(s); err != nil {
		t.Fatal(err)
	}
	if err := p.Tick(); err != nil {
		t.Fatal(err)
	}
	if len(edge.take()) != 2 || len(def.take()) != 0 {
		t.Fatal("the towers did not move to the chosen broker")
	}
	if asked[len(asked)-1] != "edge" {
		t.Fatalf("asked %v", asked)
	}
	// Unchanged towers are not sent again.
	p.Tick()
	if len(edge.take()) != 0 {
		t.Fatal("unchanged towers were published again")
	}
	// A broker that is gone is an error, not a silent skip.
	s.Broker = "gone"
	sv.settings = s
	if err := p.Tick(); err == nil {
		t.Fatal("a missing broker did not fail the tick")
	}
}

func TestSettingsBrokerIsStoredAndChecked(t *testing.T) {
	s, err := Parse([]byte(`{"broker":"edge"}`))
	if err != nil || s.Broker != "edge" {
		t.Fatalf("%+v %v", s, err)
	}
	brokerref.SetCheck(func(id string) bool { return id == "edge" })
	defer brokerref.SetCheck(nil)
	if _, err := Parse([]byte(`{"broker":"edge"}`)); err != nil {
		t.Fatal(err)
	}
	s, err = Parse([]byte(`{"broker":"nope"}`))
	if err != nil || s.Broker != "nope" {
		t.Fatalf("a stored broker that is gone must load: %+v %v", s, err)
	}
	if err := s.CheckBroker(); err == nil || !strings.Contains(err.Error(), `broker "nope" is not an MQTT broker integration`) {
		t.Fatalf("got %v", err)
	}
	if got := Default().Broker; got != "" {
		t.Fatalf("default broker %q", got)
	}
}

// A publish that keeps failing is logged when it starts and when its reason
// changes, not at every tick, and the recovery is logged once.
func TestPublisherLogsAFailureOncePerChange(t *testing.T) {
	sv, _ := newPublisherRig(t)
	logs := &lockedLog{}
	sv.Log = slog.New(slog.NewTextHandler(logs, nil))
	var mu sync.Mutex
	var pub Pub
	p := &Publisher{Service: sv, Prefix: "homelab", PubFor: func(string) Pub { mu.Lock(); defer mu.Unlock(); return pub }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tick := make(chan struct{})
	done := make(chan struct{})
	go func() { p.Run(ctx, time.Hour, tick); close(done) }()
	// Run ticks at start, then after each signal (debounced by a second).
	for i := 0; i < 3; i++ {
		tick <- struct{}{}
		time.Sleep(1100 * time.Millisecond)
	}
	if n := strings.Count(logs.String(), "stack light publish"); n != 1 {
		t.Fatalf("%d warnings for one lasting failure:\n%s", n, logs.String())
	}
	mu.Lock()
	pub = &fakePub{}
	mu.Unlock()
	tick <- struct{}{}
	time.Sleep(1100 * time.Millisecond)
	cancel()
	<-done
	if n := strings.Count(logs.String(), "publishing again"); n != 1 {
		t.Fatalf("recovery logged %d times:\n%s", n, logs.String())
	}
}

type rawStore struct{ raw json.RawMessage }

func (r rawStore) Setting(string) (json.RawMessage, bool, error) { return r.raw, true, nil }
func (r rawStore) PutSetting(string, json.RawMessage) error      { return nil }

// A stored broker that was deleted since does not reset the other settings at
// load: they are kept, the broker is kept, and the gap is logged.
func TestLoadKeepsSettingsWhoseBrokerIsGone(t *testing.T) {
	brokerref.SetCheck(func(string) bool { return false })
	defer brokerref.SetCheck(nil)
	var logs bytes.Buffer
	sv := &Service{Store: rawStore{[]byte(`{"broker":"edge","rateHz":2,"greenOnHealthy":true}`)},
		Log: slog.New(slog.NewTextHandler(&logs, nil))}
	if err := sv.Load(); err != nil {
		t.Fatal(err)
	}
	got := sv.Settings()
	if got.Broker != "edge" || got.RateHz != 2 || !got.GreenOnHealthy {
		t.Fatalf("settings reset at load: %+v", got)
	}
	if strings.Contains(logs.String(), "using defaults") || !strings.Contains(logs.String(), "gone") {
		t.Fatalf("log: %s", logs.String())
	}
}

// lockedLog is a log sink that is safe to read while goroutines write to it.
type lockedLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}
