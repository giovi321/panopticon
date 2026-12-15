package brokers

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	mochi "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"
	"github.com/mochi-mqtt/server/v2/packets"

	"github.com/giovi321/panopticon/internal/integrations"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// testBroker runs an in-process broker; rules nil allows everyone.
func testBroker(t *testing.T, rules auth.AuthRules) (*mochi.Server, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	addr := ln.Addr().String()
	ln.Close()
	if rules == nil {
		rules = auth.AuthRules{{Allow: true}}
	}
	b := mochi.New(&mochi.Options{InlineClient: true})
	must(t, b.AddHook(new(auth.Hook), &auth.Options{Ledger: &auth.Ledger{Auth: rules}}))
	must(t, b.AddListener(listeners.NewTCP(listeners.Config{ID: "t", Address: addr})))
	go b.Serve()
	t.Cleanup(func() { b.Close() })
	return b, addr
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// instances is a mutable instance list for a Manager.
type instances struct {
	mu   sync.Mutex
	list []Instance
	def  string
}

func (s *instances) get() []Instance {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Instance(nil), s.list...)
}

func (s *instances) setDefault(id string) {
	s.mu.Lock()
	s.def = id
	s.mu.Unlock()
}

func (s *instances) add(in Instance) {
	s.mu.Lock()
	s.list = append(s.list, in)
	s.mu.Unlock()
}

func newManager(s *instances) *Manager {
	return New(Options{RetryInterval: 50 * time.Millisecond, Instances: s.get, Default: func() string {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.def
	}})
}

var t0 = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

// serve runs ServeBroker until the returned stop is called; stop waits for
// it to return.
func serve(m *Manager, id string, c integrations.BrokerConfig) func() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		m.ServeBroker(ctx, id, c)
		close(done)
	}()
	return func() {
		cancel()
		<-done
	}
}

type inbox struct {
	mu   sync.Mutex
	msgs []string
}

func (b *inbox) add(topic string, payload []byte) {
	b.mu.Lock()
	b.msgs = append(b.msgs, topic+"="+string(payload))
	b.mu.Unlock()
}

func (b *inbox) has(s string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, m := range b.msgs {
		if m == s {
			return true
		}
	}
	return false
}

// A watch made before its broker exists attaches when the broker appears.
func TestWatchBeforeBrokerExistsAttaches(t *testing.T) {
	b, addr := testBroker(t, nil)
	s := &instances{}
	m := newManager(s)
	var got inbox
	stop, err := m.Watch("", "sensors/#", got.add)
	must(t, err)
	defer stop()
	if at := m.watchAttached("sensors/#"); len(at) != 1 || at[0] != "" {
		t.Fatalf("attached before any broker: %v", at)
	}

	s.add(Instance{ID: "b1", Name: "One", Enabled: true, CreatedAt: t0})
	defer serve(m, "b1", integrations.BrokerConfig{Broker: "tcp://" + addr, ClientID: "w1"})()
	waitFor(t, "connect", func() bool { return m.Connected("b1") })
	waitFor(t, "a delivered message", func() bool {
		must(t, b.Publish("sensors/hall", []byte("21"), false, 0))
		time.Sleep(30 * time.Millisecond)
		return got.has("sensors/hall=21")
	})
	if at := m.watchAttached("sensors/#"); len(at) != 1 || at[0] != "b1" {
		t.Errorf("attached to %v, want b1", at)
	}
	if st := m.BrokerState("b1"); !st.Connected || st.LastMessageAt.IsZero() {
		t.Errorf("state %+v", st)
	}
}

