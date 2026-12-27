package engine_test

import (
	"testing"

	"github.com/giovi321/panopticon/internal/engine"
)

func webRule(name, key string) engine.Rule {
	return engine.Rule{Name: name, Selector: engine.Selector{Key: key},
		Raise: "[VALUE] < 1", Clear: "[VALUE] >= 1", Severity: engine.SevWarning}
}

func cover(e *env, node, key string, affects bool) [2]string {
	kind, name := e.eng.RuleCover(node, key, affects)
	return [2]string{kind, name}
}

func TestRuleCoverItem(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	e.rule(webRule("Public URL down: web", "probe/web/up"))
	e.rule(webRule("second", "probe/*/up"))
	e.rule(engine.Rule{Name: "Machine unreachable", Type: engine.TypeAvailability, Severity: engine.SevCritical})
	// The lowest id wins, and an item rule wins over an availability rule.
	if got, want := cover(e, "orion", "probe/web/up", true), [2]string{"item", "Public URL down: web"}; got != want {
		t.Errorf("web = %v, want %v", got, want)
	}
	if got, want := cover(e, "orion", "probe/db/up", false), [2]string{"item", "second"}; got != want {
		t.Errorf("db = %v, want %v", got, want)
	}
	if got, want := cover(e, "unheard", "probe/web/up", true), [2]string{"none", ""}; got != want {
		t.Errorf("unknown node = %v, want %v", got, want)
	}
}

func TestRuleCoverDisabledIgnored(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	for _, r := range []engine.Rule{
		webRule("Check down", "probe/*/up"),
		{Name: "Machine unreachable", Type: engine.TypeAvailability, Severity: engine.SevCritical},
	} {
		if _, err := e.eng.CreateRule(r); err != nil { // Enabled is false
			t.Fatal(err)
		}
	}
	if got, want := cover(e, "orion", "probe/web/up", true), [2]string{"none", ""}; got != want {
		t.Errorf("cover = %v, want %v", got, want)
	}
}

func TestRuleCoverAvailability(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	e.st.EnsureNode("pike", "switch", "test")
	e.rule(engine.Rule{Name: "Machine unreachable", Type: engine.TypeAvailability,
		Selector: engine.Selector{Kinds: []string{"host", "vm"}}, Severity: engine.SevCritical})
	for _, c := range []struct {
		node    string
		affects bool
		want    [2]string
	}{
		{"orion", true, [2]string{"availability", "Machine unreachable"}},
		{"orion", false, [2]string{"none", ""}},
		{"pike", true, [2]string{"none", ""}},
	} {
		if got := cover(e, c.node, "probe/web/up", c.affects); got != c.want {
			t.Errorf("%s affects=%v: %v, want %v", c.node, c.affects, got, c.want)
		}
	}
}
