package channels_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/store"
)

const burstWindow = 15 * time.Minute

// burstCfg is the burst cap at max pages with the gate off, or on.
func burstCfg(max int, gate bool) channels.GateConfig {
	c := channels.GateConfig{Kinds: config.GateKinds}
	if gate {
		c = gateOn()
	}
	c.BurstMax, c.BurstWindow = max, burstWindow
	return c
}

// newBurst is the parity rig with one rule over every temp/* item and the
// burst cap set.
func newBurst(t *testing.T, c channels.GateConfig) *parity {
	t.Helper()
	p := newParity(t)
	p.tempRule()
	p.o.SetGate(c)
	return p
}

func (p *parity) tempRule() engine.Rule {
	p.t.Helper()
	x, err := p.eng.CreateRule(engine.Rule{Name: "Temperature high", Type: engine.TypeThreshold, Selector: engine.Selector{Node: "*", Key: "temp/*"},
		Raise: "[VALUE] > 90", RaiseFor: "0s", Clear: "[VALUE] < 80", ClearFor: "0s", Severity: engine.SevWarning, Track: engine.TrackNever, Enabled: true})
	if err != nil {
		p.t.Fatal(err)
	}
	return x
}

// hot raises the sensors temp/<n> of a node, all in one evaluation pass of
// the dispatcher.
func (p *parity) hot(node string, sensors ...int) {
	for _, n := range sensors {
		p.feed(node, fmt.Sprintf("temp/%d", n), "95")
	}
}

func (p *parity) issueOf(node string, sensor int) engine.Issue {
	p.t.Helper()
	key := fmt.Sprintf("temp/%d", sensor)
	for _, is := range p.issues() {
		if is.Node == node && is.ItemKey == key {
			return is
		}
	}
	p.t.Fatalf("no issue on %s %s", node, key)
	return engine.Issue{}
}

// pages are the deliveries of a kind the fake got.
func pages(f *fake, kind string) []channels.Delivery {
	var out []channels.Delivery
	for _, d := range f.bodies() {
		if d.Kind == kind {
			out = append(out, d)
		}
	}
	return out
}

func (p *parity) counts(ch string) channels.OutboxCounts {
	p.t.Helper()
	o, err := p.db.ChannelOutbox(ch, 0)
	if err != nil {
		p.t.Fatal(err)
	}
	return o.Counts
}

func TestBurstCapCoversDueSiblings(t *testing.T) {
	p := newBurst(t, burstCfg(1, false))
	p.hot("node-a", 1, 2, 3, 4, 5)
	p.step()
	raised := pages(p.tg, engine.EvRaised)
	if len(raised) != 1 {
		t.Fatalf("tg got %q, want one raised page", p.tg.kinds())
	}
	b := raised[0].Burst
	if b == nil || b.More != 4 || len(b.Lines) != 4 {
		t.Fatalf("burst note %+v, want 4 more", b)
	}
	first := p.issueOf("node-a", 1)
	if raised[0].Issue.ID != first.ID {
		t.Errorf("the page is about %s, want the oldest row", raised[0].Issue.Ref)
	}
	for i, l := range b.Lines {
		want := p.issueOf("node-a", i+2)
		if l.IssueID != want.ID || l.Ref != want.Ref || l.Title != want.Title {
			t.Errorf("line %d %+v, want %s %q", i, l, want.Ref, want.Title)
		}
		if r := p.row(want.ID, "tg", engine.EvRaised); r.Status != channels.StatusCovered {
			t.Errorf("%s: %s, want covered", want.Ref, r.Status)
		}
	}
	if c := p.counts("tg"); c.Sent != 1 || c.Covered != 4 || c.Pending != 0 {
		t.Errorf("tg counts %+v", c)
	}
	if got := p.mq.kinds(); got != "raised,raised,raised,raised,raised" {
		t.Errorf("mq got %q; it is never capped", got)
	}
	p.step()
	if n := len(p.tg.bodies()); n != 1 {
		t.Errorf("a second pass sent %d messages", n)
	}
}

