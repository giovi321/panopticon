package ingest

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync"
	"testing"
	"time"

	mochi "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"
	"github.com/mochi-mqtt/server/v2/packets"

	"github.com/giovi321/panopticon/internal/state"
)

// replayGate makes the broker behave like one that queues the whole
// retained replay of a SUBSCRIBE before it writes any of it: the retained
// copies for one client wait until the SUBSCRIBE that caused them is fully
// processed. With a small per-client queue, the copies that do not fit are
// dropped, as a broker with a queue limit drops them.
type replayGate struct {
	mochi.HookBase
	client string

	mu     sync.Mutex
	open   chan struct{}
	closed bool
}

func newReplayGate(client string) *replayGate {
	g := &replayGate{client: client, open: make(chan struct{})}
	close(g.open)
	return g
}

func (g *replayGate) ID() string { return "replay-gate" }

func (g *replayGate) Provides(b byte) bool {
	return b == mochi.OnPacketRead || b == mochi.OnPacketProcessed || b == mochi.OnPacketEncode
}

// OnPacketRead holds the client's writes from the moment a SUBSCRIBE comes in.
func (g *replayGate) OnPacketRead(cl *mochi.Client, pk packets.Packet) (packets.Packet, error) {
	if cl.ID == g.client && pk.FixedHeader.Type == packets.Subscribe {
		g.mu.Lock()
		if !g.closed {
			g.open = make(chan struct{})
		}
		g.mu.Unlock()
	}
	return pk, nil
}

// OnPacketProcessed releases them once its retained copies are queued.
func (g *replayGate) OnPacketProcessed(cl *mochi.Client, pk packets.Packet, _ error) {
	if cl.ID == g.client && pk.FixedHeader.Type == packets.Subscribe {
		g.release()
	}
}

// OnPacketEncode runs on the client's write loop: a retained copy waits
// there while the gate is shut, so the queue behind it fills up.
func (g *replayGate) OnPacketEncode(cl *mochi.Client, pk packets.Packet) packets.Packet {
	if cl.ID == g.client && pk.FixedHeader.Type == packets.Publish && pk.FixedHeader.Retain {
		g.mu.Lock()
		ch := g.open
		g.mu.Unlock()
		<-ch
	}
	return pk
}

func (g *replayGate) release() {
	g.mu.Lock()
	defer g.mu.Unlock()
	select {
	case <-g.open:
	default:
		close(g.open)
	}
}

func (g *replayGate) shut() {
	g.mu.Lock()
	g.closed = true
	g.mu.Unlock()
	g.release()
}