// A connection replaced by a save keeps the watches and the agent
// subscriptions: both are applied to the new connection.
func TestReplacedConnectionKeepsSubscriptions(t *testing.T) {
	b, addr := testBroker(t, nil)
	s := &instances{list: []Instance{{ID: "b1", Enabled: true, CreatedAt: t0}}}
	m := newManager(s)
	var agentMsgs inbox
	var agentCalls sync.Map
	m.SetAgents(func(id string, c integrations.BrokerConfig) ([]string, func(string, []byte, bool)) {
		agentCalls.Store(c.ClientID, true)
		return []string{c.BaseTopic + "/#"}, func(topic string, payload []byte, _ bool) { agentMsgs.add(topic, payload) }
	})
	var got inbox
	stop, err := m.Watch("b1", "z2m/+", got.add)
	must(t, err)
	defer stop()

	cfg := integrations.BrokerConfig{Broker: "tcp://" + addr, ClientID: "first", Agents: true, BaseTopic: "server-status"}
	stopFirst := serve(m, "b1", cfg)
	waitFor(t, "first connect", func() bool { return m.Connected("b1") })
	waitFor(t, "watch on the first connection", func() bool {
		must(t, b.Publish("z2m/a", []byte("1"), false, 0))
		time.Sleep(30 * time.Millisecond)
		return got.has("z2m/a=1")
	})
	stopFirst()
	if m.Connected("b1") {
		t.Fatal("connected after the connection stopped")
	}

	cfg.ClientID, cfg.BaseTopic = "second", "agents"
	defer serve(m, "b1", cfg)()
	waitFor(t, "second connect", func() bool { return m.Connected("b1") })
	waitFor(t, "watch on the replaced connection", func() bool {
		must(t, b.Publish("z2m/b", []byte("2"), false, 0))
		time.Sleep(30 * time.Millisecond)
		return got.has("z2m/b=2")
	})
	waitFor(t, "agent topics of the new connection", func() bool {
		must(t, b.Publish("agents/host1/cpu", []byte("5"), false, 0))
		time.Sleep(30 * time.Millisecond)
		return agentMsgs.has("agents/host1/cpu=5")
	})
	if _, ok := agentCalls.Load("second"); !ok {
		t.Error("the agent handler was not built for the new connection")
	}
}

// The default broker is the setting when it names an instance, else the
// earliest-created instance; a watch on the default moves when it changes.
func TestDefaultResolutionAndFallback(t *testing.T) {
	s := &instances{}
	m := newManager(s)
	if _, err := m.Resolve(""); !errors.Is(err, ErrNoBroker) || !strings.Contains(err.Error(), "no MQTT broker is set up") {
		t.Fatalf("no broker: %v", err)
	}
	s.add(Instance{ID: "late", Enabled: true, CreatedAt: t0.Add(time.Hour)})
	s.add(Instance{ID: "early", Enabled: true, CreatedAt: t0})
	if id := m.DefaultID(); id != "early" {
		t.Errorf("default = %q, want the earliest created", id)
	}
	s.setDefault("late")
	if id, err := m.Resolve(""); id != "late" || err != nil {
		t.Errorf("default with the setting = %q %v", id, err)
	}
	s.setDefault("gone")
	if id := m.DefaultID(); id != "early" {
		t.Errorf("default naming a missing instance = %q, want the fallback", id)
	}

	// A watch on the default follows a change of the setting.
	_, a1 := testBroker(t, nil)
	_, a2 := testBroker(t, nil)
	s.setDefault("")
	defer serve(m, "early", integrations.BrokerConfig{Broker: "tcp://" + a1, ClientID: "e"})()
	defer serve(m, "late", integrations.BrokerConfig{Broker: "tcp://" + a2, ClientID: "l"})()
	waitFor(t, "both connected", func() bool { return m.Connected("early") && m.Connected("late") })
	stop, err := m.Watch("", "x/#", func(string, []byte) {})
	must(t, err)
	defer stop()
	if at := m.watchAttached("x/#"); at[0] != "early" {
		t.Fatalf("attached to %v", at)
	}
	s.setDefault("late")
	m.Changed()
	waitFor(t, "the watch on the new default", func() bool { return m.watchAttached("x/#")[0] == "late" })
	ov := m.Overview()
	if ov.Default != "late" || len(ov.Brokers) != 2 || ov.Brokers[0].ID != "early" || !ov.Brokers[1].Default {
		t.Errorf("overview %+v", ov)
	}
}