func TestBurstCapNthPageCovers(t *testing.T) {
	p := newBurst(t, burstCfg(2, false))
	p.hot("node-a", 1, 2, 3, 4, 5)
	p.step()
	raised := pages(p.tg, engine.EvRaised)
	if len(raised) != 2 {
		t.Fatalf("tg got %q, want two raised pages", p.tg.kinds())
	}
	if raised[0].Burst != nil {
		t.Errorf("the first page lists %+v; only the last one the window allows does", raised[0].Burst)
	}
	if b := raised[1].Burst; b == nil || b.More != 3 {
		t.Errorf("the second page lists %+v, want 3 more", b)
	}
	if c := p.counts("tg"); c.Sent != 2 || c.Covered != 3 {
		t.Errorf("tg counts %+v", c)
	}
}

func TestBurstCapFollowUpAtWindowEnd(t *testing.T) {
	p := newBurst(t, burstCfg(1, false))
	t0 := p.now
	p.hot("node-a", 1)
	p.step()
	p.advance(time.Minute)
	p.hot("node-a", 2, 3)
	p.step()
	second, third := p.issueOf("node-a", 2), p.issueOf("node-a", 3)
	for _, is := range []engine.Issue{second, third} {
		if r := p.row(is.ID, "tg", engine.EvRaised); r.Status != channels.StatusCapped {
			t.Fatalf("%s: %s, want capped", is.Ref, r.Status)
		}
	}
	// The third recovers while it waits: the follow-up shows it resolved.
	p.advance(time.Minute)
	p.feed("node-a", "temp/3", "50")
	p.step()
	if r := p.row(third.ID, "tg", engine.EvRecovered); r.Status != channels.StatusCovered {
		t.Errorf("recovery of a capped issue: %s, want covered", r.Status)
	}

	p.now = t0.Add(burstWindow - time.Second)
	p.step()
	if got := p.tg.kinds(); got != "raised" {
		t.Fatalf("one tick before the window end tg got %q", got)
	}
	p.now = t0.Add(burstWindow)
	p.step()
	p.step()
	sums := pages(p.tg, channels.KindBurstSummary)
	if got := p.tg.kinds(); got != "raised,"+channels.KindBurstSummary || len(sums) != 1 {
		t.Fatalf("at the window end tg got %q, want one follow-up", got)
	}
	s := sums[0]
	if s.Issue.Title != "Temperature high: 2 more on node-a" {
		t.Errorf("title %q", s.Issue.Title)
	}
	want := second.Ref + " " + second.Title + " (open)\n" + third.Ref + " " + third.Title + " (resolved)"
	if s.Event.Text != want {
		t.Errorf("body %q, want %q", s.Event.Text, want)
	}
	if txt := channels.TelegramText(s); !strings.Contains(txt, "<b>Temperature high: 2 more on node-a</b>") {
		t.Errorf("telegram text %q", txt)
	}
	for _, is := range []engine.Issue{second, third} {
		if r := p.row(is.ID, "tg", engine.EvRaised); r.Status != channels.StatusCovered {
			t.Errorf("%s after the follow-up: %s, want covered", is.Ref, r.Status)
		}
	}
}

func TestBurstCapOffAtZero(t *testing.T) {
	p := newBurst(t, burstCfg(0, false))
	p.hot("node-a", 1, 2, 3)
	p.step()
	if got := p.tg.kinds(); got != "raised,raised,raised" {
		t.Fatalf("cap off: tg got %q", got)
	}
	for _, d := range p.tg.bodies() {
		if d.Burst != nil {
			t.Errorf("cap off: a page lists %+v", d.Burst)
		}
	}
	// A row capped while the cap was on goes into a follow-up at the next
	// pass once the cap is off.
	p.o.SetGate(burstCfg(1, false))
	p.advance(time.Minute)
	p.hot("node-a", 4)
	p.step()
	if r := p.row(p.issueOf("node-a", 4).ID, "tg", engine.EvRaised); r.Status != channels.StatusCapped {
		t.Fatalf("row %s, want capped", r.Status)
	}
	p.o.SetGate(burstCfg(0, false))
	p.step()
	if got := p.tg.kinds(); got != "raised,raised,raised,"+channels.KindBurstSummary {
		t.Errorf("tg got %q, want the follow-up at the next pass", got)
	}
}