// TestRetainedManifestsSurviveReplayOverflow: the broker drops what does
// not fit in its queue for the client during the retained replay at
// connect. Every agent's manifest and maintenance request still ends in its
// agent record, whatever order the broker replays the other topics in:
// they are subscribed first, on their own, before the large replay of the
// base topic and the discovery configs.
func TestRetainedManifestsSurviveReplayOverflow(t *testing.T) {
	const (
		nodes   = 8
		items   = 20  // other retained topics per node
		configs = 200 // retained discovery configs
		queue   = 16  // the broker's queue per client
	)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	addr := ln.Addr().String()
	ln.Close()
	opts := &mochi.Options{InlineClient: true}
	caps := *mochi.NewDefaultServerCapabilities()
	caps.MaximumClientWritesPending = queue
	opts.Capabilities = &caps
	b := mochi.New(opts)
	gate := newReplayGate("p")
	must(t, b.AddHook(new(auth.AllowHook), nil))
	must(t, b.AddHook(gate, nil))
	must(t, b.AddListener(listeners.NewTCP(listeners.Config{ID: "t", Address: addr})))
	go b.Serve()
	t.Cleanup(func() { gate.shut(); b.Close() })

	for n := 0; n < nodes; n++ {
		host := fmt.Sprintf("host%d", n+1)
		for i := 0; i < items; i++ {
			must(t, b.Publish(fmt.Sprintf("server-status/%s/sensor%d", host, i), []byte("1"), true, 0))
		}
		must(t, b.Publish("server-status/"+host+"/panopticon/manifest",
			[]byte(`{"v":1,"version":"v1.5.1","kind":"vm","interval":60,"features":["containers"]}`), true, 0))
		if n == 0 {
			must(t, b.Publish("server-status/"+host+"/panopticon/maintenance",
				[]byte(`{"v":1,"on":true,"at":"2026-12-07T09:59:00Z","reason":"disk swap"}`), true, 0))
		}
	}
	for i := 0; i < configs; i++ {
		must(t, b.Publish(fmt.Sprintf("homeassistant/sensor/host%d/s%d/config", i%nodes+1, i),
			[]byte(`{"name":"x"}`), true, 0))
	}

	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	st := state.New(clock, 5*time.Minute)
	ss := &ServerStatus{Base: "server-status", Discovery: "homeassistant", State: st, Now: clock}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	m := StartMQTT(ctx, MQTTOptions{Broker: "tcp://" + addr, ClientID: "p", Topics: ss.Topics()}, ss.Handle, log)
	waitFor(t, "connect", m.Connected)
	if !m.WaitReplayed(ctx, 300*time.Millisecond, 10*time.Second) {
		t.Fatal("the retained replay never drained")
	}
	if b.Info.MessagesDropped == 0 {
		t.Fatal("the broker dropped nothing; the test proves nothing")
	}
	var missing []string
	for n := 0; n < nodes; n++ {
		host := fmt.Sprintf("host%d", n+1)
		if a, ok := st.Agent(host); !ok || a.Version != "v1.5.1" || a.Kind != "vm" {
			missing = append(missing, host)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("no agent record from the retained manifest of %v (%d messages dropped by the broker)", missing, b.Info.MessagesDropped)
	}
	if a, _ := st.Agent("host1"); a.Maintenance == nil || a.Maintenance.Reason != "disk swap" {
		t.Fatalf("retained maintenance request lost: %+v", a.Maintenance)
	}
}

// A topic covered by another one is handled once per copy the broker
// sends, not once per matching subscription.
func TestCoveredTopicHandledOnce(t *testing.T) {
	b, addr := testBroker(t)
	must(t, b.Publish("server-status/host1/panopticon/manifest", []byte(`{"v":1}`), true, 0))
	var mu sync.Mutex
	got := map[string]int{}
	count := func(topic string) int { mu.Lock(); defer mu.Unlock(); return got[topic] }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := StartMQTT(ctx, MQTTOptions{Broker: "tcp://" + addr, ClientID: "once",
		Topics: []string{"server-status/+/panopticon/manifest", "server-status/#"}},
		func(topic string, _ []byte, _ bool) { mu.Lock(); got[topic]++; mu.Unlock() },
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	waitFor(t, "connect", m.Connected)
	if !m.WaitReplayed(ctx, 300*time.Millisecond, 10*time.Second) {
		t.Fatal("the retained replay never drained")
	}
	// The retained copy comes once per SUBSCRIBE that matches it.
	replayed := count("server-status/host1/panopticon/manifest")
	if replayed < 1 || replayed > 2 {
		t.Fatalf("retained manifest handled %d times", replayed)
	}
	// A live copy matches both subscriptions: the broker sends it once, and
	// it is handled once.
	must(t, b.Publish("server-status/host1/panopticon/manifest", []byte(`{"v":1}`), false, 0))
	must(t, b.Publish("server-status/host1/sensor", []byte("1"), false, 0))
	waitFor(t, "live message", func() bool { return count("server-status/host1/sensor") >= 1 })
	time.Sleep(200 * time.Millisecond)
	if n := count("server-status/host1/panopticon/manifest") - replayed; n != 1 {
		t.Fatalf("live manifest handled %d times", n)
	}
	if n := count("server-status/host1/sensor"); n != 1 {
		t.Fatalf("live message handled %d times", n)
	}
}

func TestFilterCovers(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"x/#", "x/+/panopticon/manifest", true},
		{"x/#", "x", true},
		{"x/+/y", "x/a/y", true},
		{"x/+/y", "x/+/y", true},
		{"x/a/y", "x/+/y", false},
		{"x/+", "x/+/y", false},
		{"x/+/#", "x/#", false},
		{"x/+/panopticon/manifest", "x/#", false},
		{"h/+/+/+/config", "x/#", false},
	} {
		if got := filterCovers(c.a, c.b); got != c.want {
			t.Errorf("filterCovers(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
	if got := routedTopics([]string{"x/+/m", "x/#", "h/+/c"}); fmt.Sprint(got) != "[x/# h/+/c]" {
		t.Fatalf("routed %v", got)
	}
}
