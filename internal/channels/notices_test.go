package channels_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
)

func TestNoticeToUnknownChannelIsError(t *testing.T) {
	p := newParity(t)
	err := p.o.NoticeTo("", []string{"tg", "nope"}, channels.KindWebhookForward, "Plaud", "text", "plaud:1")
	if err == nil || !strings.Contains(err.Error(), `"nope"`) {
		t.Fatalf("err %v, want an unknown channel error", err)
	}
	step(t, p.o, "tg", "mq")
	if got := p.tg.kinds(); got != "" {
		t.Fatalf("tg got %q although the list held an unknown channel", got)
	}
}

func TestNoticeToListedChannelsAndDefault(t *testing.T) {
	p := newParity(t)
	if err := p.o.NoticeTo("", nil, channels.KindWebhookForward, "Plaud", "one", "a:1"); err != nil {
		t.Fatal(err)
	}
	if err := p.o.NoticeTo("", []string{"mq"}, channels.KindWebhookForward, "Plaud", "two", "a:2"); err != nil {
		t.Fatal(err)
	}
	step(t, p.o, "tg", "mq")
	if got := p.tg.kinds(); got != channels.KindWebhookForward {
		t.Fatalf("tg got %q, want the one paging notice", got)
	}
	if got := p.mq.kinds(); got != channels.KindWebhookForward {
		t.Fatalf("mq got %q, want only the listed notice", got)
	}
	if !channels.IsNotice(channels.KindWebhookForward) {
		t.Fatal("webhook_forward is not a notice kind")
	}
	if d := p.tg.bodies()[0]; d.Issue.Title != "Plaud" || d.Event.Text != "one" {
		t.Fatalf("delivery %+v", d)
	}
}

func TestNoticeToSkipsDisabledChannel(t *testing.T) {
	r := newRig(t)
	on, off := &fake{}, &fake{}
	o := r.outbox(
		channels.Spec{ID: "on", Type: "telegram", Enabled: true, Events: []string{"all"}, Channel: on},
		channels.Spec{ID: "off", Type: "telegram", Enabled: false, Events: []string{"all"}, Channel: off},
	)
	if err := o.NoticeTo("", []string{"on", "off"}, channels.KindWebhookForward, "x", "y", "r:1"); err != nil {
		t.Fatal(err)
	}
	step(t, o, "on", "off")
	if on.kinds() != channels.KindWebhookForward || off.kinds() != "" {
		t.Fatalf("on %q off %q", on.kinds(), off.kinds())
	}
}

func TestForwardRespectsMaintenanceOnlyWithNode(t *testing.T) {
	p := newParity(t)
	p.window("node:gc01servicessrvr", "1h")
	p.advance(time.Minute)

	// A post mapped to the node in the window is held on paging channels.
	err := p.o.NoticeTo("gc01servicessrvr", nil, channels.KindWebhookForward, "Plaud", "held", "a:1")
	if !errors.Is(err, channels.ErrHeld) {
		t.Fatalf("err %v, want ErrHeld", err)
	}
	// A listed non-paging channel still gets it.
	err = p.o.NoticeTo("gc01servicessrvr", []string{"tg", "mq"}, channels.KindWebhookForward, "Plaud", "mixed", "a:2")
	if !errors.Is(err, channels.ErrHeld) {
		t.Fatalf("err %v, want ErrHeld", err)
	}
	// A node outside the window and a post with no node go out.
	if err := p.o.NoticeTo("other", nil, channels.KindWebhookForward, "Plaud", "other node", "a:3"); err != nil {
		t.Fatal(err)
	}
	if err := p.o.NoticeTo("", nil, channels.KindWebhookForward, "Plaud", "no node", "a:4"); err != nil {
		t.Fatal(err)
	}
	step(t, p.o, "tg", "mq")
	var tgText []string
	for _, d := range p.tg.bodies() {
		if d.Kind == channels.KindWebhookForward {
			tgText = append(tgText, d.Event.Text)
		}
	}
	if got := strings.Join(tgText, ","); got != "other node,no node" {
		t.Fatalf("tg forward notices %q", got)
	}
	var mqText []string
	for _, d := range p.mq.bodies() {
		if d.Kind == channels.KindWebhookForward {
			mqText = append(mqText, d.Event.Text)
		}
	}
	if got := strings.Join(mqText, ","); got != "mixed" {
		t.Fatalf("mq forward notices %q", got)
	}
}

func TestNoticeToRefusesVaultChannel(t *testing.T) {
	r := newRig(t)
	tg, v := &fake{}, &fake{}
	o := r.outbox(
		channels.Spec{ID: "tg", Type: "telegram", Enabled: true, Events: []string{"all"}, Channel: tg},
		channels.Spec{ID: "vault", Type: "vault", Enabled: true, Events: []string{"all"}, Channel: v},
	)
	err := o.NoticeTo("", []string{"tg", "vault"}, channels.KindWebhookForward, "x", "y", "r:1")
	if err == nil || !strings.Contains(err.Error(), `"vault"`) {
		t.Fatalf("err %v", err)
	}
	step(t, o, "tg", "vault")
	if tg.kinds() != "" || v.kinds() != "" {
		t.Fatalf("tg %q vault %q: nothing may be queued", tg.kinds(), v.kinds())
	}
}

func TestForwardRespectsNodeHold(t *testing.T) {
	p := newParity(t)
	p.o.SetHolds(channels.MuterFunc(func(node string, at time.Time) bool { return node == "held-node" }))
	err := p.o.NoticeTo("held-node", []string{"tg", "mq"}, channels.KindWebhookForward, "Plaud", "held", "h:1")
	if !errors.Is(err, channels.ErrHeld) {
		t.Fatalf("err %v, want ErrHeld", err)
	}
	if err := p.o.NoticeTo("free-node", nil, channels.KindWebhookForward, "Plaud", "free", "h:2"); err != nil {
		t.Fatal(err)
	}
	step(t, p.o, "tg", "mq")
	if got := p.tg.kinds(); got != channels.KindWebhookForward {
		t.Fatalf("tg got %q, want only the free-node notice", got)
	}
	if d := p.mq.bodies(); len(d) != 1 || d[0].Event.Text != "held" {
		t.Fatalf("mq got %+v, want the held-node notice", d)
	}
}

func TestCheckForwardChannels(t *testing.T) {
	r := newRig(t)
	o := r.outbox(
		channels.Spec{ID: "tg", Type: "telegram", Enabled: true, Events: []string{"all"}, Channel: &fake{}},
		channels.Spec{ID: "off", Type: "telegram", Enabled: false, Events: []string{"all"}, Channel: &fake{}},
		channels.Spec{ID: "vault", Type: "vault", Enabled: true, Events: []string{"all"}, Channel: &fake{}},
	)
	if err := o.CheckForwardChannels([]string{"tg", "off"}); err != nil {
		t.Fatalf("known channels: %v", err)
	}
	if err := o.CheckForwardChannels(nil); err != nil {
		t.Fatalf("empty list: %v", err)
	}
	if err := o.CheckForwardChannels([]string{"tg", "nope"}); err == nil || !strings.Contains(err.Error(), `"nope"`) {
		t.Fatalf("unknown: %v", err)
	}
	if err := o.CheckForwardChannels([]string{"vault"}); err == nil || !strings.Contains(err.Error(), "vault") {
		t.Fatalf("vault: %v", err)
	}
}
