package engine

import (
	"slices"
	"strings"
	"testing"
)

func gateRule(gate string) Rule {
	return Rule{Name: "disk", Selector: Selector{Key: "fs_usage/*"}, Raise: "[VALUE] > 90", Clear: "[VALUE] < 85", Gate: gate}
}

func TestRuleGateDefaultsToAI(t *testing.T) {
	r, err := gateRule("").Normalize()
	if err != nil {
		t.Fatal(err)
	}
	if r.Gate != GateAI {
		t.Errorf("gate %q, want %q", r.Gate, GateAI)
	}
	for _, g := range []string{GateAI, GateAlways, GateNever} {
		if r, err := gateRule(g).Normalize(); err != nil || r.Gate != g {
			t.Errorf("%s: %q %v", g, r.Gate, err)
		}
	}
}

func TestRuleGateRejectsUnknown(t *testing.T) {
	_, err := gateRule("sometimes").Normalize()
	if err == nil || !strings.Contains(err.Error(), "gate: ai, always or never") {
		t.Errorf("err %v", err)
	}
}

func TestGateHoldKindIsNotRoutable(t *testing.T) {
	if EvGateHold != "gate_hold" {
		t.Errorf("EvGateHold = %q", EvGateHold)
	}
	if slices.Contains(RouteKinds, EvGateHold) {
		t.Error("gate_hold is routable; it must never be routed to a paging channel")
	}
}
