package engine_test

import (
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
)

// The agent's start event is a boot: the grace counts from its boot time,
// though the node never read down (a planned reboot reads unknown).
func TestBootGraceFromAgentStart(t *testing.T) {
	e := graceEnv(t, state.ClassDeliveryFailure)
	e.report(true)
	e.eng.Evaluate()
	e.now = e.now.Add(step)
	booted := e.now.Add(-45 * time.Second)
	e.st.AgentStarted("orion", "v1.5.0", booted, e.now)
	e.eng.Evaluate()
	e.tick(grace-45*time.Second-step, "1")
	if ps := e.issues(false); len(ps) != 0 {
		t.Fatalf("open inside the grace: %+v", ps)
	}
	e.tick(step, "1")
	ps := e.issues(false)
	if len(ps) != 1 || !ps[0].Opened.Equal(booted.Add(grace)) {
		t.Fatalf("issues %+v, want one at %s", ps, booted.Add(grace))
	}
	if r := texts(ps[0], engine.EvRaised); len(r) != 1 || !strings.Contains(r[0], "boot grace of orion") {
		t.Fatalf("raised %v", r)
	}
}

// An item is stale after the agent's per-host stale time (3 x interval,
// at least 60 s), not the global 5 min: a value that stops arriving does
// not keep a raise holding.
func TestItemFreshnessFollowsTheAgentInterval(t *testing.T) {
	for _, agent := range []bool{false, true} {
		e := newEnv(t)
		e.clearRules()
		e.rule(engine.Rule{Name: "disk", Selector: engine.Selector{Key: "fs_usage/*"},
			Raise: "[VALUE] > 90", RaiseFor: "2m", Clear: "[VALUE] < 85", ClearFor: "2m"})
		if agent {
			e.st.SetAgentManifest("orion", state.AgentManifest{Interval: 10 * time.Second})
		}
		e.feed("orion", "fs_usage/root", "95") // one value, then silence
		e.silence(2*time.Minute+step, step)
		n := len(e.issues(false))
		if agent && n != 0 {
			t.Fatalf("with the agent's 60 s stale time a silent item raised")
		}
		if !agent && n != 1 {
			t.Fatalf("with the global 5 min stale time: %d issues, want 1", n)
		}
	}
}