// A consumer bound to a missing or disabled broker gets an error that says
// so, never a silent no-op.
func TestMissingAndDisabledBroker(t *testing.T) {
	s := &instances{list: []Instance{{ID: "off", Enabled: false, CreatedAt: t0}}}
	m := newManager(s)
	err := Ref{M: m, ID: "nope"}.Publish("a", []byte("1"), false)
	if !errors.Is(err, ErrNoBroker) || !strings.Contains(err.Error(), `MQTT broker "nope" does not exist`) {
		t.Errorf("missing: %v", err)
	}
	err = Ref{M: m, ID: "off"}.Publish("a", []byte("1"), false)
	if !errors.Is(err, ErrNoBroker) || !strings.Contains(err.Error(), `MQTT broker "off" is disabled`) {
		t.Errorf("disabled: %v", err)
	}
	if _, err := (Ref{M: m, ID: "off"}).Subscribe("a", func([]byte) {}); !errors.Is(err, ErrNoBroker) {
		t.Errorf("subscribe on a disabled broker: %v", err)
	}
	if err := (Ref{}).Publish("a", nil, false); !errors.Is(err, ErrNoBroker) {
		t.Errorf("no manager: %v", err)
	}
	if (Ref{M: m, ID: "off"}).Connected() {
		t.Error("a disabled broker reads connected")
	}
	if _, err := m.Command("host1", "refresh", []byte("1")); !errors.Is(err, ErrNoBroker) {
		t.Errorf("command without a usable broker: %v", err)
	}
}

// A command goes to the broker the node's messages came from, under that
// broker's base topic; a node never seen goes to the default broker.
func TestCommandGoesToTheNodesBroker(t *testing.T) {
	b1, a1 := testBroker(t, nil)
	b2, a2 := testBroker(t, nil)
	s := &instances{list: []Instance{{ID: "one", Enabled: true, CreatedAt: t0}, {ID: "two", Enabled: true, CreatedAt: t0.Add(time.Minute)}}}
	m := newManager(s)
	defer serve(m, "one", integrations.BrokerConfig{Broker: "tcp://" + a1, ClientID: "c1", Agents: true, BaseTopic: "ss"})()
	defer serve(m, "two", integrations.BrokerConfig{Broker: "tcp://" + a2, ClientID: "c2", Agents: true, BaseTopic: "lab"})()
	waitFor(t, "both connected", func() bool { return m.Connected("one") && m.Connected("two") })

	var got1, got2 inbox
	must(t, b1.Subscribe("#", 1, func(_ *mochi.Client, _ packets.Subscription, pk packets.Packet) { got1.add(pk.TopicName, pk.Payload) }))
	must(t, b2.Subscribe("#", 2, func(_ *mochi.Client, _ packets.Subscription, pk packets.Packet) { got2.add(pk.TopicName, pk.Payload) }))

	m.NoteNode("host2", "two")
	topic, err := m.Command("host2", "refresh", []byte("1"))
	must(t, err)
	if topic != "lab/host2/cmd/refresh" {
		t.Errorf("topic %q", topic)
	}
	waitFor(t, "command on the node's broker", func() bool { return got2.has("lab/host2/cmd/refresh=1") })
	topic, err = m.Command("host9", "refresh", []byte("1"))
	must(t, err)
	if topic != "ss/host9/cmd/refresh" {
		t.Errorf("unseen node topic %q", topic)
	}
	waitFor(t, "command on the default broker", func() bool { return got1.has("ss/host9/cmd/refresh=1") })
	if got1.has("lab/host2/cmd/refresh=1") {
		t.Error("the command also went to the other broker")
	}
}

// Probe reports a refused login, an accepted one with the agent messages,
// and a host the guard refuses in words that name network.allow.
func TestProbe(t *testing.T) {
	b, addr := testBroker(t, auth.AuthRules{{Username: "ann", Password: "right-pass", Allow: true}})
	must(t, b.Publish("server-status/host1/availability", []byte("online"), true, 0))
	ctx := context.Background()
	bad := Probe(ctx, integrations.BrokerConfig{Broker: "tcp://" + addr, Username: "ann", Password: "wrong-pass", ClientID: "p1"}, 0)
	if bad.Accepted || bad.Problem == "" || strings.Contains(bad.Problem, "wrong-pass") {
		t.Errorf("bad login: %+v", bad)
	}
	good := Probe(ctx, integrations.BrokerConfig{Broker: "tcp://" + addr, Username: "ann", Password: "right-pass", ClientID: "p2",
		Agents: true, BaseTopic: "server-status"}, 3*time.Second)
	if !good.Accepted || good.Messages < 1 {
		t.Errorf("good login: %+v", good)
	}

	g := &integrations.Guard{Allow: []netip.Prefix{netip.MustParsePrefix("198.51.100.0/24")}}
	refused := Probe(ctx, integrations.BrokerConfig{Broker: "tcp://" + addr, ClientID: "p3", Dial: g.DialFunc(nil)}, 0)
	if refused.Accepted || !strings.Contains(refused.Problem, "network.allow") || !strings.Contains(refused.Problem, "127.0.0.1") {
		t.Errorf("refused host: %+v", refused)
	}
	if p := Probe(ctx, integrations.BrokerConfig{Broker: "mqtt://host1:1883"}, 0); p.Accepted || !strings.Contains(p.Problem, "tcp or ssl") {
		t.Errorf("bad scheme: %+v", p)
	}
}

