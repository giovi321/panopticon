package engine

import (
	"strings"
	"testing"
)

func thresholdRule() Rule {
	return Rule{Name: "Memory", Type: TypeThreshold, Selector: Selector{Node: "*", Key: "fs_usage/*"},
		Raise: "[VALUE] > 90", RaiseFor: "10m", Clear: "[VALUE] < 80", ClearFor: "10m", Enabled: true}
}

func TestMergeKeepsUnsetFields(t *testing.T) {
	r, err := thresholdRule().Normalize()
	if err != nil {
		t.Fatal(err)
	}
	m := r.Merge(Override{Node: "orion", Raise: "[VALUE] > 95"})
	if m.Raise != "[VALUE] > 95" || m.RaiseFor != "10m" || m.Clear != "[VALUE] < 80" || m.ClearFor != "10m" {
		t.Errorf("merged = %+v", m)
	}
	if len(m.Overrides) != 0 {
		t.Errorf("overrides not cleared: %v", m.Overrides)
	}
}

func TestOverrideOrderingRefused(t *testing.T) {
	r, err := thresholdRule().Normalize()
	if err != nil {
		t.Fatal(err)
	}
	err = checkOverride(r, Override{Node: "n", Raise: "[VALUE] > 90", Clear: "[VALUE] < 95"})
	if err == nil || !strings.Contains(err.Error(), "clear") || !strings.Contains(err.Error(), "raise") {
		t.Fatalf("err = %v", err)
	}
	plain := thresholdRule()
	plain.Raise, plain.Clear = "[VALUE] > 90", "[VALUE] < 95"
	if _, err := plain.Normalize(); err != nil {
		t.Errorf("plain rule refused: %v", err)
	}
	// below-raise rule: clear must be at or above raise
	low := thresholdRule()
	low.Raise, low.Clear = "[VALUE] < 10", "[VALUE] > 20"
	low, err = low.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	if err := checkOverride(low, Override{Node: "n", Clear: "[VALUE] > 5"}); err == nil {
		t.Error("below-raise ordering accepted")
	}
	if err := checkOverride(low, Override{Node: "n", Clear: "[VALUE] >= 10"}); err != nil {
		t.Errorf("equal values refused: %v", err)
	}
}

func TestAvailabilityOverrideDurationsOnly(t *testing.T) {
	r, err := Rule{Name: "Up", Type: TypeAvailability, Selector: Selector{Node: "*"}, Enabled: true}.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	if err := checkOverride(r, Override{Node: "n", Raise: "[VALUE] > 1"}); err == nil {
		t.Error("raise accepted on availability")
	}
	if err := checkOverride(r, Override{Node: "n", RaiseFor: "5m"}); err != nil {
		t.Errorf("raiseFor refused: %v", err)
	}
	if err := checkOverride(r, Override{Node: "n", Key: "x", RaiseFor: "5m"}); err == nil {
		t.Error("key accepted on availability")
	}
}

func TestForItemOrder(t *testing.T) {
	r := thresholdRule()
	r.Overrides = []Override{
		{Node: "orion", Key: "fs_usage/root", Raise: "[VALUE] > 97"},
		{Node: "orion", Raise: "[VALUE] > 95"},
	}
	c, err := compile(r)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.forItem("orion", "fs_usage/root"); got.Raise != "[VALUE] > 97" {
		t.Errorf("keyed = %s", got.Raise)
	}
	if got := c.forItem("orion", "fs_usage/boot"); got.Raise != "[VALUE] > 95" {
		t.Errorf("node = %s", got.Raise)
	}
	if got := c.forItem("nimbus", "fs_usage/root"); got != c {
		t.Errorf("rule expected, got %s", got.Raise)
	}
}

func TestStaleOverrideSkipped(t *testing.T) {
	r := thresholdRule()
	r.Overrides = []Override{{Node: "n", Raise: "[VALUE] > 90", Clear: "[VALUE] < 95"}}
	c, err := compile(r)
	if err != nil {
		t.Fatal(err)
	}
	if c.forItem("n", "k") != c {
		t.Error("bad override applied")
	}
	if len(c.Overrides) != 1 {
		t.Error("stored override dropped from rule")
	}
}
