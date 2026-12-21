package channels_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/engine"
)

const (
	gateTimeout = 150 * time.Second
	availWait   = 60 * time.Second
)

func gateOn() channels.GateConfig {
	return channels.GateConfig{Enabled: true, Kinds: config.GateKinds, Timeout: gateTimeout, BatchWindow: 30 * time.Second, AvailTimeout: availWait}
}

// newGateParity is the parity rig (tg pages, mq never does) with the gate on
// and its hold notes written to the issue thread, as the main wires them.
func newGateParity(t *testing.T) *parity {
	t.Helper()
	p := newParity(t)
	p.o.SetGate(gateOn())
	p.o.SetOnHold(func(id int64, text string) {
		if err := p.eng.AddNote(id, engine.EvGateHold, "gate", text); err != nil {
			t.Error(err)
		}
	})
	return p
}

func (p *parity) gateMode(id int64, mode string) {
	p.t.Helper()
	if _, err := p.eng.PatchRule(id, func(c *engine.Rule) error { c.Gate = mode; return nil }); err != nil {
		p.t.Fatal(err)
	}
}

// only is the one issue of the rig.
func (p *parity) only() engine.Issue {
	p.t.Helper()
	ps := p.issues()
	if len(ps) != 1 {
		p.t.Fatalf("issues %d, want 1", len(ps))
	}
	return ps[0]
}

// rows lists an issue's deliveries as "channel kind status", oldest first.
func (p *parity) rows(issueID int64) string {
	p.t.Helper()
	rs, err := p.db.Deliveries(issueID)
	if err != nil {
		p.t.Fatal(err)
	}
	var out []string
	for _, r := range rs {
		out = append(out, r.Channel+" "+r.Kind+" "+r.Status)
	}
	return strings.Join(out, "; ")
}

// row is an issue's delivery of a kind on a channel.
func (p *parity) row(issueID int64, channel, kind string) channels.Record {
	p.t.Helper()
	rs, err := p.db.Deliveries(issueID)
	if err != nil {
		p.t.Fatal(err)
	}
	for _, r := range rs {
		if r.Channel == channel && r.Kind == kind {
			return r
		}
	}
	p.t.Fatalf("no %s %s row: %s", channel, kind, p.rows(issueID))
	return channels.Record{}
}

func (p *parity) decisions(issueID int64) []channels.GateDecision {
	p.t.Helper()
	ds, err := p.db.GateDecisions(channels.GateFilter{IssueID: issueID})
	if err != nil {
		p.t.Fatal(err)
	}
	// Oldest first reads easier.
	for i, j := 0, len(ds)-1; i < j; i, j = i+1, j-1 {
		ds[i], ds[j] = ds[j], ds[i]
	}
	return ds
}

func summary(ds []channels.GateDecision) string {
	var out []string
	for _, d := range ds {
		out = append(out, fmt.Sprintf("%s/%s/%s", d.Decision, d.Source, strings.Join(d.Channels, "+")))
	}
	return strings.Join(out, ", ")
}

func (p *parity) gated() []channels.GatedDelivery {
	p.t.Helper()
	g, err := p.db.GatedDue(p.now, 0)
	if err != nil {
		p.t.Fatal(err)
	}
	return g
}

// decide plays the gate worker: it decides the issue's gated rows of kind.
func (p *parity) decide(issueID int64, kind, decision string) {
	p.t.Helper()
	r := p.row(issueID, "tg", kind)
	status := channels.StatusPending
	if decision == channels.GateHold {
		status = channels.StatusHeld
	}
	n, err := p.db.DecideGated([]int64{r.ID}, channels.NewGateDecision{EventID: r.EventID, IssueID: issueID, Channels: []string{"tg"},
		Decision: decision, Source: channels.GateSourceAI, Reason: "test " + decision}, status, p.now)
	if err != nil || n != 1 {
		p.t.Fatalf("decide %s: %d %v", kind, n, err)
	}
}

func hasEvent(is engine.Issue, kind, text string) bool {
	for _, e := range is.Events {
		if e.Kind == kind && e.Text == text {
			return true
		}
	}
	return false
}

