package ingest

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	mochi "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"
)

func testBroker(t *testing.T) (*mochi.Server, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	addr := ln.Addr().String()
	ln.Close()
	b := mochi.New(&mochi.Options{InlineClient: true})
	must(t, b.AddHook(new(auth.Hook), &auth.Options{Ledger: &auth.Ledger{Auth: auth.AuthRules{{Allow: true}}}}))
	must(t, b.AddListener(listeners.NewTCP(listeners.Config{ID: "t", Address: addr})))
	go b.Serve()
	t.Cleanup(func() { b.Close() })
	return b, addr
}

// A retained backlog handled slowly at connect must not make publishes time
// out: acknowledgements are read while the handler is still busy.
func TestPublishDuringSlowRetainedBacklog(t *testing.T) {
	b, addr := testBroker(t)
	const backlog = 400
	for i := 0; i < backlog; i++ {
		must(t, b.Publish(fmt.Sprintf("backlog/n%d/x", i), []byte("1"), true, 0))
	}
	var handled atomic.Int64
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := StartMQTT(ctx, MQTTOptions{Broker: "tcp://" + addr, ClientID: "slow", Topics: []string{"backlog/#"}},
		func(string, []byte, bool) { time.Sleep(10 * time.Millisecond); handled.Add(1) },
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	m.PublishTimeout = 2 * time.Second
	waitFor(t, "connect", m.Connected)

	for i := 0; i < 40; i++ {
		if err := m.Publish(fmt.Sprintf("out/n%d", i), []byte("x"), true); err != nil {
			t.Fatalf("publish %d with %d of %d handled: %v", i, handled.Load(), backlog, err)
		}
	}
	if handled.Load() >= backlog {
		t.Fatalf("backlog already drained; the test proves nothing")
	}
}

// Publishing before the connection is open fails at once instead of
// waiting out the timeout, and works once the broker is reachable.
func TestPublishBeforeConnect(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	addr := ln.Addr().String()
	ln.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := StartMQTT(ctx, MQTTOptions{Broker: "tcp://" + addr, ClientID: "early", Topics: []string{"x/#"}},
		func(string, []byte, bool) {}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	m.PublishTimeout = 2 * time.Second
	start := time.Now()
	if err := m.Publish("out/early", []byte("x"), true); err == nil {
		t.Fatal("publish without a broker must fail")
	}
	if time.Since(start) > time.Second {
		t.Fatal("publish before connect must not wait")
	}
}

// fakeClock advances only when the code under test sleeps.
type fakeClock struct {
	mu  sync.Mutex
	t   time.Time
	hit func(now time.Time)
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) sleep(_ context.Context, d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	now := c.t
	c.mu.Unlock()
	if c.hit != nil {
		c.hit(now)
	}
}

func fakeMQTT(c *fakeClock, connectedAt time.Time) *MQTT {
	m := &MQTT{now: c.now, sleep: c.sleep, connectedAt: connectedAt}
	m.q = newMsgQueue(func(string, []byte, bool) {})
	m.q.now = c.now
	return m
}

// WaitReplayed returns after the quiet period once inbound messages stop,
// and gives up at the upper bound while they keep coming. The fake clock
// moves only through the waits.
func TestWaitReplayedFakeClock(t *testing.T) {
	t0 := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	connected := func(m *MQTT) { m.client = alwaysOpen{} }

	t.Run("drains", func(t *testing.T) {
		c := &fakeClock{t: t0}
		m := fakeMQTT(c, t0)
		connected(m)
		// A message arrives every 500 ms for the first 5 s of the replay.
		c.hit = func(now time.Time) {
			if now.Sub(t0) <= 5*time.Second {
				m.q.push("a/b", nil, true)
				m.q.mu.Lock()
				m.q.items = nil // handled at once
				m.q.mu.Unlock()
			}
		}
		if !m.WaitReplayed(context.Background(), 2*time.Second, 60*time.Second) {
			t.Fatal("replay did not drain")
		}
		if got := c.now().Sub(t0); got < 7*time.Second || got > 7200*time.Millisecond {
			t.Fatalf("returned after %v, want the last message at 5 s plus the 2 s quiet period", got)
		}
	})

	t.Run("upper bound", func(t *testing.T) {
		c := &fakeClock{t: t0}
		m := fakeMQTT(c, t0)
		connected(m)
		c.hit = func(time.Time) { m.q.push("a/b", nil, true) } // never quiet
		if m.WaitReplayed(context.Background(), 2*time.Second, 30*time.Second) {
			t.Fatal("reported drained while messages kept coming")
		}
		if got := c.now().Sub(t0); got < 30*time.Second || got > 31*time.Second {
			t.Fatalf("gave up after %v, want the 30 s bound", got)
		}
	})

	t.Run("queued messages hold it", func(t *testing.T) {
		c := &fakeClock{t: t0}
		m := fakeMQTT(c, t0)
		connected(m)
		m.q.mu.Lock()
		m.q.inflight = 1 // a slow handler is still working
		m.q.mu.Unlock()
		c.hit = func(now time.Time) {
			m.q.mu.Lock()
			defer m.q.mu.Unlock()
			if m.q.inflight > 0 && now.Sub(t0) >= 10*time.Second {
				m.q.inflight = 0
				m.q.last = now
			}
		}
		if !m.WaitReplayed(context.Background(), 2*time.Second, 60*time.Second) {
			t.Fatal("replay did not drain")
		}
		if got := c.now().Sub(t0); got < 12*time.Second {
			t.Fatalf("returned after %v, before handler finished plus quiet period", got)
		}
	})
}

// With the broker's large retained backlog still being handled, a publisher
// that waits for WaitReplayed sends every topic once, with no timeout.
func TestPublishAfterReplayDrained(t *testing.T) {
	b, addr := testBroker(t)
	const backlog = 300
	for i := 0; i < backlog; i++ {
		must(t, b.Publish(fmt.Sprintf("backlog/n%d/x", i), []byte("1"), true, 0))
	}
	var handled atomic.Int64
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	logs := &lockedLog{}
	m := StartMQTT(ctx, MQTTOptions{Broker: "tcp://" + addr, ClientID: "gated", Topics: []string{"backlog/#"}},
		func(string, []byte, bool) { time.Sleep(10 * time.Millisecond); handled.Add(1) },
		slog.New(slog.NewTextHandler(logs, nil)))
	m.PublishTimeout = 2 * time.Second
	if !m.WaitReplayed(ctx, 300*time.Millisecond, 30*time.Second) {
		t.Fatal("replay did not drain within the bound")
	}
	if handled.Load() != backlog {
		t.Fatalf("gate opened with %d of %d handled", handled.Load(), backlog)
	}
	for i := 0; i < 40; i++ {
		if err := m.Publish(fmt.Sprintf("out/n%d", i), []byte("x"), true); err != nil {
			t.Fatalf("publish %d: %v", i, err)
		}
	}
	if strings.Contains(logs.String(), "level=WARN") || strings.Contains(logs.String(), "level=ERROR") {
		t.Fatalf("unexpected warnings: %s", logs.String())
	}
}

// alwaysOpen is a client that reports an open connection.
type alwaysOpen struct{ mqtt.Client }

func (alwaysOpen) IsConnectionOpen() bool { return true }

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
