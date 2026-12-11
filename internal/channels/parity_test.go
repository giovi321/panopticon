package channels_test

import (
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/maint"
	"github.com/giovi321/panopticon/internal/state"
)

// parity is a rig with a paging channel (tg, type telegram) and a channel
// that never pages (mq, type mqtt), and the maintenance windows.
type parity struct {
	*rig
	tg, mq *fake
	o      *channels.Outbox
	m      *maint.Manager
}

func newParity(t *testing.T) *parity {
	r := newRig(t)
	p := &parity{rig: r, tg: &fake{}, mq: &fake{}}
	p.o = r.outbox(
		channels.Spec{ID: "tg", Type: "telegram", Enabled: true, Events: []string{"all"}, Channel: p.tg},
		channels.Spec{ID: "mq", Type: "mqtt", Enabled: true, Events: []string{"all"}, Channel: p.mq},
	)
	loc, _ := time.LoadLocation("Europe/Zurich")
	p.o.SetZone(loc)
	p.m = maint.New(r.db, r.st, r.clock, p.o, loc, time.Hour, nil)
	if err := p.m.Load(); err != nil {
		t.Fatal(err)
	}
	p.o.SetMaintenance(p.m)
	return p
}

func (p *parity) step() {
	p.t.Helper()
	if err := p.m.Tick(); err != nil {
		p.t.Fatal(err)
	}
	step(p.t, p.o, "tg", "mq")
}

func str(s string) *string { return &s }

func (p *parity) window(scope, dur string) maint.Window {
	p.t.Helper()
	w, err := p.m.Create(maint.Input{Scope: str(scope), Duration: str(dur), Reason: str("UPS work")}, "alex")
	if err != nil {
		p.t.Fatal(err)
	}
	return w
}

func (f *fake) bodies() []channels.Delivery {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]channels.Delivery(nil), f.sent...)
}

func TestMaintenanceHoldsPagingRecordsAndSummarises(t *testing.T) {
	p := newParity(t)
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	w := p.window("all", "1h")
	p.step()
	if got := p.tg.kinds(); got != channels.KindMaintenanceStarted {
		t.Fatalf("tg got %q, want the start notice", got)
	}

	p.advance(10 * time.Minute)
	p.feed("a", "disk", "95") // opens inside the window
	p.feed("b", "disk", "95")
	p.step()
	p.advance(10 * time.Minute)
	p.feed("b", "disk", "50") // recovers inside the window
	p.step()
	if ps := p.issues(); len(ps) != 2 {
		t.Fatalf("issues are still recorded: %+v", ps)
	}
	if got := p.tg.kinds(); got != channels.KindMaintenanceStarted {
		t.Fatalf("paging got %q inside the window", got)
	}
	if got := p.mq.kinds(); got != "raised,raised,recovered" {
		t.Fatalf("mqtt got %q; it is never held", got)
	}

	// One step before the end: no summary yet.
	p.now = w.Until.Add(-time.Second)
	p.step()
	if got := p.tg.kinds(); got != channels.KindMaintenanceStarted {
		t.Fatalf("tg got %q before the end", got)
	}
	p.now = w.Until
	p.step()
	p.step() // a second tick sends nothing more
	sent := p.tg.bodies()
	if len(sent) != 2 || sent[1].Kind != channels.KindMaintenanceSummary {
		t.Fatalf("tg got %q", p.tg.kinds())
	}
	sum := sent[1]
	if !strings.HasPrefix(sum.Issue.Title, "Maintenance ended: all") || strings.Contains(sum.Issue.Title, "early") {
		t.Errorf("title %q", sum.Issue.Title)
	}
	for _, want := range []string{"Reason: UPS work", "Opened: 2", "Still open: 1", "Recovered: 1", "A disk at 95 %", "L2 B disk"} {
		if !strings.Contains(sum.Event.Text, want) {
			t.Errorf("summary lacks %q:\n%s", want, sum.Event.Text)
		}
	}
	if txt := channels.TelegramText(sum); !strings.Contains(txt, "<b>Maintenance ended") {
		t.Errorf("telegram text %q", txt)
	}

	// After the window paging is back.
	p.advance(time.Minute)
	p.feed("c", "disk", "95")
	p.step()
	if got := p.tg.kinds(); !strings.HasSuffix(got, ",raised") {
		t.Fatalf("tg got %q after the window", got)
	}
}

