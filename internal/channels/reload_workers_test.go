package channels_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

// gate holds each send until release is closed and counts the sends in flight.
type gate struct {
	release chan struct{}
	active  atomic.Int32
	max     atomic.Int32
	entered atomic.Int32
	mu      sync.Mutex
	sent    int
}

func (g *gate) Send(ctx context.Context, d channels.Delivery) error {
	n := g.active.Add(1)
	defer g.active.Add(-1)
	for {
		m := g.max.Load()
		if n <= m || g.max.CompareAndSwap(m, n) {
			break
		}
	}
	g.entered.Add(1)
	select {
	case <-g.release:
	case <-ctx.Done():
		return ctx.Err()
	}
	g.mu.Lock()
	g.sent++
	g.mu.Unlock()
	return nil
}

func (g *gate) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.sent
}

// A channel removed and saved again at once has one worker: the new one waits
// for the old one to finish its attempt, so no delivery is sent twice at the
// same time.
func TestQuickRemoveAndReaddKeepsOneWorker(t *testing.T) {
	r := newRig(t)
	g := &gate{release: make(chan struct{})}
	o := r.outbox(spec("a", g, true, "all"))
	r.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	changed, _ := r.eng.Subscribe()
	done := make(chan struct{})
	go func() { o.Run(ctx, changed); close(done) }()

	r.feed("n", "disk", "95")
	waitFor(t, "a send in flight", func() bool { return g.entered.Load() > 0 })
	if err := o.Reload(nil, nil); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond) // the workers follow the removal
	if err := o.Reload([]channels.Spec{spec("a", g, true, "all")}, nil); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond) // the new worker would send the same delivery now
	if m := g.max.Load(); m != 1 {
		t.Errorf("sends in flight at once: %d, want 1", m)
	}
	close(g.release)
	waitFor(t, "the delivery to be sent", func() bool { return g.count() >= 1 })
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop")
	}
}

// Two remove and save cycles during one slow attempt: the worker of the first
// cycle is stopped while it waits, and the worker of the second cycle must
// still wait for the attempt that is running, so one send is in flight and the
// delivery is sent once.
func TestTwoQuickCyclesKeepOneSend(t *testing.T) {
	r := newRig(t)
	g := &gate{release: make(chan struct{})}
	o := r.outbox(spec("a", g, true, "all"))
	r.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	changed, _ := r.eng.Subscribe()
	done := make(chan struct{})
	go func() { o.Run(ctx, changed); close(done) }()

	r.feed("n", "disk", "95")
	waitFor(t, "a send in flight", func() bool { return g.entered.Load() > 0 })
	for i := 0; i < 2; i++ {
		if err := o.Reload(nil, nil); err != nil {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond) // the workers follow the removal
		if err := o.Reload([]channels.Spec{spec("a", g, true, "all")}, nil); err != nil {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if m := g.max.Load(); m != 1 {
		t.Errorf("sends in flight at once: %d, want 1", m)
	}
	close(g.release)
	waitFor(t, "the delivery to be sent", func() bool { return g.count() >= 1 })
	time.Sleep(300 * time.Millisecond)
	if n := g.count(); n != 1 {
		t.Errorf("delivery sent %d times, want 1", n)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop")
	}
}

// hook is a channel that runs fn when it sends.
type hook struct {
	mu   sync.Mutex
	fn   func()
	sent int
}

func (h *hook) Send(ctx context.Context, d channels.Delivery) error {
	h.mu.Lock()
	h.sent++
	fn := h.fn
	h.mu.Unlock()
	if fn != nil {
		fn()
	}
	return nil
}

func (h *hook) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sent
}

// A worker that is part-way through a batch when a reload changes its channel
// sends the rest through the channel as configured now.
func TestBatchAfterReloadUsesNewSpec(t *testing.T) {
	r := newRig(t)
	oldCh, newCh := &hook{}, &hook{}
	o := r.outbox(spec("a", oldCh, true, "all"))
	oldCh.fn = func() {
		oldCh.mu.Lock()
		oldCh.fn = nil
		oldCh.mu.Unlock()
		if err := o.Reload([]channels.Spec{spec("a", newCh, true, "all")}, nil); err != nil {
			t.Error(err)
		}
	}
	r.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	r.feed("n1", "disk", "95")
	r.feed("n2", "disk", "96")
	if err := o.Dispatch(); err != nil {
		t.Fatal(err)
	}
	if _, err := o.DeliverDue(context.Background(), "a"); err != nil {
		t.Fatal(err)
	}
	if oldCh.count() != 1 || newCh.count() != 1 {
		t.Errorf("old channel sent %d, new channel sent %d, want 1 and 1", oldCh.count(), newCh.count())
	}
}

// A batch stops when the reload removed or disabled its channel.
func TestBatchStopsWhenChannelIsDisabled(t *testing.T) {
	r := newRig(t)
	ch := &hook{}
	o := r.outbox(spec("a", ch, true, "all"))
	ch.fn = func() {
		if err := o.Reload([]channels.Spec{spec("a", ch, false, "all")}, nil); err != nil {
			t.Error(err)
		}
	}
	r.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	r.feed("n1", "disk", "95")
	r.feed("n2", "disk", "96")
	if err := o.Dispatch(); err != nil {
		t.Fatal(err)
	}
	if _, err := o.DeliverDue(context.Background(), "a"); err != nil {
		t.Fatal(err)
	}
	if ch.count() != 1 {
		t.Errorf("sent %d after the channel was disabled, want 1", ch.count())
	}
}

// SetPaging and Reload each read the set, change it and store it: run
// together they must not lose either change.
func TestSetPagingAndReloadDoNotOverwriteEachOther(t *testing.T) {
	r := newRig(t)
	tg := func(id string) channels.Spec {
		return channels.Spec{ID: id, Type: "telegram", Enabled: true, Events: []string{"all"}, Channel: &fake{}}
	}
	o := r.outbox(tg("a"))
	for i := 0; i < 500; i++ {
		if err := o.Reload([]channels.Spec{tg("a")}, nil); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); _ = o.SetPaging([]string{"a"}) }()
		go func() { defer wg.Done(); _ = o.Reload([]channels.Spec{tg("a"), tg("x")}, nil) }()
		wg.Wait()
		if !o.Known("x") {
			t.Fatalf("round %d: the reload was overwritten", i)
		}
	}
}
