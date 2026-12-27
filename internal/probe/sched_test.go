package probe_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/probe"
	"github.com/giovi321/panopticon/internal/state"
)

// fakeDialer refuses the addresses in down and answers the rest.
type fakeDialer struct {
	mu     sync.Mutex
	down   map[string]bool
	calls  map[string]int
	onDial func() // called on every dial, to act while a check runs
}

func newDialer() *fakeDialer { return &fakeDialer{down: map[string]bool{}, calls: map[string]int{}} }

func (d *fakeDialer) set(addr string, isDown bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if isDown {
		d.down[addr] = true
	} else {
		delete(d.down, addr)
	}
}

func (d *fakeDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if d.onDial != nil {
		d.onDial()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls[address]++
	if d.down[address] {
		return nil, &net.OpError{Op: "dial", Err: os.ErrDeadlineExceeded}
	}
	a, b := net.Pipe()
	b.Close()
	return a, nil
}

type fx struct {
	t    *testing.T
	now  time.Time
	st   *state.State
	dial *fakeDialer
	s    *probe.Scheduler
	sink *recSink
}

// recSink keeps every beat it is handed.
type recSink struct{ beats []probe.Beat }

func (r *recSink) Record(b probe.Beat) { r.beats = append(r.beats, b) }

func (f *fx) clock() time.Time { return f.now }

func loadCfg(t *testing.T, yaml string) config.Probes {
	t.Helper()
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte("auth:\n  mode: none\nprobes:\n"+yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(p, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	return c.Probes
}

func newFx(t *testing.T, yaml string) *fx {
	t.Helper()
	f := &fx{t: t, now: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC), dial: newDialer(), sink: &recSink{}}
	f.st = state.New(f.clock, 5*time.Minute)
	f.s = probe.New(loadCfg(t, yaml), probe.Deps{
		State: f.st, Now: f.clock, Dialer: f.dial, Results: f.sink,
		Jitter: func(time.Duration) time.Duration { return 0 },
	})
	return f
}

func (f *fx) host(id, addr string, tags ...string) {
	f.st.PutNode(state.Node{ID: id, Name: id, Kind: "host", Address: addr, Tags: tags, Origin: state.OriginManual})
}

// advance moves the clock by d in 15 s steps and ticks at each step.
func (f *fx) advance(d time.Duration) {
	f.t.Helper()
	for end := f.now.Add(d); f.now.Before(end); {
		f.now = f.now.Add(15 * time.Second)
		f.s.Tick(context.Background())
	}
}

func (f *fx) avail(id string) string {
	n, _ := f.st.Node(id)
	return n.Availability
}

func (f *fx) item(node, key string) string {
	for _, it := range f.st.Items(node) {
		if it.Key == key {
			return it.Value
		}
	}
	return "<none>"
}

const fromMapCfg = "  from_map: true\n  defaults: {interval: 60s, timeout: 2s, down_after: 2, back_after: 2}\n"

func TestDownOnlyAfterDownAfterFailuresAndUpAfterBackAfter(t *testing.T) {
	f := newFx(t, fromMapCfg)
	f.host("alpha", "10.0.0.1")
	f.s.Tick(context.Background()) // first run at once (jitter 0)
	if f.item("alpha", "probe/tcp22/up") != "true" {
		t.Fatalf("first success: up = %s", f.item("alpha", "probe/tcp22/up"))
	}
	if f.avail("alpha") != "" {
		t.Fatalf("an up node must not be written to: %q", f.avail("alpha"))
	}
	f.dial.set("10.0.0.1:22", true)
	f.advance(60 * time.Second) // failure 1
	if f.item("alpha", "probe/tcp22/up") != "true" || f.avail("alpha") != "" {
		t.Fatalf("one failure toggled: up=%s avail=%q", f.item("alpha", "probe/tcp22/up"), f.avail("alpha"))
	}
	f.advance(45 * time.Second) // 105 s: second run not yet due
	if f.avail("alpha") != "" {
		t.Fatal("went down before the second failure ran")
	}
	f.advance(15 * time.Second) // failure 2
	if f.item("alpha", "probe/tcp22/up") != "false" || f.avail("alpha") != "offline" {
		t.Fatalf("after 2 failures: up=%s avail=%q", f.item("alpha", "probe/tcp22/up"), f.avail("alpha"))
	}
	f.dial.set("10.0.0.1:22", false)
	f.advance(60 * time.Second) // success 1
	if f.avail("alpha") != "offline" || f.item("alpha", "probe/tcp22/up") != "false" {
		t.Fatalf("one success brought it back: avail=%q", f.avail("alpha"))
	}
	f.advance(60 * time.Second) // success 2
	if f.avail("alpha") != "online" || f.item("alpha", "probe/tcp22/up") != "true" {
		t.Fatalf("after 2 successes: avail=%q up=%s", f.avail("alpha"), f.item("alpha", "probe/tcp22/up"))
	}
	if f.item("alpha", "probe/tcp22/latency_ms") == "<none>" {
		t.Error("no latency item")
	}
}

func TestFlappingWithinThresholdsDoesNotToggle(t *testing.T) {
	f := newFx(t, fromMapCfg)
	f.host("alpha", "10.0.0.1")
	f.s.Tick(context.Background())
	for i := 0; i < 6; i++ {
		f.dial.set("10.0.0.1:22", i%2 == 0) // fail, ok, fail, ok ...
		f.advance(60 * time.Second)
		if f.avail("alpha") != "" || f.item("alpha", "probe/tcp22/up") != "true" {
			t.Fatalf("round %d toggled: avail=%q", i, f.avail("alpha"))
		}
	}
	// And the other way, from down: ok, fail, ok, fail never reaches back_after.
	f.dial.set("10.0.0.1:22", true)
	f.advance(180 * time.Second)
	if f.avail("alpha") != "offline" {
		t.Fatal("did not go down")
	}
	for i := 0; i < 6; i++ {
		f.dial.set("10.0.0.1:22", i%2 == 1) // ok, fail, ok, fail ...
		f.advance(60 * time.Second)
		if f.avail("alpha") != "offline" {
			t.Fatalf("recovery flap round %d came back", i)
		}
	}
}

func TestIntervalIsRespected(t *testing.T) {
	f := newFx(t, fromMapCfg)
	f.host("alpha", "10.0.0.1")
	f.advance(10 * time.Minute)
	if n := f.dial.calls["10.0.0.1:22"]; n < 9 || n > 11 {
		t.Errorf("%d probes in 10 minutes at a 60 s interval", n)
	}
}

func TestFromMapSelection(t *testing.T) {
	f := newFx(t, fromMapCfg+`  checks:
    - {id: web, node: delta, type: http, target: "http://10.0.0.4/", interval: 30s}
`)
	f.host("alpha", "10.0.0.1")
	f.host("beta", "")
	f.host("gamma", "10.0.0.3", "probe:none", "path:lan")
	f.host("delta", "10.0.0.4")
	f.host("eps", "10.0.0.5:2222")
	f.s.Tick(context.Background())
	want := "alpha/tcp22,delta/web,eps/tcp2222"
	if got := f.s.String(); got != want {
		t.Errorf("scheduled %s, want %s", got, want)
	}
	// A node added to the map later is picked up; a probe:none tag removes it.
	f.host("zeta", "10.0.0.6")
	f.host("alpha", "10.0.0.1", "probe:none")
	f.advance(15 * time.Second)
	if got, want := f.s.String(), "delta/web,eps/tcp2222,zeta/tcp22"; got != want {
		t.Errorf("after map change scheduled %s, want %s", got, want)
	}
}

func TestFromMapDoesNotMakeNodesReported(t *testing.T) {
	f := newFx(t, fromMapCfg)
	f.host("alpha", "10.0.0.1")
	f.s.Tick(context.Background())
	n, _ := f.st.Node("alpha")
	if n.Origin != state.OriginManual {
		t.Errorf("probe turned a map node into %q", n.Origin)
	}
}

func TestHTTPCheckDoesNotMarkNodeOfflineByDefault(t *testing.T) {
	f := newFx(t, `  defaults: {interval: 60s, timeout: 2s, down_after: 2, back_after: 2}
  checks:
    - {id: web, node: alpha, type: http, target: "http://10.0.0.1/"}
`)
	f.host("alpha", "10.0.0.1")
	f.advance(10 * time.Minute) // the fake dialer answers with a closed pipe: the HTTP check fails
	if f.item("alpha", "probe/web/up") != "false" {
		t.Fatalf("web up = %s", f.item("alpha", "probe/web/up"))
	}
	if f.avail("alpha") != "" {
		t.Errorf("a failing web page set availability %q", f.avail("alpha"))
	}
}

const groupCfg = `  defaults: {interval: 60s, timeout: 2s, down_after: 2, back_after: 2}
  from_map: true
  groups:
    - {node: edge-group, min_down: 2}
`

func (f *fx) groupFixture() {
	f.st.PutNode(state.Node{ID: "edge-group", Name: "Edge uplink", Kind: "network", Origin: state.OriginManual})
	f.host("kestrel", "192.0.2.4", "group:edge-group")
	f.host("heron", "192.0.2.5", "group:edge-group")
	f.host("outpost", "192.0.2.6", "group:edge-group")
	f.host("lan1", "198.51.100.10")
}

func TestGroupMinDown(t *testing.T) {
	f := newFx(t, groupCfg)
	f.groupFixture()
	f.advance(2 * time.Minute)
	if f.avail("edge-group") != "" || f.item("edge-group", "probe/group/up") != "true" {
		t.Fatalf("healthy group: avail=%q up=%s", f.avail("edge-group"), f.item("edge-group", "probe/group/up"))
	}
	f.dial.set("192.0.2.4:22", true)
	f.advance(4 * time.Minute)
	if f.avail("kestrel") != "offline" {
		t.Fatal("member 1 not down")
	}
	if f.avail("edge-group") != "" || f.item("edge-group", "probe/group/down_members") != "1" {
		t.Fatalf("one of three down (min_down 2): avail=%q down_members=%s", f.avail("edge-group"), f.item("edge-group", "probe/group/down_members"))
	}
	f.dial.set("192.0.2.5:22", true)
	f.advance(4 * time.Minute)
	if f.avail("edge-group") != "offline" || f.item("edge-group", "probe/group/up") != "false" {
		t.Fatalf("two of three down: avail=%q", f.avail("edge-group"))
	}
	if f.avail("lan1") != "" {
		t.Error("a host outside the group was touched")
	}
	f.dial.set("192.0.2.5:22", false)
	f.advance(4 * time.Minute)
	if f.avail("edge-group") != "online" {
		t.Fatalf("one member back: group avail=%q", f.avail("edge-group"))
	}
}

func TestGroupWithExplicitMembersAndHubProbe(t *testing.T) {
	f := newFx(t, `  defaults: {interval: 60s, timeout: 2s, down_after: 2, back_after: 2}
  checks:
    - {id: hub, node: edge-group, type: tcp, target: "192.0.2.1:22"}
    - {id: a, node: kestrel, type: tcp, target: "192.0.2.4:22"}
    - {id: b, node: heron, type: tcp, target: "192.0.2.5:22"}
  groups:
    - {node: edge-group, min_down: 2, members: [kestrel, heron]}
`)
	f.st.PutNode(state.Node{ID: "edge-group", Name: "edge", Kind: "network", Origin: state.OriginManual})
	f.host("kestrel", "")
	f.host("heron", "")
	f.advance(2 * time.Minute)
	if f.avail("edge-group") != "" {
		t.Fatal("down at the start")
	}
	f.dial.set("192.0.2.1:22", true) // the hub probe alone marks the network node down
	f.advance(4 * time.Minute)
	if f.avail("edge-group") != "offline" {
		t.Fatalf("hub probe down: %q", f.avail("edge-group"))
	}
	f.dial.set("192.0.2.1:22", false)
	f.advance(4 * time.Minute)
	if f.avail("edge-group") != "online" {
		t.Fatalf("hub back: %q", f.avail("edge-group"))
	}
	f.dial.set("192.0.2.4:22", true)
	f.dial.set("192.0.2.5:22", true)
	f.advance(4 * time.Minute)
	if f.avail("edge-group") != "offline" {
		t.Fatalf("members down: %q", f.avail("edge-group"))
	}
}

func TestOnlineIsNotForcedOnNodeAnotherSourceTookOffline(t *testing.T) {
	f := newFx(t, fromMapCfg)
	f.host("alpha", "10.0.0.1")
	f.advance(2 * time.Minute)
	f.st.SetAvailability("alpha", "mqtt", false) // the agent's last will
	f.advance(5 * time.Minute)
	if f.avail("alpha") != "offline" {
		t.Errorf("probe overrode another source's offline: %q", f.avail("alpha"))
	}
}

func TestMissingNodeIsNotCreated(t *testing.T) {
	f := newFx(t, `  checks:
    - {id: web, node: nowhere, type: tcp, target: "10.0.0.9:22"}
`)
	f.advance(5 * time.Minute)
	if _, ok := f.st.Node("nowhere"); ok {
		t.Error("probe created a node")
	}
	if n := f.dial.calls["10.0.0.9:22"]; n != 0 {
		t.Errorf("probed a node that is not on the map %d times", n)
	}
}

func TestRestartKeepsOwnershipOfOfflineNode(t *testing.T) {
	f := newFx(t, fromMapCfg)
	f.host("alpha", "10.0.0.1")
	f.dial.set("10.0.0.1:22", true)
	f.advance(4 * time.Minute)
	if f.avail("alpha") != "offline" {
		t.Fatal("not offline")
	}
	// New scheduler on the same state: as after a restart that reloads state.
	f.s = probe.New(loadCfg(t, fromMapCfg), probe.Deps{State: f.st, Now: f.clock, Dialer: f.dial, Jitter: func(time.Duration) time.Duration { return 0 }})
	f.dial.set("10.0.0.1:22", false)
	f.advance(4 * time.Minute)
	if f.avail("alpha") != "online" {
		t.Errorf("node stuck offline after restart: %q", f.avail("alpha"))
	}
}

func TestCancellation(t *testing.T) {
	f := newFx(t, fromMapCfg)
	f.host("alpha", "10.0.0.1")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f.s.Tick(ctx)
	if f.item("alpha", "probe/tcp22/up") != "<none>" {
		t.Error("results applied after cancellation")
	}
	done := make(chan struct{})
	ctx2, cancel2 := context.WithCancel(context.Background())
	go func() {
		defer close(done)
		s := probe.New(loadCfg(t, fromMapCfg), probe.Deps{State: f.st, Now: time.Now, Dialer: f.dial})
		s.Run(ctx2)
	}()
	time.Sleep(50 * time.Millisecond)
	cancel2()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not stop")
	}
}

func TestConfigValidation(t *testing.T) {
	for name, y := range map[string]string{
		"bad type":     "  checks:\n    - {id: a, node: n, type: icmp, target: x}\n",
		"no id":        "  checks:\n    - {node: n, type: tcp, target: \"h:1\"}\n",
		"dup":          "  checks:\n    - {id: a, node: n, type: tcp, target: \"h:1\"}\n    - {id: a, node: n, type: tcp, target: \"h:2\"}\n",
		"http no url":  "  checks:\n    - {id: a, node: n, type: http, target: \"host\"}\n",
		"short":        "  checks:\n    - {id: a, node: n, type: tcp, target: \"h:1\", interval: 1s}\n",
		"group no min": "  groups:\n    - {node: \"\"}\n",
	} {
		p := filepath.Join(t.TempDir(), "c.yaml")
		os.WriteFile(p, []byte("auth:\n  mode: none\nprobes:\n"+y), 0o600)
		if _, err := config.Load(p, func(string) string { return "" }); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	c := loadCfg(t, "  checks:\n    - {id: a, node: n, type: tcp, target: \"example.org\"}\n    - {id: b, node: n, type: tls, target: \"https://example.org\"}\n")
	if c.Checks[0].Target != "example.org:22" || c.Checks[1].Target != "example.org:443" {
		t.Errorf("targets %q %q", c.Checks[0].Target, c.Checks[1].Target)
	}
}

func TestSetConfigChangesTheChecksOfTheNextTick(t *testing.T) {
	f := newFx(t, "  concurrency: 4\n")
	f.host("alpha", "10.0.0.1")
	f.s.Tick(context.Background())
	if f.s.String() != "" {
		t.Fatalf("probes = %q, want none", f.s.String())
	}
	next := loadCfg(t, "  concurrency: 4\n  checks:\n    - {id: web, node: alpha, type: tcp, target: '10.0.0.1:80', interval: 30s}\n")
	f.s.SetConfig(next)
	f.s.Tick(context.Background())
	if f.s.String() != "alpha/web" {
		t.Fatalf("probes after SetConfig = %q", f.s.String())
	}
	if f.item("alpha", "probe/web/up") != "true" {
		t.Errorf("the new check did not run: %s", f.item("alpha", "probe/web/up"))
	}
	// Removing the check stops it; the concurrency of the first config stays.
	f.s.SetConfig(loadCfg(t, "  concurrency: 9\n"))
	f.s.Tick(context.Background())
	if f.s.String() != "" {
		t.Errorf("probes after removal = %q", f.s.String())
	}
}

func TestSetConfigIsSafeWhileRunning(t *testing.T) {
	f := newFx(t, "")
	f.host("alpha", "10.0.0.1")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { f.s.Run(ctx); close(done) }()
	for i := 0; i < 50; i++ {
		f.s.SetConfig(loadCfg(t, "  checks:\n    - {id: web, node: alpha, type: tcp, target: '10.0.0.1:80', interval: 30s}\n"))
		f.s.SetConfig(loadCfg(t, ""))
	}
	cancel()
	<-done
}

const oneCheckCfg = "  concurrency: 4\n  checks:\n    - {id: web, node: alpha, type: tcp, target: '10.0.0.1:80', interval: 30s, down_after: 2, back_after: 2}\n"
const twoChecksCfg = "  concurrency: 4\n  checks:\n    - {id: web, node: alpha, type: tcp, target: '10.0.0.1:80', interval: 30s, down_after: 2, back_after: 2}\n    - {id: ssh, node: alpha, type: tcp, target: '10.0.0.1:22', interval: 30s, down_after: 2, back_after: 2}\n"

// A check that took a node offline is removed: nothing decides about the node
// any more, so it goes back online and the check's items are dropped.
func TestRemovingFailingCheckBringsNodeBack(t *testing.T) {
	f := newFx(t, oneCheckCfg)
	f.host("alpha", "10.0.0.1")
	f.dial.set("10.0.0.1:80", true)
	f.advance(3 * time.Minute)
	if f.avail("alpha") != "offline" || f.item("alpha", "probe/web/up") != "false" {
		t.Fatalf("not offline: %q %s", f.avail("alpha"), f.item("alpha", "probe/web/up"))
	}
	f.s.SetConfig(loadCfg(t, "  concurrency: 4\n"))
	f.advance(time.Minute)
	if f.avail("alpha") != "online" {
		t.Errorf("node stays offline after its check was removed: %q", f.avail("alpha"))
	}
	if got := f.item("alpha", "probe/web/up"); got != "<none>" {
		t.Errorf("the removed check's item is still there: %s", got)
	}
}

// With another check still on the node, the node is not set back.
func TestRemovingOneOfTwoChecksKeepsVerdict(t *testing.T) {
	f := newFx(t, twoChecksCfg)
	f.host("alpha", "10.0.0.1")
	f.dial.set("10.0.0.1:80", true)
	f.dial.set("10.0.0.1:22", true)
	f.advance(3 * time.Minute)
	if f.avail("alpha") != "offline" {
		t.Fatal("not offline")
	}
	f.s.SetConfig(loadCfg(t, oneCheckCfg))
	f.advance(time.Minute)
	if f.avail("alpha") != "offline" {
		t.Errorf("the node was set back while a check still fails: %q", f.avail("alpha"))
	}
}

// After a restart the removed check is gone from the config; the node the old
// run took offline is set back.
func TestRemovedFailingCheckAfterRestart(t *testing.T) {
	f := newFx(t, oneCheckCfg)
	f.host("alpha", "10.0.0.1")
	f.dial.set("10.0.0.1:80", true)
	f.advance(3 * time.Minute)
	if f.avail("alpha") != "offline" {
		t.Fatal("not offline")
	}
	f.s = probe.New(loadCfg(t, "  concurrency: 4\n"), probe.Deps{State: f.st, Now: f.clock, Dialer: f.dial, Jitter: func(time.Duration) time.Duration { return 0 }})
	f.advance(time.Minute)
	if f.avail("alpha") != "online" {
		t.Errorf("node stuck offline after a restart without the check: %q", f.avail("alpha"))
	}
}

// A group removed while it holds its node offline: the node goes back online.
func TestRemovingGroupBringsGroupNodeBack(t *testing.T) {
	f := newFx(t, groupCfg)
	f.groupFixture()
	f.dial.set("192.0.2.4:22", true)
	f.dial.set("192.0.2.5:22", true)
	f.advance(6 * time.Minute)
	if f.avail("edge-group") != "offline" {
		t.Fatalf("group not offline: %q", f.avail("edge-group"))
	}
	f.s.SetConfig(loadCfg(t, "  defaults: {interval: 60s, timeout: 2s, down_after: 2, back_after: 2}\n  from_map: true\n"))
	f.advance(time.Minute)
	if f.avail("edge-group") != "online" {
		t.Errorf("group node stays offline: %q", f.avail("edge-group"))
	}
	if got := f.item("edge-group", "probe/group/up"); got != "<none>" {
		t.Errorf("group item still there: %s", got)
	}
	if f.avail("kestrel") != "offline" {
		t.Errorf("a member that is still down was touched: %q", f.avail("kestrel"))
	}
}

func TestSinkGetsEveryRawResult(t *testing.T) {
	f := newFx(t, oneCheckCfg)
	f.host("alpha", "192.0.2.1")
	for i, fail := range []bool{true, false, true, true} {
		f.dial.set("10.0.0.1:80", fail)
		if i > 0 {
			f.now = f.now.Add(30 * time.Second)
		}
		f.s.Tick(context.Background())
		want := map[int]string{0: "<none>", 1: "true", 2: "true", 3: "false"}[i]
		if got := f.item("alpha", "probe/web/up"); got != want {
			t.Fatalf("result %d: up = %s, want %s", i, got, want)
		}
	}
	if len(f.sink.beats) != 4 {
		t.Fatalf("%d beats, want 4", len(f.sink.beats))
	}
	before := []string{"unknown", "unknown", "up", "up"}
	after := []string{"unknown", "up", "up", "down"}
	for i, b := range f.sink.beats {
		if b.Node != "alpha" || b.ID != "web" || b.Result.OK != (i == 1) || b.Before != before[i] || b.After != after[i] {
			t.Errorf("beat %d: %+v", i, b)
		}
		if want := f.now.Add(time.Duration(i-3) * 30 * time.Second); !b.At.Equal(want) {
			t.Errorf("beat %d at %s, want %s", i, b.At, want)
		}
	}
}

func TestSinkGetsLatencyOnFailure(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close() // nothing listens: the dial is refused
	f := newFx(t, "")
	f.host("host1", "")
	sink := &recSink{}
	s := probe.New(loadCfg(t, "  checks:\n    - {id: ssh, node: host1, type: tcp, target: '"+addr+"'}\n"), probe.Deps{
		State: f.st, Now: f.clock, Results: sink,
		Jitter: func(time.Duration) time.Duration { return 0 },
	})
	s.Tick(context.Background())
	if len(sink.beats) != 1 {
		t.Fatalf("%d beats, want 1", len(sink.beats))
	}
	if r := sink.beats[0].Result; r.OK || r.Latency <= 0 || r.Err == "" {
		t.Errorf("result %+v", r)
	}
}

const pauseCfg = "  checks:\n    - {id: ssh, node: host1, type: tcp, target: '192.0.2.1:22', interval: 30s, down_after: 2, back_after: 2}\n"

func (f *fx) status(ref string) probe.CheckStatus {
	f.t.Helper()
	for _, c := range f.s.Checks() {
		if c.Spec.Ref() == ref {
			return c
		}
	}
	f.t.Fatalf("no check %s in %+v", ref, f.s.Checks())
	return probe.CheckStatus{}
}

func (f *fx) noItems(node, prefix string) {
	f.t.Helper()
	for _, it := range f.st.Items(node) {
		if strings.HasPrefix(it.Key, prefix) {
			f.t.Errorf("item %s = %s still there", it.Key, it.Value)
		}
	}
}

func TestPauseReleasesNodeAndForgetsItems(t *testing.T) {
	f := newFx(t, pauseCfg)
	f.host("host1", "192.0.2.1")
	f.advance(2 * time.Minute) // up once: latency item
	f.dial.set("192.0.2.1:22", true)
	f.advance(2 * time.Minute)
	if f.avail("host1") != "offline" || f.item("host1", "probe/ssh/latency_ms") == "<none>" {
		t.Fatalf("setup: avail=%q", f.avail("host1"))
	}
	if st := f.status("host1/ssh"); st.State != "down" || st.Paused {
		t.Fatalf("before the pause: %+v", st)
	}
	calls := f.dial.calls["192.0.2.1:22"]
	f.s.SetPaused(map[string]bool{"host1/ssh": true})
	f.s.Tick(context.Background())
	if f.avail("host1") != "online" {
		t.Errorf("node not released: %q", f.avail("host1"))
	}
	f.noItems("host1", "probe/ssh/")
	if st := f.status("host1/ssh"); st.State != "paused" || !st.Paused {
		t.Errorf("status %+v", st)
	}
	f.advance(2 * time.Minute)
	if n := f.dial.calls["192.0.2.1:22"]; n != calls {
		t.Errorf("paused check dialled %d more times", n-calls)
	}
}

func TestPausedResultInFlightIsDropped(t *testing.T) {
	f := newFx(t, pauseCfg)
	f.host("host1", "192.0.2.1")
	f.s.Tick(context.Background())
	if f.item("host1", "probe/ssh/up") != "true" {
		t.Fatal("setup: not up")
	}
	f.dial.onDial = func() { f.s.SetPaused(map[string]bool{"host1/ssh": true}) }
	f.now = f.now.Add(30 * time.Second)
	f.s.Tick(context.Background())
	f.noItems("host1", "probe/ssh/")
	if len(f.sink.beats) != 1 {
		t.Errorf("%d beats, want only the one before the pause", len(f.sink.beats))
	}
	if st := f.status("host1/ssh"); st.State != "paused" {
		t.Errorf("status %+v", st)
	}
}

func TestResumeStartsUnknown(t *testing.T) {
	f := newFx(t, pauseCfg)
	f.host("host1", "192.0.2.1")
	f.s.Tick(context.Background())
	f.s.SetPaused(map[string]bool{"host1/ssh": true})
	f.s.Tick(context.Background())
	f.s.SetPaused(nil)
	f.dial.set("192.0.2.1:22", true)
	f.s.Tick(context.Background())
	if n := f.dial.calls["192.0.2.1:22"]; n != 2 {
		t.Fatalf("%d dials, want the resumed check to run", n)
	}
	if got := f.item("host1", "probe/ssh/up"); got != "<none>" {
		t.Errorf("up = %s after one failure from unknown", got)
	}
	if st := f.status("host1/ssh"); st.State != "unknown" || st.Paused {
		t.Errorf("status %+v", st)
	}
}

func TestChecksListsMapAndPaused(t *testing.T) {
	f := newFx(t, fromMapCfg+`  checks:
    - {id: web, node: host2, type: http, target: "http://files.example.org/"}
`)
	f.host("host1", "192.0.2.1")
	f.host("host2", "192.0.2.2")
	f.s.SetPaused(map[string]bool{"host2/web": true})
	f.s.Tick(context.Background())
	got := f.s.Checks()
	if len(got) != 2 {
		t.Fatalf("checks %+v", got)
	}
	m, w := got[0], got[1]
	if m.Spec.Ref() != "host1/tcp22" || !m.Spec.FromMap || m.State != "up" || m.Paused || probe.TypeOf(m.Spec) != "tcp" {
		t.Errorf("map check %+v", m)
	}
	if w.Spec.Ref() != "host2/web" || w.Spec.FromMap || w.State != "paused" || !w.Paused || probe.TypeOf(w.Spec) != "http" {
		t.Errorf("explicit check %+v", w)
	}
	got[0].State = "changed"
	if f.s.Checks()[0].State != "up" {
		t.Error("Checks returns its own slice")
	}
}

func TestExpectFailureDoesNotDecideAvailability(t *testing.T) {
	f := newFx(t, `  defaults: {interval: 60s, timeout: 2s, down_after: 2, back_after: 2}
  checks:
    - {id: closed, node: host1, type: tcp, target: "192.0.2.10:23", expect_failure: true}
`)
	f.host("host1", "192.0.2.10")
	f.dial.set("192.0.2.10:23", true)
	f.advance(10 * time.Minute)
	if st := f.status("host1/closed"); st.Spec.Affects || !st.Spec.ExpectFailure {
		t.Errorf("spec = %+v", st.Spec)
	}
	if f.avail("host1") != "" {
		t.Errorf("a port that must stay closed set availability %q", f.avail("host1"))
	}
}

func TestDNSDoesNotDecideAvailabilityByDefault(t *testing.T) {
	f := newFx(t, `  defaults: {interval: 60s, timeout: 2s, down_after: 2, back_after: 2}
  checks:
    - {id: name, node: host1, type: dns, target: files.example.org, record: aaaa, resolver: 192.0.2.53, expect: ["2001:db8::1"]}
`)
	f.host("host1", "192.0.2.10")
	f.advance(10 * time.Minute)
	sp := f.status("host1/name").Spec
	if sp.Affects || sp.Record != "AAAA" || sp.Resolver != "192.0.2.53:53" || len(sp.Expect) != 1 {
		t.Errorf("spec = %+v", sp)
	}
	if f.avail("host1") != "" {
		t.Errorf("a dns check set availability %q", f.avail("host1"))
	}
}

func TestJSONValueItemForNumbersOnly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"n":42,"s":"42"}`))
	}))
	defer srv.Close()
	for _, c := range []struct{ name, path, expect, want string }{
		{"number", "n", "", "42"},
		{"string", "s", "", "<none>"},
		{"failed comparison", "n", "43", "42"},
	} {
		t.Run(c.name, func(t *testing.T) {
			now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
			f := &fx{t: t, now: now}
			f.st = state.New(f.clock, 5*time.Minute)
			cfg := loadCfg(t, `  checks:
    - {id: web, node: host1, type: http, target: "`+srv.URL+`", json_path: "`+c.path+`", json_expect: "`+c.expect+`"}
`)
			f.s = probe.New(cfg, probe.Deps{State: f.st, Now: f.clock,
				Jitter: func(time.Duration) time.Duration { return 0 }})
			f.host("host1", "")
			f.s.Tick(context.Background())
			if got := f.item("host1", "probe/web/json_value"); got != c.want {
				t.Errorf("json_value = %s, want %s", got, c.want)
			}
		})
	}
}

const flagged = `  checks:
    - {node: host1, id: closed, type: tcp, target: "host1.example.org:23", expect_failure: true, down_after: 2, interval: 15s}
`

func TestExpectFailureThresholdsUseHealthy(t *testing.T) {
	f := newFx(t, flagged)
	f.host("host1", "host1.example.org")
	f.dial.set("host1.example.org:23", true)
	f.advance(15 * time.Second)
	if got := f.item("host1", "probe/closed/up"); got != "true" {
		t.Fatalf("up %s after a connect with no answer", got)
	}
	if f.item("host1", "probe/closed/latency_ms") == "<none>" {
		t.Error("no latency for a healthy result")
	}
	f.dial.set("host1.example.org:23", false)
	f.advance(15 * time.Second)
	if got := f.item("host1", "probe/closed/up"); got != "true" {
		t.Fatalf("up %s after one answer", got)
	}
	f.advance(15 * time.Second)
	if got := f.item("host1", "probe/closed/up"); got != "false" {
		t.Errorf("up %s after two answers", got)
	}
}

func TestExpectFailureBeatsCountHealthy(t *testing.T) {
	f := newFx(t, flagged)
	f.host("host1", "host1.example.org")
	f.dial.set("host1.example.org:23", true)
	f.advance(15 * time.Second)
	if len(f.sink.beats) != 1 || !f.sink.beats[0].Result.OK || f.sink.beats[0].After != "up" {
		t.Errorf("beats %+v", f.sink.beats)
	}
}

// Up means the opposite with the flag, so turning it starts the check anew.
func TestExpectFailureChangeResetsState(t *testing.T) {
	f := newFx(t, flagged)
	f.host("host1", "host1.example.org")
	f.dial.set("host1.example.org:23", true)
	f.advance(15 * time.Second)
	for _, yaml := range []string{strings.Replace(flagged, "expect_failure: true, ", "", 1), flagged} {
		before := f.status("host1/closed").State
		f.s.SetConfig(loadCfg(t, yaml))
		// The port stops answering or answers again, so that the next run
		// fails under the new meaning.
		f.dial.set("host1.example.org:23", yaml != flagged)
		f.advance(15 * time.Second)
		if got := f.status("host1/closed").State; got != "unknown" {
			t.Errorf("state %s after the change, was %s", got, before)
		}
		f.advance(15 * time.Second)
		if got := f.status("host1/closed").State; got != "down" {
			t.Errorf("state %s after two failures", got)
		}
	}
}
