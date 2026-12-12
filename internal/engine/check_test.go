package engine_test

import (
	"errors"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
)

func checkByNode(t *testing.T, items []engine.CheckItem) map[string]engine.CheckItem {
	t.Helper()
	m := map[string]engine.CheckItem{}
	for _, it := range items {
		m[it.Node] = it
	}
	return m
}

// checkEnv has orion at 91 with an open issue, nimbus at 96 and kestrel
// at 70 without one, and wren stale.
func checkEnv(t *testing.T) (*env, engine.Rule) {
	t.Helper()
	e, r := memEnv(t, "memory_used")
	for _, id := range []string{"kestrel", "wren"} {
		e.st.SetNodeInfo(id, id, "", "test")
		e.st.EnsureNode(id, "host", "test")
	}
	e.runAll("memory_used", 11*time.Minute, map[string]string{"orion": "91", "wren": "50"})
	if _, ok := e.issueOn("orion"); !ok {
		t.Fatal("no issue on orion")
	}
	// wren stops reporting; the others report now.
	e.now = e.now.Add(30 * time.Minute)
	e.feedAll("memory_used", map[string]string{"orion": "91", "nimbus": "96", "kestrel": "70"})
	return e, r
}

func TestCheckVerdicts(t *testing.T) {
	e, r := checkEnv(t)
	draft := r
	draft.Raise, draft.Clear = "[VALUE] > 95", "[VALUE] < 80"
	items, err := e.eng.CheckRule(draft)
	if err != nil {
		t.Fatal(err)
	}
	by := checkByNode(t, items)
	want := map[string][2]string{
		"orion":   {"would_resolve", "would resolve at once: above 95 no longer holds"},
		"nimbus":  {"would_open", "would open after 10m above 95"},
		"kestrel": {"stays_clear", "stays clear"},
		"wren":    {"no_value", "no current value"},
	}
	for node, w := range want {
		got, ok := by[node]
		if !ok {
			t.Errorf("%s: no item", node)
			continue
		}
		if got.Verdict != w[0] || got.Text != w[1] {
			t.Errorf("%s: %s %q, want %s %q", node, got.Verdict, got.Text, w[0], w[1])
		}
	}
	if by["orion"].Issue == nil || by["orion"].Issue.State != engine.StateOpen {
		t.Errorf("orion issue = %+v", by["orion"].Issue)
	}
	if by["nimbus"].Issue != nil || by["nimbus"].Value == nil || *by["nimbus"].Value != 96 {
		t.Errorf("nimbus = %+v", by["nimbus"])
	}
	if by["wren"].Value != nil {
		t.Errorf("wren value = %v", *by["wren"].Value)
	}
}

func TestCheckOtherVerdicts(t *testing.T) {
	e, r := checkEnv(t)
	draft := r
	draft.Raise, draft.Clear, draft.RaiseFor = "[VALUE] > 95", "[VALUE] < 92", "0s"
	items, err := e.eng.CheckRule(draft)
	if err != nil {
		t.Fatal(err)
	}
	by := checkByNode(t, items)
	if g := by["orion"]; g.Verdict != "would_resolve" || g.Text != "would resolve at once: above 95 no longer holds" {
		t.Errorf("orion = %s %q", g.Verdict, g.Text)
	}
	if g := by["nimbus"]; g.Verdict != "would_open" || g.Text != "would open now above 95" {
		t.Errorf("nimbus = %s %q", g.Verdict, g.Text)
	}
	draft.Raise, draft.Clear, draft.RaiseFor, draft.Worse = "[VALUE] > 90", "[VALUE] < 80", "10m", "[VALUE] > 90.5"
	draft.WorseFor = ""
	items, err = e.eng.CheckRule(draft)
	if err != nil {
		t.Fatal(err)
	}
	if g := checkByNode(t, items)["orion"]; g.Verdict != "would_worsen" || g.Text != "would turn critical after 10m above 90.5" {
		t.Errorf("orion = %s %q", g.Verdict, g.Text)
	}
	draft.Worse = ""
	items, _ = e.eng.CheckRule(draft)
	if g := checkByNode(t, items)["orion"]; g.Verdict != "stays_open" || g.Text != "stays open: 91 is past the raise limit" {
		t.Errorf("orion = %s %q", g.Verdict, g.Text)
	}
}

func TestCheckOwnOverride(t *testing.T) {
	e, r := checkEnv(t)
	e.override(r.ID, engine.Override{Node: "orion", Raise: "[VALUE] > 95"})
	// The own limit closed orion's issue at 91; let it raise at 96 under the
	// limit, then fall back to 91.
	e.runAll("memory_used", 11*time.Minute, map[string]string{"orion": "96"})
	if _, ok := e.issueOn("orion"); !ok {
		t.Fatal("no issue at 96 under the own limit")
	}
	e.feedAll("memory_used", map[string]string{"orion": "91", "nimbus": "96", "kestrel": "70"})
	draft := r
	draft.Raise = "[VALUE] > 85"
	draft.Overrides = []engine.Override{{Node: "orion", Raise: "[VALUE] > 95"}}
	items, err := e.eng.CheckRule(draft)
	if err != nil {
		t.Fatal(err)
	}
	by := checkByNode(t, items)
	g := by["orion"]
	if !g.Own || g.Verdict != "stays_open" || g.Text != "stays open: 91 is between the limits" {
		t.Errorf("orion = own %v %s %q", g.Own, g.Verdict, g.Text)
	}
	if by["nimbus"].Own || by["nimbus"].Verdict != "would_open" {
		t.Errorf("nimbus = %+v", by["nimbus"])
	}
}