func TestMaintenanceEndEarly(t *testing.T) {
	p := newParity(t)
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	w := p.window("all", "2h")
	p.step()
	p.advance(5 * time.Minute)
	ended, err := p.m.End(w.ID)
	if err != nil || ended.State != maint.StateEnded {
		t.Fatalf("end: %+v %v", ended, err)
	}
	if _, err := p.m.End(w.ID); err == nil {
		t.Fatal("a second end must fail")
	}
	p.step()
	sent := p.tg.bodies()
	if len(sent) != 2 || !strings.Contains(sent[1].Issue.Title, "ended early") ||
		!strings.Contains(sent[1].Event.Text, "Nothing opened or recovered") {
		t.Fatalf("got %+v", sent)
	}
	p.feed("a", "disk", "95") // after the early end: pages
	p.step()
	if !strings.HasSuffix(p.tg.kinds(), ",raised") {
		t.Fatalf("tg got %q", p.tg.kinds())
	}
}

func TestMaintenanceScheduledWindowDroppedSendsNothing(t *testing.T) {
	p := newParity(t)
	from := p.now.Add(time.Hour).Format(time.RFC3339)
	w, err := p.m.Create(maint.Input{From: &from, Duration: str("1h")}, "alex")
	if err != nil || w.State != maint.StateScheduled {
		t.Fatalf("%+v %v", w, err)
	}
	if _, err := p.m.End(w.ID); err != nil {
		t.Fatal(err)
	}
	p.advance(3 * time.Hour)
	p.step()
	if got := p.tg.kinds(); got != "" {
		t.Fatalf("tg got %q", got)
	}
}

