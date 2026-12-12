package engine_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
)

// memEnv is an env with a "Memory usage" rule (raise > 90 for 10m, clear < 80
// for 10m) over two hosts, orion and nimbus.
func memEnv(t *testing.T, key string) (*env, engine.Rule) {
	t.Helper()
	e := newEnv(t)
	e.clearRules()
	for _, id := range []string{"nimbus"} {
		e.st.SetNodeInfo(id, id, "", "test")
		e.st.EnsureNode(id, "host", "test")
	}
	r := e.rule(engine.Rule{Name: "Memory usage", Selector: engine.Selector{Key: key},
		Raise: "[VALUE] > 90", RaiseFor: "10m", Clear: "[VALUE] < 80", ClearFor: "10m",
		Severity: engine.SevWarning})
	return e, r
}

// feedAll feeds each node's value for key and evaluates.
func (e *env) feedAll(key string, vals map[string]string) {
	for n, v := range vals {
		e.st.SetItemMeta(n, key, "test", state.Meta{Name: key, Unit: "%", Kind: state.KindNumber})
		e.feed(n, key, v)
	}
	e.eng.Evaluate()
}

// runAll advances d in steps, feeding every node before each evaluation.
func (e *env) runAll(key string, d time.Duration, vals map[string]string) {
	e.feedAll(key, vals)
	for end := e.now.Add(d); e.now.Before(end); {
		e.now = e.now.Add(step)
		e.feedAll(key, vals)
	}
}