func TestCheckAvailability(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	e.rule(engine.Rule{Name: "Unreachable", Type: engine.TypeAvailability, RaiseFor: "2m", ClearFor: "1m"})
	e.st.SetAvailability("orion", "test", false)
	e.eng.Evaluate()
	rs, err := e.eng.Rules()
	if err != nil || len(rs) != 1 {
		t.Fatal(rs, err)
	}
	items, err := e.eng.CheckRule(rs[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("items = %+v", items)
	}
	g := items[0]
	if g.Value != nil || g.State != "down" {
		t.Errorf("item = %+v", g)
	}
	// No issue yet: the 2m raise has not run out, but the verdict ignores the clock.
	if g.Issue != nil || (g.Verdict != "would_open" || g.Text != "would open after 2m down") {
		t.Errorf("verdict = %s %q", g.Verdict, g.Text)
	}
}

func TestCheckBoolRule(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	r := e.rule(engine.Rule{Name: "Failed", Selector: engine.Selector{Key: "ok"},
		Raise: "[VALUE] == 1", RaiseFor: "1m", Clear: "[VALUE] == 0", ClearFor: "1m"})
	e.st.SetItemMeta("orion", "ok", "test", state.Meta{Name: "ok", Kind: state.KindBool})
	e.feed("orion", "ok", "true")
	e.eng.Evaluate()
	for i := 0; i < 6; i++ {
		e.now = e.now.Add(15 * time.Second)
		e.feed("orion", "ok", "true")
		e.eng.Evaluate()
	}
	if _, ok := e.issueOn("orion"); !ok {
		t.Fatal("no issue")
	}
	items, err := e.eng.CheckRule(r)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Verdict != "stays_open" {
		t.Errorf("items = %+v", items)
	}
}

func TestCheckRefusesBadDraft(t *testing.T) {
	e, r := checkEnv(t)
	r.Raise = "nonsense"
	if _, err := e.eng.CheckRule(r); !errors.Is(err, engine.ErrInvalid) {
		t.Errorf("err = %v", err)
	}
}

func TestMatchedCountsNodesThatReportTheItem(t *testing.T) {
	e, r := checkEnv(t)
	// A node the selector matches that never reports memory_used.
	e.st.SetNodeInfo("heron5", "heron5", "", "test")
	e.st.EnsureNode("heron5", "host", "test")
	if got := e.eng.MatchedNodes(r); got != 4 {
		t.Errorf("threshold matched = %d, want 4 (heron5 reports nothing)", got)
	}
	// An availability rule matches by selector alone.
	r.Type = engine.TypeAvailability
	if got := e.eng.MatchedNodes(r); got != 5 {
		t.Errorf("availability matched = %d, want 5", got)
	}
}

func TestItemFresh(t *testing.T) {
	e, r := checkEnv(t)
	byNode := map[string]state.Item{}
	for _, it := range e.st.Items("") {
		if it.Key == "memory_used" {
			byNode[it.Node] = it
		}
	}
	if !e.eng.ItemFresh(r, byNode["orion"]) {
		t.Error("orion reported now: want fresh")
	}
	if e.eng.ItemFresh(r, byNode["wren"]) {
		t.Error("wren silent for 30m: want stale")
	}
	// The rule's own stale time wins over the node's.
	long := r
	long.StaleAfter = "2h"
	if !e.eng.ItemFresh(long, byNode["wren"]) {
		t.Error("staleAfter 2h: wren want fresh")
	}
	if e.eng.ItemFresh(r, state.Item{Node: "nowhere", Key: "memory_used"}) {
		t.Error("unknown node: want not fresh")
	}
}

func TestCheckClearOnlyDraftStaysOpen(t *testing.T) {
	e, r := memEnv(t, "memory_used")
	e.runAll("memory_used", 11*time.Minute, map[string]string{"orion": "91"})
	e.runAll("memory_used", time.Minute, map[string]string{"orion": "88"})
	draft := r
	draft.Clear = "[VALUE] < 70"
	items, err := e.eng.CheckRule(draft)
	if err != nil {
		t.Fatal(err)
	}
	if g := checkByNode(t, items)["orion"]; g.Verdict != "stays_open" || g.Text != "stays open: 88 is between the limits" {
		t.Errorf("orion = %s %q", g.Verdict, g.Text)
	}
	draft = r
	draft.Raise = "[VALUE]>90.0" // the same condition written differently
	items, _ = e.eng.CheckRule(draft)
	if g := checkByNode(t, items)["orion"]; g.Verdict != "stays_open" {
		t.Errorf("cosmetic draft = %s %q", g.Verdict, g.Text)
	}
}
