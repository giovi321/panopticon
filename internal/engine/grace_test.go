package engine_test

import (
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
)

const grace = 300 * time.Second

// newGraceFoldEnv is the sample home lab with the boot grace on.
func newGraceFoldEnv(t *testing.T) *foldEnv {
	e := newFoldEnv(t)
	e.eng.SetBootGrace(grace)
	return e
}

// hypervisorOutage takes orion and pike down until the VM is
// folded, brings orion back and returns the time it came back.
func hypervisorOutage(t *testing.T, e *foldEnv) time.Time {
	t.Helper()
	e.setDown("orion", "pike")
	e.advance(2*time.Minute + 2*step)
	root := e.only("orion")
	if len(root.Children) != 1 || root.Children[0] != "pike" {
		t.Fatalf("children %v", root.Children)
	}
	e.setUp("orion")
	e.advance(step) // orion reports up: it came back at this step
	return e.now
}

func TestBootGraceHoldsDependentThenRaises(t *testing.T) {
	e := newGraceFoldEnv(t)
	back := hypervisorOutage(t, e)
	// orion's issue recovers after its 1 min clear; the VM is still
	// down but its hypervisor just booted: held through the grace.
	e.advance(grace - 2*step)
	if ps := e.open(); len(ps) != 0 {
		t.Fatalf("open during the grace: %+v", ps)
	}
	// One step before the boundary: still held.
	e.advance(step)
	if e.now != back.Add(grace-step) {
		t.Fatalf("clock %s, want %s", e.now, back.Add(grace-step))
	}
	if ps := e.open(); len(ps) != 0 {
		t.Fatalf("open one step before the grace ends: %+v", ps)
	}
	// Exactly at the boundary the raise is no longer held.
	e.advance(step)
	p := e.only("pike")
	if !p.Opened.Equal(back.Add(grace)) {
		t.Fatalf("opened %s, want %s", p.Opened, back.Add(grace))
	}
	raised := texts(p, engine.EvRaised)
	if len(raised) != 1 || !strings.Contains(raised[0], "boot grace of orion") || !strings.Contains(raised[0], "Was folded into L") {
		t.Fatalf("raised %v", raised)
	}
}

func TestBootGraceDependentRecoversInside(t *testing.T) {
	e := newGraceFoldEnv(t)
	hypervisorOutage(t, e)
	e.advance(2 * time.Minute)
	e.setUp("pike") // the VM finishes booting inside the grace
	e.advance(grace)
	if ps := e.open(); len(ps) != 0 {
		t.Fatalf("issues after the VM came up inside the grace: %+v", ps)
	}
	all := e.issues(true)
	if len(all) != 1 || all[0].Node != "orion" {
		t.Fatalf("issues %+v", all)
	}
}

func TestBootGraceOffOpensAtOnce(t *testing.T) {
	e := newFoldEnv(t) // grace 0
	hypervisorOutage(t, e)
	e.advance(time.Minute + 2*step)
	e.only("pike")
}

// graceEnv is one host with a delivery-failure item.
func graceEnv(t *testing.T, class string) *env {
	e := newEnv(t)
	e.clearRules()
	e.rule(engine.Rule{Name: "delivery", Selector: engine.Selector{Key: "delivery/*"},
		Raise: "[VALUE] == 1", RaiseFor: "0s", Clear: "[VALUE] == 0", ClearFor: "0s"})
	e.st.SetItemMarks("orion", "delivery/panopticon", "test", class, nil)
	return e
}

func (e *env) report(online bool) {
	e.st.SetAvailability("orion", "test", online)
	e.feed("orion", "last_seen", "1")
}

// reboot takes orion down for a minute and back; it returns when it
// came back.
func (e *env) reboot() time.Time {
	e.report(true)
	e.eng.Evaluate()
	e.now = e.now.Add(step)
	e.report(false)
	e.eng.Evaluate()
	e.now = e.now.Add(time.Minute)
	e.report(true)
	e.eng.Evaluate()
	return e.now
}

// tick feeds the delivery item and the heartbeat every step for d.
func (e *env) tick(d time.Duration, v string) {
	for end := e.now.Add(d); e.now.Before(end); {
		e.now = e.now.Add(step)
		e.report(true)
		e.feed("orion", "delivery/panopticon", v)
		e.eng.Evaluate()
	}
}