func (e *env) override(id int64, o engine.Override) engine.Rule {
	e.t.Helper()
	if o.SetBy == "" {
		o.SetBy = "alex"
	}
	if o.Source == "" {
		o.Source = "web"
	}
	r, err := e.eng.SetOverride(id, o)
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func (e *env) issueOn(node string) (engine.Issue, bool) {
	for _, p := range e.issues(false) {
		if p.Node == node {
			return p, true
		}
	}
	return engine.Issue{}, false
}

func ruleChanged(p engine.Issue) []string {
	var out []string
	for _, ev := range p.Events {
		if ev.Kind == engine.EvRuleChanged {
			out = append(out, ev.Who+": "+ev.Text)
		}
	}
	return out
}

func TestOverrideAppliesToOneNode(t *testing.T) {
	e, r := memEnv(t, "memory_used")
	e.override(r.ID, engine.Override{Node: "orion", Raise: "[VALUE] > 95"})
	e.runAll("memory_used", 11*time.Minute, map[string]string{"orion": "91", "nimbus": "93"})
	if _, ok := e.issueOn("orion"); ok {
		t.Error("orion raised at 91 under its own > 95")
	}
	if _, ok := e.issueOn("nimbus"); !ok {
		t.Error("nimbus did not raise at 93 under the rule's > 90")
	}
}

func TestOpenIssueContinuesUnderOverride(t *testing.T) {
	e, r := memEnv(t, "memory_used")
	vals := map[string]string{"orion": "91"}
	e.runAll("memory_used", 11*time.Minute, vals)
	p, ok := e.issueOn("orion")
	if !ok {
		t.Fatal("no issue at 91")
	}
	e.override(r.ID, engine.Override{Node: "orion", Raise: "[VALUE] > 89", Clear: "[VALUE] < 85"})
	p2, ok := e.issueOn("orion")
	if !ok || p2.ID != p.ID {
		t.Fatalf("issue changed: %+v", p2)
	}
	got := ruleChanged(p2)
	want := "alex: Limit for orion changed: raise > 89 for 10m (was > 90), clear < 85 for 10m (was < 80)"
	if len(got) != 1 || got[0] != want {
		t.Fatalf("events = %q, want %q", got, want)
	}
	e.runAll("memory_used", 11*time.Minute, map[string]string{"orion": "84"})
	if _, ok := e.issueOn("orion"); ok {
		t.Error("issue still open: 84 is below the override's clear 85")
	}
	all := e.issues(true)
	if len(all) != 1 || all[0].ID != p.ID || all[0].State != engine.StateResolved {
		t.Errorf("issues = %+v", all)
	}
}

func TestKeyedOverride(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	e.st.SetItemMeta("orion", "fs_usage/boot", "test", state.Meta{Name: "disk /boot", Unit: "%", Kind: state.KindNumber})
	r := e.rule(engine.Rule{Name: "Disks", Selector: engine.Selector{Key: "fs_usage/*"},
		Raise: "[VALUE] > 90", RaiseFor: "10m", Clear: "[VALUE] < 80", ClearFor: "10m", Severity: engine.SevWarning})
	e.override(r.ID, engine.Override{Node: "orion", Key: "fs_usage/root", Raise: "[VALUE] > 95"})
	feed := func() {
		e.feed("orion", "fs_usage/root", "91")
		e.feed("orion", "fs_usage/boot", "91")
		e.eng.Evaluate()
	}
	feed()
	for end := e.now.Add(11 * time.Minute); e.now.Before(end); {
		e.now = e.now.Add(step)
		feed()
	}
	ps := e.issues(false)
	if len(ps) != 1 || ps[0].ItemKey != "fs_usage/boot" {
		t.Fatalf("issues = %+v", ps)
	}
}

func TestEveryNodeKeepsOwnLimit(t *testing.T) {
	e, r := memEnv(t, "memory_used")
	vals := map[string]string{"orion": "96", "nimbus": "96"}
	e.override(r.ID, engine.Override{Node: "orion", Raise: "[VALUE] > 95"})
	e.runAll("memory_used", 11*time.Minute, vals)
	patched, err := e.eng.PatchRule(r.ID, func(x *engine.Rule) error { x.Raise = "[VALUE] > 85"; return nil })
	if err != nil {
		t.Fatal(err)
	}
	e.eng.AnnounceRuleChange(r, patched, "alex")
	base := "alex: Rule changed for every node: raise > 85 for 10m (was > 90), clear < 80 for 10m"
	p1, _ := e.issueOn("orion")
	if got := ruleChanged(p1); len(got) != 1 || got[0] != base+"; orion keeps its own limit" {
		t.Errorf("orion events = %q", got)
	}
	p2, _ := e.issueOn("nimbus")
	if got := ruleChanged(p2); len(got) != 1 || got[0] != base {
		t.Errorf("nimbus events = %q", got)
	}
	// orion still evaluates at > 95: at 90 it does not raise anew, while
	// the rule's > 85 would.
	e.runAll("memory_used", 11*time.Minute, map[string]string{"orion": "70", "nimbus": "70"})
	e.runAll("memory_used", 11*time.Minute, map[string]string{"orion": "90", "nimbus": "90"})
	if _, ok := e.issueOn("orion"); ok {
		t.Error("orion raised at 90: its own > 95 was lost")
	}
	if _, ok := e.issueOn("nimbus"); !ok {
		t.Error("nimbus did not raise at 90 under the new > 85")
	}
}

func TestOverrideNodeNotSelected(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	r := e.rule(engine.Rule{Name: "Memory usage", Selector: engine.Selector{Key: "memory_used", Kinds: []string{"host"}},
		Raise: "[VALUE] > 90", RaiseFor: "10m", Clear: "[VALUE] < 80", ClearFor: "10m", Severity: engine.SevWarning})
	e.st.SetItemMeta("orion", "memory_used", "test", state.Meta{Name: "memory", Unit: "%", Kind: state.KindNumber})
	e.override(r.ID, engine.Override{Node: "orion", Raise: "[VALUE] > 95"})
	selected := func() bool {
		rs, err := e.eng.Rules()
		if err != nil {
			t.Fatal(err)
		}
		if len(rs) != 1 || len(rs[0].Overrides) != 1 {
			t.Fatalf("rules = %+v", rs)
		}
		return rs[0].Overrides[0].Selected
	}
	if !selected() {
		t.Error("override not selected while the node is a host")
	}
	n, _ := e.st.Node("orion")
	n.Kind = "vm"
	e.st.PutNode(n)
	if selected() {
		t.Error("override selected although the rule no longer selects a vm")
	}
	e.runAll("memory_used", 11*time.Minute, map[string]string{"orion": "99"})
	if _, ok := e.issueOn("orion"); ok {
		t.Error("an issue for a node the rule no longer selects")
	}
	n.Kind = "host"
	e.st.PutNode(n)
	if !selected() {
		t.Error("override not selected again after the kind came back")
	}
	e.runAll("memory_used", 11*time.Minute, map[string]string{"orion": "92"})
	if _, ok := e.issueOn("orion"); ok {
		t.Error("raised at 92: the stored override (> 95) does not apply again")
	}
}

func TestOverrideRefusals(t *testing.T) {
	e, r := memEnv(t, "memory_used")
	e.st.SetItemMeta("orion", "memory_used", "test", state.Meta{Name: "memory", Unit: "%", Kind: state.KindNumber})
	cases := []struct {
		o    engine.Override
		want string
	}{
		{engine.Override{Node: "nosuch", Raise: "[VALUE] > 95"}, "does not select nosuch now"},
		{engine.Override{Node: "orion", Key: "nope", Raise: "[VALUE] > 95"}, "orion has no item nope this rule matches"},
	}
	for _, c := range cases {
		c.o.SetBy, c.o.Source = "alex", "web"
		_, err := e.eng.SetOverride(r.ID, c.o)
		if !errors.Is(err, engine.ErrInvalid) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: err = %v, want ErrInvalid with %q", c.o, err, c.want)
		}
		if rs, _ := e.eng.Rules(); len(rs[0].Overrides) != 0 {
			t.Errorf("%+v: stored overrides %+v", c.o, rs[0].Overrides)
		}
	}
	// a node the rule does not select
	e.st.PutNode(state.Node{ID: "vm1", Name: "vm1", Kind: "vm"})
	e.clearRules()
	r = e.rule(engine.Rule{Name: "Hosts only", Selector: engine.Selector{Key: "memory_used", Kinds: []string{"host"}},
		Raise: "[VALUE] > 90", RaiseFor: "10m", Clear: "[VALUE] < 80", ClearFor: "10m"})
	_, err := e.eng.SetOverride(r.ID, engine.Override{Node: "vm1", Raise: "[VALUE] > 95", SetBy: "alex", Source: "web"})
	if !errors.Is(err, engine.ErrInvalid) || !strings.Contains(err.Error(), "does not select vm1 now") {
		t.Errorf("err = %v", err)
	}
	rs, _ := e.eng.Rules()
	for _, x := range rs {
		if len(x.Overrides) != 0 {
			t.Errorf("stored overrides: %+v", x.Overrides)
		}
	}
}

