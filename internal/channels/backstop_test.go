package channels_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
	gatesvc "github.com/giovi321/panopticon/internal/gate"
)

// gateBackstops is a gate worker that answers every event with decision
// and the backstops beside it, on the rig's store and clock.
func gateBackstops(p *parity, decision string) (*gatesvc.Service, *gatesvc.Backstops) {
	cfg := gatesvc.Config{Enabled: true, Timeout: gateTimeout, AvailTimeout: availWait, RunnerDeadline: 90 * time.Second,
		BatchWindow: 30 * time.Second, MaxBundleBytes: 16000, LateAt: "07:30", MaxHold: 72 * time.Hour, MaxHoldCritical: 12 * time.Hour,
		HoldAlarmPerHour: 10, SummaryDay: 15, SummaryAt: "09:00", SummarySendEmpty: true}
	svc := &gatesvc.Service{Store: p.db, Router: &decideRunner{decision: decision}, Now: p.clock,
		Config: func() gatesvc.Config { return cfg },
		Notes:  func(id int64, text string) error { return p.eng.AddNote(id, engine.EvGateHold, "gate", text) }}
	bs := &gatesvc.Backstops{Svc: svc, Store: p.db, Notices: p.o, Config: svc.Config, Now: p.clock}
	return svc, bs
}

// A held page reaches Telegram at the maximum hold, with the gate's own AI
// still answering hold to everything; the page says why it is late.
func TestMaxHoldPagesThroughTheOutbox(t *testing.T) {
	p := newGateParity(t)
	svc, bs := gateBackstops(p, "hold")
	// No late review in the way: the AI would hold it again anyway.
	if err := p.db.SetMeta(gatesvc.MetaLateLast, "99999999999999"); err != nil {
		t.Fatal(err)
	}
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.feed("a", "disk", "95")
	p.step()
	p.advance(30 * time.Second)
	if !svc.Step(context.Background()) {
		t.Fatal("the worker did not decide")
	}
	p.step()
	if got := p.tg.kinds(); got != "" {
		t.Fatalf("tg got %q for a held event", got)
	}
	// The hold was made 30 s after the event; the cap counts from the hold.
	p.advance(72*time.Hour - time.Second)
	bs.Tick(context.Background())
	p.step()
	if got := p.tg.kinds(); got != "" {
		t.Fatalf("tg got %q before the maximum hold", got)
	}
	p.advance(time.Second)
	bs.Tick(context.Background())
	p.step()
	ds := p.tg.bodies()
	if len(ds) != 1 || ds[0].Kind != engine.EvRaised {
		t.Fatalf("tg got %d deliveries, want the raised page", len(ds))
	}
	if text := channels.TelegramText(ds[0]); !strings.Contains(text, "Late page: held 72 h and still open") {
		t.Errorf("page text has no max-hold line:\n%s", text)
	}
}

func TestGateNoticeStoresDataOnce(t *testing.T) {
	p := newGateParity(t)
	for i := 0; i < 2; i++ {
		if err := p.o.GateNotice(nil, channels.KindGateSummary, "Gate summary", "body", "gate:1", `{"holds":[]}`); err != nil {
			t.Fatal(err)
		}
	}
	ns, err := p.db.DueNotices("tg", p.now, 10)
	if err != nil || len(ns) != 1 || ns[0].Data != `{"holds":[]}` || ns[0].Kind != channels.KindGateSummary {
		t.Fatalf("tg notices %+v (%v), want one summary with its data", ns, err)
	}
	if ns, _ := p.db.DueNotices("mq", p.now, 10); len(ns) != 0 {
		t.Errorf("mq is not a paging channel and got %d notices", len(ns))
	}
	if err := p.o.GateNotice([]string{"mq"}, channels.KindGateSummary, "Gate summary", "body", "gate:1", ""); err != nil {
		t.Fatal(err)
	}
	if ns, _ := p.db.DueNotices("mq", p.now, 10); len(ns) != 1 {
		t.Errorf("listed channel mq got %d notices, want 1", len(ns))
	}
	// An unknown channel is skipped and named; the others still get it, and
	// with none left the paging channels do.
	err = p.o.GateNotice([]string{"nope", "mq"}, channels.KindGateSummary, "t", "b", "gate:2", "")
	var sk *channels.SkippedChannelsError
	if !errors.As(err, &sk) || len(sk.IDs) != 1 || sk.IDs[0] != "nope" {
		t.Errorf("err %v, want nope skipped", err)
	}
	if ns, _ := p.db.DueNotices("mq", p.now, 10); len(ns) != 2 {
		t.Errorf("mq got %d notices, want 2", len(ns))
	}
	if err := p.o.GateNotice([]string{"nope"}, channels.KindGateSummary, "t", "b", "gate:3", ""); !errors.As(err, &sk) {
		t.Errorf("err %v, want a skipped error", err)
	}
	if ns, _ := p.db.DueNotices("tg", p.now, 10); len(ns) != 2 {
		t.Errorf("tg got %d notices, want the summary and the fallback", len(ns))
	}
}

// The alarm is a notice: it reaches the paging channel at once while the
// gate holds everything, and never waits for the gate.
func TestAlarmIsNotGated(t *testing.T) {
	p := newGateParity(t)
	svc, bs := gateBackstops(p, "hold")
	if err := p.db.SetMeta(gatesvc.MetaLateLast, "99999999999999"); err != nil {
		t.Fatal(err)
	}
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	for _, n := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"} {
		p.feed("node-"+n, "disk", "95")
	}
	p.step()
	p.advance(30 * time.Second)
	if !svc.Step(context.Background()) {
		t.Fatal("the worker did not decide")
	}
	p.step()
	if got := p.tg.kinds(); got != "" {
		t.Fatalf("tg got %q for held events", got)
	}
	bs.Tick(context.Background())
	p.step()
	if got := p.tg.kinds(); got != channels.KindGateAlarm {
		t.Fatalf("tg got %q, want the alarm", got)
	}
	if text := channels.TelegramText(p.tg.bodies()[0]); !strings.Contains(text, "Gate held 11 events in the last hour") {
		t.Errorf("alarm text:\n%s", text)
	}
	if g := p.gated(); len(g) != 0 {
		t.Errorf("gated rows after the alarm: %+v", g)
	}
}

// R1-1: when every listed channel exists but is disabled, the notice goes
// to the paging channels and the disabled ones are named.
func TestGateNoticeDisabledListFallsBackToPaging(t *testing.T) {
	r := newRig(t)
	tg := &fake{}
	o := r.outbox(
		channels.Spec{ID: "tg", Type: "telegram", Enabled: true, Events: []string{"all"}, Channel: tg},
		channels.Spec{ID: "off", Type: "telegram", Enabled: false, Events: []string{"all"}, Channel: &fake{}},
	)
	err := o.GateNotice([]string{"off"}, channels.KindGateSummary, "t", "b", "gate:1", "")
	var sk *channels.SkippedChannelsError
	if !errors.As(err, &sk) || len(sk.IDs) != 1 || sk.IDs[0] != "off" {
		t.Errorf("err %v, want off named", err)
	}
	if ns, _ := r.db.DueNotices("tg", r.now, 10); len(ns) != 1 {
		t.Errorf("tg got %d notices, want the fallback", len(ns))
	}
}