func TestBootGraceDeliveryFailureHeldThenRaised(t *testing.T) {
	e := graceEnv(t, state.ClassDeliveryFailure)
	back := e.reboot()
	e.tick(grace-step, "1")
	if ps := e.issues(false); len(ps) != 0 {
		t.Fatalf("open inside the grace: %+v", ps)
	}
	e.tick(step, "1") // exactly back + grace
	ps := e.issues(false)
	if len(ps) != 1 || !ps[0].Opened.Equal(back.Add(grace)) {
		t.Fatalf("issues %+v, want one opened at %s", ps, back.Add(grace))
	}
	if r := texts(ps[0], engine.EvRaised); len(r) != 1 || !strings.Contains(r[0], "boot grace of orion") {
		t.Fatalf("raised %v", r)
	}
}

func TestBootGraceDeliveryFailureClearsInside(t *testing.T) {
	e := graceEnv(t, state.ClassDeliveryFailure)
	e.reboot()
	e.tick(2*time.Minute, "1")
	e.tick(grace, "0") // delivered again: never pages
	if ps := e.issues(true); len(ps) != 0 {
		t.Fatalf("issues %+v", ps)
	}
}

func TestBootGraceNotForOtherItems(t *testing.T) {
	e := graceEnv(t, "") // a 403 or a plain item: pages at once
	back := e.reboot()
	e.tick(step, "1")
	ps := e.issues(false)
	if len(ps) != 1 || !ps[0].Opened.Equal(back.Add(step)) {
		t.Fatalf("issues %+v", ps)
	}
}

func TestBootGraceFromUptimeReset(t *testing.T) {
	e := graceEnv(t, state.ClassDeliveryFailure)
	e.report(true)
	e.feed("orion", "uptime", "86400")
	e.eng.Evaluate()
	e.now = e.now.Add(step)
	// The host rebooted without Panopticon seeing it down: uptime 60 s.
	e.feed("orion", "uptime", "60")
	e.eng.Evaluate()
	booted := e.now.Add(-60 * time.Second)
	e.tick(grace-60*time.Second-step, "1")
	if ps := e.issues(false); len(ps) != 0 {
		t.Fatalf("open inside the grace: %+v", ps)
	}
	e.tick(step, "1")
	ps := e.issues(false)
	if len(ps) != 1 || !ps[0].Opened.Equal(booted.Add(grace)) {
		t.Fatalf("issues %+v, want one at %s", ps, booted.Add(grace))
	}
}

// Mixed alerts: an item on workbench that names orion and wren.
func mixedEnv(t *testing.T) *foldEnv {
	e := newFoldEnv(t)
	e.rule(engine.Rule{Name: "http check", Selector: engine.Selector{Key: "alert/*"},
		Raise: "[VALUE] == 1", RaiseFor: "0s", Clear: "[VALUE] == 0", ClearFor: "0s"})
	e.st.SetItemMarks("workbench", "alert/http", "n8n", "", []string{"orion", "wren"})
	return e
}

func (e *foldEnv) alert(v string) {
	e.st.Observe(state.Observation{Node: "workbench", Key: "alert/http", Source: "n8n", Raw: v, At: e.now})
}

func TestMixedAlertSomeDownOpensWithNote(t *testing.T) {
	e := mixedEnv(t)
	e.setDown("orion")
	e.advance(2*time.Minute + step)
	e.only("orion")
	e.alert("1")
	e.advance(step)
	var mixed *engine.Issue
	for _, p := range e.open() {
		if p.Node == "workbench" {
			mixed = &p
		}
	}
	if mixed == nil {
		t.Fatalf("no issue for the mixed alert: %+v", e.open())
	}
	r := texts(*mixed, engine.EvRaised)
	if len(r) != 1 || !strings.Contains(strings.ToLower(r[0]), "mixed alert: orion down") ||
		!strings.Contains(strings.ToLower(r[0]), "wren is not") {
		t.Fatalf("raised %v", r)
	}
}

func TestMixedAlertAllDownFolds(t *testing.T) {
	e := mixedEnv(t)
	e.setDown("orion", "wren")
	e.advance(2*time.Minute + step)
	e.alert("1")
	e.advance(step)
	for _, p := range e.open() {
		if p.Node == "workbench" {
			t.Fatalf("the alert opened its own issue: %+v", p)
		}
	}
	folded := false
	for _, p := range e.open() {
		for _, c := range p.Children {
			if strings.EqualFold(c, "workbench") {
				folded = true
			}
		}
	}
	if !folded {
		t.Fatalf("not folded: %+v", e.open())
	}
}

func TestMixedAlertNoneDownWaitsTheSettleWindow(t *testing.T) {
	e := mixedEnv(t)
	e.alert("1")
	e.advance(settle - step)
	if ps := e.open(); len(ps) != 0 {
		t.Fatalf("open before the settle window: %+v", ps)
	}
	e.alert("1")
	e.advance(2 * step)
	e.only("workbench")
}
