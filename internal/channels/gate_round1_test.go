package channels_test

import (
	"errors"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/store"
)

// faultyStore is the real store with reads that can be made to fail.
type faultyStore struct {
	*store.Store
	failEvents, failGate bool
}

func (f *faultyStore) EventsAfter(after int64, limit int) ([]channels.Event, error) {
	if f.failEvents {
		return nil, errors.New("disk I/O error")
	}
	return f.Store.EventsAfter(after, limit)
}

func (f *faultyStore) IssueGateState(id int64) (channels.GateDecision, channels.GateDecision, bool, error) {
	if f.failGate {
		return channels.GateDecision{}, channels.GateDecision{}, false, errors.New("database is locked")
	}
	return f.Store.IssueGateState(id)
}

func faultyOutbox(t *testing.T, r *rig, tg *fake) (*channels.Outbox, *faultyStore) {
	t.Helper()
	fs := &faultyStore{Store: r.db}
	o, err := channels.New(fs, []channels.Spec{{ID: "tg", Type: "telegram", Enabled: true, Events: []string{"all"}, Channel: tg}},
		"https://panopticon.example", channels.DefaultBackoff(), r.clock, nil)
	if err != nil {
		t.Fatal(err)
	}
	o.SetGate(gateOn())
	return o, fs
}

// I1, M2: a recovery waits while a judged row of the issue still waits for
// the gate, a grace past that row's deadline, even when the issue already has
// a decision; at the end it goes out like the row before it.
func TestRecoveryWaitsForGatedJudgedRow(t *testing.T) {
	p := newGateParity(t)
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.feed("a", "disk", "95")
	p.step()
	is := p.only()
	p.decide(is.ID, engine.EvRaised, channels.GateHold)
	p.now = p.now.Add(engine.ReminderEvery)
	p.feed("a", "disk", "95")
	reminderAt := p.now
	p.step()
	p.advance(10 * time.Second)
	p.feed("a", "disk", "50")
	p.step()
	rec := p.row(is.ID, "tg", engine.EvRecovered)
	if rec.Status != channels.StatusGated {
		t.Fatalf("recovery %s, want gated behind the reminder", rec.Status)
	}
	deadline := reminderAt.Add(gateTimeout)
	var until time.Time
	for _, g := range p.gated() {
		if g.Kind == engine.EvRecovered {
			until = g.GateUntil
		}
	}
	if !until.Equal(deadline.Add(channels.FollowGrace)) {
		t.Fatalf("recovery until %v, want %v", until, deadline.Add(channels.FollowGrace))
	}
	p.now = deadline.Add(-time.Second)
	p.step()
	if got := p.tg.kinds(); got != "" {
		t.Fatalf("tg got %q before the deadline", got)
	}
	p.now = deadline
	p.step()
	if got := p.tg.kinds(); got != "reminder" {
		t.Fatalf("tg got %q at the reminder's deadline", got)
	}
	p.now = deadline.Add(channels.FollowGrace - time.Second)
	p.step()
	if got := p.tg.kinds(); got != "reminder" {
		t.Fatalf("tg got %q one second before the recovery's deadline", got)
	}
	p.now = deadline.Add(channels.FollowGrace)
	p.step()
	if got := p.tg.kinds(); got != "reminder,recovered" {
		t.Fatalf("tg got %q", got)
	}
}

// I2: during a pause the recovery of a held issue stays held.
func TestPausedKeepsRecoveryOfHeldIssueSilent(t *testing.T) {
	p := newGateParity(t)
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.feed("h", "disk", "95")
	p.step()
	is := p.only()
	p.decide(is.ID, engine.EvRaised, channels.GateHold)
	cfg := gateOn()
	cfg.PausedUntil = p.now.Add(24 * time.Hour)
	p.o.SetGate(cfg)
	p.advance(time.Minute)
	p.feed("h", "disk", "50")
	p.step()
	if got := p.tg.kinds(); got != "" {
		t.Fatalf("tg got %q; a pause does not page the recovery of a held issue", got)
	}
	if got := summary(p.decisions(is.ID)); got != "hold/ai/tg, hold/follow/tg" {
		t.Fatalf("decisions %q", got)
	}
}

// M3: a dispatch that cannot read its events still releases gated rows past
// their deadline.
func TestReleaseRunsWhenPlanFails(t *testing.T) {
	r := newRig(t)
	tg := &fake{}
	o, fs := faultyOutbox(t, r, tg)
	r.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	r.feed("a", "disk", "95")
	at := r.now
	step(t, o, "tg")
	fs.failEvents = true
	r.now = at.Add(gateTimeout)
	if err := o.Dispatch(); err == nil {
		t.Fatal("dispatch did not report the failed read")
	}
	rs, _ := r.db.Deliveries(r.issues()[0].ID)
	if len(rs) != 1 || rs[0].Status != channels.StatusPending {
		t.Fatalf("rows %+v; the gated row is not released", rs)
	}
}

// M4: an unreadable gate state pages at once with a fail-open decision.
func TestGateStateReadErrorFailsOpen(t *testing.T) {
	r := newRig(t)
	tg := &fake{}
	o, fs := faultyOutbox(t, r, tg)
	fs.failGate = true
	r.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	r.feed("a", "disk", "95")
	step(t, o, "tg")
	if got := tg.kinds(); got != "raised" {
		t.Fatalf("tg got %q", got)
	}
	ds, _ := r.db.GateDecisions(channels.GateFilter{})
	if summary(ds) != "notify/fail-open/tg" || ds[0].Reason != "gate state unreadable" {
		t.Fatalf("decisions %q", summary(ds))
	}
	if g := tg.bodies()[0].Gate; g == nil || g.Source != channels.GateSourceFailOpen {
		t.Errorf("page gate %+v", g)
	}
}
