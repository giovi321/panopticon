package api_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
)

// factsRig is an overrideRig-style rig with a Memory usage rule, an outbox
// with mqtt and vault channels, and one open issue on orion at 91 %.
func factsRig(t *testing.T, raise string) (*rig, engine.Rule, int64) {
	t.Helper()
	r := newRig(t, nil)
	for _, x := range decode[[]engine.Rule](t, r.do("GET", "/api/rules", "")) {
		if x.Name != "Memory usage" {
			r.want(r.do("DELETE", "/api/rules/"+itoa(x.ID), ""), 204)
		}
	}
	o, err := channels.New(r.db, []channels.Spec{
		{ID: "mqtt", Type: "mqtt", Enabled: true, Events: []string{"all"}, Channel: &sink{}},
		{ID: "vault", Type: "vault", Enabled: true, Events: []string{"all"}, Channel: &sink{}},
		{ID: "page", Type: "webhook", Enabled: true, Events: []string{"raised"}, Channel: &sink{}},
	}, "https://panopticon.example", channels.DefaultBackoff(), func() time.Time { return r.now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.h = (&api.Server{State: r.st, Now: func() time.Time { return r.now }, Engine: r.eng, DeleteNode: r.db.DeleteNode, Map: r.m, Outbox: o}).Handler()
	r.st.EnsureNode("orion", "host", "t")
	r.st.SetNodeInfo("orion", "orion", "", "t")
	r.st.EnsureNode("nimbus", "host", "t")
	r.st.SetItemMeta("orion", "memory_used", "t", state.Meta{Name: "memory", Unit: "%", Kind: state.KindNumber})
	rules, _ := r.eng.Rules()
	rule := rules[0]
	if raise != "" {
		r.want(r.do("PUT", "/api/rules/"+itoa(rule.ID)+"/overrides/orion", `{"raise":"`+raise+`"}`), 200)
	}
	for i := 0; i <= 30; i++ {
		r.st.Observe(state.Observation{Node: "orion", Key: "memory_used", Source: "t", Raw: "91", At: r.now})
		r.eng.Evaluate()
		r.now = r.now.Add(time.Minute)
	}
	return r, rule, 0
}

func issueDoc(t *testing.T, r *rig) map[string]any {
	t.Helper()
	ps := decode[[]engine.Issue](t, r.do("GET", "/api/issues", ""))
	if len(ps) != 1 {
		t.Fatalf("issues = %+v", ps)
	}
	var doc map[string]any
	w := r.do("GET", "/api/issues/L"+itoa(ps[0].ID), "")
	r.want(w, 200)
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestIssueRuleFacts(t *testing.T) {
	// The override raises to 95, which closes the issue open at 91: raise a
	// new one at 97 under the override, then let the value fall to 91.
	r, rule, _ := factsRig(t, "")
	r.want(r.do("PUT", "/api/rules/"+itoa(rule.ID)+"/overrides/orion", `{"raise":"[VALUE] > 95"}`), 200)
	for i := 0; i <= 30; i++ {
		r.st.Observe(state.Observation{Node: "orion", Key: "memory_used", Source: "t", Raw: "97", At: r.now})
		r.eng.Evaluate()
		r.now = r.now.Add(time.Minute)
	}
	r.st.Observe(state.Observation{Node: "orion", Key: "memory_used", Source: "t", Raw: "91", At: r.now})
	r.eng.Evaluate()
	doc := issueDoc(t, r)
	got := doc["rule"].(map[string]any)
	in := got["inForce"].(map[string]any)
	own := got["ruleLimits"].(map[string]any)
	if in["raise"] != "[VALUE] > 95" || own["raise"] != "[VALUE] > 90" {
		t.Errorf("limits: inForce %v ruleLimits %v", in, own)
	}
	if got["own"].(map[string]any)["node"] != "orion" || got["nodeOverride"] != true || got["numeric"] != true {
		t.Errorf("own/nodeOverride/numeric: %v", got)
	}
	if got["value"] != float64(91) || got["unit"] != "%" || got["matched"] != float64(1) || got["itemsOnNode"] != float64(1) {
		t.Errorf("value/unit/matched/itemsOnNode: %v", got)
	}
	if got["name"] != "Memory usage" || got["type"] != "threshold" || got["deleted"] != false {
		t.Errorf("identity: %v", got)
	}
	routes := got["routes"].(map[string]any)
	if rem, _ := json.Marshal(routes["reminder"]); string(rem) != `["mqtt","vault"]` {
		t.Errorf("routes = %v", routes)
	}
}

func TestIssueRuleDeleted(t *testing.T) {
	r, rule, _ := factsRig(t, "")
	doc := issueDoc(t, r)
	r.want(r.do("DELETE", "/api/rules/"+itoa(rule.ID), ""), 204)
	got := doc
	w := r.do("GET", "/api/issues/L"+itoa(int64(doc["id"].(float64))), "")
	r.want(w, 200)
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(got["rule"])
	if string(b) != `{"deleted":true,"id":`+itoa(rule.ID)+`}` {
		t.Errorf("rule = %s", b)
	}
}

func TestIssueRuleBool(t *testing.T) {
	r, rule, _ := factsRig(t, "")
	r.want(r.do("PATCH", "/api/rules/"+itoa(rule.ID), `{"raise":"[VALUE] == 91","clear":"[VALUE] != 91"}`), 200)
	got := issueDoc(t, r)["rule"].(map[string]any)
	if got["numeric"] != false {
		t.Errorf("numeric = %v", got["numeric"])
	}
}

func TestIssueNodeFacts(t *testing.T) {
	r, _, _ := factsRig(t, "")
	// Two more open issues on orion.
	for _, k := range []string{"swap_used", "fs_usage/root"} {
		r.want(r.do("POST", "/api/rules", `{"name":"`+k+`","selector":{"node":"*","key":"`+k+`"},"raise":"[VALUE] > 50","raiseFor":"0s","clear":"[VALUE] < 20","clearFor":"0s","severity":"warning"}`), 201)
		r.st.SetItemMeta("orion", k, "t", state.Meta{Name: k, Unit: "%", Kind: state.KindNumber})
		r.st.Observe(state.Observation{Node: "orion", Key: k, Source: "t", Raw: "70", At: r.now})
	}
	for i := 0; i < 3; i++ {
		r.eng.Evaluate()
		r.now = r.now.Add(time.Minute)
	}
	ps := decode[[]engine.Issue](t, r.do("GET", "/api/issues", ""))
	if len(ps) != 3 {
		t.Fatalf("issues = %d", len(ps))
	}
	var doc map[string]any
	w := r.do("GET", "/api/issues/L"+itoa(ps[0].ID), "")
	r.want(w, 200)
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc["node"] != "orion" {
		t.Errorf("the issue's own node string is kept: %v", doc["node"])
	}
	nf := doc["nodeFacts"].(map[string]any)
	if nf["openIssues"] != float64(3) || nf["heldUntil"] != nil {
		t.Errorf("nodeFacts = %v", nf)
	}
	others := nf["others"].([]any)
	want := map[string]bool{ps[1].Ref: true, ps[2].Ref: true}
	if len(others) != 2 || !want[others[0].(string)] || !want[others[1].(string)] {
		t.Errorf("others = %v, want %v", others, want)
	}
}

// The hold is read from the node, so a resolved issue on a held node still
// shows it.
func TestNodeFactsHeldUntilFromTheHold(t *testing.T) {
	r, _, _ := factsRig(t, "")
	ps := decode[[]engine.Issue](t, r.do("GET", "/api/issues", ""))
	if len(ps) != 1 {
		t.Fatalf("issues = %d", len(ps))
	}
	for i := 0; i <= 30; i++ { // back under the clear limit long enough to resolve
		r.st.Observe(state.Observation{Node: "orion", Key: "memory_used", Source: "t", Raw: "10", At: r.now})
		r.eng.Evaluate()
		r.now = r.now.Add(time.Minute)
	}
	if open := decode[[]engine.Issue](t, r.do("GET", "/api/issues", "")); len(open) != 0 {
		t.Fatalf("issue still open: %+v", open)
	}
	until := r.now.Add(48 * time.Hour).UTC().Truncate(time.Second)
	r.want(r.do("PUT", "/api/holds/orion", `{"until":"`+until.Format(time.RFC3339)+`","note":"unplugged"}`), 200)
	doc := decode[map[string]any](t, r.do("GET", "/api/issues/L"+itoa(ps[0].ID), ""))
	nf, _ := doc["nodeFacts"].(map[string]any)
	if nf == nil || nf["heldUntil"] != until.Format(time.RFC3339) {
		t.Errorf("nodeFacts = %v, want heldUntil %s", nf, until.Format(time.RFC3339))
	}
}

func TestIssueRuleOmitsStaleValue(t *testing.T) {
	r, _, _ := factsRig(t, "")
	// The agent goes quiet: the item keeps its last number, but it is not current.
	r.now = r.now.Add(3 * time.Hour)
	got := issueDoc(t, r)["rule"].(map[string]any)
	if v, ok := got["value"]; ok && v != nil {
		t.Errorf("stale value shown: %v", v)
	}
	if got["unit"] != "%" {
		t.Errorf("unit = %v", got["unit"])
	}
}
