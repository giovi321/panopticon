package channels_test

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

func gatePage(n *channels.GateNote) channels.Delivery {
	now := time.Date(2026, 12, 20, 15, 0, 0, 0, time.UTC)
	return channels.Delivery{ID: 7, Channel: "tg", Kind: engine.EvRaised, Now: now, Link: "https://panopticon.example/#/issues/L4",
		Issue: engine.Issue{ID: 4, Ref: "L4", Title: "disk-0001 review failed", Severity: engine.SevWarning, Opened: now.Add(-time.Hour)},
		Event: channels.Event{ID: 9, IssueID: 4, Event: engine.Event{At: now, Kind: engine.EvRaised, Who: "core", Text: "x"}}, Gate: n}
}

func TestTelegramTextGateLine(t *testing.T) {
	held := time.Date(2026, 12, 20, 14, 2, 0, 0, time.UTC)
	long := strings.Repeat("<a&b> ", 2000)
	for _, c := range []struct {
		name string
		note *channels.GateNote
		want string // "" means no gate line
	}{
		{"ai notify", &channels.GateNote{Decision: channels.GateNotify, Source: channels.GateSourceAI, Reason: "nine disks <failing>"},
			"Gate: nine disks &lt;failing&gt;"},
		{"fail-open", &channels.GateNote{Decision: channels.GateNotify, Source: channels.GateSourceFailOpen, Reason: "gate did not decide within 2m30s"},
			"Gate: not decided (gate did not decide within 2m30s), sent anyway"},
		{"cap", &channels.GateNote{Decision: channels.GateNotify, Source: channels.GateSourceCap, Reason: "daily run budget reached"},
			"Gate: not decided (daily run budget reached), sent anyway"},
		{"late review", &channels.GateNote{Decision: channels.GateNotify, Source: channels.GateSourceLateReview, Reason: "still failing",
			HeldAt: held, HeldReason: "runner fault"}, "Late page: held at 14:02 because runner fault; now: still failing"},
		{"late review, other day", &channels.GateNote{Decision: channels.GateNotify, Source: channels.GateSourceLateReview, Reason: "still failing",
			HeldAt: held.Add(-24 * time.Hour), HeldReason: "runner fault"}, "Late page: held at 19 Dec 14:02 because runner fault; now: still failing"},
		{"max hold", &channels.GateNote{Decision: channels.GateNotify, Source: channels.GateSourceMaxHold, Reason: "held 12 h and still open",
			HeldAt: time.Date(2026, 12, 19, 15, 0, 0, 0, time.UTC)}, "Late page: held 12 h and still open"},
		{"max hold, no reason", &channels.GateNote{Decision: channels.GateNotify, Source: channels.GateSourceMaxHold,
			HeldAt: time.Date(2026, 12, 17, 15, 0, 0, 0, time.UTC)}, "Late page: held 72 h and still open"},
		{"released", &channels.GateNote{Decision: channels.GateNotify, Source: channels.GateSourceReleased, Reason: "page me"}, "(released by you)"},
		{"rule", &channels.GateNote{Decision: channels.GateNotify, Source: channels.GateSourceRule, Reason: "rule gate set to always"}, ""},
		{"paused", &channels.GateNote{Decision: channels.GateNotify, Source: channels.GateSourcePaused, Reason: "gate paused"}, ""},
		{"follow", &channels.GateNote{Decision: channels.GateNotify, Source: channels.GateSourceFollow, Reason: "follows"}, ""},
		{"no decision", nil, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			txt := channels.TelegramText(gatePage(c.note))
			lines := strings.Split(txt, "\n")
			if c.want == "" {
				if len(lines) != 3 || strings.Contains(txt, "Gate") || strings.Contains(txt, "Late page") {
					t.Fatalf("a gate line where none belongs:\n%s", txt)
				}
				return
			}
			if len(lines) != 4 || lines[2] != c.want {
				t.Fatalf("text:\n%s\nwant line 3 %q", txt, c.want)
			}
			if !strings.HasPrefix(lines[3], "<a href=") {
				t.Errorf("the link is not last:\n%s", txt)
			}
		})
	}
	// Long reasons are cut: the message stays under Telegram's 4096.
	n := &channels.GateNote{Decision: channels.GateNotify, Source: channels.GateSourceLateReview, Reason: long, HeldAt: held, HeldReason: long}
	if txt := channels.TelegramText(gatePage(n)); utf8.RuneCountInString(txt) >= 4096 || strings.Contains(txt, "<a&b>") {
		t.Errorf("long reasons: %d runes, escaped %v", utf8.RuneCountInString(txt), !strings.Contains(txt, "<a&b>"))
	}
}

