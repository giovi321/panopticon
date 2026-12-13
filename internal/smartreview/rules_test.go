package smartreview

import (
	"testing"

	"github.com/giovi321/panopticon/internal/engine"
)

func TestRulesSeededOnce(t *testing.T) {
	e := newItemEnv(t)
	byName := func() map[string]engine.Rule {
		rs, err := e.eng.Rules()
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]engine.Rule{}
		for _, r := range rs {
			m[r.Name] = r
		}
		return m
	}
	m := byName()
	for _, c := range []struct{ name, key, sev string }{
		{"SMART replace verdict", "disk-*/smart_verdict", engine.SevWarning},
		{"SMART review failed", "disk-*/smart_verdict", engine.SevWarning},
		{"SMART test overdue", "disk-*/smart_test_overdue", engine.SevWarning},
		{"SMART test runner failed", "smart-tests/runner_failed", engine.SevWarning},
		{"SMART redundancy at risk", "*/smart_group_at_risk", engine.SevCritical},
	} {
		r, ok := m[c.name]
		if !ok || !r.Enabled || r.Triage != engine.TriageOff || r.Selector.Key != c.key || r.Severity != c.sev {
			t.Errorf("%s: %+v", c.name, r)
		}
	}
	if r := m["SMART replace verdict"]; r.Raise != "[VALUE] >= 2" || r.Worse != "[VALUE] >= 3" || r.Clear != "[VALUE] < 2" {
		t.Errorf("replace verdict limits %+v", r)
	}
	if r := m["SMART review failed"]; r.Raise != "[VALUE] < 0" {
		t.Errorf("review failed %+v", r)
	}
	if r := m["SMART test overdue"]; r.RaiseFor != "1h" {
		t.Errorf("overdue %+v", r)
	}
	if r := m["SMART test runner failed"]; r.RaiseFor != "5m" {
		t.Errorf("runner %+v", r)
	}
	// Seeded once: a deleted rule is not recreated by the next load.
	if err := e.eng.DeleteRule(m["SMART test overdue"].ID); err != nil {
		t.Fatal(err)
	}
	if err := e.eng.Load(); err != nil {
		t.Fatal(err)
	}
	m = byName()
	if _, ok := m["SMART test overdue"]; ok {
		t.Error("deleted rule came back")
	}
	if len(m) < 4 {
		t.Errorf("rules %d", len(m))
	}
}

func TestFailingBelowFromRule(t *testing.T) {
	if v, ok := FailingBelow(engine.DiskRules()); !ok || v != 60 {
		t.Fatalf("default %v %v", v, ok)
	}
	rs := engine.DiskRules()
	rs[0].Raise = "[VALUE] < 45"
	if v, ok := FailingBelow(rs); !ok || v != 45 {
		t.Fatalf("edited %v %v", v, ok)
	}
	if _, ok := FailingBelow(nil); ok {
		t.Fatal("no rule must not report a limit")
	}
}
