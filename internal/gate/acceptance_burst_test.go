package gate_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

// The temperature burst of scenario 3 with the AI notifying every raise and
// the burst cap at its default (one page per rule and node in 15 minutes).
// The paged sensor recovers inside the window and its recovery pages; the
// four listed sensors recover silently; a sixth raise of the same rule on the
// same node inside the window waits and comes as one follow-up at the
// window's end.
func TestAcceptanceBurstRecoveryPages(t *testing.T) {
	var fx burstFixture
	readFixture(t, "temp-burst-2026-12.json", &fx)
	hotFrom, raisedAt := mustTime(t, fx.HotFrom), mustTime(t, fx.Raised)
	r := newReplay(t, hotFrom.Add(-time.Minute))
	r.fix.notifyAll = true
	window := r.cfg.Gate.Burst.Window.Duration
	if *r.cfg.Gate.Burst.MaxPages != 1 || window != 15*time.Minute {
		t.Fatalf("burst cap defaults %d %s", *r.cfg.Gate.Burst.MaxPages, window)
	}
	if _, err := r.eng.CreateRule(engine.Rule{Name: fx.Rule.Name, Type: engine.TypeThreshold,
		Selector: engine.Selector{Node: "*", Key: fx.Rule.Key, Kinds: []string{"host"}},
		Raise:    fx.Rule.Raise, RaiseFor: fx.Rule.RaiseFor, Clear: fx.Rule.Clear, ClearFor: fx.Rule.ClearFor,
		Severity: fx.Rule.Severity, Track: fx.Rule.Track, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	clearFor, raiseFor := mustDur(t, fx.Rule.ClearFor), mustDur(t, fx.Rule.RaiseFor)
	const sixth = "temperature/temp6"

	r.runTo(hotFrom)
	for _, s := range fx.Sensors {
		r.observe(fx.Node, s.Key, s.Name, "C", s.Hot, nil)
	}
	r.work()
	r.runTo(raisedAt)
	paged := raisedAt.Add(r.cfg.Gate.BatchWindow.Duration)
	r.runTo(paged)
	raised := r.tg.all()
	if len(raised) != 1 || raised[0].Kind != engine.EvRaised || raised[0].Burst == nil || raised[0].Burst.More != 4 {
		t.Fatalf("tg got %d messages at the batch window, want one page listing four", len(raised))
	}
	pagedIssue := raised[0].Issue
	var pagedKey string
	for _, s := range fx.Sensors {
		if r.issueOf(fx.Node, s.Key).ID == pagedIssue.ID {
			pagedKey = s.Key
		}
	}

	// Every sensor cools a minute after the page and recovers after the
	// clear hold, inside the window; a sixth sensor turns hot then and
	// raises inside the window too.
	cool := paged.Add(time.Minute)
	r.runTo(cool)
	for _, s := range fx.Sensors {
		r.observe(fx.Node, s.Key, s.Name, "C", s.Cool, nil)
	}
	r.observe(fx.Node, sixth, "Core 4 temperature", "C", "99", nil)
	r.work()
	recovered := cool.Add(clearFor)
	if !recovered.Before(paged.Add(window)) || !cool.Add(raiseFor).Before(paged.Add(window)) {
		t.Fatalf("the fixture's holds do not fit the window")
	}
	r.runTo(cool.Add(min(clearFor, raiseFor)))
	r.runTo(cool.Add(max(clearFor, raiseFor)))
	r.runTo(r.now.Add(r.cfg.Gate.BatchWindow.Duration + time.Minute))

	name := map[int64]string{}
	for _, s := range fx.Sensors {
		name[r.issueOf(fx.Node, s.Key).ID] = s.Name
	}
	six := r.issueOf(fx.Node, sixth)
	name[six.ID] = "Core 4 temperature"
	got := sent(r.tg, name)
	if len(got) != 2 || got[1] != "recovered "+name[pagedIssue.ID] {
		t.Fatalf("tg got %v, want the page and the recovery of %s", got, pagedKey)
	}
	for _, s := range fx.Sensors {
		is := r.issueOf(fx.Node, s.Key)
		if is.State != engine.StateResolved {
			t.Errorf("%s is %s", s.Name, is.State)
		}
		if is.ID == pagedIssue.ID {
			continue
		}
		ds, err := r.db.Deliveries(is.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range ds {
			if d.Channel == "tg" && d.Status != channels.StatusCovered {
				t.Errorf("%s: tg %s %s, want covered", s.Name, d.Kind, d.Status)
			}
		}
	}
	sixRow := func() string {
		ds, err := r.db.Deliveries(six.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range ds {
			if d.Channel == "tg" && d.Kind == engine.EvRaised {
				return d.Status
			}
		}
		return ""
	}
	if st := sixRow(); st != channels.StatusCapped {
		t.Fatalf("the sixth raise on tg is %q, want capped", st)
	}

	// One tick before the window's end nothing more; at it one follow-up.
	end := r.tg.at[0].Add(window)
	r.runTo(end.Add(-tick))
	if n := len(r.tg.all()); n != 2 {
		t.Fatalf("one tick before the window end tg got %v", sent(r.tg, name))
	}
	r.runTo(end)
	all := r.tg.all()
	if len(all) != 3 || all[2].Kind != channels.KindBurstSummary {
		t.Fatalf("at the window end tg got %d messages, want one follow-up", len(all))
	}
	sum := all[2]
	if want := fmt.Sprintf("%s: 1 more on %s", fx.Rule.Name, fx.Node); sum.Issue.Title != want {
		t.Errorf("follow-up title %q, want %q", sum.Issue.Title, want)
	}
	if !strings.Contains(sum.Event.Text, six.Ref+" ") || !strings.HasSuffix(sum.Event.Text, "(open)") {
		t.Errorf("follow-up body %q", sum.Event.Text)
	}
	if st := sixRow(); st != channels.StatusCovered {
		t.Errorf("the sixth raise on tg is %q after the follow-up, want covered", st)
	}
	r.runTo(end.Add(time.Hour))
	if n := len(r.tg.all()); n != 3 {
		t.Errorf("tg got %d messages after the follow-up, want 3", n)
	}
	if n := r.mq.count(engine.EvRaised); n != 6 {
		t.Errorf("mq got %d raises, want all six", n)
	}
}

func mustDur(t *testing.T, s string) time.Duration {
	t.Helper()
	d, err := time.ParseDuration(s)
	if err != nil {
		t.Fatal(err)
	}
	return d
}
