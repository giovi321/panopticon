package api_test

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/history"
	"github.com/giovi321/panopticon/internal/ruletest"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

// ruleTestRig is the API rig with the own history as the only source.
func ruleTestRig(t *testing.T) *rig {
	r := newRig(t, nil)
	now := func() time.Time { return r.now }
	srv := &api.Server{State: r.st, Now: now, Engine: r.eng, DeleteNode: r.db.DeleteNode, Map: r.m,
		RuleTest: &ruletest.Tester{State: r.st, Fetch: &history.Fetcher{Sources: []history.Source{&history.Own{R: r.db, SampleEvery: 5 * time.Minute}}},
			StaleAfter: 5 * time.Minute, Now: now}}
	r.h = srv.Handler()

	// orion / root: 80 % for a day, 93 % from 6 days ago for two hours
	// (sampled every 5 minutes, as the recorder writes it), then 80 % again.
	v := 80.0
	r.st.Observe(state.Observation{Node: "orion", Key: "fs_usage/root", Source: "server-status", Raw: "80", At: r.now})
	r.st.SetItemMeta("orion", "fs_usage/root", "server-status", state.Meta{Name: "Filesystem / usage", Unit: "%", Kind: state.KindNumber})
	var rows []store.HistoryRow
	start := r.now.Add(-7 * 24 * time.Hour)
	high := r.now.Add(-6 * 24 * time.Hour)
	for at := start; !at.After(r.now); at = at.Add(5 * time.Minute) {
		x := v
		if !at.Before(high) && at.Before(high.Add(2*time.Hour)) {
			x = 93
		}
		rows = append(rows, store.HistoryRow{Item: "orion/fs_usage/root", At: at, Num: &x})
	}
	if err := r.db.AppendHistory(rows); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRuleTestEndpointReplaysWithoutSideEffects(t *testing.T) {
	r := ruleTestRig(t)
	rules := decode[[]engine.Rule](t, r.do("GET", "/api/rules", ""))
	var diskID int64
	for _, x := range rules {
		if x.Name == "Disk usage" {
			diskID = x.ID
		}
	}
	if diskID == 0 {
		t.Fatal("no seeded disk rule")
	}
	w := r.do("POST", "/api/rules/"+strconv.FormatInt(diskID, 10)+"/test", "")
	r.want(w, http.StatusOK)
	res := decode[ruletest.Result](t, w)
	if res.Rule.ID != diskID || res.Matched != 1 || res.Sources[history.SourceOwn] != 1 || res.Requested != "auto" || res.Items[0].Source != "own" {
		t.Fatalf("result %+v", res)
	}
	if !res.From.Equal(r.now.Add(-7*24*time.Hour)) || !res.To.Equal(r.now) {
		t.Fatalf("span %s..%s", res.From, res.To)
	}
	if len(res.Issues) != 1 {
		t.Fatalf("issues %+v", res.Issues)
	}
	high := r.now.Add(-6 * 24 * time.Hour)
	pr := res.Issues[0]
	// Raise > 90 for 5m; clear < 85 for 5m.
	if !pr.Opened.Equal(high.Add(5*time.Minute)) || *pr.OpenedValue != 93 {
		t.Fatalf("opened %s at %v, want %s", pr.Opened, pr.OpenedValue, high.Add(5*time.Minute))
	}
	if !pr.Closed.Equal(high.Add(2*time.Hour+5*time.Minute)) || *pr.ClosedValue != 80 {
		t.Fatalf("closed %s at %v, want %s", pr.Closed, pr.ClosedValue, high.Add(2*time.Hour+5*time.Minute))
	}

	// The edited rule from the body is tested instead of the stored one:
	// raising at 95 finds nothing.
	w = r.do("POST", "/api/rules/"+strconv.FormatInt(diskID, 10)+"/test",
		`{"rule":{"name":"Disk usage","selector":{"node":"*","key":"fs_usage/*"},"raise":"[VALUE] > 95","raiseFor":"5m","clear":"[VALUE] < 85","clearFor":"5m"},"days":7}`)
	r.want(w, http.StatusOK)
	if res := decode[ruletest.Result](t, w); len(res.Issues) != 0 || res.Rule.Raise != "[VALUE] > 95" {
		t.Fatalf("edited rule: %+v", res)
	}

	// An unsaved rule without a name.
	w = r.do("POST", "/api/rules/test", `{"rule":{"selector":{"key":"fs_usage/root"},"raise":"[VALUE] > 92","raiseFor":"1h","clear":"[VALUE] < 85"},"days":7}`)
	r.want(w, http.StatusOK)
	if res := decode[ruletest.Result](t, w); len(res.Issues) != 1 || !res.Issues[0].Opened.Equal(high.Add(time.Hour)) {
		t.Fatalf("unsaved rule: %+v", res.Issues)
	}

	// Nothing reached the live engine or the database.
	for _, all := range []bool{false, true} {
		ps, err := r.db.Issues(all)
		if err != nil || len(ps) != 0 {
			t.Fatalf("stored issues %+v, %v", ps, err)
		}
	}
	if ps, _ := r.eng.Issues(true); len(ps) != 0 {
		t.Fatalf("live engine issues %+v", ps)
	}
	if rs, _ := r.eng.Rules(); len(rs) != len(rules) {
		t.Fatalf("rules changed: %d, was %d", len(rs), len(rules))
	}
}

func TestRuleTestEndpointErrors(t *testing.T) {
	r := ruleTestRig(t)
	r.want(r.do("POST", "/api/rules/999/test", ""), http.StatusNotFound)
	r.want(r.do("POST", "/api/rules/test", ""), http.StatusBadRequest)
	r.want(r.do("POST", "/api/rules/test", `{"rule":{"name":"x","type":"availability"}}`), http.StatusBadRequest)
	r.want(r.do("POST", "/api/rules/test", `{"rule":{"name":"x","selector":{"key":"a"},"raise":"[VALUE] > 1","clear":"[VALUE] < 1"},"days":30}`), http.StatusBadRequest)
	r.want(r.do("POST", "/api/rules/test", `{"rule":{"name":"x","selector":{"key":"a"},"raise":"bad","clear":"[VALUE] < 1"}}`), http.StatusBadRequest)

	r.want(r.do("POST", "/api/rules/test", `{"rule":{"name":"x","selector":{"key":"a"},"raise":"[VALUE] > 1","clear":"[VALUE] < 1"},"source":"openobserve"}`), http.StatusBadRequest)
	src := decode[struct {
		Enabled bool
		Order   []string
	}](t, r.do("GET", "/api/history/sources", ""))
	if !src.Enabled || len(src.Order) != 1 || src.Order[0] != "own" {
		t.Fatalf("sources %+v", src)
	}

	// Without a history source the tests are off.
	off := newRig(t, nil)
	r.want(off.do("POST", "/api/rules/test", `{"rule":{"name":"x"}}`), http.StatusServiceUnavailable)
}

// A draft that breaks a stored, in-force override is refused by the check and
// the test with the reason Save gives.
func TestDraftBreakingOverrideRefused(t *testing.T) {
	r := ruleTestRig(t)
	rules := decode[[]engine.Rule](t, r.do("GET", "/api/rules", ""))
	var id int64
	for _, x := range rules {
		if x.Name == "Disk usage" {
			id = x.ID
		}
	}
	base := "/api/rules/" + strconv.FormatInt(id, 10)
	r.want(r.do("PUT", base+"/overrides/orion", `{"clear":"[VALUE] < 88"}`), http.StatusOK)
	const msg = "orion's own limit would not hold under this change"
	for _, path := range []string{"/check", "/test"} {
		w := r.do("POST", base+path, `{"rule":{"raise":"[VALUE] > 87"}}`)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), msg) {
			t.Errorf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	// Save refuses the same change.
	if w := r.do("PATCH", base, `{"raise":"[VALUE] > 87"}`); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), msg) {
		t.Errorf("patch: %d %s", w.Code, w.Body.String())
	}
	// A draft that replaces the broken override is not refused.
	r.want(r.do("POST", base+"/check", `{"rule":{"raise":"[VALUE] > 87"},"override":{"node":"orion","clear":"[VALUE] < 80"}}`), http.StatusOK)
}

// /test overlays the fields sent over the stored rule, as /check does.
func TestRuleTestOverlaysStoredRule(t *testing.T) {
	r := ruleTestRig(t)
	rules := decode[[]engine.Rule](t, r.do("GET", "/api/rules", ""))
	var id int64
	for _, x := range rules {
		if x.Name == "Disk usage" {
			id = x.ID
		}
	}
	w := r.do("POST", "/api/rules/"+strconv.FormatInt(id, 10)+"/test", `{"rule":{"raise":"[VALUE] > 95"}}`)
	r.want(w, http.StatusOK)
	res := decode[ruletest.Result](t, w)
	if res.Rule.Raise != "[VALUE] > 95" || res.Rule.Clear != "[VALUE] < 85" || res.Rule.Selector.Key != "fs_usage/*" || res.Matched != 1 {
		t.Fatalf("rule = %+v matched %d", res.Rule, res.Matched)
	}
}
