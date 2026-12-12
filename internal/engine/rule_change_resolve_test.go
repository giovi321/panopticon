package engine_test

import (
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
)

// openAt91 opens an orion memory issue at 91 and returns the env and rule.
func openAt91(t *testing.T) (*env, engine.Rule, engine.Issue) {
	t.Helper()
	e, r := memEnv(t, "memory_used")
	e.runAll("memory_used", 11*time.Minute, map[string]string{"orion": "91"})
	p, ok := e.issueOn("orion")
	if !ok {
		t.Fatal("no issue at 91")
	}
	return e, r, p
}

func patchRaise(t *testing.T, e *env, id int64, raise string) {
	t.Helper()
	if _, err := e.eng.PatchRule(id, func(x *engine.Rule) error { x.Raise = raise; return nil }); err != nil {
		t.Fatal(err)
	}
}

func resolvedWith(t *testing.T, e *env, id int64, want string) {
	t.Helper()
	if _, ok := e.issueOn("orion"); ok {
		t.Fatal("issue still open")
	}
	for _, p := range e.issues(true) {
		if p.ID != id {
			continue
		}
		if p.State != engine.StateResolved {
			t.Fatalf("state = %s", p.State)
		}
		last := p.Events[len(p.Events)-1]
		if last.Kind != engine.EvClosed || !strings.Contains(last.Text, want) {
			t.Fatalf("last event = %+v, want closed containing %q", last, want)
		}
		return
	}
	t.Fatal("issue not found")
}

func TestPatchRaiseResolvesWhenNoLongerHolds(t *testing.T) {
	e, r, p := openAt91(t)
	patchRaise(t, e, r.ID, "[VALUE] > 95")
	resolvedWith(t, e, p.ID, "rule changed: [VALUE] > 95 no longer holds (now 91 %)")
}

func TestSetOverrideRaisingLimitResolves(t *testing.T) {
	e, r, p := openAt91(t)
	e.override(r.ID, engine.Override{Node: "orion", Raise: "[VALUE] > 95"})
	resolvedWith(t, e, p.ID, "rule changed: ")
}

func TestRemoveOverrideReraises(t *testing.T) {
	e, r := memEnv(t, "memory_used")
	vals := map[string]string{"orion": "91"}
	e.override(r.ID, engine.Override{Node: "orion", Raise: "[VALUE] > 95"})
	e.runAll("memory_used", 11*time.Minute, vals)
	if _, ok := e.issueOn("orion"); ok {
		t.Fatal("raised under the lenient override")
	}
	if _, err := e.eng.RemoveOverride(r.ID, "orion", "", "alex"); err != nil {
		t.Fatal(err)
	}
	e.runAll("memory_used", 11*time.Minute, vals)
	if _, ok := e.issueOn("orion"); !ok {
		t.Fatal("no issue under the stricter rule")
	}
}

func TestRaiseStillTrueStaysOpen(t *testing.T) {
	e, r, p := openAt91(t)
	patchRaise(t, e, r.ID, "[VALUE] > 85")
	if q, ok := e.issueOn("orion"); !ok || q.ID != p.ID {
		t.Fatal("issue closed although the new raise holds")
	}
}

func TestStaleItemStaysOpenAfterRaiseChange(t *testing.T) {
	e, r, p := openAt91(t)
	e.now = e.now.Add(10 * time.Minute) // no new value: stale
	patchRaise(t, e, r.ID, "[VALUE] > 95")
	if _, ok := e.issueOn("orion"); !ok {
		t.Fatal("stale item resolved")
	}
	// The mark must not wait for a later fresh value.
	e.runAll("memory_used", time.Minute, map[string]string{"orion": "91"})
	if q, ok := e.issueOn("orion"); !ok || q.ID != p.ID {
		t.Fatal("mark leaked into a later pass")
	}
}

// deadBand opens an issue and lets the value fall into the band between the
// raise and the clear level.
func deadBand(t *testing.T) (*env, engine.Rule, engine.Issue) {
	e, r, p := openAt91(t)
	e.runAll("memory_used", time.Minute, map[string]string{"orion": "88"})
	if _, ok := e.issueOn("orion"); !ok {
		t.Fatal("issue closed in the band")
	}
	return e, r, p
}

func TestOtherLimitChangesDoNotResolve(t *testing.T) {
	changes := map[string]func(*engine.Rule){
		"clear only":    func(x *engine.Rule) { x.Clear = "[VALUE] < 70" },
		"severity only": func(x *engine.Rule) { x.Severity = engine.SevCritical },
		"raiseFor only": func(x *engine.Rule) { x.RaiseFor = "5m" },
	}
	for name, ch := range changes {
		t.Run(name, func(t *testing.T) {
			e, r, p := deadBand(t)
			if _, err := e.eng.PatchRule(r.ID, func(x *engine.Rule) error { ch(x); return nil }); err != nil {
				t.Fatal(err)
			}
			if q, ok := e.issueOn("orion"); !ok || q.ID != p.ID {
				t.Fatal("issue resolved")
			}
		})
	}
	t.Run("cosmetic raise edit", func(t *testing.T) {
		e, r, p := deadBand(t)
		patchRaise(t, e, r.ID, "[VALUE]>90.0")
		if q, ok := e.issueOn("orion"); !ok || q.ID != p.ID {
			t.Fatal("issue resolved by a rewrite of the same condition")
		}
	})
	t.Run("override clear only", func(t *testing.T) {
		e, r, p := deadBand(t)
		e.override(r.ID, engine.Override{Node: "orion", Clear: "[VALUE] < 70"})
		if q, ok := e.issueOn("orion"); !ok || q.ID != p.ID {
			t.Fatal("issue resolved")
		}
	})
}

func TestRaiseChangeLeavesOtherIssuesOpen(t *testing.T) {
	e, r := memEnv(t, "memory_used")
	vals := map[string]string{"orion": "91", "nimbus": "91"}
	e.runAll("memory_used", 11*time.Minute, vals)
	e.runAll("memory_used", time.Minute, map[string]string{"orion": "91", "nimbus": "88"})
	e.override(r.ID, engine.Override{Node: "orion", Raise: "[VALUE] > 95"})
	if _, ok := e.issueOn("orion"); ok {
		t.Error("orion issue still open")
	}
	if _, ok := e.issueOn("nimbus"); !ok {
		t.Error("nimbus issue closed: its limits did not change")
	}
	other := e.rule(engine.Rule{Name: "Swap", Selector: engine.Selector{Key: "swap_used"},
		Raise: "[VALUE] > 50", RaiseFor: "1m", Clear: "[VALUE] < 20", ClearFor: "1m", Severity: engine.SevWarning})
	e.runAll("swap_used", 2*time.Minute, map[string]string{"nimbus": "60"})
	e.runAll("swap_used", time.Minute, map[string]string{"nimbus": "40"})
	patchRaise(t, e, r.ID, "[VALUE] > 99")
	n := 0
	for _, p := range e.issues(false) {
		if p.RuleID == other.ID {
			n++
		}
	}
	if n != 1 {
		t.Errorf("swap issues open = %d, want 1", n)
	}
}
