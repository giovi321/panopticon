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
		if last.Kind != engine.EvRecovered || !strings.Contains(last.Text, want) {
			t.Fatalf("last event = %+v, want recovered containing %q", last, want)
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

func patchType(t *testing.T, e *env, id int64, typ string) error {
	t.Helper()
	_, err := e.eng.PatchRule(id, func(x *engine.Rule) error { x.Type = typ; return nil })
	return err
}

// A threshold rule patched to availability and back must not panic: the
// availability copy has no raise condition to compare. The leftover issue
// stays open, because there is no old raise to call changed.
func TestTypeFlipBackToThresholdStaysOpen(t *testing.T) {
	e, r, p := openAt91(t)
	if err := patchType(t, e, r.ID, engine.TypeAvailability); err != nil {
		t.Fatal(err)
	}
	back := func(x *engine.Rule) error {
		x.Type = engine.TypeThreshold
		x.Selector.Key = "memory_used"
		x.Raise, x.Clear = "[VALUE] > 95", "[VALUE] < 85"
		return nil
	}
	if _, err := e.eng.PatchRule(r.ID, back); err != nil {
		t.Fatal(err)
	}
	e.runAll("memory_used", time.Minute, map[string]string{"orion": "91"})
	if q, ok := e.issueOn("orion"); !ok || q.ID != p.ID {
		t.Fatal("issue closed by an edit with no old raise to compare")
	}
	e.runAll("memory_used", time.Minute, map[string]string{"orion": "91"})
}

func TestCheckRuleAgainstAvailabilityCopy(t *testing.T) {
	e, r, _ := openAt91(t)
	if err := patchType(t, e, r.ID, engine.TypeAvailability); err != nil {
		t.Fatal(err)
	}
	draft := r
	draft.Raise = "[VALUE] > 95"
	if _, err := e.eng.CheckRule(draft); err != nil {
		t.Fatal(err)
	}
}

func TestCheckIgnoredIssueDoesNotPromiseResolve(t *testing.T) {
	e, r, p := openAt91(t)
	if _, err := e.eng.Decide(p.ID, "ignore", time.Time{}, "me"); err != nil {
		t.Fatal(err)
	}
	draft := r
	draft.Raise = "[VALUE] > 95"
	items, err := e.eng.CheckRule(draft)
	if err != nil {
		t.Fatal(err)
	}
	if g := checkByNode(t, items)["orion"]; g.Verdict == engine.VerdictWouldResolve && strings.Contains(g.Text, "at once") {
		t.Errorf("ignored issue previewed as %s %q", g.Verdict, g.Text)
	}
	patchRaise(t, e, r.ID, "[VALUE] > 95")
	for _, q := range e.issues(true) {
		if q.ID == p.ID && q.State != "ignored" {
			t.Fatalf("engine changed an ignored issue: %s", q.State)
		}
	}
}

// lastEvent is the last event of the issue with id, resolved or not.
func lastEv(t *testing.T, e *env, id int64) engine.Event {
	t.Helper()
	for _, p := range e.issues(true) {
		if p.ID == id {
			return p.Events[len(p.Events)-1]
		}
	}
	t.Fatal("issue not found")
	return engine.Event{}
}

func TestPatchRuleByRecordsActor(t *testing.T) {
	e, r, p := openAt91(t)
	if _, err := e.eng.PatchRuleBy(r.ID, "alex", func(x *engine.Rule) error { x.Raise = "[VALUE] > 95"; return nil }); err != nil {
		t.Fatal(err)
	}
	ev := lastEv(t, e, p.ID)
	if ev.Who != "alex" || ev.Kind != engine.EvRecovered || !strings.HasPrefix(ev.Text, "Recovered: rule changed") {
		t.Fatalf("event = %+v", ev)
	}
	// Without an actor the engine speaks.
	e2, r2, p2 := openAt91(t)
	patchRaise(t, e2, r2.ID, "[VALUE] > 95")
	if ev := lastEv(t, e2, p2.ID); ev.Who != "core" {
		t.Fatalf("who = %q, want core", ev.Who)
	}
}

func TestOverrideRecordsActor(t *testing.T) {
	e, r, p := openAt91(t)
	e.override(r.ID, engine.Override{Node: "orion", Raise: "[VALUE] > 95", SetBy: "sam"})
	if ev := lastEv(t, e, p.ID); ev.Who != "sam" || ev.Kind != engine.EvRecovered {
		t.Fatalf("event = %+v", ev)
	}
}

func TestDeleteRuleClosesOpenIssue(t *testing.T) {
	e, r, p := openAt91(t)
	if err := e.eng.DeleteRuleBy(r.ID, "alex"); err != nil {
		t.Fatal(err)
	}
	resolvedWith(t, e, p.ID, "rule deleted")
	if ev := lastEv(t, e, p.ID); ev.Who != "alex" {
		t.Fatalf("who = %q", ev.Who)
	}
}

func TestDisableRuleClosesOpenIssue(t *testing.T) {
	e, r, p := openAt91(t)
	if _, err := e.eng.PatchRuleBy(r.ID, "alex", func(x *engine.Rule) error { x.Enabled = false; return nil }); err != nil {
		t.Fatal(err)
	}
	resolvedWith(t, e, p.ID, "rule disabled")
	if ev := lastEv(t, e, p.ID); ev.Who != "alex" {
		t.Fatalf("who = %q", ev.Who)
	}
}

func TestSelectorChangeClosesIssueOfExcludedNode(t *testing.T) {
	e, r := memEnv(t, "memory_used")
	e.runAll("memory_used", 11*time.Minute, map[string]string{"orion": "91", "nimbus": "91"})
	if _, err := e.eng.PatchRuleBy(r.ID, "alex", func(x *engine.Rule) error { x.Selector.Node = "nimbus"; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.issueOn("orion"); ok {
		t.Fatal("orion issue open although the rule no longer selects it")
	}
	if _, ok := e.issueOn("nimbus"); !ok {
		t.Fatal("nimbus issue closed")
	}
	for _, p := range e.issues(true) {
		if p.Node == "orion" {
			ev := p.Events[len(p.Events)-1]
			if ev.Kind != engine.EvRecovered || ev.Who != "alex" || ev.Text != "Recovered: rule no longer applies to orion" {
				t.Fatalf("event = %+v", ev)
			}
		}
	}
}

func TestNoFlapAfterRecheckClose(t *testing.T) {
	e, r, p := openAt91(t)
	patchRaise(t, e, r.ID, "[VALUE] > 95")
	resolvedWith(t, e, p.ID, "rule changed")
	// The value stays at 91: it is not above the new raise, so no new issue.
	e.runAll("memory_used", 30*time.Minute, map[string]string{"orion": "91"})
	if _, ok := e.issueOn("orion"); ok {
		t.Fatal("issue raised again below the new raise level")
	}
	// Above the new level it opens only after the full duration.
	vals := map[string]string{"orion": "97"}
	e.runAll("memory_used", 5*time.Minute, vals)
	if _, ok := e.issueOn("orion"); ok {
		t.Fatal("raised before the raise duration")
	}
	e.runAll("memory_used", 6*time.Minute, vals)
	if q, ok := e.issueOn("orion"); !ok || q.ID == p.ID {
		t.Fatal("no new issue after the full duration above the new level")
	}
}
