package ruleops_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/history"
	"github.com/giovi321/panopticon/internal/ruleops"
	"github.com/giovi321/panopticon/internal/ruletest"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

func TestPatchAnnounces(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	st := state.New(clock, 5*time.Minute)
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	eng := engine.New(db, st, clock, 5*time.Minute, nil)
	eng.SetOverrideRepo(db)
	if err := eng.Load(); err != nil {
		t.Fatal(err)
	}
	st.SetNodeInfo("orion", "orion", "", "test")
	st.EnsureNode("orion", "host", "test")
	st.SetItemMeta("orion", "memory_used", "test", state.Meta{Name: "memory", Unit: "%", Kind: state.KindNumber})
	rule, err := eng.CreateRule(engine.Rule{Name: "Memory usage", Enabled: true, Selector: engine.Selector{Key: "memory_used"},
		Raise: "[VALUE] > 90", RaiseFor: "1m", Clear: "[VALUE] < 80", ClearFor: "1m", Severity: engine.SevWarning})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		st.Observe(state.Observation{Node: "orion", Key: "memory_used", Source: "test", Raw: "97", At: now})
		eng.Evaluate()
		now = now.Add(time.Minute)
	}
	ops := &ruleops.Ops{Engine: eng, Now: clock}
	if _, err := ops.Patch(rule.ID, json.RawMessage(`{"raise":"[VALUE] > 95"}`), "alex"); err != nil {
		t.Fatal(err)
	}
	ps, err := eng.Issues(false)
	if err != nil || len(ps) != 1 {
		t.Fatalf("issues = %+v, %v", ps, err)
	}
	found := false
	for _, ev := range ps[0].Events {
		if ev.Kind == engine.EvRuleChanged && ev.Who == "alex" && strings.HasPrefix(ev.Text, "Rule changed for every node: raise > 95") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no every-node event: %+v", ps[0].Events)
	}
}

// checkRig has a memory rule (raise > 90 for 10m, clear < 80) over orion
// at 91 with an open issue, and nimbus at 70.
func checkRig(t *testing.T) (*ruleops.Ops, *engine.Engine, *state.State, engine.Rule, func() time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	st := state.New(clock, time.Hour)
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	eng := engine.New(db, st, clock, time.Hour, nil)
	eng.SetOverrideRepo(db)
	if err := eng.Load(); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"orion", "nimbus"} {
		st.SetNodeInfo(id, id, "", "test")
		st.EnsureNode(id, "host", "test")
		st.SetItemMeta(id, "memory_used", "test", state.Meta{Name: "memory", Unit: "%", Kind: state.KindNumber})
	}
	rule, err := eng.CreateRule(engine.Rule{Name: "Memory usage", Enabled: true, Selector: engine.Selector{Key: "memory_used"},
		Raise: "[VALUE] > 90", RaiseFor: "1m", Clear: "[VALUE] < 80", ClearFor: "1m", Severity: engine.SevWarning})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		st.Observe(state.Observation{Node: "orion", Key: "memory_used", Source: "test", Raw: "91", At: now})
		st.Observe(state.Observation{Node: "nimbus", Key: "memory_used", Source: "test", Raw: "70", At: now})
		eng.Evaluate()
		now = now.Add(time.Minute)
	}
	if ps, _ := eng.Issues(false); len(ps) != 1 {
		t.Fatalf("issues = %+v", ps)
	}
	return &ruleops.Ops{Engine: eng, Now: clock}, eng, st, rule, clock
}

func decodeCheck(t *testing.T, body string) ruleops.CheckRequest {
	t.Helper()
	var req ruleops.CheckRequest
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatal(err)
	}
	return req
}