func TestBurstCapRecoveryOfPagedRaisePages(t *testing.T) {
	p := newBurst(t, burstCfg(1, false))
	p.hot("node-a", 1, 2, 3)
	p.step()
	p.advance(time.Minute)
	p.feed("node-a", "temp/1", "50")
	p.step()
	if got := p.tg.kinds(); got != "raised,recovered" {
		t.Fatalf("tg got %q, want the recovery of the paged raise", got)
	}
}

func TestBurstCapRecoveryOfCoveredIssueSilent(t *testing.T) {
	p := newBurst(t, burstCfg(1, false))
	p.hot("node-a", 1, 2, 3)
	p.step()
	p.advance(time.Minute)
	p.feed("node-a", "temp/2", "50")
	p.step()
	if got := p.tg.kinds(); got != "raised" {
		t.Fatalf("tg got %q, want nothing for the recovery of a covered issue", got)
	}
	if r := p.row(p.issueOf("node-a", 2).ID, "tg", engine.EvRecovered); r.Status != channels.StatusCovered {
		t.Errorf("recovery row %s, want covered", r.Status)
	}
	if got := p.mq.kinds(); !strings.HasSuffix(got, ",recovered") {
		t.Errorf("mq got %q", got)
	}
	// Past the window the recovery of a covered issue is still silent.
	p.advance(time.Hour)
	p.feed("node-a", "temp/3", "50")
	p.step()
	if got := p.tg.kinds(); got != "raised" {
		t.Errorf("tg got %q after the window", got)
	}
}

func TestBurstCapAppliesToReleases(t *testing.T) {
	t.Run("fail-open at the deadline", func(t *testing.T) {
		p := newBurst(t, burstCfg(1, true))
		p.hot("node-a", 1, 2, 3)
		p.step()
		if n := len(p.gated()); n != 3 {
			t.Fatalf("%d gated rows, want 3", n)
		}
		p.now = p.now.Add(gateTimeout - time.Second)
		p.step()
		if got := p.tg.kinds(); got != "" {
			t.Fatalf("before the deadline tg got %q", got)
		}
		p.now = p.now.Add(time.Second)
		p.step()
		raised := pages(p.tg, engine.EvRaised)
		if len(raised) != 1 || raised[0].Burst == nil || raised[0].Burst.More != 2 {
			t.Fatalf("tg got %q, want one fail-open page listing 2", p.tg.kinds())
		}
		if g := raised[0].Gate; g == nil || g.Source != channels.GateSourceFailOpen {
			t.Errorf("gate note %+v, want fail-open", g)
		}
	})
	for _, src := range []string{channels.GateSourceLateReview, channels.GateSourceMaxHold} {
		t.Run(src, func(t *testing.T) {
			p := newBurst(t, burstCfg(1, true))
			p.hot("node-a", 1)
			p.step()
			a := p.issueOf("node-a", 1)
			p.decide(a.ID, engine.EvRaised, channels.GateNotify)
			p.step()
			p.advance(time.Minute)
			p.hot("node-a", 2)
			p.step()
			b := p.issueOf("node-a", 2)
			p.decide(b.ID, engine.EvRaised, channels.GateHold)
			p.step()
			hold := p.row(b.ID, "tg", engine.EvRaised).GateDecisionID
			if n, err := p.db.ReleaseHeldOf([]int64{hold}, channels.NewGateDecision{Decision: channels.GateNotify, Source: src, Reason: "late"}, p.now); err != nil || n != 1 {
				t.Fatalf("release %d %v", n, err)
			}
			p.step()
			if got := p.tg.kinds(); got != "raised" {
				t.Errorf("tg got %q, want the release capped", got)
			}
			if r := p.row(b.ID, "tg", engine.EvRaised); r.Status != channels.StatusCapped {
				t.Errorf("released row %s, want capped", r.Status)
			}
		})
	}
	t.Run("gate off", func(t *testing.T) {
		p := newBurst(t, burstCfg(1, false))
		p.hot("node-a", 1)
		p.step()
		p.advance(time.Minute)
		p.hot("node-a", 2)
		p.step()
		if got := p.tg.kinds(); got != "raised" {
			t.Errorf("tg got %q, want the second raise capped", got)
		}
	})
}