func TestGateOffLeavesPending(t *testing.T) {
	p := newParity(t)
	p.o.SetGate(channels.GateConfig{Enabled: false, Kinds: config.GateKinds, Timeout: gateTimeout})
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.feed("a", "disk", "95")
	p.step()
	if got := p.tg.kinds(); got != "raised" {
		t.Fatalf("tg got %q", got)
	}
	is := p.only()
	if ds := p.decisions(is.ID); len(ds) != 0 {
		t.Errorf("decisions with the gate off: %s", summary(ds))
	}
}

func TestGateOnWritesGatedForRaised(t *testing.T) {
	p := newGateParity(t)
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.feed("a", "disk", "95")
	at := p.now
	p.step()
	is := p.only()
	if got := p.rows(is.ID); got != "tg raised gated; mq raised sent" {
		t.Fatalf("rows %q", got)
	}
	if got := p.tg.kinds(); got != "" {
		t.Errorf("tg got %q while gated", got)
	}
	g := p.gated()
	if len(g) != 1 || g[0].Channel != "tg" || !g[0].GateUntil.Equal(at.Add(gateTimeout)) {
		t.Fatalf("gated %+v, want tg until %v", g, at.Add(gateTimeout))
	}
	if ds := p.decisions(is.ID); len(ds) != 0 {
		t.Errorf("a gated row has no decision yet: %s", summary(ds))
	}
}

