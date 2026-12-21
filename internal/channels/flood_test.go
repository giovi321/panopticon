package channels_test

import (
	"context"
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

// floodCfg is the flood guard at limit pages per hour, the burst cap at
// burst (0: off), with the gate off.
func floodCfg(limit, burst int) channels.GateConfig {
	c := burstCfg(burst, false)
	c.FloodPerHour = limit
	return c
}

// newFlood is the parity rig (tg pages, mq does not) with the temperature
// rule and the flood guard set. The rig starts at 10:00 UTC, 11:00 in the
// outbox zone: the clock hour ends at 11:00 UTC.
func newFlood(t *testing.T, c channels.GateConfig) *parity {
	t.Helper()
	p := newParity(t)
	p.tempRule()
	p.o.SetGate(c)
	return p
}

// raise raises temp/1 on the nodes node-<from> to node-<to>, all in one pass.
func (p *parity) raise(from, to int) {
	for i := from; i <= to; i++ {
		p.hot(fmt.Sprintf("node-%02d", i), 1)
	}
}

func (p *parity) floodRow(node string) channels.Record {
	p.t.Helper()
	return p.row(p.issueOf(node, 1).ID, "tg", engine.EvRaised)
}

func (p *parity) notices(kind string) []store.Notice {
	p.t.Helper()
	ns, err := p.db.Notices()
	if err != nil {
		p.t.Fatal(err)
	}
	var out []store.Notice
	for _, n := range ns {
		if n.Kind == kind {
			out = append(out, n)
		}
	}
	return out
}

func TestFloodGuardCeiling(t *testing.T) {
	p := newFlood(t, floodCfg(10, 0))
	p.raise(1, 11)
	p.step()
	if n := len(pages(p.tg, engine.EvRaised)); n != 10 {
		t.Fatalf("tg got %q, want 10 raised pages", p.tg.kinds())
	}
	if r := p.floodRow("node-11"); r.Status != channels.StatusFlooded {
		t.Errorf("the 11th raise is %s, want flooded", r.Status)
	}
	// Sent counts the trip notice too.
	if c := p.counts("tg"); c.Sent != 11 || c.Flooded != 1 || c.Pending != 0 {
		t.Errorf("tg counts %+v", c)
	}
	if n := p.mq.kinds(); strings.Count(n, engine.EvRaised) != 11 {
		t.Errorf("mq got %q; it is never held", n)
	}
	if got := p.tg.kinds(); !strings.HasSuffix(got, ","+channels.KindFloodTripped) {
		t.Errorf("tg got %q, want the trip notice after the pages", got)
	}
}

func TestFloodGuardTripNoticeOnce(t *testing.T) {
	p := newFlood(t, floodCfg(10, 0))
	p.raise(1, 12)
	p.step()
	p.advance(10 * time.Minute)
	p.raise(13, 14)
	p.step()
	trips := pages(p.tg, channels.KindFloodTripped)
	if len(trips) != 1 {
		t.Fatalf("tg got %d trip notices, want one: %q", len(trips), p.tg.kinds())
	}
	if trips[0].Issue.Title != "Flood guard: more than 10 pages this hour" {
		t.Errorf("title %q", trips[0].Issue.Title)
	}
	// 10:00 UTC is 11:00 in the zone: the hour ends at 12:00 there.
	if trips[0].Event.Text != "The rest come as one summary at 12:00." {
		t.Errorf("body %q", trips[0].Event.Text)
	}
	if c := p.counts("tg"); c.Flooded != 4 {
		t.Errorf("tg counts %+v", c)
	}
}

func TestFloodSummaryAtHourEnd(t *testing.T) {
	p := newFlood(t, floodCfg(10, 0))
	t0 := p.now
	p.raise(1, 12)
	p.step()
	before := len(p.tg.bodies())
	p.now = t0.Add(time.Hour - time.Second)
	p.step()
	if n := len(p.tg.bodies()); n != before {
		t.Fatalf("one tick before the hour end tg got %q", p.tg.kinds())
	}
	p.now = t0.Add(time.Hour)
	p.step()
	sums := pages(p.tg, channels.KindFloodSummary)
	if len(sums) != 1 || len(p.tg.bodies()) != before+1 {
		t.Fatalf("at the hour end tg got %q, want one summary", p.tg.kinds())
	}
	s := sums[0]
	if s.Issue.Title != "2 alerts held by the flood guard" {
		t.Errorf("title %q", s.Issue.Title)
	}
	a, b := p.issueOf("node-11", 1), p.issueOf("node-12", 1)
	want := "WARNING node-11 " + a.Ref + " " + a.Title + " (open)\nWARNING node-12 " + b.Ref + " " + b.Title + " (open)"
	if s.Event.Text != want {
		t.Errorf("body %q, want %q", s.Event.Text, want)
	}
	for _, n := range []string{"node-11", "node-12"} {
		if r := p.floodRow(n); r.Status != channels.StatusCovered {
			t.Errorf("%s after the summary: %s, want covered", n, r.Status)
		}
	}
	if c := p.counts("tg"); c.Flooded != 0 || c.Covered != 2 {
		t.Errorf("tg counts %+v", c)
	}
	p.step()
	if n := len(pages(p.tg, channels.KindFloodSummary)); n != 1 {
		t.Errorf("%d summaries after a second pass", n)
	}
}

func TestFloodSummaryCriticalFirst(t *testing.T) {
	p := newFlood(t, floodCfg(10, 0))
	p.rule("disk", engine.SevCritical, engine.TrackNever, nil)
	t0 := p.now
	p.raise(1, 10)
	p.step()
	p.advance(time.Minute)
	p.hot("node-w1", 1)
	p.feed("node-c1", "disk", "95")
	p.hot("node-w2", 1)
	p.feed("node-c2", "disk", "95")
	p.step()
	p.now = t0.Add(time.Hour)
	p.step()
	sums := pages(p.tg, channels.KindFloodSummary)
	if len(sums) != 1 {
		t.Fatalf("tg got %q", p.tg.kinds())
	}
	var order []string
	for _, l := range strings.Split(sums[0].Event.Text, "\n") {
		f := strings.Fields(l)
		order = append(order, f[0]+" "+f[1])
	}
	if got := strings.Join(order, ", "); got != "CRITICAL node-c1, CRITICAL node-c2, WARNING node-w1, WARNING node-w2" {
		t.Errorf("order %s", got)
	}
}

func TestFloodSummaryCap50(t *testing.T) {
	p := newFlood(t, floodCfg(10, 0))
	t0 := p.now
	p.raise(1, 65)
	p.step()
	p.now = t0.Add(time.Hour)
	p.step()
	sums := pages(p.tg, channels.KindFloodSummary)
	if len(sums) != 1 {
		t.Fatalf("tg got %q", p.tg.kinds())
	}
	if sums[0].Issue.Title != "55 alerts held by the flood guard" {
		t.Errorf("title %q", sums[0].Issue.Title)
	}
	lines := strings.Split(sums[0].Event.Text, "\n")
	if len(lines) != 51 || lines[50] != "... and 5 more" {
		t.Errorf("%d lines, last %q; want 50 and the rest counted", len(lines), lines[len(lines)-1])
	}
	if c := p.counts("tg"); c.Covered != 55 || c.Flooded != 0 {
		t.Errorf("tg counts %+v", c)
	}
}

func TestFloodSummaryFitsTelegram(t *testing.T) {
	p := newFlood(t, floodCfg(10, 0))
	t0 := p.now
	p.raise(1, 10)
	p.step()
	long := strings.Repeat("x", 90)
	const n = 45
	for i := 1; i <= n; i++ {
		p.feed(fmt.Sprintf("node-%02d", i), "temp/"+long, "95")
	}
	p.step()
	p.now = t0.Add(time.Hour)
	p.step()
	sums := pages(p.tg, channels.KindFloodSummary)
	if len(sums) != 1 {
		t.Fatalf("tg got %q", p.tg.kinds())
	}
	body := sums[0].Event.Text
	if len(body) > 3500 {
		t.Errorf("body is %d bytes, over the Telegram cut", len(body))
	}
	lines := strings.Split(body, "\n")
	last := lines[len(lines)-1]
	if want := fmt.Sprintf("... and %d more", n-(len(lines)-1)); last != want || len(lines) > 50 {
		t.Errorf("last line %q of %d, want %q", last, len(lines), want)
	}
	if txt := channels.TelegramText(sums[0]); !strings.Contains(txt, last) {
		t.Errorf("telegram text lost the last line")
	}
}

func TestFloodGuardOffAtZero(t *testing.T) {
	p := newFlood(t, floodCfg(0, 0))
	p.raise(1, 15)
	p.step()
	if n := len(pages(p.tg, engine.EvRaised)); n != 15 {
		t.Fatalf("guard off: tg got %q", p.tg.kinds())
	}
	// Rows flooded while the guard was on are summarised at the next pass
	// once it is off.
	p.o.SetGate(floodCfg(15, 0))
	p.advance(time.Minute)
	p.raise(16, 17)
	p.step()
	if c := p.counts("tg"); c.Flooded != 2 {
		t.Fatalf("tg counts %+v, want two flooded", c)
	}
	p.o.SetGate(floodCfg(0, 0))
	p.step()
	if sums := pages(p.tg, channels.KindFloodSummary); len(sums) != 1 || sums[0].Issue.Title != "2 alerts held by the flood guard" {
		t.Errorf("tg got %q, want the summary at the next pass", p.tg.kinds())
	}
}

func TestFloodGuardWithGateOff(t *testing.T) {
	t.Run("gate off", func(t *testing.T) {
		c := floodCfg(10, 0)
		if c.Enabled {
			t.Fatal("the gate is on")
		}
		p := newFlood(t, c)
		p.raise(1, 11)
		p.step()
		if r := p.floodRow("node-11"); r.Status != channels.StatusFlooded {
			t.Errorf("the 11th raise is %s, want flooded", r.Status)
		}
	})
	t.Run("fail-open at the deadline", func(t *testing.T) {
		c := gateOn()
		c.FloodPerHour = 10
		p := newFlood(t, c)
		p.raise(1, 11)
		p.step()
		p.now = p.now.Add(gateTimeout)
		p.step()
		if n := len(pages(p.tg, engine.EvRaised)); n != 10 {
			t.Fatalf("tg got %q, want 10 fail-open pages", p.tg.kinds())
		}
		if r := p.floodRow("node-11"); r.Status != channels.StatusFlooded {
			t.Errorf("the 11th raise is %s, want flooded", r.Status)
		}
	})
}

func TestFloodGuardCountsBurstSummary(t *testing.T) {
	p := newFlood(t, floodCfg(3, 1))
	t0 := p.now
	p.hot("node-a", 1)
	p.step()
	p.advance(time.Minute)
	p.hot("node-a", 2)
	p.step()
	p.now = t0.Add(burstWindow)
	p.step()
	if n := len(pages(p.tg, channels.KindBurstSummary)); n != 1 {
		t.Fatalf("tg got %q, want the burst follow-up", p.tg.kinds())
	}
	// One page and one follow-up: the third page of the hour goes, the
	// fourth is flooded.
	p.advance(time.Minute)
	p.hot("node-b", 1)
	p.step()
	p.advance(time.Minute)
	p.hot("node-c", 1)
	p.step()
	if r := p.row(p.issueOf("node-b", 1).ID, "tg", engine.EvRaised); r.Status != channels.StatusSent {
		t.Errorf("node-b %s, want sent", r.Status)
	}
	if r := p.row(p.issueOf("node-c", 1).ID, "tg", engine.EvRaised); r.Status != channels.StatusFlooded {
		t.Errorf("node-c %s, want flooded: the follow-up counts", r.Status)
	}
}

func TestFloodGuardTakesBurstFollowUp(t *testing.T) {
	p := newFlood(t, floodCfg(2, 1))
	t0 := p.now
	p.hot("node-a", 1)
	p.step()
	p.advance(time.Minute)
	p.hot("node-a", 2)
	p.hot("node-b", 1)
	p.step()
	second := p.issueOf("node-a", 2)
	if r := p.row(second.ID, "tg", engine.EvRaised); r.Status != channels.StatusCapped {
		t.Fatalf("second raise on node-a %s, want capped", r.Status)
	}
	// At the window's end the channel is at its ceiling: the capped row goes
	// into the hour's flood summary, not into a burst follow-up.
	p.now = t0.Add(burstWindow)
	p.step()
	if n := len(pages(p.tg, channels.KindBurstSummary)); n != 0 {
		t.Errorf("tg got %q, want no burst follow-up over the ceiling", p.tg.kinds())
	}
	if r := p.row(second.ID, "tg", engine.EvRaised); r.Status != channels.StatusFlooded {
		t.Fatalf("second raise %s, want flooded", r.Status)
	}
	if n := len(pages(p.tg, channels.KindFloodTripped)); n != 1 {
		t.Errorf("tg got %q, want the trip notice", p.tg.kinds())
	}
	p.now = t0.Add(time.Hour)
	p.step()
	sums := pages(p.tg, channels.KindFloodSummary)
	if len(sums) != 1 || !strings.Contains(sums[0].Event.Text, second.Ref) {
		t.Errorf("tg got %q, want the flood summary listing %s", p.tg.kinds(), second.Ref)
	}
}

// A recovery of an issue whose raise paged on its own goes out at once in a
// flood hour and costs nothing of the hour's ceiling (decision 379).
func TestFloodRecoveryOfPagedIssueSkipsTheGuard(t *testing.T) {
	p := newFlood(t, floodCfg(2, 0))
	t0 := p.now
	p.hot("node-a", 1)
	p.hot("node-b", 1)
	p.hot("node-c", 1)
	p.step()
	if r := p.floodRow("node-c"); r.Status != channels.StatusFlooded {
		t.Fatalf("node-c raise %s, want flooded: the hour is tripped", r.Status)
	}
	before, err := p.db.FloodCount("tg", t0, t0.Add(time.Hour))
	if err != nil || before != 2 {
		t.Fatalf("count %d %v, want 2", before, err)
	}
	p.advance(time.Minute)
	p.feed("node-a", "temp/1", "50")
	p.step()
	a := p.issueOf("node-a", 1)
	if r := p.row(a.ID, "tg", engine.EvRecovered); r.Status != channels.StatusSent {
		t.Fatalf("recovery of a paged raise %s, want sent at once", r.Status)
	}
	if n, err := p.db.FloodCount("tg", t0, t0.Add(time.Hour)); err != nil || n != before {
		t.Errorf("count %d %v, want %d: the recovery does not count", n, err, before)
	}
	// The ceiling is unchanged: a further raise is still flooded, and the
	// trip notice is not sent twice.
	p.hot("node-d", 1)
	p.step()
	if r := p.floodRow("node-d"); r.Status != channels.StatusFlooded {
		t.Errorf("node-d raise %s, want flooded", r.Status)
	}
	if n := len(pages(p.tg, channels.KindFloodTripped)); n != 1 {
		t.Errorf("tg got %q, want one trip notice", p.tg.kinds())
	}
	p.now = t0.Add(time.Hour)
	p.step()
	sums := pages(p.tg, channels.KindFloodSummary)
	if len(sums) != 1 || strings.Contains(sums[0].Event.Text, a.Ref+" ") {
		t.Errorf("tg got %q, summary %+v: node-a is not in it", p.tg.kinds(), sums)
	}
}

// A recovery of an issue whose raise the guard held stays in the hour's
// summary, so a wave of recoveries cannot flood the channel.
func TestFloodRecoveryOfFloodedIssueGoesToSummary(t *testing.T) {
	p := newFlood(t, floodCfg(2, 0))
	t0 := p.now
	p.hot("node-a", 1)
	p.hot("node-b", 1)
	p.hot("node-c", 1)
	p.step()
	p.advance(time.Minute)
	p.feed("node-c", "temp/1", "50")
	p.step()
	c := p.issueOf("node-c", 1)
	if r := p.row(c.ID, "tg", engine.EvRecovered); r.Status != channels.StatusFlooded {
		t.Fatalf("recovery of a flooded raise %s, want flooded", r.Status)
	}
	if n := len(pages(p.tg, engine.EvRecovered)); n != 0 {
		t.Errorf("tg got %q, want no recovery page", p.tg.kinds())
	}
	p.now = t0.Add(time.Hour)
	p.step()
	sums := pages(p.tg, channels.KindFloodSummary)
	if len(sums) != 1 || sums[0].Event.Text != "WARNING node-c "+c.Ref+" "+c.Title+" (resolved)" {
		t.Errorf("tg got %q, summary %+v", p.tg.kinds(), sums)
	}
}

// 30 issues raise in one hour, 10 page and 20 are flooded; all 30 recover in
// the same hour: the 10 paged ones send their recovery, the other 20 are in
// the hour's summary.
func TestFloodWaveOfRecoveries(t *testing.T) {
	p := newFlood(t, floodCfg(10, 0))
	t0 := p.now
	p.raise(1, 30)
	p.step()
	if n := len(pages(p.tg, engine.EvRaised)); n != 10 {
		t.Fatalf("tg got %d raised pages, want 10", n)
	}
	p.advance(10 * time.Minute)
	for i := 1; i <= 30; i++ {
		p.feed(fmt.Sprintf("node-%02d", i), "temp/1", "50")
	}
	p.step()
	rec := pages(p.tg, engine.EvRecovered)
	if len(rec) != 10 {
		t.Fatalf("tg got %d recovery pages, want 10: %q", len(rec), p.tg.kinds())
	}
	for _, d := range rec {
		var i int
		if _, err := fmt.Sscanf(d.Issue.Node, "node-%02d", &i); err != nil || i > 10 {
			t.Errorf("recovery page of %s, want only node-01 to node-10", d.Issue.Node)
		}
	}
	if n, err := p.db.FloodCount("tg", t0, t0.Add(time.Hour)); err != nil || n != 10 {
		t.Errorf("count %d %v, want 10", n, err)
	}
	p.now = t0.Add(time.Hour)
	p.step()
	sums := pages(p.tg, channels.KindFloodSummary)
	if len(sums) != 1 {
		t.Fatalf("tg got %q, want one summary", p.tg.kinds())
	}
	if sums[0].Issue.Title != "20 alerts held by the flood guard" {
		t.Errorf("title %q", sums[0].Issue.Title)
	}
	lines := strings.Split(sums[0].Event.Text, "\n")
	if len(lines) != 20 {
		t.Fatalf("summary has %d lines, want 20", len(lines))
	}
	for k, l := range lines {
		if want := fmt.Sprintf("WARNING node-%02d ", 11+k); !strings.HasPrefix(l, want) || !strings.HasSuffix(l, "(resolved)") {
			t.Errorf("line %d %q, want %q...(resolved)", k, l, want)
		}
	}
	if n := len(pages(p.tg, engine.EvRecovered)); n != 10 {
		t.Errorf("tg got %d recovery pages after the summary, want 10", n)
	}
}

func TestFloodGuardSkipsDecisionsAndOtherNotices(t *testing.T) {
	p := newFlood(t, floodCfg(1, 0))
	t0 := p.now
	p.hot("node-a", 1)
	p.step()
	a := p.issueOf("node-a", 1)
	if err := p.eng.AddNote(a.ID, engine.EvComment, "alex", "looking"); err != nil {
		t.Fatal(err)
	}
	if err := p.eng.AddNote(a.ID, engine.EvDecision, "alex", "replace the fan"); err != nil {
		t.Fatal(err)
	}
	if err := p.o.Notice(channels.KindHoldEnded, "Hold ended", "node-a", "hold:1"); err != nil {
		t.Fatal(err)
	}
	p.hot("node-b", 1)
	p.step()
	got := p.tg.kinds()
	for _, k := range []string{engine.EvComment, engine.EvDecision, channels.KindHoldEnded, channels.KindFloodTripped} {
		if !strings.Contains(got, k) {
			t.Errorf("tg got %q, lacks %s", got, k)
		}
	}
	if r := p.row(p.issueOf("node-b", 1).ID, "tg", engine.EvRaised); r.Status != channels.StatusFlooded {
		t.Errorf("node-b %s, want flooded", r.Status)
	}
	p.now = t0.Add(time.Hour)
	p.step()
	// Neither the comment, the decision, the notices, the trip notice nor
	// the summary counted: one page in the hour.
	if n, err := p.db.FloodCount("tg", t0, t0.Add(time.Hour)); err != nil || n != 1 {
		t.Errorf("count %d %v, want 1", n, err)
	}
	if n, err := p.db.FloodCount("tg", t0.Add(time.Hour), t0.Add(2*time.Hour)); err != nil || n != 0 {
		t.Errorf("count of the next hour %d %v, want 0: the summary is not counted", n, err)
	}
}

func TestFloodGuardPerChannel(t *testing.T) {
	r := newRig(t)
	tg, wh := &fake{}, &fake{}
	o := r.outbox(
		channels.Spec{ID: "tg", Type: "telegram", Enabled: true, Events: []string{"all"}, Channel: tg},
		channels.Spec{ID: "wh", Type: "webhook", Enabled: true, Events: []string{"all"}, Channel: wh},
	)
	p := &parity{rig: r, tg: tg, o: o}
	p.tempRule()
	o.SetGate(floodCfg(2, 0))
	wh.err = errors.New("down")
	p.raise(1, 3)
	step(t, o, "tg", "wh")
	// Sent counts the trip notice too.
	if c := p.counts("tg"); c.Sent != 3 || c.Flooded != 1 {
		t.Fatalf("tg counts %+v", c)
	}
	if c := p.counts("wh"); c.Pending != 3 || c.Flooded != 0 {
		t.Fatalf("wh counts %+v, want three pending: tg's pages do not count on wh", c)
	}
	wh.err = nil
	r.advance(time.Minute)
	step(t, o, "tg", "wh")
	if c := p.counts("wh"); c.Sent != 3 || c.Flooded != 1 {
		t.Errorf("wh counts %+v", c)
	}
	if n := len(pages(wh, channels.KindFloodTripped)); n != 1 {
		t.Errorf("wh got %q, want its own trip notice", wh.kinds())
	}
}

func TestFloodGuardSurvivesRestart(t *testing.T) {
	p := newFlood(t, floodCfg(2, 0))
	p.raise(1, 2)
	p.step()
	p.o = p.outbox(
		channels.Spec{ID: "tg", Type: "telegram", Enabled: true, Events: []string{"all"}, Channel: p.tg},
		channels.Spec{ID: "mq", Type: "mqtt", Enabled: true, Events: []string{"all"}, Channel: p.mq},
	)
	p.o.SetGate(floodCfg(2, 0))
	p.advance(time.Minute)
	p.raise(3, 3)
	step(t, p.o, "tg", "mq")
	if r := p.floodRow("node-03"); r.Status != channels.StatusFlooded {
		t.Errorf("third raise after a restart %s, want flooded", r.Status)
	}
}

// floodFails is the store with the flood count failing.
type floodFails struct{ *store.Store }

func (floodFails) FloodCount(string, time.Time, time.Time) (int, error) {
	return 0, errors.New("disk I/O error")
}

func TestFloodGuardReadErrorSends(t *testing.T) {
	r := newRig(t)
	tg := &fake{}
	o, err := channels.New(floodFails{r.db}, []channels.Spec{{ID: "tg", Type: "telegram", Enabled: true, Events: []string{"all"}, Channel: tg}},
		"https://panopticon.example", channels.DefaultBackoff(), r.clock, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := &parity{rig: r, tg: tg, o: o}
	p.tempRule()
	o.SetGate(floodCfg(2, 0))
	p.raise(1, 4)
	step(t, o, "tg")
	if got := tg.kinds(); got != "raised,raised,raised,raised" {
		t.Errorf("tg got %q, want every page when the count fails", got)
	}
}

func TestFloodedBurstPageCoversNothing(t *testing.T) {
	p := newFlood(t, floodCfg(1, 1))
	p.hot("node-b", 1)
	p.step()
	p.advance(time.Minute)
	p.hot("node-a", 1, 2, 3)
	p.step()
	for _, d := range p.tg.bodies() {
		if d.Burst != nil {
			t.Errorf("a page lists %+v", d.Burst)
		}
	}
	for i := 1; i <= 3; i++ {
		if r := p.row(p.issueOf("node-a", i).ID, "tg", engine.EvRaised); r.Status != channels.StatusFlooded {
			t.Errorf("node-a temp/%d %s, want flooded", i, r.Status)
		}
	}
	if c := p.counts("tg"); c.Covered != 0 || c.Flooded != 3 {
		t.Errorf("tg counts %+v", c)
	}
}

func TestFloodGuardHotReload(t *testing.T) {
	p := newFlood(t, floodCfg(2, 0))
	p.raise(1, 3)
	p.step()
	if r := p.floodRow("node-03"); r.Status != channels.StatusFlooded {
		t.Fatalf("third raise %s", r.Status)
	}
	p.o.SetGate(floodCfg(4, 0))
	p.advance(time.Minute)
	p.raise(4, 5)
	p.step()
	if r := p.floodRow("node-04"); r.Status != channels.StatusSent {
		t.Errorf("after raising the ceiling node-04 %s, want sent", r.Status)
	}
	if r := p.floodRow("node-05"); r.Status != channels.StatusSent {
		t.Errorf("after raising the ceiling node-05 %s, want sent", r.Status)
	}
	p.o.SetGate(floodCfg(1, 0))
	p.advance(time.Minute)
	p.raise(6, 6)
	p.step()
	if r := p.floodRow("node-06"); r.Status != channels.StatusFlooded {
		t.Errorf("after lowering the ceiling node-06 %s, want flooded", r.Status)
	}
}

func TestFloodGuardExemptsOwnerReleases(t *testing.T) {
	// "Page me" (api.ReleaseHolds) and a missed verdict (api gate feedback)
	// both release with a decision of source released and these reasons:
	// such a page is never held, and it counts toward the ceiling (decision
	// 380).
	for name, reason := range map[string]string{"page me": "(released by alex)", "missed verdict": "(released by you)"} {
		t.Run(name, func(t *testing.T) {
			c := gateOn()
			c.FloodPerHour = 1
			p := newFlood(t, c)
			t0 := p.now
			p.hot("node-a", 1)
			p.step()
			a := p.issueOf("node-a", 1)
			p.decide(a.ID, engine.EvRaised, channels.GateNotify)
			p.step()
			p.advance(time.Minute)
			p.hot("node-b", 1)
			p.step()
			b := p.issueOf("node-b", 1)
			p.decide(b.ID, engine.EvRaised, channels.GateHold)
			p.step()
			hold := p.row(b.ID, "tg", engine.EvRaised).GateDecisionID
			if n, err := p.db.ReleaseHeldOf([]int64{hold}, channels.NewGateDecision{Decision: channels.GateNotify,
				Source: channels.GateSourceReleased, Reason: reason}, p.now); err != nil || n != 1 {
				t.Fatalf("release %d %v", n, err)
			}
			p.step()
			if r := p.row(b.ID, "tg", engine.EvRaised); r.Status != channels.StatusSent {
				t.Fatalf("owner release %s, want sent over the ceiling", r.Status)
			}
			if n, err := p.db.FloodCount("tg", t0, t0.Add(time.Hour)); err != nil || n != 2 {
				t.Errorf("count %d %v, want 2: the owner's release counts", n, err)
			}
			if n := len(pages(p.tg, channels.KindFloodTripped)); n != 0 {
				t.Errorf("tg got %q, want no trip: nothing was held", p.tg.kinds())
			}
		})
	}
}

// Two "Page me" presses, then 9 automatic pages in one hour at the default
// ceiling: both presses go at once, 8 automatic pages go, the 9th is held
// for the summary and the trip notice is sent.
func TestFloodOwnerReleasesCountTowardCeiling(t *testing.T) {
	c := gateOn()
	c.FloodPerHour = 10
	p := newFlood(t, c)
	t0 := p.now
	for _, n := range []string{"node-p1", "node-p2"} {
		p.hot(n, 1)
	}
	p.step()
	var holds []int64
	for _, n := range []string{"node-p1", "node-p2"} {
		is := p.issueOf(n, 1)
		p.decide(is.ID, engine.EvRaised, channels.GateHold)
		holds = append(holds, p.row(is.ID, "tg", engine.EvRaised).GateDecisionID)
	}
	p.step()
	if n, err := p.db.ReleaseHeldOf(holds, channels.NewGateDecision{Decision: channels.GateNotify,
		Source: channels.GateSourceReleased, Reason: "(released by alex)"}, p.now); err != nil || n != 2 {
		t.Fatalf("release %d %v", n, err)
	}
	p.step()
	for _, n := range []string{"node-p1", "node-p2"} {
		if r := p.row(p.issueOf(n, 1).ID, "tg", engine.EvRaised); r.Status != channels.StatusSent {
			t.Fatalf("%s press %s, want sent at once", n, r.Status)
		}
	}
	p.advance(time.Minute)
	p.raise(1, 9)
	p.step()
	for i := 1; i <= 9; i++ {
		p.decide(p.issueOf(fmt.Sprintf("node-%02d", i), 1).ID, engine.EvRaised, channels.GateNotify)
	}
	p.step()
	if n := len(pages(p.tg, engine.EvRaised)); n != 10 {
		t.Fatalf("tg got %d raised pages, want 2 presses and 8 automatic: %q", n, p.tg.kinds())
	}
	if r := p.floodRow("node-09"); r.Status != channels.StatusFlooded {
		t.Errorf("the 9th automatic page %s, want flooded", r.Status)
	}
	if n := len(pages(p.tg, channels.KindFloodTripped)); n != 1 {
		t.Errorf("tg got %q, want the trip notice", p.tg.kinds())
	}
	if n, err := p.db.FloodCount("tg", t0, t0.Add(time.Hour)); err != nil || n != 10 {
		t.Errorf("count %d %v, want 10", n, err)
	}
}

func TestGateConfigFromFlood(t *testing.T) {
	c := config.Default()
	if g := channels.GateConfigFrom(c.Gate); g.FloodPerHour != 10 || g.Enabled {
		t.Errorf("default %+v, want the guard at 10 with the gate off", g)
	}
	zero := 0
	c.Gate.Flood.MaxPerHour = &zero
	if g := channels.GateConfigFrom(c.Gate); g.FloodPerHour != 0 {
		t.Errorf("max_per_hour 0: %d", g.FloodPerHour)
	}
}

func TestFloodSummaryThenRecoveryPages(t *testing.T) {
	p := newFlood(t, floodCfg(1, 1))
	t0 := p.now
	p.hot("node-a", 1)
	p.hot("node-b", 1)
	p.step()
	b := p.issueOf("node-b", 1)
	if r := p.row(b.ID, "tg", engine.EvRaised); r.Status != channels.StatusFlooded {
		t.Fatalf("node-b raise %s, want flooded", r.Status)
	}
	p.now = t0.Add(time.Hour)
	p.step()
	if n := len(pages(p.tg, channels.KindFloodSummary)); n != 1 {
		t.Fatalf("tg got %q, want the summary", p.tg.kinds())
	}
	// In the next hour the issue listed in the summary recovers: it pages,
	// it is no silent recovery of an issue only listed by the burst cap.
	p.advance(time.Minute)
	p.feed("node-b", "temp/1", "50")
	p.step()
	if r := p.row(b.ID, "tg", engine.EvRecovered); r.Status != channels.StatusSent {
		t.Errorf("recovery after the flood summary %s, want sent", r.Status)
	}
	// node-b's recovery used the second hour's one page. node-a paged on its
	// own, so inside this flood hour its recovery still goes out at once.
	p.advance(time.Minute)
	p.feed("node-a", "temp/1", "50")
	p.step()
	if r := p.row(p.issueOf("node-a", 1).ID, "tg", engine.EvRecovered); r.Status != channels.StatusSent {
		t.Errorf("recovery of a paged issue inside a flood hour %s, want sent", r.Status)
	}
}

// floodWriteFails is the store with the move to flooded failing.
type floodWriteFails struct{ *store.Store }

func (floodWriteFails) FloodRow(int64, time.Time, time.Time) (bool, error) {
	return false, errors.New("disk I/O error")
}

func newFloodWriteFails(t *testing.T, c channels.GateConfig) *parity {
	t.Helper()
	r := newRig(t)
	tg := &fake{}
	o, err := channels.New(floodWriteFails{r.db}, []channels.Spec{{ID: "tg", Type: "telegram", Enabled: true, Events: []string{"all"}, Channel: tg}},
		"https://panopticon.example", channels.DefaultBackoff(), r.clock, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := &parity{rig: r, tg: tg, o: o}
	p.tempRule()
	o.SetGate(c)
	return p
}

func TestFloodGuardWriteErrorSends(t *testing.T) {
	p := newFloodWriteFails(t, floodCfg(2, 0))
	p.raise(1, 4)
	step(t, p.o, "tg")
	if got := p.tg.kinds(); got != "raised,raised,raised,raised" {
		t.Errorf("tg got %q, want every page when the move to flooded fails", got)
	}
}

func TestFloodBurstMoveFailureSendsFollowUp(t *testing.T) {
	p := newFloodWriteFails(t, floodCfg(2, 1))
	t0 := p.now
	p.hot("node-a", 1)
	step(t, p.o, "tg")
	p.advance(time.Minute)
	p.hot("node-a", 2)
	p.hot("node-b", 1)
	step(t, p.o, "tg")
	if r := p.row(p.issueOf("node-a", 2).ID, "tg", engine.EvRaised); r.Status != channels.StatusCapped {
		t.Fatalf("second raise %s, want capped", r.Status)
	}
	// Over the ceiling at the window's end, the move to flooded fails: the
	// dispatch pass goes on and the burst follow-up is queued instead.
	p.now = t0.Add(burstWindow)
	step(t, p.o, "tg")
	if n := len(pages(p.tg, channels.KindBurstSummary)); n != 1 {
		t.Errorf("tg got %q, want the burst follow-up", p.tg.kinds())
	}
}

// gateChan is a channel whose Send, once armed, tells it was entered and
// waits until release is closed.
type gateChan struct {
	armed   bool
	entered chan struct{}
	release chan struct{}
	f       fake
}

func (g *gateChan) Send(ctx context.Context, d channels.Delivery) error {
	if g.armed {
		g.entered <- struct{}{}
		<-g.release
	}
	return g.f.Send(ctx, d)
}

func TestFloodBurstFollowUpWaitsForTheWorker(t *testing.T) {
	r := newRig(t)
	g := &gateChan{entered: make(chan struct{}, 1), release: make(chan struct{})}
	o := r.outbox(channels.Spec{ID: "tg", Type: "telegram", Enabled: true, Events: []string{"all"}, Channel: g})
	p := &parity{rig: r, o: o}
	p.tempRule()
	o.SetGate(floodCfg(3, 1))
	t0 := r.now
	p.hot("node-a", 1)
	step(t, o, "tg")
	r.advance(time.Minute)
	p.hot("node-a", 2)
	step(t, o, "tg")
	// A raise on another node is queued just before the window's end.
	r.now = t0.Add(burstWindow - time.Second)
	p.hot("node-b", 1)
	if err := o.Dispatch(); err != nil {
		t.Fatal(err)
	}

	// The worker is inside that send at the window's end: the dispatch pass
	// leaves the follow-up for the next pass rather than count beside it.
	r.now = t0.Add(burstWindow)
	g.armed = true
	done := make(chan error)
	go func() {
		_, err := o.DeliverDue(context.Background(), "tg")
		done <- err
	}()
	<-g.entered
	if err := o.Dispatch(); err != nil {
		t.Fatal(err)
	}
	if n := len(p.notices(channels.KindBurstSummary)); n != 0 {
		t.Errorf("%d follow-ups queued while the worker sent", n)
	}
	close(g.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	g.armed = false
	if err := o.Dispatch(); err != nil {
		t.Fatal(err)
	}
	if n := len(p.notices(channels.KindBurstSummary)); n != 1 {
		t.Errorf("%d follow-ups after the send, want one", n)
	}
}