func TestBurstCapExemptsOwnerReleases(t *testing.T) {
	// Both "Page me" and a missed verdict release with a decision of source
	// released; such a page is neither capped nor counted.
	for _, reason := range []string{"page me", "missed"} {
		t.Run(reason, func(t *testing.T) {
			p := newBurst(t, burstCfg(1, true))
			t0 := p.now
			p.hot("node-a", 1)
			p.step()
			a := p.issueOf("node-a", 1)
			p.decide(a.ID, engine.EvRaised, channels.GateNotify)
			p.step()
			p.advance(time.Minute)
			p.hot("node-a", 2)
			p.step()
			b := p.issueOf("node-a", 2)
			p.decide(b.ID, engine.EvRaised, channels.GateHold)
			p.step()
			hold := p.row(b.ID, "tg", engine.EvRaised).GateDecisionID
			if n, err := p.db.ReleaseHeldOf([]int64{hold}, channels.NewGateDecision{Decision: channels.GateNotify,
				Source: channels.GateSourceReleased, Reason: reason}, p.now); err != nil || n != 1 {
				t.Fatalf("release %d %v", n, err)
			}
			p.step()
			// Not capped, although the page of the first raise is in the window.
			if r := p.row(b.ID, "tg", engine.EvRaised); r.Status != channels.StatusSent {
				t.Fatalf("owner release %s, want sent", r.Status)
			}
			if d := pages(p.tg, engine.EvRaised); len(d) != 2 || d[1].Burst != nil {
				t.Fatalf("tg got %q", p.tg.kinds())
			}
			// Not counted: once the first page is out of the window, a third
			// raise pages although the release is still inside it.
			p.now = t0.Add(burstWindow + time.Second)
			p.hot("node-a", 3)
			p.step()
			c := p.issueOf("node-a", 3)
			p.decide(c.ID, engine.EvRaised, channels.GateNotify)
			p.step()
			if r := p.row(c.ID, "tg", engine.EvRaised); r.Status != channels.StatusSent {
				t.Errorf("third raise %s, want sent: the owner's release must not count", r.Status)
			}
		})
	}
}

func TestBurstCapSkipsDecisionsCommentsNotices(t *testing.T) {
	p := newBurst(t, burstCfg(1, false))
	p.hot("node-a", 1, 2)
	p.step()
	a, b := p.issueOf("node-a", 1), p.issueOf("node-a", 2)
	if err := p.eng.AddNote(b.ID, engine.EvComment, "alex", "looking"); err != nil {
		t.Fatal(err)
	}
	if err := p.eng.AddNote(a.ID, engine.EvDecision, "alex", "replace the fan"); err != nil {
		t.Fatal(err)
	}
	if err := p.o.Notice(channels.KindHoldEnded, "Hold ended", "node-a", "hold:1"); err != nil {
		t.Fatal(err)
	}
	p.step()
	got := p.tg.kinds()
	for _, k := range []string{engine.EvComment, engine.EvDecision, channels.KindHoldEnded} {
		if !strings.Contains(got, k) {
			t.Errorf("tg got %q, lacks %s", got, k)
		}
	}
	if c := p.counts("tg"); c.Capped != 0 {
		t.Errorf("tg counts %+v", c)
	}
}

