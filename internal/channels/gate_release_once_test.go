package channels_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
	gatesvc "github.com/giovi321/panopticon/internal/gate"
)

// heldWithReminders opens an issue whose raise and the given number of
// daily reminders the gate's AI all held, through Dispatch and the decision
// worker, and returns the issue and its hold decisions, oldest first.
func heldWithReminders(t *testing.T, p *parity, svc *gatesvc.Service, reminders int) (engine.Issue, []channels.GateDecision) {
	t.Helper()
	if err := p.db.SetMeta(gatesvc.MetaLateLast, "99999999999999"); err != nil {
		t.Fatal(err)
	}
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.feed("a", "disk", "95")
	for i := 0; i <= reminders; i++ {
		if i > 0 {
			p.now = p.now.Add(engine.ReminderEvery)
			p.feed("a", "disk", "95")
		}
		p.step()
		p.advance(30 * time.Second)
		if !svc.Step(context.Background()) {
			t.Fatalf("the worker did not decide event %d", i)
		}
		p.step()
	}
	is := p.only()
	if got := p.rows(is.ID); strings.Count(got, "tg ") != reminders+1 || strings.Contains(got, "tg raised pending") {
		t.Fatalf("tg rows %s", got)
	}
	if got := p.tg.kinds(); got != "" {
		t.Fatalf("tg got %q while everything was held", got)
	}
	var holds []channels.GateDecision
	for _, d := range p.decisions(is.ID) {
		if d.Decision == channels.GateHold {
			holds = append(holds, d)
		}
	}
	if len(holds) != reminders+1 {
		t.Fatalf("holds %s, want %d", summary(p.decisions(is.ID)), reminders+1)
	}
	return is, holds
}

// onePage checks that the release sent one message on tg, the newest held
// event, that the older held rows are superseded and that nothing of the
// issue is held any more.
func onePage(t *testing.T, p *parity, is engine.Issue, kind string) channels.Delivery {
	t.Helper()
	ds := p.tg.bodies()
	if len(ds) != 1 || ds[0].Kind != kind {
		t.Fatalf("tg got %q, want one %s page", p.tg.kinds(), kind)
	}
	rs, err := p.db.Deliveries(is.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rs {
		if r.Channel != "tg" || r.ID == ds[0].ID {
			continue
		}
		if r.Status != channels.StatusSuperseded {
			t.Errorf("older tg row %d (%s) is %s, want superseded", r.ID, r.Kind, r.Status)
		}
	}
	if open, _ := p.db.GateDecisions(channels.GateFilter{IssueID: is.ID, Open: true}); len(open) != 0 {
		t.Errorf("open holds after the release: %s", summary(open))
	}
	if held, _ := p.db.HeldOpen(p.now); len(held) != 0 {
		t.Errorf("held issues after the release: %+v", held)
	}
	// Nothing else goes out later.
	p.advance(time.Hour)
	p.step()
	if got := p.tg.kinds(); got != kind {
		t.Errorf("tg got %q after the release, want only the one page", got)
	}
	return ds[0]
}

// The maximum hold of a warning held on its raise and three reminders pages
// once, with the newest reminder, and says how many held events it covers.
func TestMaxHoldOfStretchPagesOnce(t *testing.T) {
	p := newGateParity(t)
	svc, bs := gateBackstops(p, "hold")
	is, _ := heldWithReminders(t, p, svc, 3)
	bs.Tick(context.Background())
	p.step()
	d := onePage(t, p, is, engine.EvReminder)
	if text := channels.TelegramText(d); !strings.Contains(text, "Late page: held 72 h and still open (covers 4 held events)") {
		t.Errorf("page text:\n%s", text)
	}
}

// The owner's missed on the first hold of a stretch pages the issue once,
// with its newest held event; the Telegram "Page me" release of the other
// holds that follows finds nothing left to send.
func TestMissedOnStretchPagesOnce(t *testing.T) {
	p := newGateParity(t)
	svc, _ := gateBackstops(p, "hold")
	is, holds := heldWithReminders(t, p, svc, 2)
	srv := &api.Server{Gate: p.db, Outbox: p.o, Now: p.clock}
	res, err := srv.GateFeedback(context.Background(), holds[0].ID, channels.VerdictMissed, "", "telegram")
	if err != nil || res.Released != 3 {
		t.Fatalf("missed: %+v %v; want the three held rows settled", res, err)
	}
	var others []int64
	for _, h := range holds[1:] {
		others = append(others, h.ID)
	}
	if n, err := srv.ReleaseHolds(context.Background(), others); err != nil || n != 0 {
		t.Errorf("Page me release of the other holds: %d %v; want nothing left", n, err)
	}
	p.step()
	onePage(t, p, is, engine.EvReminder)
}

// The late review's late_page on a stretch of a raise and two reminders
// pages once, with the newest reminder.
func TestLatePageOfStretchPagesOnce(t *testing.T) {
	p := newGateParity(t)
	svc, bs := gateBackstops(p, "hold")
	is, _ := heldWithReminders(t, p, svc, 2)
	svc.Router.(*decideRunner).decision = gatesvc.LatePage
	if err := p.db.SetMeta(gatesvc.MetaLateLast, "0"); err != nil {
		t.Fatal(err)
	}
	bs.Tick(context.Background())
	p.step()
	d := onePage(t, p, is, engine.EvReminder)
	if text := channels.TelegramText(d); !strings.Contains(text, "Late page: held at") || !strings.Contains(text, "(covers 3 held events)") {
		t.Errorf("page text:\n%s", text)
	}
}