// gateHook is a broker hook for tests: it lets everyone in, refuses
// subscriptions to deny while refuse is set, and holds the acknowledgement
// of subscriptions to slow for delay.
type gateHook struct {
	mochi.HookBase
	deny   string
	refuse atomic.Bool
	slow   string
	delay  time.Duration
}

func (h *gateHook) ID() string { return "gate" }
func (h *gateHook) Provides(b byte) bool {
	return bytes.Contains([]byte{mochi.OnConnectAuthenticate, mochi.OnACLCheck, mochi.OnSubscribe}, []byte{b})
}
func (h *gateHook) OnConnectAuthenticate(*mochi.Client, packets.Packet) bool { return true }
func (h *gateHook) OnACLCheck(_ *mochi.Client, topic string, write bool) bool {
	return write || topic != h.deny || !h.refuse.Load()
}
func (h *gateHook) OnSubscribe(_ *mochi.Client, pk packets.Packet) packets.Packet {
	for _, f := range pk.Filters {
		if f.Filter == h.slow {
			time.Sleep(h.delay)
		}
	}
	return pk
}

func gateBroker(t *testing.T, h *gateHook) (*mochi.Server, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	addr := ln.Addr().String()
	ln.Close()
	b := mochi.New(&mochi.Options{InlineClient: true})
	must(t, b.AddHook(h, nil))
	must(t, b.AddListener(listeners.NewTCP(listeners.Config{ID: "g", Address: addr})))
	go b.Serve()
	t.Cleanup(func() { b.Close() })
	return b, addr
}

// A watch the broker refuses stays registered and is subscribed by a later
// retry once the broker grants it, without any other change.
func TestRefusedWatchIsRetried(t *testing.T) {
	h := &gateHook{deny: "z2m/#"}
	h.refuse.Store(true)
	b, addr := gateBroker(t, h)
	s := &instances{list: []Instance{{ID: "b1", Enabled: true, CreatedAt: t0}}}
	m := newManager(s)
	defer serve(m, "b1", integrations.BrokerConfig{Broker: "tcp://" + addr, ClientID: "r1"})()
	waitFor(t, "connect", func() bool { return m.Connected("b1") })
	var got inbox
	stop, err := m.Watch("b1", "z2m/#", got.add)
	must(t, err)
	defer stop()
	if at := m.watchAttached("z2m/#"); len(at) != 1 || at[0] != "" {
		t.Fatalf("a refused watch reads attached: %v", at)
	}
	if st := m.BrokerState("b1"); !strings.Contains(st.LastError, "refused") {
		t.Errorf("last error %q", st.LastError)
	}
	h.refuse.Store(false)
	waitFor(t, "the retried watch", func() bool { return len(m.watchAttached("z2m/#")) == 1 && m.watchAttached("z2m/#")[0] == "b1" })
	waitFor(t, "a delivered message", func() bool {
		must(t, b.Publish("z2m/a", []byte("1"), false, 0))
		time.Sleep(30 * time.Millisecond)
		return got.has("z2m/a=1")
	})
}

// The connection subscribes a watch again through the retry when the
// broker refused it at the connect.
func TestWatchRefusedAtReconnectIsRetried(t *testing.T) {
	h := &gateHook{deny: "z2m/#"}
	b, addr := gateBroker(t, h)
	s := &instances{list: []Instance{{ID: "b1", Enabled: true, CreatedAt: t0}}}
	m := newManager(s)
	var got inbox
	stop, err := m.Watch("b1", "z2m/#", got.add)
	must(t, err)
	defer stop()
	// Refused when the connection subscribes its watches on connect.
	h.refuse.Store(true)
	defer serve(m, "b1", integrations.BrokerConfig{Broker: "tcp://" + addr, ClientID: "r2"})()
	waitFor(t, "connect", func() bool { return m.Connected("b1") })
	time.Sleep(200 * time.Millisecond)
	h.refuse.Store(false)
	waitFor(t, "a delivered message after the retry", func() bool {
		must(t, b.Publish("z2m/b", []byte("2"), false, 0))
		time.Sleep(30 * time.Millisecond)
		return got.has("z2m/b=2")
	})
}