func TestBurstCapPerChannel(t *testing.T) {
	r := newRig(t)
	tg, wh := &fake{}, &fake{}
	o := r.outbox(
		channels.Spec{ID: "tg", Type: "telegram", Enabled: true, Events: []string{"all"}, Channel: tg},
		channels.Spec{ID: "wh", Type: "webhook", Enabled: true, Events: []string{"all"}, Channel: wh},
	)
	p := &parity{rig: r, tg: tg, o: o}
	p.tempRule()
	o.SetGate(burstCfg(1, false))
	// tg fails the first round: the page on wh counts and covers only on wh.
	tg.err = errors.New("down")
	p.hot("node-a", 1, 2, 3)
	step(t, o, "tg", "wh")
	if got := wh.kinds(); got != "raised" {
		t.Fatalf("wh got %q", got)
	}
	if c := p.counts("tg"); c.Pending != 3 || c.Covered != 0 {
		t.Fatalf("tg counts %+v, want three pending", c)
	}
	tg.err = nil
	r.advance(time.Minute)
	step(t, o, "tg", "wh")
	raised := pages(tg, engine.EvRaised)
	if len(raised) != 1 || raised[0].Burst == nil || raised[0].Burst.More != 2 {
		t.Fatalf("tg got %q, want its own page listing 2", tg.kinds())
	}
	if c := p.counts("wh"); c.Sent != 1 || c.Covered != 2 {
		t.Errorf("wh counts %+v", c)
	}
}

func TestBurstCapNoRuleNotCapped(t *testing.T) {
	p := newBurst(t, burstCfg(1, false))
	for i := 1; i <= 3; i++ {
		if _, err := p.db.InsertIssue(engine.Issue{Fingerprint: fmt.Sprintf("x%d", i), Node: "node-a", Root: "node-a", Title: "no rule",
			State: engine.StateOpen, Severity: "warning", Opened: p.now},
			engine.Event{At: p.now, Kind: engine.EvRaised, Who: "core", Text: "r"}); err != nil {
			t.Fatal(err)
		}
	}
	p.step()
	if got := p.tg.kinds(); got != "raised,raised,raised" {
		t.Errorf("tg got %q, want every page of issues without a rule", got)
	}
}

func TestBurstCapSurvivesRestart(t *testing.T) {
	p := newBurst(t, burstCfg(1, false))
	p.hot("node-a", 1)
	p.step()
	// A new outbox on the same database reads the count from the sent rows.
	p.o = p.outbox(
		channels.Spec{ID: "tg", Type: "telegram", Enabled: true, Events: []string{"all"}, Channel: p.tg},
		channels.Spec{ID: "mq", Type: "mqtt", Enabled: true, Events: []string{"all"}, Channel: p.mq},
	)
	p.o.SetGate(burstCfg(1, false))
	p.advance(time.Minute)
	p.hot("node-a", 2)
	step(t, p.o, "tg", "mq")
	if got := p.tg.kinds(); got != "raised" {
		t.Errorf("tg got %q after a restart, want the second raise capped", got)
	}
}

// burstFails is the store with the burst counts failing.
type burstFails struct{ *store.Store }

func (burstFails) BurstSent(string, int64, string, []string, time.Time) (int, time.Time, error) {
	return 0, time.Time{}, errors.New("disk I/O error")
}