func TestWebhookPayloadCarriesGate(t *testing.T) {
	rc := &recorder{}
	srv := httptest.NewServer(rc)
	defer srv.Close()
	w := &channels.Webhook{URL: srv.URL, Secret: "s"}
	d := gatePage(&channels.GateNote{DecisionID: 5, Decision: channels.GateNotify, Source: channels.GateSourceAI, Reason: "nine disks failing"})
	if err := w.Send(t.Context(), d); err != nil {
		t.Fatal(err)
	}
	d.Gate = nil
	if err := w.Send(t.Context(), d); err != nil {
		t.Fatal(err)
	}
	var with, without map[string]json.RawMessage
	if err := json.Unmarshal(rc.bodies[0], &with); err != nil {
		t.Fatal(err)
	}
	if got := string(with["gate"]); got != `{"decision":"notify","source":"ai","reason":"nine disks failing"}` {
		t.Errorf("gate %s", got)
	}
	_ = json.Unmarshal(rc.bodies[1], &without)
	if _, ok := without["gate"]; ok {
		t.Errorf("a page without a decision carries gate: %s", rc.bodies[1])
	}
}

// The outbox reads the decision a delivery names and puts it on the page; a
// late page names the hold it replaced.
func TestPageCarriesItsGateDecision(t *testing.T) {
	p := newGateParity(t)
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.feed("a", "disk", "95")
	p.step()
	is := p.only()
	p.decide(is.ID, engine.EvRaised, channels.GateNotify)
	p.step()
	sent := p.tg.bodies()
	if len(sent) != 1 || sent[0].Gate == nil || sent[0].Gate.Source != channels.GateSourceAI || sent[0].Gate.Reason != "test notify" {
		t.Fatalf("page gate %+v", sent)
	}
	if !strings.Contains(channels.TelegramText(sent[0]), "Gate: test notify") {
		t.Errorf("text %q", channels.TelegramText(sent[0]))
	}

	p.feed("b", "disk", "95")
	heldAt := p.now
	p.step()
	var b engine.Issue
	for _, x := range p.issues() {
		if x.Node == "b" {
			b = x
		}
	}
	p.decide(b.ID, engine.EvRaised, channels.GateHold)
	hold := p.decisions(b.ID)[0]
	p.now = p.now.Add(time.Hour)
	if n, err := p.db.ReleaseHeldOf([]int64{hold.ID}, channels.NewGateDecision{Decision: channels.GateNotify, Source: channels.GateSourceLateReview,
		Reason: "still failing"}, p.now); err != nil || n != 1 {
		t.Fatalf("release %d %v", n, err)
	}
	p.step()
	sent = p.tg.bodies()
	g := sent[len(sent)-1].Gate
	if g == nil || g.Source != channels.GateSourceLateReview || g.HeldReason != "test hold" || !g.HeldAt.Equal(heldAt) {
		t.Fatalf("late page gate %+v", g)
	}
	if loc := g.HeldAt.Location(); loc.String() != "Europe/Berlin" {
		t.Errorf("held time in %v, want the outbox zone", loc)
	}
}
