package channels_test

import (
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

// muteRule mutes a rule until the given time through the engine, as the
// API does.
func (p *parity) muteRule(id int64, until *time.Time) engine.Rule {
	p.t.Helper()
	r, err := p.eng.PatchRule(id, func(c *engine.Rule) error {
		c.MutedUntil = until
		if until != nil {
			c.MutedBy = "alex"
		}
		return nil
	})
	if err != nil {
		p.t.Fatal(err)
	}
	return r
}

func TestRuleMuteHoldsPagingNotMQTTAndTellsTheEnd(t *testing.T) {
	p := newParity(t)
	rule := p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.rule("temp", engine.SevWarning, engine.TrackNever, nil)
	until := p.now.Add(time.Hour)
	p.muteRule(rule.ID, &until)

	p.feed("a", "disk", "95") // muted rule, stays open
	p.feed("b", "disk", "95") // muted rule, closes inside the mute
	p.feed("a", "temp", "95") // another rule: pages
	p.step()
	p.advance(10 * time.Minute)
	p.feed("b", "disk", "50")
	p.step()

	if ps := p.issues(); len(ps) != 3 {
		t.Fatalf("the rule keeps opening and closing issues: %+v", ps)
	}
	if got := p.tg.kinds(); got != "raised" {
		t.Fatalf("paging got %q; only the unmuted rule pages", got)
	}
	if got := p.mq.kinds(); got != "raised,raised,raised,recovered" {
		t.Fatalf("mqtt got %q; it is never held", got)
	}

	// One second before the end nothing is told.
	p.now = until.Add(-time.Second)
	p.step()
	if got := p.tg.kinds(); got != "raised" {
		t.Fatalf("paging got %q before the end", got)
	}
	// At the end one notice names the issue still open, not the closed one.
	p.now = until
	p.step()
	p.step()
	sent := p.tg.bodies()
	if len(sent) != 2 || sent[1].Kind != channels.KindMuteEnded {
		t.Fatalf("paging got %q, want one mute_ended after raised", p.tg.kinds())
	}
	n := sent[1]
	if !strings.Contains(n.Issue.Title, "disk") || !strings.Contains(n.Issue.Title, "A disk") || strings.Contains(n.Issue.Title, "B disk") {
		t.Errorf("title %q", n.Issue.Title)
	}
	if !strings.Contains(n.Event.Text, "was muted") || !strings.Contains(n.Event.Text, "still open") {
		t.Errorf("body %q", n.Event.Text)
	}
	if n.Issue.ID == 0 || n.Issue.Node != "a" || !strings.HasSuffix(n.Link, "/#/issues/"+n.Issue.Ref) {
		t.Errorf("issue %d node %q link %q", n.Issue.ID, n.Issue.Node, n.Link)
	}
	if got := p.mq.kinds(); strings.Contains(got, "mute_ended") {
		t.Errorf("mqtt got a mute notice: %q", got)
	}

	// After the mute the rule pages again.
	p.advance(time.Minute)
	p.feed("c", "disk", "95")
	p.step()
	if got := p.tg.kinds(); !strings.HasSuffix(got, ",raised") {
		t.Fatalf("paging got %q after the mute", got)
	}
}

func TestRuleMuteNoNoticeWhenEverythingClosed(t *testing.T) {
	p := newParity(t)
	rule := p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	until := p.now.Add(30 * time.Minute)
	p.muteRule(rule.ID, &until)
	p.feed("a", "disk", "95")
	p.advance(5 * time.Minute)
	p.feed("a", "disk", "50")
	p.step()
	p.now = until.Add(time.Minute)
	p.step()
	if got := p.tg.kinds(); got != "" {
		t.Fatalf("paging got %q; the issue closed during the mute", got)
	}
}

func TestRuleUnmuteEarlyTellsOnceAndResumesPaging(t *testing.T) {
	p := newParity(t)
	rule := p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	until := p.now.Add(5 * time.Hour)
	p.muteRule(rule.ID, &until)
	p.feed("a", "disk", "95")
	p.step()
	p.advance(20 * time.Minute)
	p.muteRule(rule.ID, nil)
	p.step()
	p.step()
	if got := p.tg.kinds(); got != channels.KindMuteEnded {
		t.Fatalf("paging got %q, want one mute_ended", got)
	}
	// The old end time passing adds nothing.
	p.now = until.Add(time.Minute)
	p.step()
	if got := p.tg.kinds(); got != channels.KindMuteEnded {
		t.Fatalf("paging got %q after the old end", got)
	}
	p.feed("a", "disk", "99")
	p.feed("b", "disk", "95")
	p.step()
	if got := p.tg.kinds(); !strings.HasSuffix(got, ",raised") {
		t.Fatalf("paging got %q after unmuting", got)
	}
}

func TestRuleMuteSurvivesRestartAndStillTellsTheEnd(t *testing.T) {
	p := newParity(t)
	rule := p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	until := p.now.Add(time.Hour)
	p.muteRule(rule.ID, &until)
	p.feed("a", "disk", "95")
	p.step()
	p.restart()
	p2 := &parity{rig: p.rig, tg: p.tg, mq: p.mq}
	p2.o = p.rig.outbox(channels.Spec{ID: "tg", Type: "telegram", Enabled: true, Events: []string{"all"}, Channel: p.tg},
		channels.Spec{ID: "mq", Type: "mqtt", Enabled: true, Events: []string{"all"}, Channel: p.mq})
	p.now = until.Add(time.Second)
	step(t, p2.o, "tg", "mq")
	step(t, p2.o, "tg", "mq")
	if got := p.tg.kinds(); got != channels.KindMuteEnded {
		t.Fatalf("paging got %q, want one mute_ended", got)
	}
}

// twoPaging adds a second paging channel (webhook) next to tg.
func twoPaging(p *parity) *fake {
	wh := &fake{}
	p.o = p.rig.outbox(
		channels.Spec{ID: "tg", Type: "telegram", Enabled: true, Events: []string{"all"}, Channel: p.tg},
		channels.Spec{ID: "wh", Type: "webhook", Enabled: true, Events: []string{"all"}, Channel: wh},
		channels.Spec{ID: "mq", Type: "mqtt", Enabled: true, Events: []string{"all"}, Channel: p.mq})
	return wh
}

func (p *parity) step3() {
	p.t.Helper()
	step(p.t, p.o, "tg", "wh", "mq")
}

func muteNotices(f *fake) []channels.Delivery {
	var out []channels.Delivery
	for _, d := range f.bodies() {
		if d.Kind == channels.KindMuteEnded {
			out = append(out, d)
		}
	}
	return out
}

// wantPerIssue checks a channel got one mute_ended per wanted node, each
// naming its own issue with a link.
func wantPerIssue(t *testing.T, name string, f *fake, nodes ...string) {
	t.Helper()
	got := muteNotices(f)
	if len(got) != len(nodes) {
		t.Fatalf("%s got %d mute notices, want %d: %q", name, len(got), len(nodes), f.kinds())
	}
	seen := map[int64]bool{}
	for i, d := range got {
		want := strings.ToUpper(nodes[i]) + " disk"
		if !strings.Contains(d.Issue.Title, want) || d.Issue.Node != nodes[i] {
			t.Errorf("%s notice %d: title %q node %q, want %q", name, i, d.Issue.Title, d.Issue.Node, want)
		}
		if d.Issue.ID == 0 || seen[d.Issue.ID] || !strings.HasSuffix(d.Link, "/#/issues/"+d.Issue.Ref) {
			t.Errorf("%s notice %d: issue %d link %q", name, i, d.Issue.ID, d.Link)
		}
		seen[d.Issue.ID] = true
	}
}

func TestRuleMuteEndTellsEachOpenIssueOnEachPagingChannel(t *testing.T) {
	p := newParity(t)
	wh := twoPaging(p)
	rule := p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	until := p.now.Add(time.Hour)
	p.muteRule(rule.ID, &until)
	p.feed("a", "disk", "95")
	p.feed("b", "disk", "95")
	p.feed("c", "disk", "95")
	p.step3()
	p.advance(10 * time.Minute)
	p.feed("b", "disk", "50") // closes during the mute
	p.step3()
	if len(muteNotices(p.tg))+len(muteNotices(wh)) != 0 {
		t.Fatal("a notice went out during the mute")
	}
	p.now = until.Add(-time.Second)
	p.step3()
	if len(muteNotices(p.tg)) != 0 {
		t.Fatal("a notice went out before the end")
	}
	p.now = until
	p.step3()
	p.step3()
	wantPerIssue(t, "tg", p.tg, "a", "c")
	wantPerIssue(t, "wh", wh, "a", "c")
	if got := p.mq.kinds(); strings.Contains(got, "mute_ended") {
		t.Errorf("mqtt got a mute notice: %q", got)
	}
	// Later ticks add nothing.
	p.advance(time.Hour)
	p.step3()
	wantPerIssue(t, "tg", p.tg, "a", "c")
}

func TestRuleUnmuteEarlyTellsEachOpenIssue(t *testing.T) {
	p := newParity(t)
	wh := twoPaging(p)
	rule := p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	until := p.now.Add(5 * time.Hour)
	p.muteRule(rule.ID, &until)
	p.feed("a", "disk", "95")
	p.feed("b", "disk", "95")
	p.feed("c", "disk", "95")
	p.step3()
	p.advance(10 * time.Minute)
	p.feed("b", "disk", "50")
	p.step3()
	p.muteRule(rule.ID, nil)
	p.step3()
	p.step3()
	wantPerIssue(t, "tg", p.tg, "a", "c")
	wantPerIssue(t, "wh", wh, "a", "c")
	p.now = until.Add(time.Minute)
	p.step3()
	wantPerIssue(t, "tg", p.tg, "a", "c")
}

func TestRuleMuteEndRestartAfterSendingSendsNothingAgain(t *testing.T) {
	p := newParity(t)
	rule := p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	until := p.now.Add(time.Hour)
	p.muteRule(rule.ID, &until)
	p.feed("a", "disk", "95")
	p.feed("b", "disk", "95")
	p.step()
	p.now = until
	p.step()
	p.step()
	wantPerIssue(t, "tg", p.tg, "a", "b")
	p.restart()
	p.o = p.rig.outbox(channels.Spec{ID: "tg", Type: "telegram", Enabled: true, Events: []string{"all"}, Channel: p.tg},
		channels.Spec{ID: "mq", Type: "mqtt", Enabled: true, Events: []string{"all"}, Channel: p.mq})
	p.now = until.Add(time.Minute)
	step(t, p.o, "tg", "mq")
	step(t, p.o, "tg", "mq")
	wantPerIssue(t, "tg", p.tg, "a", "b")
}

func TestRuleMuteValidation(t *testing.T) {
	p := newParity(t)
	rule := p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	past := p.now.Add(-time.Minute)
	if _, err := p.eng.PatchRule(rule.ID, func(c *engine.Rule) error { c.MutedUntil = &past; return nil }); err == nil {
		t.Error("a mute in the past is accepted")
	}
	far := p.now.Add(2 * engine.MaxMute)
	if _, err := p.eng.PatchRule(rule.ID, func(c *engine.Rule) error { c.MutedUntil = &far; return nil }); err == nil {
		t.Error("a mute beyond the maximum is accepted")
	}
	if p.eng.RuleMuted(rule.ID, p.now) {
		t.Error("rule is muted after refused changes")
	}
}