// A broker slow to acknowledge a subscription holds up neither the watches
// of another broker, nor a change of the default, nor the stop of a broker.
func TestSlowBrokerDoesNotStallOthers(t *testing.T) {
	slow := &gateHook{slow: "slow/#", delay: 3 * time.Second}
	_, aSlow := gateBroker(t, slow)
	_, aFast := testBroker(t, nil)
	s := &instances{list: []Instance{{ID: "slow", Enabled: true, CreatedAt: t0}, {ID: "fast", Enabled: true, CreatedAt: t0.Add(time.Minute)}}}
	m := New(Options{RetryInterval: 50 * time.Millisecond, SubscribeTimeout: 5 * time.Second, Instances: s.get})
	defer serve(m, "slow", integrations.BrokerConfig{Broker: "tcp://" + aSlow, ClientID: "s1"})()
	stopFast := serve(m, "fast", integrations.BrokerConfig{Broker: "tcp://" + aFast, ClientID: "f1"})
	waitFor(t, "both connected", func() bool { return m.Connected("slow") && m.Connected("fast") })

	pending := make(chan struct{})
	go func() {
		stop, _ := m.Watch("slow", "slow/#", func(string, []byte) {})
		close(pending)
		if stop != nil {
			stop()
		}
	}()
	time.Sleep(300 * time.Millisecond) // the slow subscribe is in flight

	start := time.Now()
	stop, err := m.Watch("fast", "fast/#", func(string, []byte) {})
	must(t, err)
	m.Changed()
	stop()
	stopFast()
	if d := time.Since(start); d > time.Second {
		t.Errorf("the other broker waited %v for the slow one", d)
	}
	select {
	case <-pending:
		t.Error("the slow subscribe finished early; the test proves nothing")
	default:
	}
	<-pending
}

// A node whose broker was deleted gets its commands on the default broker.
func TestCommandForDeletedBrokerGoesToDefault(t *testing.T) {
	b1, a1 := testBroker(t, nil)
	s := &instances{list: []Instance{{ID: "one", Enabled: true, CreatedAt: t0}, {ID: "two", Enabled: true, CreatedAt: t0.Add(time.Minute)}}}
	m := newManager(s)
	defer serve(m, "one", integrations.BrokerConfig{Broker: "tcp://" + a1, ClientID: "c1", Agents: true, BaseTopic: "ss"})()
	waitFor(t, "connected", func() bool { return m.Connected("one") })
	var got inbox
	must(t, b1.Subscribe("#", 1, func(_ *mochi.Client, _ packets.Subscription, pk packets.Packet) { got.add(pk.TopicName, pk.Payload) }))

	m.NoteNode("host2", "two")
	m.NoteNode("host3", "two")
	s.mu.Lock()
	s.list = s.list[:1]
	s.mu.Unlock()
	// Before anything noticed the delete, the command still falls back.
	topic, err := m.Command("host2", "refresh", []byte("1"))
	if err != nil || topic != "ss/host2/cmd/refresh" {
		t.Fatalf("command %q %v", topic, err)
	}
	waitFor(t, "command on the default broker", func() bool { return got.has("ss/host2/cmd/refresh=1") })
	m.Changed()
	if id := m.NodeBroker("host3"); id != "" {
		t.Errorf("node still on the deleted broker %q", id)
	}
}

func TestDisplayAddress(t *testing.T) {
	for in, want := range map[string]string{
		"tcp://ann:pw-123@host1:1883": "tcp://host1:1883",
		"ssl://host1:8883":            "ssl://host1:8883",
		"tcp://ann@192.0.2.1:1883":    "tcp://192.0.2.1:1883",
	} {
		if got := DisplayAddress(in); got != want {
			t.Errorf("%s: %q", in, got)
		}
	}
}
