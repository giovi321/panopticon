package engine

import (
	"strings"
	"testing"
)

func TestParseCondition(t *testing.T) {
	ok := []struct {
		in   string
		op   string
		val  float64
		hold map[float64]bool
	}{
		{"[VALUE] > 90", ">", 90, map[float64]bool{90: false, 90.1: true}},
		{"[VALUE]>=90", ">=", 90, map[float64]bool{90: true, 89.9: false}},
		{"[VALUE] < 85.5", "<", 85.5, map[float64]bool{85.5: false, 85: true}},
		{"[VALUE] <= 0", "<=", 0, map[float64]bool{0: true, 1: false}},
		{"[VALUE] == 0", "==", 0, map[float64]bool{0: true, 1: false}},
		{"[VALUE] != 0", "!=", 0, map[float64]bool{0: false, 2: true}},
		{"  [VALUE] == true ", "==", 1, map[float64]bool{1: true, 0: false}},
		{"[VALUE] == FALSE", "==", 0, map[float64]bool{0: true, 1: false}},
		{"[VALUE] > -5", ">", -5, map[float64]bool{-4: true, -5: false}},
	}
	for _, c := range ok {
		got, err := ParseCondition(c.in)
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if got.Op != c.op || got.Value != c.val {
			t.Errorf("%q = %+v, want %s %v", c.in, got, c.op, c.val)
		}
		for v, want := range c.hold {
			if got.Holds(v) != want {
				t.Errorf("%q Holds(%v) = %v, want %v", c.in, v, !want, want)
			}
		}
	}
	bad := []struct{ in, msg string }{
		{"", "empty"},
		{"90", "expected [VALUE]"},
		{"VALUE > 90", "expected [VALUE]"},
		{"[VALUE] => 90", "expected [VALUE]"},
		{"[VALUE] > ", "expected [VALUE]"},
		{"[VALUE] > abc", `"abc" is not a number`},
		{"[VALUE] > 90 && [VALUE] < 95", "expected [VALUE]"},
	}
	for _, c := range bad {
		_, err := ParseCondition(c.in)
		if err == nil || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("%q: error %v, want it to contain %q", c.in, err, c.msg)
		}
	}
}

func TestGlob(t *testing.T) {
	cases := []struct {
		pat, s string
		want   bool
	}{
		{"*", "anything/at/all", true},
		{"", "x", true},
		{"fs_usage/*", "fs_usage/root", true},
		{"fs_usage/*", "fs_usage//var/lib", true},
		{"fs_usage/*", "fs_type/root", false},
		{"*/raid_failed_devices", "md0/raid_failed_devices", true},
		{"*/raid_failed_devices", "raid_failed_devices", false},
		{"memory_used", "memory_used", true},
		{"memory_used", "memory_used2", false},
		{"ori?n", "orion", true},
		{"ori?n", "orin", false},
		{"a*b*c", "aXXbYYc", true},
		{"a*b*c", "aXXbYY", false},
	}
	for _, c := range cases {
		if got := glob(c.pat, c.s); got != c.want {
			t.Errorf("glob(%q, %q) = %v, want %v", c.pat, c.s, got, c.want)
		}
	}
}

func TestRuleValidation(t *testing.T) {
	good := Rule{Name: "x", Selector: Selector{Key: "fs_usage/*"}, Raise: "[VALUE] > 90", Clear: "[VALUE] < 85"}
	cases := []struct {
		name string
		edit func(*Rule)
		msg  string
	}{
		{"no name", func(r *Rule) { r.Name = " " }, "name is required"},
		{"bad type", func(r *Rule) { r.Type = "weird" }, `type "weird"`},
		{"bad severity", func(r *Rule) { r.Severity = "panic" }, `severity "panic"`},
		{"no key", func(r *Rule) { r.Selector.Key = "" }, "selector.key"},
		{"no raise", func(r *Rule) { r.Raise = "" }, "raise is required"},
		{"no clear", func(r *Rule) { r.Clear = "" }, "clear is required"},
		{"bad raise", func(r *Rule) { r.Raise = "> 90" }, "raise: condition"},
		{"bad clear", func(r *Rule) { r.Clear = "[VALUE] ~ 3" }, "clear: condition"},
		{"bad worse", func(r *Rule) { r.Worse = "[VALUE] > x" }, "worse: condition"},
		{"bad duration", func(r *Rule) { r.RaiseFor = "five minutes" }, `raiseFor "five minutes"`},
		{"negative duration", func(r *Rule) { r.ClearFor = "-1m" }, "must not be negative"},
		{"bad stale", func(r *Rule) { r.StaleAfter = "soon" }, "staleAfter"},
	}
	for _, c := range cases {
		r := good
		c.edit(&r)
		_, err := r.Normalize()
		if err == nil || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("%s: error %v, want it to contain %q", c.name, err, c.msg)
		}
	}
	n, err := good.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	if n.Type != TypeThreshold || n.Severity != SevWarning || n.Selector.Node != "*" || n.RaiseFor != "0s" {
		t.Errorf("defaults not filled: %+v", n)
	}
	av, err := Rule{Name: "up", Type: TypeAvailability, Raise: "junk"}.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	if av.RaiseFor != "2m" || av.ClearFor != "1m" || len(av.Selector.Kinds) != 1 || av.Selector.Kinds[0] != "host" || av.Raise != "" {
		t.Errorf("availability defaults: %+v", av)
	}
}
