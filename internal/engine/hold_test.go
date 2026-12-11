package engine_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
)

func raiseDisk(e *env) engine.Issue {
	e.t.Helper()
	e.clearRules()
	e.diskRule()
	e.run(5*time.Minute+step, step, "92")
	ps := e.issues(false)
	if len(ps) != 1 {
		e.t.Fatalf("want 1 issue, got %d", len(ps))
	}
	return ps[0]
}

func TestSetHoldSubSecondUntilRejected(t *testing.T) {
	e := newEnv(t)
	// The clock sits 100 ms into a second and until 400 ms after it: both fall
	// in the same whole second, so the stored hold would be already ended.
	e.now = e.now.Add(100 * time.Millisecond)
	if _, err := e.eng.SetHold("orion", e.now.Add(400*time.Millisecond), "", "me", "web"); !errors.Is(err, engine.ErrInvalid) {
		t.Errorf("sub-second until: %v", err)
	}
}

func TestSetHoldValidates(t *testing.T) {
	e := newEnv(t)
	now := e.now
	if _, err := e.eng.SetHold("nope", now.Add(time.Hour), "", "me", "web"); !errors.Is(err, engine.ErrNotFound) {
		t.Errorf("unknown node: %v", err)
	}
	if _, err := e.eng.SetHold("orion", now, "", "me", "web"); !errors.Is(err, engine.ErrInvalid) {
		t.Errorf("until = now: %v", err)
	}
	if _, err := e.eng.SetHold("orion", now.Add(367*24*time.Hour), "", "me", "web"); !errors.Is(err, engine.ErrInvalid) {
		t.Errorf("until too far: %v", err)
	}
	if _, err := e.eng.SetHold("orion", now.Add(time.Hour), strings.Repeat("a", 501), "me", "web"); !errors.Is(err, engine.ErrInvalid) {
		t.Errorf("long note: %v", err)
	}
	if _, err := e.eng.SetHold("orion", now.Add(time.Hour), "", "me", "x"); !errors.Is(err, engine.ErrInvalid) {
		t.Errorf("bad source: %v", err)
	}
	h, err := e.eng.SetHold("orion", now.Add(366*24*time.Hour), "", "", "web")
	if err != nil {
		t.Fatalf("366 days: %v", err)
	}
	if h.SetBy != "me" {
		t.Errorf("SetBy = %q, want me", h.SetBy)
	}
}