func TestCheckSummary(t *testing.T) {
	ops, eng, st, rule, clock := checkRig(t)
	ps, _ := eng.Issues(false)
	ref := ps[0].Ref
	// The draft clears orion's own issue (clear < 95): only the owner's issue changes.
	res, err := ops.Check(rule.ID, decodeCheck(t, `{"rule":{"raise":"[VALUE] > 97","clear":"[VALUE] < 95"},"issue":"`+ref+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	if res.Summary != "No other issue opens or closes" || len(res.Closes) != 1 || res.Closes[0] != ref {
		t.Errorf("summary %q closes %v", res.Summary, res.Closes)
	}
	if res.Matched != 2 || res.Above != 0 {
		t.Errorf("matched %d above %d", res.Matched, res.Above)
	}
	// Without the issue named, the close is listed.
	res, _ = ops.Check(rule.ID, decodeCheck(t, `{"rule":{"raise":"[VALUE] > 97","clear":"[VALUE] < 95"}}`))
	if res.Summary != "Closes "+ref+" on orion." {
		t.Errorf("summary %q", res.Summary)
	}
	// nimbus rises to 92: a draft raise of > 85 opens it.
	st.Observe(state.Observation{Node: "nimbus", Key: "memory_used", Source: "test", Raw: "92", At: clock()})
	res, err = ops.Check(rule.ID, decodeCheck(t, `{"rule":{"raise":"[VALUE] > 85"},"issue":"`+ref+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	if res.Summary != "Opens on nimbus." || len(res.Opens) != 1 || res.Opens[0] != "nimbus" || res.Above != 2 {
		t.Errorf("summary %q opens %v above %d", res.Summary, res.Opens, res.Above)
	}
}

func TestCheckDraftOverride(t *testing.T) {
	ops, _, _, rule, _ := checkRig(t)
	res, err := ops.Check(rule.ID, decodeCheck(t, `{"override":{"node":"orion","raise":"[VALUE] > 95","clear":"[VALUE] < 90"}}`))
	if err != nil {
		t.Fatal(err)
	}
	var own bool
	for _, it := range res.Items {
		if it.Node == "orion" {
			own = it.Own
		}
	}
	if !own {
		t.Errorf("orion not own: %+v", res.Items)
	}
	for body, what := range map[string]string{
		`{"override":{"node":"heron9","raise":"[VALUE] > 95"}}`:                          "node not selected",
		`{"override":{"node":"orion","raise":"[VALUE] > 90","clear":"[VALUE] < 95"}}`: "clear above raise",
		`{"rule":{"raise":"nonsense"}}`:                                                  "bad condition",
	} {
		if _, err := ops.Check(rule.ID, decodeCheck(t, body)); !errors.Is(err, engine.ErrInvalid) {
			t.Errorf("%s: err = %v", what, err)
		}
	}
	if _, err := ops.Check(999, decodeCheck(t, `{}`)); !errors.Is(err, engine.ErrNotFound) {
		t.Errorf("unknown rule: err = %v", err)
	}
}

func TestCheckStoresNothing(t *testing.T) {
	ops, eng, _, rule, _ := checkRig(t)
	before, _ := eng.Rules()
	b0, _ := json.Marshal(before)
	issuesBefore, _ := eng.Issues(true)
	if _, err := ops.Check(rule.ID, decodeCheck(t, `{"rule":{"raise":"[VALUE] > 99"},"override":{"node":"orion","raise":"[VALUE] > 95"}}`)); err != nil {
		t.Fatal(err)
	}
	after, _ := eng.Rules()
	b1, _ := json.Marshal(after)
	if string(b0) != string(b1) {
		t.Errorf("rules changed:\n%s\n%s", b0, b1)
	}
	if ia, _ := eng.Issues(true); len(ia) != len(issuesBefore) || len(ia[0].Events) != len(issuesBefore[0].Events) {
		t.Errorf("issues changed")
	}
}

type flatHistory struct{ v float64 }

func (flatHistory) Configured() []string { return []string{history.SourceHA} }

func (f flatHistory) Fetch(_ context.Context, items []history.ItemRef, from, _ time.Time, _ string) ([]history.Series, []string) {
	out := make([]history.Series, len(items))
	for i, ref := range items {
		v := f.v
		out[i] = history.Series{Item: ref.ID, Source: history.SourceHA, Points: []history.Point{{At: from.Add(-time.Hour), Num: &v}}}
	}
	return out, nil
}

func TestHistoryTestWithOverride(t *testing.T) {
	ops, _, st, rule, clock := checkRig(t)
	ops.Tester = &ruletest.Tester{State: st, Fetch: flatHistory{v: 91}, StaleAfter: time.Hour, Now: clock}
	res, err := ops.TestStored(context.Background(), rule.ID, ruleops.TestRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var on91 int
	for _, is := range res.Issues {
		if is.Node == "orion" {
			on91++
		}
	}
	if on91 != 1 {
		t.Fatalf("no override: issues on orion = %d (%+v)", on91, res.Issues)
	}
	var req ruleops.TestRequest
	if err := json.Unmarshal([]byte(`{"override":{"node":"orion","raise":"[VALUE] > 95"}}`), &req); err != nil {
		t.Fatal(err)
	}
	res, err = ops.TestStored(context.Background(), rule.ID, req)
	if err != nil {
		t.Fatal(err)
	}
	for _, is := range res.Issues {
		if is.Node == "orion" {
			t.Errorf("issue on orion under its own > 95: %+v", is)
		}
	}
	// Removing the stored override in the draft brings the rule back.
	if _, err := ops.SetOverride(rule.ID, "orion", json.RawMessage(`{"raise":"[VALUE] > 95"}`), "me", "web"); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{"removeOverrides":[{"node":"orion"}]}`), &req); err != nil {
		t.Fatal(err)
	}
	req.Override = nil
	res, err = ops.TestStored(context.Background(), rule.ID, req)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, is := range res.Issues {
		if is.Node == "orion" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("override removed in the draft: issues = %d", n)
	}
}

func TestCheckAndHistoryShareStoredOverrides(t *testing.T) {
	ops, _, st, rule, clock := checkRig(t)
	ops.Tester = &ruletest.Tester{State: st, Fetch: flatHistory{v: 91}, StaleAfter: time.Hour, Now: clock}
	if _, err := ops.SetOverride(rule.ID, "nimbus", json.RawMessage(`{"raise":"[VALUE] > 95"}`), "me", "web"); err != nil {
		t.Fatal(err)
	}
	const draft = `"override":{"node":"orion","raise":"[VALUE] > 97"}`
	res, err := ops.Check(rule.ID, decodeCheck(t, `{"rule":{"raise":"[VALUE] > 88"},`+draft+`}`))
	if err != nil {
		t.Fatal(err)
	}
	own := map[string]bool{}
	for _, it := range res.Items {
		own[it.Node] = it.Own
	}
	if !own["orion"] || !own["nimbus"] {
		t.Errorf("check own = %v", own)
	}
	var req ruleops.TestRequest
	body := `{"rule":{"name":"Memory usage","selector":{"key":"memory_used"},"raise":"[VALUE] > 88","raiseFor":"1m","clear":"[VALUE] < 80","clearFor":"1m"},` + draft + `}`
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatal(err)
	}
	hist, err := ops.TestStored(context.Background(), rule.ID, req)
	if err != nil {
		t.Fatal(err)
	}
	for _, is := range hist.Issues {
		t.Errorf("issue on %s: both nodes have own limits above 91", is.Node)
	}
}

func TestCheckOpensNamesKeyOnlyForSeveralItems(t *testing.T) {
	ops, _, st, rule, clock := checkRig(t)
	st.SetItemMeta("nimbus", "memory_cache", "test", state.Meta{Name: "cache", Unit: "%", Kind: state.KindNumber})
	st.Observe(state.Observation{Node: "nimbus", Key: "memory_cache", Source: "test", Raw: "96", At: clock()})
	res, err := ops.Check(rule.ID, decodeCheck(t, `{"rule":{"selector":{"key":"memory_*"},"raise":"[VALUE] > 85"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Opens) != 1 || res.Opens[0] != "nimbus memory_cache" || res.Summary != "Opens on nimbus memory_cache." {
		t.Errorf("opens %v summary %q", res.Opens, res.Summary)
	}
}

func TestCheckRefusesBadIssueRefAndAvailabilityRaise(t *testing.T) {
	ops, eng, _, rule, _ := checkRig(t)
	if _, err := ops.Check(rule.ID, decodeCheck(t, `{"issue":"banana"}`)); !errors.Is(err, engine.ErrInvalid) {
		t.Errorf("issue: err = %v", err)
	}
	av, err := eng.CreateRule(engine.Rule{Name: "Unreachable", Type: engine.TypeAvailability, Enabled: true, RaiseFor: "2m", ClearFor: "1m"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ops.Check(av.ID, decodeCheck(t, `{"override":{"node":"orion","raise":"[VALUE] > 95"}}`)); !errors.Is(err, engine.ErrInvalid) {
		t.Errorf("availability raise: err = %v", err)
	}
	if _, err := ops.Check(av.ID, decodeCheck(t, `{"override":{"node":"orion","raiseFor":"5m"}}`)); err != nil {
		t.Errorf("availability raiseFor: %v", err)
	}
}
