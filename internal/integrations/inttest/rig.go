// Package inttest is a test rig for integration types: a manager over a
// real store, state and map on a fake clock.
package inttest

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/topo"
)

// T0 is where the fake clock starts.
var T0 = time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

type syncWriter struct {
	mu *sync.Mutex
	b  *bytes.Buffer
}

func (w syncWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

// Rig is a running manager.
type Rig struct {
	T      *testing.T
	Clock  *integrations.FakeClock
	State  *state.State
	Map    *topo.Map
	M      *integrations.Manager
	Logs   *bytes.Buffer
	mu     sync.Mutex
	forgot []string
}

// New starts a manager whose environment holds secrets.
func New(t *testing.T, secrets map[string]string) *Rig {
	t.Helper()
	r := &Rig{T: t, Clock: integrations.NewFakeClock(T0), Logs: &bytes.Buffer{}}
	r.State = state.New(r.Clock.Now, 5*time.Minute)
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	r.Map, err = topo.New(db, r.State, r.Clock.Now)
	if err != nil {
		t.Fatal(err)
	}
	eng := engine.New(db, r.State, r.Clock.Now, 5*time.Minute, nil)
	eng.SetDeps(r.Map, engine.DefaultSettle)
	if err := eng.Load(); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	r.M = integrations.New(integrations.Options{Repo: db, State: r.State, Map: r.Map, Clock: r.Clock,
		Log:     slog.New(slog.NewTextHandler(syncWriter{&mu, r.Logs}, nil)),
		Secrets: &integrations.Secrets{Getenv: func(k string) string { return secrets[k] }},
		Jitter:  func(time.Duration) time.Duration { return 0 },
		Forget: func(id string) error {
			r.mu.Lock()
			r.forgot = append(r.forgot, id)
			r.mu.Unlock()
			return nil
		}})
	ctx, cancel := context.WithCancel(context.Background())
	if err := r.M.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		r.M.Wait()
	})
	return r
}

// Forgotten lists the node ids the manager forgot.
func (r *Rig) Forgotten() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.forgot...)
}

// Eventually polls a condition in real time: instances run on their own
// goroutines while the clock moves only when the test says.
func (r *Rig) Eventually(what string, ok func() bool) {
	r.T.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	r.T.Fatalf("timed out waiting for %s; log:\n%s", what, r.Logs.String())
}

// Item finds an item of a node.
func (r *Rig) Item(node, key string) (state.Item, bool) {
	for _, it := range r.State.Items(node) {
		if it.Key == key {
			return it, true
		}
	}
	return state.Item{}, false
}

// Poll moves the clock through one interval of a poll instance and waits
// until calls() has grown.
func (r *Rig) Poll(iv time.Duration, calls func() int) {
	r.T.Helper()
	before := calls()
	if !r.Clock.WaitForWaiters(2, 5*time.Second) {
		r.T.Fatal("the instance is not waiting for its next poll")
	}
	r.Clock.Advance(iv + time.Second)
	r.Eventually("the next poll", func() bool { return calls() > before })
	time.Sleep(30 * time.Millisecond)
}
