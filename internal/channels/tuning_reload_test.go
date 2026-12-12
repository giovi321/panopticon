package channels_test

import (
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

// A backoff change while a delivery waits for its retry keeps the delivery
// and the channel (and so its connection); the next failure uses the new
// backoff.
func TestOutboxReloadKeepsQueue(t *testing.T) {
	r := newRig(t)
	r.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	ch := &fake{fail: 2}
	o := r.outbox(spec("all", ch, true, "all"))
	r.feed("a", "disk", "95")
	step(t, o, "all")
	rec := records(t, o, 1)[0]
	if rec.Status != channels.StatusPending || !rec.NextAt.Equal(r.now.Add(30*time.Second)) {
		t.Fatalf("before: %+v", rec)
	}
	if err := o.SetBackoff(channels.Backoff{Base: 5 * time.Second, Max: time.Minute, MaxAttempts: 4}); err != nil {
		t.Fatal(err)
	}
	// The waiting delivery is still there, with the time it was given.
	if rec := records(t, o, 1)[0]; rec.Status != channels.StatusPending || !rec.NextAt.Equal(r.now.Add(30*time.Second)) {
		t.Fatalf("after the change: %+v", rec)
	}
	r.advance(30 * time.Second)
	step(t, o, "all")
	rec = records(t, o, 1)[0]
	// The second failure waits Base*2 of the new backoff.
	if rec.Status != channels.StatusPending || ch.tries != 2 || !rec.NextAt.Equal(r.now.Add(10*time.Second)) {
		t.Fatalf("second failure with the new backoff: tries %d, %+v", ch.tries, rec)
	}
	r.advance(10 * time.Second)
	step(t, o, "all")
	rec = records(t, o, 1)[0]
	if rec.Status != channels.StatusSent || len(ch.sent) != 1 {
		t.Fatalf("delivery lost: %+v sent %d", rec, len(ch.sent))
	}
}

// New attempt limits apply to a delivery already waiting.
func TestOutboxReloadMaxAttempts(t *testing.T) {
	r := newRig(t)
	r.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	ch := &fake{fail: 5}
	o := r.outbox(spec("all", ch, true, "all"))
	r.feed("a", "disk", "95")
	step(t, o, "all")
	if err := o.SetBackoff(channels.Backoff{Base: 30 * time.Second, Max: time.Minute, MaxAttempts: 2}); err != nil {
		t.Fatal(err)
	}
	r.advance(30 * time.Second)
	step(t, o, "all")
	if rec := records(t, o, 1)[0]; rec.Status != channels.StatusFailed {
		t.Fatalf("still %q after the second attempt of 2", rec.Status)
	}
	if err := o.SetBackoff(channels.Backoff{}); err == nil {
		t.Error("an empty backoff was accepted")
	}
}

// A new grace applies to the next decision.
func TestOutboxReloadGrace(t *testing.T) {
	r, o, vault := newVault(t)
	r.rule("disk", engine.SevWarning, engine.TrackLasting, nil)
	o.SetGrace(2 * time.Minute)
	r.feed("a", "disk", "95")
	step(t, o, "vault")
	r.advance(time.Minute)
	step(t, o, "vault")
	if len(trackedIDs(vault)) != 0 {
		t.Fatal("tracked before the new grace")
	}
	r.advance(time.Minute)
	step(t, o, "vault")
	if got := trackedIDs(vault); len(got) != 1 {
		t.Fatalf("tracked %v after the new grace", got)
	}
}

// Setting the zone and the backoff while the outbox works does not race.
func TestOutboxTuningWhileRunning(t *testing.T) {
	r := newRig(t)
	r.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	ch := &fake{fail: 1000}
	o := r.outbox(spec("all", ch, true, "all"))
	r.feed("a", "disk", "95")
	zone, _ := time.LoadLocation("Europe/Zurich")
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			o.SetZone(zone)
			o.SetZone(time.UTC)
			_ = o.SetBackoff(channels.Backoff{Base: time.Second, Max: time.Minute, MaxAttempts: 10 + i})
			o.SetGrace(time.Duration(i+1) * time.Second)
		}
	}()
	for i := 0; i < 20; i++ {
		step(t, o, "all")
		r.advance(time.Minute)
		_ = o.Zone()
	}
	wg.Wait()
}