func TestBurstCapReadErrorSends(t *testing.T) {
	r := newRig(t)
	tg := &fake{}
	o, err := channels.New(burstFails{r.db}, []channels.Spec{{ID: "tg", Type: "telegram", Enabled: true, Events: []string{"all"}, Channel: tg}},
		"https://panopticon.example", channels.DefaultBackoff(), r.clock, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := &parity{rig: r, tg: tg, o: o}
	p.tempRule()
	o.SetGate(burstCfg(1, false))
	p.hot("node-a", 1, 2, 3)
	step(t, o, "tg")
	if got := tg.kinds(); got != "raised,raised,raised" {
		t.Errorf("tg got %q, want every page when the count fails", got)
	}
}

func TestBurstCapHotReload(t *testing.T) {
	p := newBurst(t, burstCfg(1, false))
	p.hot("node-a", 1)
	p.step()
	p.advance(time.Minute)
	p.hot("node-a", 2)
	p.step()
	if got := p.tg.kinds(); got != "raised" {
		t.Fatalf("tg got %q", got)
	}
	// Three pages allowed from the next send on.
	p.o.SetGate(burstCfg(3, false))
	p.advance(time.Minute)
	p.hot("node-a", 3)
	p.step()
	if got := p.tg.kinds(); got != "raised,raised" {
		t.Fatalf("tg got %q after raising the cap", got)
	}
	// A shorter window: the pages of two minutes ago are out of it.
	c := burstCfg(1, false)
	c.BurstWindow = time.Minute
	p.o.SetGate(c)
	p.advance(2 * time.Minute)
	p.hot("node-a", 4)
	p.step()
	if got := pages(p.tg, engine.EvRaised); len(got) != 3 {
		t.Errorf("tg got %q after shortening the window", p.tg.kinds())
	}
}

func TestBurstSendFailureCoversNothing(t *testing.T) {
	p := newBurst(t, burstCfg(1, false))
	p.tg.err = errors.New("down")
	p.hot("node-a", 1, 2, 3)
	p.step()
	if c := p.counts("tg"); c.Covered != 0 || c.Capped != 0 || c.Pending != 3 {
		t.Errorf("tg counts %+v, want three pending and nothing covered", c)
	}
}

func TestBurstSummaryNoticeFits(t *testing.T) {
	p := newBurst(t, burstCfg(1, false))
	t0 := p.now
	p.hot("node-a", 0)
	p.step()
	p.advance(time.Minute)
	long := strings.Repeat("x", 90)
	const n = 70
	for i := 1; i <= n; i++ {
		p.feed("node-a", fmt.Sprintf("temp/%d-%s", i, long), "95")
	}
	p.step()
	if c := p.counts("tg"); c.Capped != n {
		t.Fatalf("tg counts %+v, want %d capped", c, n)
	}
	p.now = t0.Add(burstWindow)
	p.step()
	sums := pages(p.tg, channels.KindBurstSummary)
	if len(sums) != 1 {
		t.Fatalf("tg got %q", p.tg.kinds())
	}
	body := sums[0].Event.Text
	if len(body) > 3500 {
		t.Errorf("body is %d bytes, over the Telegram cut", len(body))
	}
	lines := strings.Split(body, "\n")
	last := lines[len(lines)-1]
	if want := fmt.Sprintf("... and %d more", n-(len(lines)-1)); last != want {
		t.Errorf("last line %q, want %q", last, want)
	}
	if sums[0].Issue.Title != fmt.Sprintf("Temperature high: %d more on node-a", n) {
		t.Errorf("title %q", sums[0].Issue.Title)
	}
	if txt := channels.TelegramText(sums[0]); !strings.Contains(txt, last) {
		t.Errorf("telegram text lost the last line")
	}
	if c := p.counts("tg"); c.Covered != n || c.Capped != 0 {
		t.Errorf("tg counts %+v after the follow-up", c)
	}
}

func TestBurstSummaryCap50(t *testing.T) {
	p := newBurst(t, burstCfg(1, false))
	t0 := p.now
	p.hot("node-a", 0)
	p.step()
	p.advance(time.Minute)
	for i := 1; i <= 55; i++ {
		p.hot("node-a", i)
	}
	p.step()
	p.now = t0.Add(burstWindow)
	p.step()
	sums := pages(p.tg, channels.KindBurstSummary)
	if len(sums) != 1 {
		t.Fatalf("tg got %q", p.tg.kinds())
	}
	lines := strings.Split(sums[0].Event.Text, "\n")
	if len(lines) != 51 || lines[50] != "... and 5 more" {
		t.Errorf("%d lines, last %q; want 50 and the rest counted", len(lines), lines[len(lines)-1])
	}
}

func TestGateConfigFromBurst(t *testing.T) {
	c := config.Default()
	g := channels.GateConfigFrom(c.Gate)
	if g.BurstMax != 1 || g.BurstWindow != 15*time.Minute || g.Enabled {
		t.Errorf("default %+v, want the cap on with the gate off", g)
	}
	zero := 0
	c.Gate.Burst.MaxPages = &zero
	if g := channels.GateConfigFrom(c.Gate); g.BurstMax != 0 {
		t.Errorf("max_pages 0: %d", g.BurstMax)
	}
}

func TestBurstCapEscalationOfPagedIssuePages(t *testing.T) {
	p := newBurst(t, burstCfg(1, false))
	p.hot("node-a", 1)
	p.step()
	p.advance(time.Minute)
	p.hot("node-a", 2)
	p.step()
	second := p.issueOf("node-a", 2)
	if r := p.row(second.ID, "tg", engine.EvRaised); r.Status != channels.StatusCapped {
		t.Fatalf("second raise %s, want capped", r.Status)
	}
	// A worse of the paged issue is not a new issue of the burst: it pages
	// while the second issue stays capped.
	p.advance(time.Minute)
	if err := p.eng.AddNote(p.issueOf("node-a", 1).ID, engine.EvWorse, "core", "critical now"); err != nil {
		t.Fatal(err)
	}
	p.step()
	if got := p.tg.kinds(); got != "raised,worse" {
		t.Errorf("tg got %q, want the worse of the paged issue", got)
	}
	if r := p.row(second.ID, "tg", engine.EvRaised); r.Status != channels.StatusCapped {
		t.Errorf("second raise %s after the worse, want still capped", r.Status)
	}
}

func TestBurstCoverSkipsPagedIssue(t *testing.T) {
	p := newBurst(t, burstCfg(2, false))
	p.hot("node-a", 1)
	p.step()
	first := p.issueOf("node-a", 1)
	// In one pass: the raise of a second issue, which takes the last place,
	// and then a worse of the paged issue. The covering page must not list
	// the worse: it pages on its own.
	p.advance(time.Minute)
	p.hot("node-a", 2)
	if err := p.eng.AddNote(first.ID, engine.EvWorse, "core", "critical now"); err != nil {
		t.Fatal(err)
	}
	p.step()
	if r := p.row(first.ID, "tg", engine.EvWorse); r.Status != channels.StatusSent {
		t.Fatalf("worse of the paged issue %s, want sent on its own", r.Status)
	}
	for _, d := range pages(p.tg, engine.EvRaised) {
		if d.Burst != nil {
			t.Errorf("a page lists %+v", d.Burst)
		}
	}
}

func TestBurstNoteCountsIssues(t *testing.T) {
	p := newBurst(t, burstCfg(1, false))
	p.hot("node-a", 1, 2, 3)
	// The third issue has a raise and a worse pending: one issue, two rows.
	if err := p.eng.AddNote(p.issueOf("node-a", 3).ID, engine.EvWorse, "core", "worse"); err != nil {
		t.Fatal(err)
	}
	p.step()
	raised := pages(p.tg, engine.EvRaised)
	if len(raised) != 1 || raised[0].Burst == nil {
		t.Fatalf("tg got %q", p.tg.kinds())
	}
	if b := raised[0].Burst; b.More != 2 || len(b.Lines) != 3 || channels.BurstText(b) != "and 2 more from the same rule on this node: "+
		p.issueOf("node-a", 2).Title+"; "+p.issueOf("node-a", 3).Title {
		t.Errorf("note %+v, text %q; want 2 issues, 3 rows covered", b, channels.BurstText(b))
	}
	if c := p.counts("tg"); c.Covered != 3 || c.Sent != 1 {
		t.Errorf("tg counts %+v", c)
	}
}
