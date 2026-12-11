package engine_test

import (
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
)

const failKey = "integration/hass/failing"

// failEnv has the seeded Integration failing rule and an instance node.
func failEnv(t *testing.T) *env {
	e := newEnv(t)
	e.st.EnsureNode("integration.hass", "integration", "integration:hass")
	e.st.SetNodeInfo("integration.hass", "Integration hass", "", "integration:hass")
	e.st.SetItemMeta("integration.hass", failKey, "integration:hass", state.Meta{Name: "Integration hass failing", Kind: state.KindBool})
	return e
}

func (e *env) failFor(d time.Duration, v string) {
	e.t.Helper()
	feed := func() {
		e.st.Observe(state.Observation{Node: "integration.hass", Key: failKey, Source: "integration:hass", Raw: v, Kind: state.KindBool, At: e.now})
	}
	feed()
	e.eng.Evaluate()
	for end := e.now.Add(d); e.now.Before(end); {
		e.now = e.now.Add(step)
		feed()
		e.eng.Evaluate()
	}
}

func TestIntegrationFailingRuleSeeded(t *testing.T) {
	e := newEnv(t)
	var found *engine.Rule
	all, _ := e.eng.Rules()
	for i := range all {
		if all[i].Name == "Integration failing" {
			found = &all[i]
		}
	}
	if found == nil || !found.Enabled || found.Severity != engine.SevWarning || found.RaiseFor != "10m" ||
		found.Selector.Key != "integration/*/failing" {
		t.Fatalf("rule: %+v", found)
	}
	// Seeded once: a deleted rule stays deleted across a restart.
	if err := e.eng.DeleteRule(found.ID); err != nil {
		t.Fatal(err)
	}
	e.restart()
	all, _ = e.eng.Rules()
	for _, r := range all {
		if r.Name == "Integration failing" {
			t.Fatal("rule seeded again after a restart")
		}
	}
}

func TestIntegrationFailingNineMinutesOpensNothing(t *testing.T) {
	e := failEnv(t)
	e.failFor(9*time.Minute, "true")
	if ps := e.issues(false); len(ps) != 0 {
		t.Fatalf("issues after 9 min: %+v", ps)
	}
}

func TestIntegrationFailingTenMinutesWarnsAndRecoveryCloses(t *testing.T) {
	e := failEnv(t)
	e.failFor(10*time.Minute+step, "true")
	ps := e.issues(false)
	if len(ps) != 1 || ps[0].Severity != "warning" || ps[0].Node != "integration.hass" ||
		ps[0].Title != "Integration hass failing" {
		t.Fatalf("issues after 10 min: %+v", ps)
	}
	e.failFor(3*time.Minute, "false")
	if ps := e.issues(false); len(ps) != 0 {
		t.Fatalf("still open after recovery: %+v", ps)
	}
}

func TestIntegrationFailingOnAttachedNode(t *testing.T) {
	e := newEnv(t)
	key := "integration/hass/failing"
	e.st.SetItemMeta("orion", key, "integration:hass", state.Meta{Name: "Integration hass failing", Kind: state.KindBool})
	feed := func() {
		e.st.Observe(state.Observation{Node: "orion", Key: key, Source: "integration:hass", Raw: "true", Kind: state.KindBool, At: e.now})
	}
	feed()
	e.eng.Evaluate()
	for end := e.now.Add(11 * time.Minute); e.now.Before(end); {
		e.now = e.now.Add(step)
		feed()
		e.eng.Evaluate()
	}
	ps := e.issues(false)
	if len(ps) != 1 || ps[0].Node != "orion" {
		t.Fatalf("issues: %+v", ps)
	}
}
