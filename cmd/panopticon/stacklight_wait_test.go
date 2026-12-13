package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

// lightConn is a broker connection for the stack light's first wait.
type lightConn struct {
	mu      sync.Mutex
	problem error
	replay  bool
}

func (c *lightConn) setProblem(err error) {
	c.mu.Lock()
	c.problem = err
	c.mu.Unlock()
}

func (c *lightConn) Publish(string, []byte, bool) error { return nil }
func (c *lightConn) Connected() bool                    { return true }
func (c *lightConn) Subscribe(string, func([]byte)) (func(), error) {
	return func() {}, nil
}
func (c *lightConn) WaitReplayed(ctx context.Context, _, _ time.Duration) bool {
	if c.replay {
		return true
	}
	<-ctx.Done()
	return false
}
func (c *lightConn) Problem() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.problem
}

type syncBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// A stack light whose broker is disabled or missing does not wait forever and
// in silence: the state is logged once, and a changed setting takes effect.
func TestStackLightWaitFollowsTheBrokerSetting(t *testing.T) {
	gone := &lightConn{problem: errors.New(`MQTT broker "old" is disabled`)}
	good := &lightConn{replay: true}
	var mu sync.Mutex
	setting := "old"
	broker := func() string { mu.Lock(); defer mu.Unlock(); return setting }
	mq := func(id string) brokerConn {
		if id == "new" {
			return good
		}
		return gone
	}
	changed := make(chan struct{}, 1)
	var logs syncBuf
	log := slog.New(slog.NewTextHandler(&logs, nil))
	done := make(chan struct{})
	go func() {
		waitForLightBroker(context.Background(), broker, mq, changed, 20*time.Millisecond, log)
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("returned while its broker is disabled")
	case <-time.After(200 * time.Millisecond):
	}
	if n := strings.Count(logs.String(), "waits for its broker"); n != 1 {
		t.Fatalf("%d waiting lines, want 1:\n%s", n, logs.String())
	}
	mu.Lock()
	setting = "new"
	mu.Unlock()
	changed <- struct{}{}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("a changed broker setting did not end the wait")
	}
}

// A replay wait on a broker that is deleted meanwhile is ended and retried.
func TestStackLightWaitEndsWhenTheBrokerGoesAway(t *testing.T) {
	c := &lightConn{}
	next := &lightConn{replay: true}
	var mu sync.Mutex
	cur := brokerConn(c)
	mq := func(string) brokerConn { mu.Lock(); defer mu.Unlock(); return cur }
	done := make(chan struct{})
	go func() {
		waitForLightBroker(context.Background(), func() string { return "" }, mq, make(chan struct{}), 20*time.Millisecond,
			slog.New(slog.NewTextHandler(io.Discard, nil)))
		close(done)
	}()
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	c.setProblem(errors.New("gone"))
	cur = next
	mu.Unlock()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the wait did not end")
	}
}