func TestMaintenanceScopes(t *testing.T) {
	p := newParity(t)
	p.st.EnsureNode("vm1", "vm", "t")
	p.st.EnsureNode("h1", "host", "t")
	n, _ := p.st.Node("h1")
	n.Tags = []string{"site:outpost"}
	p.st.PutNode(n)
	cases := []struct {
		scope string
		muted map[string]bool
	}{
		{"all", map[string]bool{"vm1": true, "h1": true, "x": true}},
		{"node:vm*", map[string]bool{"vm1": true, "h1": false, "x": false}},
		{"kind:vm", map[string]bool{"vm1": true, "h1": false, "x": false}},
		{"tag:site:outpost", map[string]bool{"vm1": false, "h1": true, "x": false}},
	}
	for _, c := range cases {
		w := p.window(c.scope, "1h")
		for node, want := range c.muted {
			if got := p.m.Muted(node, p.now.Add(time.Minute)); got != want {
				t.Errorf("%s: muted(%s) = %v, want %v", c.scope, node, got, want)
			}
		}
		if p.m.Muted("vm1", w.Until) || p.m.Muted("vm1", w.From.Add(-time.Second)) {
			t.Errorf("%s: muted outside the window", c.scope)
		}
		if _, err := p.m.End(w.ID); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []string{"node:", "site:x", "kind: vm"} {
		if _, err := p.m.Create(maint.Input{Scope: str(bad), Duration: str("1h")}, "alex"); err == nil {
			t.Errorf("scope %q accepted", bad)
		}
	}
}

func TestMaintenanceScopeHoldsOnlyItsNodes(t *testing.T) {
	p := newParity(t)
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.window("node:a", "1h")
	p.step()
	p.feed("a", "disk", "95")
	p.feed("b", "disk", "95")
	p.step()
	sent := p.tg.bodies()
	if len(sent) != 2 || sent[1].Kind != engine.EvRaised || sent[1].Issue.Node != "b" {
		t.Fatalf("tg got %q", p.tg.kinds())
	}
}

func TestMaintenanceSwitch(t *testing.T) {
	p := newParity(t) // switch_for 1h
	ws, created, err := p.m.Switch(true, "", "sender:home-assistant")
	if err != nil || !created || len(ws) != 1 || ws[0].Scope != "all" || ws[0].Source != maint.SourceSwitch {
		t.Fatalf("on: %+v %v %v", ws, created, err)
	}
	first := ws[0]
	// Home Assistant repeats "on" every 5 minutes: the same window, moved.
	p.advance(5 * time.Minute)
	ws, created, err = p.m.Switch(true, "", "sender:home-assistant")
	if err != nil || created || len(ws) != 1 || ws[0].ID != first.ID || !ws[0].Until.Equal(p.now.Add(time.Hour)) {
		t.Fatalf("on again: %+v %v %v", ws, created, err)
	}
	// An API window is not ended by the switch.
	api := p.window("node:x", "3h")
	p.advance(time.Minute)
	ws, _, err = p.m.Switch(false, "", "sender:home-assistant")
	if err != nil || len(ws) != 1 || ws[0].ID != first.ID || ws[0].State != maint.StateEnded {
		t.Fatalf("off: %+v %v", ws, err)
	}
	if w, _ := p.m.Get(api.ID); w.State != maint.StateActive {
		t.Fatalf("api window %+v", w)
	}
	// Off with nothing open is fine.
	if ws, _, err := p.m.Switch(false, "", "x"); err != nil || len(ws) != 0 {
		t.Fatalf("second off: %+v %v", ws, err)
	}
	p.step()
	kinds := p.tg.kinds()
	if strings.Count(kinds, channels.KindMaintenanceSummary) != 1 {
		t.Fatalf("tg got %q", kinds)
	}
}

func TestMaintenanceNoticesNotDuplicatedAfterRestart(t *testing.T) {
	p := newParity(t)
	p.window("all", "1h")
	p.step()
	// A new manager on the same store (a restart) sends no second start.
	m2 := maint.New(p.db, p.st, p.clock, p.o, time.UTC, time.Hour, nil)
	if err := m2.Load(); err != nil {
		t.Fatal(err)
	}
	if err := m2.Tick(); err != nil {
		t.Fatal(err)
	}
	// A notice queued twice under the same ref (crash before the flag was
	// written) is stored once.
	if err := p.o.Notice(channels.KindMaintenanceStarted, "again", "", "maintenance:1"); err != nil {
		t.Fatal(err)
	}
	step(t, p.o, "tg")
	if got := p.tg.kinds(); got != channels.KindMaintenanceStarted {
		t.Fatalf("tg got %q", got)
	}
}

func TestDigestCollectsAndSendsOnceAtItsTime(t *testing.T) {
	p := newParity(t)
	x := p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	if _, err := p.eng.PatchRule(x.ID, func(r *engine.Rule) error { r.Digest = "daily 08:00"; return nil }); err != nil {
		t.Fatal(err)
	}
	// 10:00 UTC on 7 Dec; the digest is due at 08:00 local on 8 Dec,
	// 07:00 UTC.
	p.feed("a", "disk", "95")
	p.advance(time.Hour)
	p.feed("a", "disk", "50")
	p.step()
	if got := p.tg.kinds(); got != "" {
		t.Fatalf("tg got %q before the digest time", got)
	}
	if got := p.mq.kinds(); got != "raised,recovered" {
		t.Fatalf("mqtt got %q; it gets every event", got)
	}
	p.now = time.Date(2026, 12, 8, 6, 59, 59, 0, time.UTC)
	p.step()
	if got := p.tg.kinds(); got != "" {
		t.Fatalf("tg got %q a second early", got)
	}
	p.now = time.Date(2026, 12, 8, 7, 0, 0, 0, time.UTC)
	p.step()
	p.step()
	sent := p.tg.bodies()
	if len(sent) != 1 || sent[0].Kind != channels.KindDigest {
		t.Fatalf("tg got %q", p.tg.kinds())
	}
	if !strings.Contains(sent[0].Issue.Title, "Digest: disk, 2 events") ||
		strings.Count(sent[0].Event.Text, "\n") != 1 || !strings.Contains(sent[0].Event.Text, "Mon 11:00 L1") {
		t.Fatalf("digest %q\n%s", sent[0].Issue.Title, sent[0].Event.Text)
	}
	// Nothing happened since: the next day sends nothing.
	p.now = time.Date(2026, 12, 9, 7, 0, 0, 0, time.UTC)
	p.step()
	if len(p.tg.bodies()) != 1 {
		t.Fatalf("tg got %q on an empty day", p.tg.kinds())
	}
}

func TestPagingChannelsOnlyTelegramAndWebhook(t *testing.T) {
	p := newParity(t)
	if err := p.o.SetPaging([]string{"mq"}); err == nil {
		t.Fatal("an mqtt channel accepted as paging")
	}
	if err := p.o.SetPaging([]string{"nope"}); err == nil {
		t.Fatal("an unknown channel accepted as paging")
	}
	if got := p.o.Paging(); len(got) != 1 || got[0] != "tg" {
		t.Fatalf("default paging %v", got)
	}
}

func TestMaintenanceFromAgentRequest(t *testing.T) {
	p := newParity(t) // switch_for 1h
	p.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	p.st.SetAgentMaintenance("a", &state.AgentMaintenance{On: true, At: p.now, Reason: "kernel update"})
	p.step()
	ws := p.m.List(true)
	if len(ws) != 1 || ws[0].Scope != "node:a" || ws[0].Source != maint.SourceAgent || ws[0].Reason != "kernel update" ||
		!ws[0].Until.Equal(p.now.Add(time.Hour)) {
		t.Fatalf("windows %+v", ws)
	}
	id := ws[0].ID
	p.feed("a", "disk", "95")
	p.feed("b", "disk", "95")
	p.step()
	if got := p.tg.kinds(); got != channels.KindMaintenanceStarted+",raised" {
		t.Fatalf("tg got %q; only b pages", got)
	}
	// Open-ended: the window moves along while the request stays.
	p.now = p.now.Add(40 * time.Minute)
	p.step()
	if w, _ := p.m.Get(id); !w.Until.Equal(p.now.Add(time.Hour)) || w.State != maint.StateActive {
		t.Fatalf("not moved: %+v", w)
	}
	// The host says off: the window ends and its summary goes out.
	p.advance(time.Minute)
	p.st.SetAgentMaintenance("a", &state.AgentMaintenance{On: false, At: p.now})
	p.step()
	p.step()
	if w, _ := p.m.Get(id); w.State != maint.StateEnded || !w.EndedAt.Equal(p.now) {
		t.Fatalf("not ended: %+v", w)
	}
	if got := p.tg.kinds(); got != channels.KindMaintenanceStarted+",raised,"+channels.KindMaintenanceSummary {
		t.Fatalf("tg got %q", got)
	}
	// A request with an end: the window ends then, without a further off.
	until := p.now.Add(20 * time.Minute)
	p.st.SetAgentMaintenance("b", &state.AgentMaintenance{On: true, At: p.now, Until: until})
	p.step()
	ws = p.m.List(true)
	if len(ws) != 1 || ws[0].Scope != "node:b" || !ws[0].Until.Equal(until) {
		t.Fatalf("windows %+v", ws)
	}
	p.now = until
	p.step()
	if ws := p.m.List(true); len(ws) != 0 {
		t.Fatalf("still active %+v", ws)
	}
}
