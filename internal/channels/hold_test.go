package channels_test

import (
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/topo"
)

// newHoldParity is newParity with node holds wired the way main wires them.
func newHoldParity(t *testing.T) *parity {
	t.Helper()
	p := newParity(t)
	p.o.SetHolds(channels.MuterFunc(p.eng.HeldAt))
	p.eng.SetHoldNotifier(p.o)
	return p
}

// hold sets a hold on a node that exists.
func (p *parity) hold(node string, d time.Duration) engine.Hold {
	p.t.Helper()
	p.st.EnsureNode(node, "host", "t")
	h, err := p.eng.SetHold(node, p.now.Add(d), "", "me", engine.HoldSourceWeb)
	if err != nil {
		p.t.Fatal(err)
	}
	return h
}

// next evaluates, then dispatches and delivers.
func (p *parity) next() {
	p.t.Helper()
	p.eng.Evaluate()
	p.step()
}

func TestNoticeKindMatchesEngine(t *testing.T) {
	if channels.KindHoldEnded != engine.NoticeHoldEnded {
		t.Fatalf("%q != %q", channels.KindHoldEnded, engine.NoticeHoldEnded)
	}
	if !channels.IsNotice(channels.KindHoldEnded) {
		t.Fatal("hold_ended is not a notice")
	}
}

func TestHoldHoldsPagingNotMQTTAndTellsTheEnd(t *testing.T) {
	p := newHoldParity(t)
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	h := p.hold("a", time.Hour)
	p.next()
	p.advance(time.Minute)
	p.feed("a", "disk", "95")
	p.feed("b", "disk", "95")
	p.next()
	if got := p.tg.kinds(); got != "raised" {
		t.Fatalf("tg got %q, want only b raised", got)
	}
	sent := p.tg.bodies()
	if len(sent) != 1 || !strings.Contains(sent[0].Issue.Title, "B") {
		t.Fatalf("tg got %+v", sent)
	}
	mq := p.mq.kinds()
	if strings.Count(mq, "raised") != 2 || !strings.Contains(mq, engine.EvHold) {
		t.Fatalf("mqtt got %q; it gets everything", mq)
	}

	p.now = h.Until
	p.next()
	p.next()
	sent = p.tg.bodies()
	if len(sent) != 2 || sent[1].Kind != channels.KindHoldEnded {
		t.Fatalf("tg got %q, want one hold_ended after the raise", p.tg.kinds())
	}
	if sent[1].Issue.Title != "A: hold ended, still open" || !strings.Contains(sent[1].Event.Text, "L1 ") {
		t.Errorf("notice %q / %q", sent[1].Issue.Title, sent[1].Event.Text)
	}
	if strings.Contains(p.tg.kinds(), engine.EvHold+",") || strings.HasSuffix(p.tg.kinds(), ","+engine.EvHold) {
		t.Errorf("tg got a hold event: %q", p.tg.kinds())
	}
}

func TestHoldEndedByHandRacesDispatch(t *testing.T) {
	p := newHoldParity(t)
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.hold("a", time.Hour)
	p.next() // the hold's own thread event is dispatched and skipped
	p.advance(time.Minute)
	p.feed("a", "disk", "95")
	p.eng.Evaluate() // raised under the hold, not dispatched yet
	if err := p.eng.EndHold("a", "me"); err != nil {
		t.Fatal(err)
	}
	p.step()
	if got := p.tg.kinds(); got != "" {
		t.Fatalf("tg got %q; an event of the held span stays held after a manual end", got)
	}
}

func TestHoldOnFoldedChildDoesNotHoldRoot(t *testing.T) {
	p := newHoldParity(t)
	m, err := topo.New(p.db, p.st, p.clock)
	if err != nil {
		t.Fatal(err)
	}
	p.eng = engine.New(p.db, p.st, p.clock, time.Hour, nil)
	p.eng.SetDeps(m, 10*time.Second)
	if err := p.eng.Load(); err != nil {
		t.Fatal(err)
	}
	rs, _ := p.eng.Rules()
	for _, x := range rs {
		if err := p.eng.DeleteRule(x.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.eng.CreateRule(engine.Rule{Name: "host unreachable", Type: engine.TypeAvailability,
		Selector: engine.Selector{Node: "*", Kinds: []string{"host"}}, RaiseFor: "30s", ClearFor: "30s",
		Severity: engine.SevCritical, Track: engine.TrackNever, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	p.o.SetHolds(channels.MuterFunc(p.eng.HeldAt))
	p.eng.SetHoldNotifier(p.o)
	for _, id := range []string{"root", "child"} {
		p.st.EnsureNode(id, "host", "t")
		p.st.SetNodeInfo(id, strings.ToUpper(id), "", "t")
	}
	if _, err := m.CreateLink(topo.LinkInput{From: "child", To: "root", Type: topo.RunsOn}); err != nil {
		t.Fatal(err)
	}
	up := func(ok bool) {
		for _, id := range []string{"root", "child"} {
			p.st.SetAvailability(id, "t", ok)
			if ok {
				p.st.Observe(state.Observation{Node: id, Key: "last_seen", Source: "t", Raw: "1", At: p.now})
			}
		}
	}
	up(true)
	p.next()
	p.hold("child", 2*time.Hour)
	for i := 0; i < 12; i++ {
		p.now = p.now.Add(15 * time.Second)
		up(false)
		p.next()
	}
	sent := p.tg.bodies()
	var root bool
	for _, d := range sent {
		if d.Kind == engine.EvRaised && d.Issue.Node == "root" {
			root = true
		}
		if d.Issue.Node == "child" {
			t.Errorf("a held child paged: %s %s", d.Kind, d.Issue.Title)
		}
	}
	if !root {
		t.Fatalf("the root's raise did not reach tg: %q", p.tg.kinds())
	}
}

func TestHoldAndMaintenanceIndependent(t *testing.T) {
	p := newHoldParity(t)
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.window("node:a", "30m")
	p.step()
	p.hold("a", 2*time.Hour)
	p.next()
	p.advance(31 * time.Minute)
	p.feed("a", "disk", "95")
	p.next()
	p.next()
	if got := p.tg.kinds(); strings.Contains(got, "raised") {
		t.Fatalf("tg got %q; the hold is still on", got)
	}
	if got := p.tg.kinds(); !strings.Contains(got, channels.KindMaintenanceSummary) {
		t.Fatalf("tg got %q; the maintenance summary must still arrive", got)
	}
}

func TestNotedNeverPages(t *testing.T) {
	p := newParity(t)
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.feed("a", "disk", "95")
	p.next()
	is := p.issues()
	if len(is) != 1 {
		t.Fatalf("issues %+v", is)
	}
	if err := p.eng.AddNote(is[0].ID, engine.EvNoted, "vault", "Vault note #251: 251 A.md"); err != nil {
		t.Fatal(err)
	}
	p.next()
	if strings.Contains(p.tg.kinds(), engine.EvNoted) {
		t.Errorf("tg got a noted event: %q", p.tg.kinds())
	}
	if !strings.Contains(p.mq.kinds(), engine.EvNoted) {
		t.Errorf("mqtt did not get the noted event: %q", p.mq.kinds())
	}
}