func TestSetHoldWritesThreadEventsAndAnnotates(t *testing.T) {
	e := newEnv(t)
	p := raiseDisk(e)
	until := e.now.Add(48 * time.Hour)
	if _, err := e.eng.SetHold("orion", until, "disk swap", "me", "web"); err != nil {
		t.Fatal(err)
	}
	got, err := e.eng.Issue(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := got.Events[len(got.Events)-1]
	if last.Kind != "hold" || last.Who != "core" || !strings.HasPrefix(last.Text, "Held with orion until ") {
		t.Errorf("last event = %+v", last)
	}
	if !got.HeldUntil.Equal(until) || got.State != "open" {
		t.Errorf("issue = %+v", got)
	}
	ps := e.issues(false)
	if len(ps) != 1 || !ps[0].HeldUntil.Equal(until) {
		t.Errorf("Issues HeldUntil = %+v", ps)
	}
}

func TestHoldReplaceKeepsSetAt(t *testing.T) {
	e := newEnv(t)
	t0 := e.now
	if _, err := e.eng.SetHold("orion", t0.Add(2*time.Hour), "a", "me", "web"); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(time.Hour)
	if _, err := e.eng.SetHold("orion", t0.Add(5*time.Hour), "b", "me", "mcp"); err != nil {
		t.Fatal(err)
	}
	h, ok := e.eng.HoldOf("orion")
	if !ok || !h.SetAt.Equal(t0) || !h.Until.Equal(t0.Add(5*time.Hour)) || h.Note != "b" || h.Source != "mcp" {
		t.Errorf("hold = %+v", h)
	}
	if n := len(e.eng.Holds()); n != 1 {
		t.Errorf("holds = %d", n)
	}
}

func TestOpenedWhileHeld(t *testing.T) {
	e := newEnv(t)
	if _, err := e.eng.SetHold("orion", e.now.Add(48*time.Hour), "", "me", "web"); err != nil {
		t.Fatal(err)
	}
	p := raiseDisk(e)
	found := false
	for _, ev := range p.Events {
		if ev.Kind == "hold" && strings.Contains(ev.Text, "Opened while orion is held until ") {
			found = true
		}
	}
	if !found {
		t.Errorf("events = %+v", p.Events)
	}
}

func TestEndHoldByHand(t *testing.T) {
	e := newEnv(t)
	p := raiseDisk(e)
	if _, err := e.eng.SetHold("orion", e.now.Add(48*time.Hour), "", "me", "web"); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(2 * time.Minute)
	stamp := e.now.Add(-time.Minute)
	if err := e.eng.EndHold("orion", "me"); err != nil {
		t.Fatal(err)
	}
	got, _ := e.eng.Issue(p.ID)
	if last := got.Events[len(got.Events)-1]; last.Text != "Hold on orion ended" {
		t.Errorf("last event = %+v", last)
	}
	if _, ok := e.eng.HoldOf("orion"); ok {
		t.Error("hold still there")
	}
	if !e.eng.HeldAt("orion", stamp) {
		t.Error("stamp before end not held")
	}
	if !e.eng.HeldAt("orion", e.now) {
		t.Error("end instant not held")
	}
	if e.eng.HeldAt("orion", e.now.Add(time.Second)) {
		t.Error("after end held")
	}
	e.now = e.now.Add(61 * time.Minute)
	e.eng.Evaluate()
	if e.eng.HeldAt("orion", stamp) {
		t.Error("ended span not pruned")
	}
	if err := e.eng.EndHold("orion", "me"); !errors.Is(err, engine.ErrNotFound) {
		t.Errorf("second end: %v", err)
	}
}

func TestHoldSurvivesRestart(t *testing.T) {
	e := newEnv(t)
	until := e.now.Add(time.Hour)
	if _, err := e.eng.SetHold("orion", until, "n", "me", "web"); err != nil {
		t.Fatal(err)
	}
	e.restart()
	h, ok := e.eng.HoldOf("orion")
	if !ok || !h.Until.Equal(until) {
		t.Errorf("hold = %+v %v", h, ok)
	}
}

func TestForgetNodeDropsHold(t *testing.T) {
	e := newEnv(t)
	if _, err := e.eng.SetHold("orion", e.now.Add(time.Hour), "", "me", "web"); err != nil {
		t.Fatal(err)
	}
	if err := e.eng.ForgetNode("orion", nil); err != nil {
		t.Fatal(err)
	}
	hs, err := e.db.Holds()
	if err != nil || len(hs) != 0 {
		t.Errorf("holds = %v %v", hs, err)
	}
	if _, ok := e.eng.HoldOf("orion"); ok {
		t.Error("hold in memory")
	}
}

func TestNodePauses(t *testing.T) {
	e := newEnv(t)
	m := state.Meta{Name: "disk", Unit: "%", Kind: state.KindNumber}
	e.st.SetItemMeta("orion", "fs_usage/data", "test", m)
	e.st.EnsureNode("other", "host", "test")
	e.st.SetItemMeta("other", "fs_usage/root", "test", m)
	e.clearRules()
	e.diskRule()
	feedAll := func() {
		e.feed("orion", "fs_usage/root", "92")
		e.feed("orion", "fs_usage/data", "92")
		e.feed("other", "fs_usage/root", "92")
	}
	feedAll()
	e.eng.Evaluate()
	for i := 0; i < 25; i++ {
		e.now = e.now.Add(step * 4)
		feedAll()
		e.eng.Evaluate()
	}
	ps := e.issues(false)
	if len(ps) != 3 {
		t.Fatalf("issues = %d, want 3", len(ps))
	}
	snoozeEnd := e.now.Add(3 * time.Hour)
	snoozed1 := false
	for _, p := range ps {
		if p.Node == "other" || (p.Node == "orion" && p.ItemKey == "fs_usage/root" && !snoozed1) {
			if p.Node == "orion" {
				snoozed1 = true
			}
			if _, err := e.eng.Decide(p.ID, "snooze", snoozeEnd, "me"); err != nil {
				t.Fatal(err)
			}
		}
	}
	held, snoozed := e.eng.NodePauses()
	if len(held) != 0 || len(snoozed) != 1 || !snoozed["other"].Equal(snoozeEnd) {
		t.Errorf("held = %v snoozed = %v", held, snoozed)
	}
	hold := e.now.Add(2 * time.Hour)
	if _, err := e.eng.SetHold("orion", hold, "", "me", "web"); err != nil {
		t.Fatal(err)
	}
	held, _ = e.eng.NodePauses()
	if len(held) != 1 || !held["orion"].Equal(hold) {
		t.Errorf("held = %v", held)
	}
}

type notice struct{ kind, title, body, ref string }

type fakeNotifier struct {
	got []notice
	err error
}

func (f *fakeNotifier) Notice(kind, title, body, ref string) error {
	if f.err != nil {
		return f.err
	}
	f.got = append(f.got, notice{kind, title, body, ref})
	return nil
}

func lastEvent(t *testing.T, e *env, id int64) engine.Event {
	t.Helper()
	p, err := e.eng.Issue(id)
	if err != nil {
		t.Fatal(err)
	}
	return p.Events[len(p.Events)-1]
}

func TestHoldEndsAtItsTimeWithNotice(t *testing.T) {
	e := newEnv(t)
	fn := &fakeNotifier{}
	e.eng.SetHoldNotifier(fn)
	p := raiseDisk(e)
	until := e.now.Add(2 * time.Hour)
	if _, err := e.eng.SetHold("orion", until, "", "me", "web"); err != nil {
		t.Fatal(err)
	}
	e.now = until.Add(-time.Second)
	e.eng.Evaluate()
	if len(fn.got) != 0 {
		t.Fatalf("notice before end: %+v", fn.got)
	}
	if _, ok := e.eng.HoldOf("orion"); !ok {
		t.Fatal("hold gone before its end")
	}
	e.now = until
	e.eng.Evaluate()
	if len(fn.got) != 1 {
		t.Fatalf("notices = %+v", fn.got)
	}
	n := fn.got[0]
	if n.kind != "hold_ended" || n.title != "orion: hold ended, still open" ||
		n.body != fmt.Sprintf("L%d %s", p.ID, p.Title) {
		t.Errorf("notice = %+v", n)
	}
	if _, ok := e.eng.HoldOf("orion"); ok {
		t.Error("hold still there")
	}
	if ev := lastEvent(t, e, p.ID); ev.Text != "Hold on orion ended" {
		t.Errorf("last event = %+v", ev)
	}
	e.now = e.now.Add(time.Minute)
	e.eng.Evaluate()
	if len(fn.got) != 1 {
		t.Errorf("second notice: %+v", fn.got)
	}
	if !e.eng.HeldAt("orion", until) {
		t.Error("end instant not held")
	}
}

func TestHoldEndNoNoticeWhenNothingOpen(t *testing.T) {
	e := newEnv(t)
	fn := &fakeNotifier{}
	e.eng.SetHoldNotifier(fn)
	e.clearRules()
	e.diskRule()
	until := e.now.Add(2 * time.Hour)
	if _, err := e.eng.SetHold("orion", until, "", "me", "web"); err != nil {
		t.Fatal(err)
	}
	e.run(5*time.Minute+step, step, "92")
	if n := len(e.issues(false)); n != 1 {
		t.Fatalf("issues = %d", n)
	}
	e.run(5*time.Minute+step, step, "50")
	if n := len(e.issues(false)); n != 0 {
		t.Fatalf("issues after recovery = %d", n)
	}
	e.now = until.Add(time.Minute)
	e.eng.Evaluate()
	if len(fn.got) != 0 {
		t.Errorf("notices = %+v", fn.got)
	}
	if _, ok := e.eng.HoldOf("orion"); ok {
		t.Error("hold still there")
	}
}

func TestHoldEndByHandSendsNoNotice(t *testing.T) {
	e := newEnv(t)
	fn := &fakeNotifier{}
	e.eng.SetHoldNotifier(fn)
	raiseDisk(e)
	if _, err := e.eng.SetHold("orion", e.now.Add(time.Hour), "", "me", "web"); err != nil {
		t.Fatal(err)
	}
	if err := e.eng.EndHold("orion", "me"); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(2 * time.Hour)
	e.eng.Evaluate()
	if len(fn.got) != 0 {
		t.Errorf("notices = %+v", fn.got)
	}
}

func TestHoldReplacedBeforeEndNoNoticeAtOldEnd(t *testing.T) {
	e := newEnv(t)
	fn := &fakeNotifier{}
	e.eng.SetHoldNotifier(fn)
	raiseDisk(e)
	t0 := e.now
	if _, err := e.eng.SetHold("orion", t0.Add(time.Hour), "", "me", "web"); err != nil {
		t.Fatal(err)
	}
	e.now = t0.Add(30 * time.Minute)
	if _, err := e.eng.SetHold("orion", t0.Add(3*time.Hour), "", "me", "web"); err != nil {
		t.Fatal(err)
	}
	e.now = t0.Add(time.Hour)
	e.eng.Evaluate()
	if len(fn.got) != 0 {
		t.Errorf("notice at old end: %+v", fn.got)
	}
	if !e.eng.HeldAt("orion", e.now) {
		t.Error("not held at old end")
	}
	e.now = t0.Add(3 * time.Hour)
	e.eng.Evaluate()
	if len(fn.got) != 1 {
		t.Errorf("notices at new end = %+v", fn.got)
	}
}

func TestHoldEndAfterDowntimeSentOnce(t *testing.T) {
	e := newEnv(t)
	raiseDisk(e)
	t0 := e.now
	h, err := e.eng.SetHold("orion", t0.Add(time.Hour), "", "me", "web")
	if err != nil {
		t.Fatal(err)
	}
	e.now = t0.Add(5 * time.Hour)
	e.open()
	fn := &fakeNotifier{}
	e.eng.SetHoldNotifier(fn)
	e.eng.Evaluate()
	if len(fn.got) != 1 {
		t.Fatalf("notices = %+v", fn.got)
	}
	want := fmt.Sprintf("hold:orion:%d:%d", h.SetAt.UnixMilli(), h.Until.UnixMilli())
	if fn.got[0].ref != want {
		t.Errorf("ref = %q, want %q", fn.got[0].ref, want)
	}
	e.open()
	fn2 := &fakeNotifier{}
	e.eng.SetHoldNotifier(fn2)
	e.eng.Evaluate()
	if len(fn2.got) != 0 {
		t.Errorf("notices after second restart = %+v", fn2.got)
	}
}

func TestHoldEndNotifierErrorRetries(t *testing.T) {
	e := newEnv(t)
	fn := &fakeNotifier{err: errors.New("down")}
	e.eng.SetHoldNotifier(fn)
	p := raiseDisk(e)
	until := e.now.Add(time.Hour)
	if _, err := e.eng.SetHold("orion", until, "", "me", "web"); err != nil {
		t.Fatal(err)
	}
	e.now = until
	e.eng.Evaluate()
	if _, ok := e.eng.HoldOf("orion"); !ok {
		t.Fatal("hold dropped on notifier error")
	}
	if ev := lastEvent(t, e, p.ID); ev.Text == "Hold on orion ended" {
		t.Error("end event written despite error")
	}
	fn.err = nil
	e.now = e.now.Add(15 * time.Second)
	e.eng.Evaluate()
	if len(fn.got) != 1 {
		t.Fatalf("notices = %+v", fn.got)
	}
	if _, ok := e.eng.HoldOf("orion"); ok {
		t.Error("hold still there after retry")
	}
}