func TestPatchKeepsOverrides(t *testing.T) {
	e, r := memEnv(t, "memory_used")
	e.override(r.ID, engine.Override{Node: "orion", Raise: "[VALUE] > 95"})
	out, err := e.eng.PatchRule(r.ID, func(x *engine.Rule) error { x.Overrides = []engine.Override{}; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Overrides) != 1 || out.Overrides[0].Raise != "[VALUE] > 95" {
		t.Errorf("patched = %+v", out.Overrides)
	}
	rs, _ := e.eng.Rules()
	if len(rs[0].Overrides) != 1 {
		t.Errorf("stored = %+v", rs[0].Overrides)
	}
}

func TestRemoveOverrideRestoresRule(t *testing.T) {
	e, r := memEnv(t, "memory_used")
	vals := map[string]string{"orion": "91"}
	e.override(r.ID, engine.Override{Node: "orion", Raise: "[VALUE] > 95"})
	e.runAll("memory_used", 11*time.Minute, vals)
	if _, ok := e.issueOn("orion"); ok {
		t.Fatal("raised under the override")
	}
	out, err := e.eng.RemoveOverride(r.ID, "ORION", "", "alex")
	if err != nil {
		t.Fatal(err)
	}
	if out.Overrides == nil || len(out.Overrides) != 0 {
		t.Errorf("overrides = %#v", out.Overrides)
	}
	e.runAll("memory_used", 11*time.Minute, vals)
	p, ok := e.issueOn("orion")
	if !ok {
		t.Fatal("no issue under the rule's > 90 after removal")
	}
	_ = p
	if _, err := e.eng.RemoveOverride(r.ID, "orion", "", "alex"); !errors.Is(err, engine.ErrNotFound) {
		t.Errorf("second removal err = %v", err)
	}
}

func TestRemoveOverrideEvent(t *testing.T) {
	e, r := memEnv(t, "memory_used")
	e.override(r.ID, engine.Override{Node: "orion", Raise: "[VALUE] > 80", Clear: "[VALUE] < 70"})
	e.runAll("memory_used", 11*time.Minute, map[string]string{"orion": "85"})
	if _, ok := e.issueOn("orion"); !ok {
		t.Fatal("no issue under the override")
	}
	if _, err := e.eng.RemoveOverride(r.ID, "orion", "", "alex"); err != nil {
		t.Fatal(err)
	}
	// The rule's > 90 no longer holds at 85, so the issue resolves; its
	// events keep the change.
	all := e.issues(true)
	if len(all) != 1 {
		t.Fatalf("issues = %+v", all)
	}
	got := ruleChanged(all[0])
	want := "alex: Own limit for orion removed: back to raise > 90 for 10m, clear < 80 for 10m"
	if len(got) != 1 || got[0] != want {
		t.Errorf("events = %q", got)
	}
}

func TestOverrideNeedsTheStore(t *testing.T) {
	e := newEnv(t)
	e.eng = engine.New(e.db, e.st, e.clock, stale, nil)
	if err := e.eng.Load(); err != nil {
		t.Fatal(err)
	}
	rs, _ := e.eng.Rules()
	_, err := e.eng.SetOverride(rs[0].ID, engine.Override{Node: "orion", Raise: "[VALUE] > 95"})
	if !errors.Is(err, engine.ErrInvalid) || !strings.Contains(err.Error(), "per-node limits need the store") {
		t.Errorf("err = %v", err)
	}
}

func TestPatchRefusedWhenOverrideBreaks(t *testing.T) {
	e, r := memEnv(t, "memory_used")
	e.override(r.ID, engine.Override{Node: "orion", Clear: "[VALUE] < 85"})
	_, err := e.eng.PatchRule(r.ID, func(x *engine.Rule) error { x.Raise = "[VALUE] > 82"; return nil })
	if !errors.Is(err, engine.ErrInvalid) || !strings.Contains(err.Error(), "orion's own limit would not hold under this change: ") ||
		!strings.HasSuffix(err.Error(), "; change or remove it first") {
		t.Fatalf("err = %v", err)
	}
	rs, _ := e.eng.Rules()
	if rs[0].Raise != "[VALUE] > 90" || len(rs[0].Overrides) != 1 || !rs[0].Overrides[0].Selected {
		t.Errorf("rule = %+v", rs[0])
	}
	// the override is still in force: it clears at 84 (the rule would not)
	e.runAll("memory_used", 11*time.Minute, map[string]string{"orion": "91"})
	if _, ok := e.issueOn("orion"); !ok {
		t.Fatal("no issue at 91")
	}
	e.runAll("memory_used", 11*time.Minute, map[string]string{"orion": "84"})
	if _, ok := e.issueOn("orion"); ok {
		t.Error("issue still open at 84: the override's clear < 85 is not in force")
	}
}

func TestAnnounceIgnoresRawDifferences(t *testing.T) {
	e, r := memEnv(t, "memory_used")
	e.runAll("memory_used", 11*time.Minute, map[string]string{"orion": "95"})
	raw := r
	raw.RaiseFor = "600s"
	e.eng.AnnounceRuleChange(raw, r, "alex")
	p, _ := e.issueOn("orion")
	if got := ruleChanged(p); len(got) != 0 {
		t.Errorf("events = %q", got)
	}
}

func TestIdenticalOverrideResaveAddsNoEvent(t *testing.T) {
	e, r := memEnv(t, "memory_used")
	e.runAll("memory_used", 11*time.Minute, map[string]string{"orion": "91"})
	o := engine.Override{Node: "orion", Raise: "[VALUE] > 89", Clear: "[VALUE] < 85"}
	e.override(r.ID, o)
	e.now = e.now.Add(time.Hour)
	got := e.override(r.ID, o)
	p, ok := e.issueOn("orion")
	if !ok {
		t.Fatal("issue closed although the raise still holds")
	}
	if ev := ruleChanged(p); len(ev) != 1 {
		t.Errorf("events = %q, want only the first save", ev)
	}
	// The save itself still stores who and when.
	if len(got.Overrides) != 1 || !got.Overrides[0].SetAt.Equal(e.now.UTC()) {
		t.Errorf("override = %+v, want setAt %s", got.Overrides, e.now.UTC())
	}
}