// Review focus 5: vault and MQTT deliveries are never gated.
func TestVaultAndMQTTNeverGated(t *testing.T) {
	r := newRig(t)
	tg, hook, vault, mq := &fake{}, &fake{}, &fake{}, &fake{}
	o := r.outbox(
		channels.Spec{ID: "tg", Type: "telegram", Enabled: true, Events: []string{"all"}, Channel: tg},
		channels.Spec{ID: "hook", Type: "webhook", Enabled: true, Events: []string{"all"}, Channel: hook},
		channels.Spec{ID: "vault", Type: "vault", Enabled: true, Events: []string{"all"}, Channel: vault},
		channels.Spec{ID: "mq", Type: "mqtt", Enabled: true, Events: []string{"all"}, Channel: mq},
	)
	o.SetGate(gateOn())
	r.rule("disk", engine.SevWarning, engine.TrackAlways, nil)
	r.feed("a", "disk", "95")
	step(t, o, "tg", "hook", "vault", "mq")
	ps := r.issues()
	rs, err := r.db.Deliveries(ps[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, x := range rs {
		got = append(got, x.Channel+" "+x.Kind+" "+x.Status)
	}
	want := "tg raised gated; hook raised gated; vault raised sent; mq raised sent"
	if strings.Join(got, "; ") != want {
		t.Fatalf("rows %q\nwant %q", strings.Join(got, "; "), want)
	}
	ds, _ := r.db.GateDecisions(channels.GateFilter{})
	if len(ds) != 0 {
		t.Errorf("decisions %s", summary(ds))
	}
}

func TestAvailabilityRuleGetsShortTimeout(t *testing.T) {
	p := newGateParity(t)
	p.availRule()
	at := p.down("h")
	g := p.gated()
	if len(g) != 1 || g[0].Kind != engine.EvRaised || !g[0].GateUntil.Equal(at.Add(availWait)) {
		t.Fatalf("gated %+v, want one raised until %v", g, at.Add(availWait))
	}
}

func (p *parity) availRule() engine.Rule {
	p.t.Helper()
	r, err := p.eng.CreateRule(engine.Rule{Name: "host unreachable", Type: engine.TypeAvailability,
		Selector: engine.Selector{Node: "*", Kinds: []string{"host"}}, RaiseFor: "0s", ClearFor: "0s",
		Severity: engine.SevCritical, Track: engine.TrackNever, Enabled: true})
	if err != nil {
		p.t.Fatal(err)
	}
	return r
}

// down takes a host down and dispatches; it returns the time of the raise.
func (p *parity) down(node string) time.Time {
	p.t.Helper()
	p.st.EnsureNode(node, "host", "t")
	p.st.SetNodeInfo(node, strings.ToUpper(node), "", "t")
	p.st.SetAvailability(node, "t", true)
	p.next()
	p.now = p.now.Add(time.Second)
	p.st.SetAvailability(node, "t", false)
	at := p.now
	p.next()
	return at
}

func TestRuleAlwaysPagesWithoutAI(t *testing.T) {
	p := newGateParity(t)
	r := p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.gateMode(r.ID, engine.GateAlways)
	p.feed("a", "disk", "95")
	p.step()
	if got := p.tg.kinds(); got != "raised" {
		t.Fatalf("tg got %q", got)
	}
	is := p.only()
	ds := p.decisions(is.ID)
	if got := summary(ds); got != "notify/rule/tg" {
		t.Fatalf("decisions %q", got)
	}
	if ds[0].RuleID != r.ID || ds[0].Reason != "rule gate set to always" {
		t.Errorf("decision %+v", ds[0])
	}
	if len(p.gated()) != 0 {
		t.Error("a gated row with the rule set to always")
	}
}

func TestRuleNeverHoldsAndAddsThreadEvent(t *testing.T) {
	p := newGateParity(t)
	r := p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.gateMode(r.ID, engine.GateNever)
	p.feed("a", "disk", "95")
	p.step()
	p.step() // the hold note is dispatched too
	is := p.only()
	if got := p.tg.kinds(); got != "" {
		t.Fatalf("tg got %q; the event is held", got)
	}
	if got := summary(p.decisions(is.ID)); got != "hold/rule/tg" {
		t.Fatalf("decisions %q", got)
	}
	if got := p.rows(is.ID); !strings.HasPrefix(got, "tg raised held; mq raised sent") {
		t.Fatalf("rows %q", got)
	}
	if !hasEvent(is, engine.EvGateHold, "Held: rule gate set to never") {
		t.Errorf("thread lacks the hold note: %+v", is.Events)
	}
	if got := p.mq.kinds(); got != "raised,"+engine.EvGateHold {
		t.Errorf("mq got %q", got)
	}
}

func TestPausedPagesEverything(t *testing.T) {
	p := newGateParity(t)
	cfg := gateOn()
	cfg.PausedUntil = p.now.Add(10 * time.Minute)
	p.o.SetGate(cfg)
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.feed("a", "disk", "95")
	p.step()
	if got := p.tg.kinds(); got != "raised" {
		t.Fatalf("tg got %q while paused", got)
	}
	a := p.issues()[0]
	ds := p.decisions(a.ID)
	if summary(ds) != "notify/paused/tg" || !strings.HasPrefix(ds[0].Reason, "gate paused until ") {
		t.Fatalf("decisions %q %q", summary(ds), ds[0].Reason)
	}
	// One second before the end the pause still holds.
	p.now = cfg.PausedUntil.Add(-time.Second)
	p.feed("b", "disk", "95")
	p.step()
	if got := p.tg.kinds(); got != "raised,raised" {
		t.Fatalf("tg got %q one second before the pause ends", got)
	}
	p.now = cfg.PausedUntil
	p.feed("c", "disk", "95")
	p.step()
	if got := p.tg.kinds(); got != "raised,raised" {
		t.Fatalf("tg got %q after the pause", got)
	}
	if g := p.gated(); len(g) != 1 {
		t.Fatalf("gated after the pause: %+v", g)
	}
}

func TestRecoveryOfHeldIssueIsHeld(t *testing.T) {
	p := newGateParity(t)
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.feed("a", "disk", "95")
	p.step()
	is := p.only()
	p.decide(is.ID, engine.EvRaised, channels.GateHold)
	p.advance(time.Minute)
	p.feed("a", "disk", "50")
	p.step()
	p.step()
	if got := p.tg.kinds(); got != "" {
		t.Fatalf("tg got %q; the recovery of a held issue stays silent", got)
	}
	if got := p.row(is.ID, "tg", engine.EvRecovered).Status; got != channels.StatusHeld {
		t.Fatalf("recovered row %s", got)
	}
	ds := p.decisions(is.ID)
	if got := summary(ds); got != "hold/ai/tg, hold/follow/tg" {
		t.Fatalf("decisions %q", got)
	}
	if ds[1].Reason != "recovery of a held issue" {
		t.Errorf("reason %q", ds[1].Reason)
	}
	if !hasEvent(p.issues()[0], engine.EvGateHold, "Held: recovery of a held issue") {
		t.Error("thread lacks the hold note of the recovery")
	}
}

func TestRecoveryOfNotifiedIssuePages(t *testing.T) {
	p := newGateParity(t)
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.feed("a", "disk", "95")
	p.step()
	is := p.only()
	p.decide(is.ID, engine.EvRaised, channels.GateNotify)
	p.step()
	p.advance(time.Minute)
	p.feed("a", "disk", "50")
	p.step()
	if got := p.tg.kinds(); got != "raised,recovered" {
		t.Fatalf("tg got %q", got)
	}
	if got := summary(p.decisions(is.ID)); got != "notify/ai/tg, notify/follow/tg" {
		t.Fatalf("decisions %q", got)
	}
}

// A held issue that was paged later (a release) pages its recovery.
func TestRecoveryOfReleasedIssuePages(t *testing.T) {
	p := newGateParity(t)
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.feed("a", "disk", "95")
	p.step()
	is := p.only()
	p.decide(is.ID, engine.EvRaised, channels.GateHold)
	held := p.decisions(is.ID)[0]
	if n, err := p.db.ReleaseHeldOf([]int64{held.ID}, channels.NewGateDecision{Decision: channels.GateNotify,
		Source: channels.GateSourceReleased, Reason: "page me"}, p.now); err != nil || n != 1 {
		t.Fatalf("release %d %v", n, err)
	}
	p.step()
	p.advance(time.Minute)
	p.feed("a", "disk", "50")
	p.step()
	if got := p.tg.kinds(); got != "raised,recovered" {
		t.Fatalf("tg got %q", got)
	}
	if got := summary(p.decisions(is.ID)); got != "hold/ai/tg, notify/released/tg, notify/follow/tg" {
		t.Fatalf("decisions %q", got)
	}
}

// Held, paged, held again: the issue paged once, so its recovery pages.
func TestRecoveryAfterPageBetweenHoldsPages(t *testing.T) {
	p := newGateParity(t)
	r := p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.feed("a", "disk", "95")
	p.step()
	is := p.only()
	p.decide(is.ID, engine.EvRaised, channels.GateHold)
	p.now = p.now.Add(engine.ReminderEvery)
	p.feed("a", "disk", "95")
	p.step()
	p.decide(is.ID, engine.EvReminder, channels.GateNotify)
	p.step()
	p.gateMode(r.ID, engine.GateNever)
	p.now = p.now.Add(engine.ReminderEvery)
	p.feed("a", "disk", "95")
	p.step()
	p.advance(time.Minute)
	p.feed("a", "disk", "50")
	p.step()
	if got := p.tg.kinds(); got != "reminder,recovered" {
		t.Fatalf("tg got %q", got)
	}
	if got := summary(p.decisions(is.ID)); got != "hold/ai/tg, notify/ai/tg, hold/rule/tg, notify/follow/tg" {
		t.Fatalf("decisions %q", got)
	}
}

func TestRecoveryWhileRaiseGatedIsGated(t *testing.T) {
	p := newGateParity(t)
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	// Raise and recovery reach the outbox in one pass.
	p.feed("a", "disk", "95")
	at := p.now
	p.feed("a", "disk", "50")
	p.step()
	is := p.only()
	if got := p.rows(is.ID); got != "tg raised gated; mq raised sent; tg recovered gated; mq recovered sent" {
		t.Fatalf("rows %q", got)
	}
	g := p.gated()
	if len(g) != 2 || !g[0].GateUntil.Equal(at.Add(gateTimeout)) || !g[1].GateUntil.Equal(g[0].GateUntil.Add(channels.FollowGrace)) {
		t.Fatalf("gated %+v", g)
	}
	// In a later pass too.
	p.feed("b", "disk", "95")
	p.step()
	p.advance(10 * time.Second)
	p.feed("b", "disk", "50")
	p.step()
	var b []channels.GatedDelivery
	for _, x := range p.gated() {
		if x.IssueID != is.ID {
			b = append(b, x)
		}
	}
	if len(b) != 2 || b[1].Kind != engine.EvRecovered || !b[1].GateUntil.Equal(b[0].GateUntil.Add(channels.FollowGrace)) {
		t.Fatalf("issue b gated %+v", b)
	}
	if len(p.decisions(is.ID)) != 0 {
		t.Error("a gated recovery has no decision yet")
	}
	// With no worker, issue a's raise goes out at its deadline and the
	// recovery a grace later, in order.
	p.now = at.Add(gateTimeout)
	p.step()
	if got := p.row(is.ID, "tg", engine.EvRecovered).Status; got != channels.StatusGated {
		t.Fatalf("recovery %s at the raise's deadline", got)
	}
	p.now = at.Add(gateTimeout + channels.FollowGrace)
	p.step()
	if got := p.rows(is.ID); got != "tg raised sent; mq raised sent; tg recovered sent; mq recovered sent" {
		t.Fatalf("rows %q", got)
	}
}

func TestDecisionAndCommentNeverGated(t *testing.T) {
	p := newGateParity(t)
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.feed("a", "disk", "95")
	p.step()
	is := p.only()
	if err := p.eng.AddNote(is.ID, engine.EvComment, "me", "looking"); err != nil {
		t.Fatal(err)
	}
	if err := p.eng.AddNote(is.ID, engine.EvDecision, "me", "Acknowledged"); err != nil {
		t.Fatal(err)
	}
	p.step()
	if s := p.row(is.ID, "tg", engine.EvComment).Status; s == channels.StatusGated || s == channels.StatusHeld {
		t.Errorf("comment %s", s)
	}
	if s := p.row(is.ID, "tg", engine.EvDecision).Status; s == channels.StatusGated || s == channels.StatusHeld {
		t.Errorf("decision %s", s)
	}
	if ds := p.decisions(is.ID); len(ds) != 0 {
		t.Errorf("decisions %s", summary(ds))
	}
}

func TestMaintenanceStillWinsOverGate(t *testing.T) {
	p := newGateParity(t)
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.window("node:a", "1h")
	p.step()
	p.feed("a", "disk", "95")
	p.step()
	is := p.only()
	if got := p.rows(is.ID); got != "mq raised sent" {
		t.Fatalf("rows %q; the window holds the page, no gated row", got)
	}
	if len(p.gated()) != 0 || len(p.decisions(is.ID)) != 0 {
		t.Error("gate state inside a window")
	}
}

func TestDigestRuleNotGated(t *testing.T) {
	p := newGateParity(t)
	r := p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	if _, err := p.eng.PatchRule(r.ID, func(c *engine.Rule) error { c.Digest = "daily 07:00"; return nil }); err != nil {
		t.Fatal(err)
	}
	p.feed("a", "disk", "95")
	p.step()
	is := p.only()
	if got := p.rows(is.ID); got != "mq raised sent" {
		t.Fatalf("rows %q; a digest rule's event waits in the digest", got)
	}
	if len(p.gated()) != 0 {
		t.Error("a digest event was gated")
	}
}

// G2: a reminder of a notified issue follows the page, with no AI.
func TestReminderOfNotifiedIssueFollows(t *testing.T) {
	p := newGateParity(t)
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.feed("a", "disk", "95")
	p.step()
	is := p.only()
	p.decide(is.ID, engine.EvRaised, channels.GateNotify)
	p.step()
	p.now = p.now.Add(engine.ReminderEvery)
	p.feed("a", "disk", "95")
	p.step()
	if got := p.tg.kinds(); got != "raised,reminder" {
		t.Fatalf("tg got %q", got)
	}
	if got := summary(p.decisions(is.ID)); got != "notify/ai/tg, notify/follow/tg" {
		t.Fatalf("decisions %q", got)
	}
}

// G2: a reminder of a held issue is judged again.
func TestReminderOfHeldIssueIsJudged(t *testing.T) {
	p := newGateParity(t)
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.feed("a", "disk", "95")
	p.step()
	is := p.only()
	p.decide(is.ID, engine.EvRaised, channels.GateHold)
	p.now = p.now.Add(engine.ReminderEvery)
	p.feed("a", "disk", "95")
	p.step()
	if got := p.row(is.ID, "tg", engine.EvReminder).Status; got != channels.StatusGated {
		t.Fatalf("reminder row %s, want gated", got)
	}
	if got := p.tg.kinds(); got != "" {
		t.Fatalf("tg got %q", got)
	}
}

// The gate worker is poked after a commit that gated rows, and not after one
// that did not.
func TestOnGatedCalledAfterGatedCommit(t *testing.T) {
	p := newGateParity(t)
	pokes := 0
	p.o.SetOnGated(func() { pokes++ })
	r := p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.feed("a", "disk", "95")
	p.step()
	if pokes != 1 {
		t.Fatalf("pokes %d after a gated raise", pokes)
	}
	p.gateMode(r.ID, engine.GateAlways)
	p.feed("b", "disk", "95")
	p.step()
	if pokes != 1 {
		t.Fatalf("pokes %d after a raise the rule paged", pokes)
	}
}

func TestGateConfigFromSettings(t *testing.T) {
	g := config.Gate{Enabled: true, PausedUntil: "2026-12-21T12:00:00Z", Timeout: config.Duration{Duration: gateTimeout},
		Availability: config.GateAvailability{Timeout: config.Duration{Duration: availWait}}}
	c := channels.GateConfigFrom(g)
	if !c.Enabled || c.Timeout != gateTimeout || c.AvailTimeout != availWait || strings.Join(c.Kinds, ",") != strings.Join(config.GateKinds, ",") ||
		!c.PausedUntil.Equal(time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("config %+v", c)
	}
	g.PausedUntil = "tomorrow"
	if c := channels.GateConfigFrom(g); !c.PausedUntil.IsZero() {
		t.Errorf("a pause that does not parse: %v", c.PausedUntil)
	}
}

// One event on two paging channels gets one decision covering both.
func TestOneDecisionCoversEveryPagingChannel(t *testing.T) {
	r := newRig(t)
	tg, hook := &fake{}, &fake{}
	o := r.outbox(
		channels.Spec{ID: "tg", Type: "telegram", Enabled: true, Events: []string{"all"}, Channel: tg},
		channels.Spec{ID: "hook", Type: "webhook", Enabled: true, Events: []string{"all"}, Channel: hook},
	)
	o.SetGate(gateOn())
	x := r.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	if _, err := r.eng.PatchRule(x.ID, func(c *engine.Rule) error { c.Gate = engine.GateNever; return nil }); err != nil {
		t.Fatal(err)
	}
	r.feed("a", "disk", "95")
	step(t, o, "tg", "hook")
	ds, _ := r.db.GateDecisions(channels.GateFilter{})
	if got := summary(ds); got != "hold/rule/tg+hook" {
		t.Fatalf("decisions %q", got)
	}
	rs, _ := r.db.Deliveries(r.issues()[0].ID)
	for _, x := range rs {
		if x.Status != channels.StatusHeld {
			t.Errorf("%s %s %s", x.Channel, x.Kind, x.Status)
		}
	}
}

// Review focus 1: with no gate worker, the outbox itself pages a gated row
// at its deadline, and not one second before.
func TestTimeoutReleaseWithoutGateWorker(t *testing.T) {
	p := newGateParity(t)
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.feed("a", "disk", "95")
	at := p.now
	p.step()
	is := p.only()
	p.now = at.Add(gateTimeout - time.Second)
	p.step()
	if got := p.tg.kinds(); got != "" {
		t.Fatalf("tg got %q one second before the deadline", got)
	}
	p.now = at.Add(gateTimeout)
	p.step()
	if got := p.tg.kinds(); got != "raised" {
		t.Fatalf("tg got %q at the deadline", got)
	}
	ds := p.decisions(is.ID)
	if got := summary(ds); got != "notify/fail-open/tg" {
		t.Fatalf("decisions %q", got)
	}
	if ds[0].Reason != "gate did not decide within 2m30s" {
		t.Errorf("reason %q", ds[0].Reason)
	}
}

func TestAvailabilityReleaseAt60s(t *testing.T) {
	p := newGateParity(t)
	p.availRule()
	at := p.down("h")
	p.now = at.Add(availWait - time.Second)
	p.step()
	if got := p.tg.kinds(); got != "" {
		t.Fatalf("tg got %q one second before 60 s", got)
	}
	p.now = at.Add(availWait)
	p.step()
	if got := p.tg.kinds(); got != "raised" {
		t.Fatalf("tg got %q at 60 s", got)
	}
}

// Switching the gate off leaves no row waiting for good: rows already gated
// go out at their deadline.
func TestGateOffStillReleasesGatedRows(t *testing.T) {
	p := newGateParity(t)
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.feed("a", "disk", "95")
	at := p.now
	p.step()
	p.o.SetGate(channels.GateConfig{})
	p.now = at.Add(gateTimeout - time.Second)
	p.step()
	if got := p.tg.kinds(); got != "" {
		t.Fatalf("tg got %q one second before the deadline", got)
	}
	p.now = at.Add(gateTimeout)
	p.step()
	if got := p.tg.kinds(); got != "raised" {
		t.Fatalf("tg got %q", got)
	}
}

// Review focus 3: a decision that arrives after the timeout release changes
// nothing.
func TestLateDecisionAfterTimeoutReleaseChangesNothing(t *testing.T) {
	p := newGateParity(t)
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.feed("a", "disk", "95")
	at := p.now
	p.step()
	is := p.only()
	r := p.row(is.ID, "tg", engine.EvRaised)
	p.now = at.Add(gateTimeout)
	p.step()
	for _, dec := range []string{channels.GateHold, channels.GateNotify} {
		status := channels.StatusPending
		if dec == channels.GateHold {
			status = channels.StatusHeld
		}
		n, err := p.db.DecideGated([]int64{r.ID}, channels.NewGateDecision{EventID: r.EventID, IssueID: is.ID, Channels: []string{"tg"},
			Decision: dec, Source: channels.GateSourceAI, Reason: "late"}, status, p.now)
		if err != nil || n != 0 {
			t.Fatalf("late %s moved %d rows (%v)", dec, n, err)
		}
	}
	p.step()
	if got := p.row(is.ID, "tg", engine.EvRaised).Status; got != channels.StatusSent {
		t.Fatalf("row %s after a late decision", got)
	}
	if got := p.tg.kinds(); got != "raised" {
		t.Fatalf("tg got %q", got)
	}
	_, last, ok, err := p.db.IssueGateState(is.ID)
	if err != nil || !ok || last.Source != channels.GateSourceFailOpen {
		t.Fatalf("gate state %+v %v %v; the late decisions are no state", last, ok, err)
	}
}

// A later delivery of the issue on the channel waits for the gated one, so
// it cannot overtake it.
func TestLaterDeliveryWaitsForGatedRaise(t *testing.T) {
	p := newGateParity(t)
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.feed("a", "disk", "95")
	at := p.now
	p.step()
	is := p.only()
	if err := p.eng.AddNote(is.ID, engine.EvComment, "me", "looking"); err != nil {
		t.Fatal(err)
	}
	p.step()
	if got := p.tg.kinds(); got != "" {
		t.Fatalf("tg got %q; the comment overtook the gated raise", got)
	}
	p.now = at.Add(gateTimeout)
	p.step()
	if got := p.tg.kinds(); got != "raised,comment" {
		t.Fatalf("tg got %q", got)
	}
}

func TestChannelOutboxCountsGatedAndHeld(t *testing.T) {
	p := newGateParity(t)
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	never := p.rule("temp", engine.SevWarning, engine.TrackNever, nil)
	p.gateMode(never.ID, engine.GateNever)
	p.feed("a", "disk", "95")
	p.feed("a", "temp", "95")
	p.step()
	out, err := p.o.ChannelOutbox("tg", 10)
	if err != nil {
		t.Fatal(err)
	}
	if out.Counts.Gated != 1 || out.Counts.Held != 1 || out.Counts.Pending != 0 {
		t.Fatalf("counts %+v", out.Counts)
	}
}
