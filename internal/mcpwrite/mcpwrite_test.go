package mcpwrite_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/bindings"
	"github.com/giovi321/panopticon/internal/dashboard"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/history"
	"github.com/giovi321/panopticon/internal/mcp"
	"github.com/giovi321/panopticon/internal/mcpwrite"
	"github.com/giovi321/panopticon/internal/ruleops"
	"github.com/giovi321/panopticon/internal/ruletest"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/tracker"
	"github.com/giovi321/panopticon/internal/triage"
)

type rig struct {
	t        *testing.T
	now      time.Time
	st       *state.State
	db       *store.Store
	eng      *engine.Engine
	ts       *httptest.Server
	user     string
	acked    []int64
	reserved []string
	mu       sync.Mutex
	clockMu  sync.RWMutex
	nodeID   string
}

func newRig(t *testing.T, write bool) *rig { return newRigWith(t, write, nil) }

// newRigWith is newRig with a hook that adds dependencies to the write
// toolset before the server starts.
func newRigWith(t *testing.T, write bool, extra func(r *rig, ts *mcpwrite.Toolset)) *rig {
	t.Helper()
	r := &rig{t: t, now: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC), user: "ops-laptop"}
	now := r.clock
	r.st = state.New(now, 5*time.Minute)
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	r.db = db
	r.eng = engine.New(db, r.st, now, 5*time.Minute, nil)
	r.eng.SetOverrideRepo(db)
	if err := r.eng.Load(); err != nil {
		t.Fatal(err)
	}
	reg := bindings.NewRegistry()
	if err := reg.Register(bindings.AgentHosts{St: r.st}); err != nil {
		t.Fatal(err)
	}
	bsvc := bindings.New(db, r.st, reg, now, nil)
	if err := bsvc.Load(); err != nil {
		t.Fatal(err)
	}
	r.st.PutNode(state.Node{ID: "orion", Name: "ORION", Kind: "host", Origin: state.OriginManual})
	r.st.PutNode(state.Node{ID: "nextcloud", Name: "Nextcloud", Kind: "service", Origin: state.OriginManual})
	r.st.Observe(state.Observation{Node: "orion", Key: "cpu_usage", Source: "mqtt", Raw: "12", At: r.now})
	r.st.SetItemMeta("orion", "cpu_usage", "mqtt", state.Meta{Name: "CPU", Unit: "%", Kind: state.KindNumber})

	srv := &mcp.Server{Tools: &triage.Toolbox{Src: triage.Sources{Issues: r.eng, State: r.st}}, Version: "test"}
	if write {
		ts := &mcpwrite.Toolset{
			Dashboards: &dashboard.Service{Store: db, Now: now},
			Rules:      &ruleops.Ops{Engine: r.eng, Now: now, KnownChannel: func(id string) bool { return id == "telegram" }},
			Engine:     r.eng, State: r.st, Bindings: bsvc, Audit: db, Now: now,
			AfterDecision: func(id int64) { r.acked = append(r.acked, id) },
			Reserve: func(a string, seen int) (tracker.Reservation, error) {
				r.reserved = append(r.reserved, fmt.Sprintf("%s/%d", a, seen))
				return tracker.Reservation{Number: 251 + len(r.reserved) - 1, Actor: a, ReservedAt: r.clock(), ExpiresAt: r.clock().Add(tracker.ReserveFor)}, nil
			},
		}
		if extra != nil {
			extra(r, ts)
		}
		srv.Write = ts
	}
	h := http.Handler(srv)
	r.ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if r.user != "" {
			req = req.WithContext(auth.WithUser(req.Context(), &auth.User{Name: r.user, Method: "token"}))
		}
		h.ServeHTTP(w, req)
	}))
	t.Cleanup(r.ts.Close)
	return r
}

func (r *rig) rpc(body string) map[string]any {
	r.t.Helper()
	resp, err := http.Post(r.ts.URL, "application/json", strings.NewReader(body))
	if err != nil {
		r.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return out
}

// call returns the tool's text and whether it was an error.
func (r *rig) call(name, args string) (string, bool) {
	r.t.Helper()
	out := r.rpc(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + name + `","arguments":` + args + `}}`)
	if out["error"] != nil {
		return out["error"].(map[string]any)["message"].(string), true
	}
	res := out["result"].(map[string]any)
	return res["content"].([]any)[0].(map[string]any)["text"].(string), res["isError"].(bool)
}

func (r *rig) ok(name, args string) string {
	r.t.Helper()
	text, isErr := r.call(name, args)
	if isErr {
		r.t.Fatalf("%s %s: %s", name, args, text)
	}
	return text
}

func (r *rig) refused(name, args, want string) {
	r.t.Helper()
	text, isErr := r.call(name, args)
	if !isErr || !strings.Contains(text, want) {
		r.t.Fatalf("%s %s: error %v, text %q, want %q", name, args, isErr, text, want)
	}
}

func (r *rig) audit() []store.MCPAuditRow {
	rows, err := r.db.MCPAudit(100)
	if err != nil {
		r.t.Fatal(err)
	}
	return rows
}

func toolMap(r *rig) map[string]map[string]any {
	out := r.rpc(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	m := map[string]map[string]any{}
	for _, x := range out["result"].(map[string]any)["tools"].([]any) {
		tl := x.(map[string]any)
		m[tl["name"].(string)] = tl
	}
	return m
}

func TestListShowsReadToolsOnlyWithoutTheWriteToolset(t *testing.T) {
	ro := toolMap(newRig(t, false))
	if len(ro) == 0 || ro["list_issues"] == nil || ro["apply_dashboard_layout"] != nil || ro["create_rule"] != nil {
		t.Fatalf("read-only server lists %d tools: %v", len(ro), ro["create_rule"])
	}
	for n, tl := range ro {
		if tl["annotations"].(map[string]any)["readOnlyHint"] != true {
			t.Errorf("%s is not readOnlyHint", n)
		}
	}
	r := newRig(t, false)
	text, isErr := r.call("create_rule", `{}`)
	if isErr && !strings.Contains(text, "unknown tool") {
		t.Fatalf("%s", text)
	}
	if !isErr {
		t.Fatal("write tool answered on a read-only server")
	}
}

func TestListShowsBothAndAnnotatesWrites(t *testing.T) {
	rw := toolMap(newRig(t, true))
	if rw["list_issues"] == nil || rw["apply_dashboard_layout"] == nil {
		t.Fatal("read and write tools expected")
	}
	destructive := map[string]bool{"ignore_issue": true, "remove_dashboard_card": true, "delete_dashboard_page": true, "delete_rule": true, "unbind_node": true, "set_rule_override": true, "remove_rule_override": true}
	writes := 0
	for n, tl := range rw {
		a := tl["annotations"].(map[string]any)
		if a["readOnlyHint"] == false {
			writes++
			if a["destructiveHint"] != destructive[n] {
				t.Errorf("%s: destructiveHint %v", n, a["destructiveHint"])
			}
			if destructive[n] != strings.HasPrefix(tl["description"].(string), "Destructive:") {
				t.Errorf("%s: description %q", n, tl["description"])
			}
		} else if destructive[n] {
			t.Errorf("%s should write", n)
		}
	}
	if writes != 26 {
		t.Errorf("%d write tools", writes)
	}
}

func TestDashboardPagesTools(t *testing.T) {
	r := newRig(t, true)
	if out := r.ok("create_dashboard_page", `{"name":"Rack"}`); !strings.Contains(out, `"id": "rack"`) {
		t.Fatal(out)
	}
	r.ok("add_dashboard_card", `{"dashboard":"rack","type":"stat"}`)
	if out := r.ok("get_dashboard", `{"dashboard":"rack"}`); !strings.Contains(out, `"type": "stat"`) {
		t.Fatal(out)
	}
	if out := r.ok("get_dashboard", `{}`); strings.Contains(out, `"type": "stat"`) || !strings.Contains(out, `"id": "home"`) {
		t.Fatal(out)
	}
	r.ok("update_dashboard_page", `{"dashboard":"rack","position":0}`)
	if out := r.ok("get_dashboard", `{}`); !strings.Contains(out, `"id": "rack"`) {
		t.Fatalf("no dashboard argument must mean the first page: %s", out)
	}
	if out := r.ok("list_dashboards", `{}`); strings.Index(out, `"rack"`) > strings.Index(out, `"home"`) {
		t.Fatal(out)
	}
	r.refused("delete_dashboard_page", `{"dashboard":"home"}`, "cannot be deleted")
	r.ok("delete_dashboard_page", `{"dashboard":"rack"}`)
	r.refused("get_dashboard", `{"dashboard":"rack"}`, "does not exist")
	tools := map[string]bool{}
	for _, a := range r.audit() {
		tools[a.Tool] = true
	}
	if !tools["create_dashboard_page"] || !tools["update_dashboard_page"] || !tools["delete_dashboard_page"] {
		t.Fatalf("audit: %v", tools)
	}
}

func TestDashboardDesignAndVersions(t *testing.T) {
	r := newRig(t, true)
	if out := r.ok("list_card_types", `{}`); !strings.Contains(out, `"timeseries"`) || !strings.Contains(out, "sparkRange") {
		t.Fatalf("card types: %.200s", out)
	}
	if out := r.ok("list_dashboard_sources", `{"kind":"hosts"}`); !strings.Contains(out, `"orion"`) {
		t.Fatalf("hosts: %s", out)
	}
	if out := r.ok("list_dashboard_sources", `{"kind":"items","node":"orion"}`); !strings.Contains(out, "cpu_usage") || !strings.Contains(out, `"unit": "%"`) {
		t.Fatalf("items: %s", out)
	}
	if out := r.ok("list_dashboard_sources", `{"kind":"items"}`); !strings.Contains(out, `"nodes": 1`) {
		t.Fatalf("items across nodes: %s", out)
	}
	r.refused("list_dashboard_sources", `{"kind":"items","node":"nope"}`, "no node")

	layout := `{"version":1,"cards":[{"id":"fleet","type":"hosts","x":0,"y":0,"w":12,"h":8,"settings":{"sparks":["cpu","gpu"]}}],"css":""}`
	if out := r.ok("validate_dashboard_layout", `{"layout":`+layout+`}`); !strings.Contains(out, `"valid": true`) || !strings.Contains(out, "gpu") {
		t.Fatalf("validate: %s", out)
	}
	if out := r.ok("validate_dashboard_layout", `{"layout":{"cards":[{"id":"a","type":"stat","x":0,"y":0,"w":1,"h":2}]}}`); !strings.Contains(out, `"valid": false`) || !strings.Contains(out, "width 1") {
		t.Fatalf("validate refusal: %s", out)
	}
	if rows := r.audit(); len(rows) != 0 {
		t.Fatalf("a dry run was audited: %+v", rows)
	}

	out := r.ok("apply_dashboard_layout", `{"layout":`+layout+`,"name":"Lab"}`)
	if !strings.Contains(out, `"version": 1`) || !strings.Contains(out, `"stored": true`) {
		t.Fatalf("apply: %s", out)
	}
	r.refused("apply_dashboard_layout", `{"layout":{"cards":[{"id":"a","type":"radar","x":0,"y":0,"w":3,"h":3}]}}`, "radar")

	r.ok("add_dashboard_card", `{"type":"stat","settings":{"metric":"hosts.down"},"css":":scope{outline:1px solid red}"}`)
	text := r.ok("get_dashboard", `{}`)
	if !strings.Contains(text, `"id": "stat"`) || !strings.Contains(text, `"name": "Lab"`) || !strings.Contains(text, `"latestVersion": 2`) {
		t.Fatalf("get: %s", text)
	}
	if !strings.Contains(r.ok("add_dashboard_card", `{"type":"stat"}`), `"version": 3`) {
		t.Fatal("version 3")
	}
	if out := r.ok("add_dashboard_card", `{"type":"stat","css":"a{}"}`); !strings.Contains(out, "advancedMode") {
		t.Fatalf("advanced note missing: %s", out)
	}
	r.refused("add_dashboard_card", `{"type":"stat","css":"@import url(x)"}`, "css")
	r.refused("move_dashboard_card", `{"id":"stat","x":0,"y":0}`, "overlap")
	r.refused("move_dashboard_card", `{"id":"stat"}`, "at least one")
	r.ok("move_dashboard_card", `{"id":"stat","h":3}`)
	r.ok("update_dashboard_card", `{"id":"stat","settings":{"metric":"issues.open"},"css":""}`)
	r.refused("update_dashboard_card", `{"id":"nope","css":"a{}"}`, "no card")
	r.refused("update_dashboard_card", `{"id":"stat"}`, "settings, css")
	r.ok("remove_dashboard_card", `{"id":"stat-2"}`)
	r.refused("remove_dashboard_card", `{"id":"stat-2"}`, "no card")

	vs := r.ok("list_dashboard_versions", `{}`)
	if !strings.Contains(vs, `"actor": "ops-laptop"`) || !strings.Contains(vs, `"source": "mcp"`) || !strings.Contains(vs, "remove card stat-2") {
		t.Fatalf("versions: %s", vs)
	}
	if v := r.ok("get_dashboard_version", `{"version":1}`); !strings.Contains(v, `"cards"`) {
		t.Fatalf("version 1: %s", v)
	}
	r.refused("get_dashboard_version", `{"version":99}`, "does not exist")
	if out := r.ok("rollback_dashboard", `{"version":1}`); !strings.Contains(out, `"stored": true`) {
		t.Fatalf("rollback: %s", out)
	}
	if got := r.ok("get_dashboard", `{}`); strings.Contains(got, `"id": "stat"`) || !strings.Contains(got, `"latestVersion": 8`) {
		t.Fatalf("after rollback: %s", got)
	}
	r.refused("rollback_dashboard", `{"version":99}`, "does not exist")

	// Every write is audited with the actor, refusals included.
	rows := r.audit()
	var okN, errN int
	for _, row := range rows {
		if row.Actor != "ops-laptop" || !row.At.Equal(r.now) {
			t.Fatalf("row %+v", row)
		}
		if row.Outcome == "ok" {
			okN++
		} else {
			errN++
			if row.Error == "" {
				t.Fatalf("error row without text: %+v", row)
			}
		}
	}
	if okN != 8 || errN != 8 {
		t.Fatalf("audit ok %d error %d: %+v", okN, errN, rows)
	}
	if rows[0].Tool != "rollback_dashboard" || rows[0].Outcome != "error" {
		t.Fatalf("order: %+v", rows[0])
	}
	if args := rows[len(rows)-1].Arguments; !strings.Contains(args, `"layout"`) {
		t.Fatalf("the first row keeps its arguments: %s", args)
	}
}

func TestAuditActorFollowsTheContext(t *testing.T) {
	r := newRig(t, true)
	r.user = "alex"
	r.ok("add_dashboard_card", `{"type":"stat"}`)
	r.user = ""
	r.ok("add_dashboard_card", `{"type":"stat"}`)
	rows := r.audit()
	if rows[0].Actor != "unknown" || rows[1].Actor != "alex" {
		t.Fatalf("%+v", rows)
	}
	vs := r.ok("list_dashboard_versions", `{}`)
	if !strings.Contains(vs, `"actor": "alex"`) || !strings.Contains(vs, `"actor": "unknown"`) {
		t.Fatalf("%s", vs)
	}
}

func TestRuleToolsUseTheHTTPPath(t *testing.T) {
	r := newRig(t, true)
	out := r.ok("create_rule", `{"rule":{"name":"CPU high","selector":{"node":"*","key":"cpu_usage"},"raise":"[VALUE] > 90","raiseFor":"5m","clear":"[VALUE] < 80","clearFor":"5m","routes":{"raised":["telegram"]}}}`)
	var made engine.Rule
	if err := json.Unmarshal([]byte(out), &made); err != nil || made.ID == 0 || !made.Enabled || made.Severity != "warning" || made.Type != "threshold" {
		t.Fatalf("created: %s %v", out, err)
	}
	// What the HTTP path stores for the same body is the same rule.
	ops := &ruleops.Ops{Engine: r.eng, Now: r.clock, KnownChannel: func(id string) bool { return id == "telegram" }}
	rule := ruleops.NewRule()
	if err := ruleops.DecodeRule([]byte(`{"name":"CPU high","selector":{"node":"*","key":"cpu_usage"},"raise":"[VALUE] > 90","raiseFor":"5m","clear":"[VALUE] < 80","clearFor":"5m","routes":{"raised":["telegram"]}}`), &rule); err != nil {
		t.Fatal(err)
	}
	twin, err := ops.Create(rule)
	if err != nil {
		t.Fatal(err)
	}
	a, b := made, twin
	a.ID, b.ID = 0, 0
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	if string(ja) != string(jb) {
		t.Fatalf("MCP rule differs from the HTTP path's:\n%s\n%s", ja, jb)
	}
	id := `"id":` + itoa(made.ID)

	r.refused("create_rule", `{"rule":{"name":"x","selector":{"key":"k"},"raise":"nope","clear":"[VALUE] < 1"}}`, "raise")
	r.refused("create_rule", `{"rule":{"name":"x","selector":{"key":"k"},"raise":"[VALUE] > 1","clear":"[VALUE] < 1","routes":{"raised":["sms"]}}}`, `no channel "sms"`)
	r.refused("create_rule", `{"rule":{"name":"x","colour":"red"}}`, "unknown field")
	r.refused("create_rule", `{}`, "rule is required")

	if o := r.ok("update_rule", `{`+id+`,"patch":{"severity":"critical","selector":{"key":"cpu_*"}}}`); !strings.Contains(o, `"severity": "critical"`) || !strings.Contains(o, `"key": "cpu_*"`) || !strings.Contains(o, `"node": "*"`) {
		t.Fatalf("update: %s", o)
	}
	r.refused("update_rule", `{`+id+`,"patch":{"clear":"nope"}}`, "clear")
	r.refused("update_rule", `{"id":9999,"patch":{"enabled":false}}`, "not found")
	if o := r.ok("set_rule_enabled", `{`+id+`,"enabled":false}`); !strings.Contains(o, `"enabled": false`) {
		t.Fatalf("disable: %s", o)
	}
	if o := r.ok("get_rule", `{`+id+`}`); !strings.Contains(o, "CPU high") {
		t.Fatalf("get: %s", o)
	}
	if o := r.ok("list_rules", `{}`); strings.Count(o, `"name": "CPU high"`) != 2 {
		t.Fatalf("list: %.300s", o)
	}
	// No history source in this rig: the test is refused, not run.
	r.refused("test_rule", `{`+id+`}`, "rule tests are off")

	r.ok("delete_rule", `{`+id+`}`)
	r.refused("delete_rule", `{`+id+`}`, "not found")
	rows := r.audit()
	if len(rows) != 11 || rows[0].Tool != "delete_rule" || rows[0].Outcome != "error" {
		t.Fatalf("audit: %d rows, %+v", len(rows), rows[0])
	}
}

func TestMutesAndSnoozes(t *testing.T) {
	r := newRig(t, true)
	rules, _ := r.eng.Rules()
	id := `"id":` + itoa(rules[0].ID)

	o := r.ok("mute_rule", `{`+id+`,"for":"3d"}`)
	var got struct {
		MutedUntil time.Time `json:"mutedUntil"`
		MutedBy    string    `json:"mutedBy"`
	}
	json.Unmarshal([]byte(o), &got)
	if !got.MutedUntil.Equal(r.now.Add(72*time.Hour)) || got.MutedBy != "ops-laptop" {
		t.Fatalf("mute: %s", o)
	}
	r.refused("mute_rule", `{`+id+`,"for":"400d"}`, "within a year")
	r.refused("mute_rule", `{`+id+`,"until":"2026-12-01T00:00:00Z"}`, "future")
	r.refused("mute_rule", `{`+id+`}`, "until or for is required")
	r.refused("mute_rule", `{`+id+`,"until":"2026-12-10T00:00:00Z","for":"1h"}`, "not both")
	r.refused("mute_rule", `{`+id+`,"for":"soon"}`, "span")
	r.refused("mute_rule", `{"id":999,"for":"1h"}`, "not found")
	// The mute runs on the clock: advance past it and the rule is unmuted.
	r.advance(73 * time.Hour)
	if r.eng.RuleMuted(rules[0].ID, r.now) {
		t.Fatal("mute outlived its end")
	}
	r.ok("mute_rule", `{`+id+`,"until":"2026-12-20T08:00:00Z"}`)
	if o := r.ok("unmute_rule", `{`+id+`}`); !strings.Contains(o, `"mutedUntil": null`) {
		t.Fatalf("unmute: %s", o)
	}

	// An issue: raise the disk rule's issue through the engine.
	r.st.SetItemMeta("orion", "fs_usage/root", "t", state.Meta{Name: "disk /", Unit: "%", Kind: state.KindNumber})
	for i := 0; i <= 20; i++ {
		r.st.Observe(state.Observation{Node: "orion", Key: "fs_usage/root", Source: "t", Raw: "92", At: r.now})
		r.eng.Evaluate()
		r.advance(time.Minute)
	}
	ps, _ := r.eng.Issues(false)
	if len(ps) == 0 {
		t.Fatal("no issue raised")
	}
	pid := `"issue":"` + engine.LocalRef(ps[0].ID) + `"`
	o = r.ok("snooze_issue", `{`+pid+`,"for":"2h"}`)
	if !strings.Contains(o, `"state": "snoozed"`) || len(r.acked) != 1 {
		t.Fatalf("snooze: %s acked %v", o, r.acked)
	}
	r.refused("snooze_issue", `{`+pid+`,"until":"2020-01-01T00:00:00Z"}`, "future")
	r.refused("snooze_issue", `{"issue":"L99999","for":"1h"}`, "not found")
	if o := r.ok("unsnooze_issue", `{`+pid+`}`); !strings.Contains(o, `"state": "open"`) {
		t.Fatalf("unsnooze: %s", o)
	}
	r.refused("unsnooze_issue", `{`+pid+`}`, "open")
	events := ps[0].ID
	p, _ := r.eng.Issue(events)
	foundWho := false
	for _, e := range p.Events {
		if e.Who == "ops-laptop" {
			foundWho = true
		}
	}
	if !foundWho {
		t.Fatalf("decision not attributed to the actor: %+v", p.Events)
	}
}

func TestBindingTools(t *testing.T) {
	r := newRig(t, true)
	r.st.EnsureNode("agenthost", "host", state.SourceServerStatus)
	if o := r.ok("list_node_bindings", `{"node":"nextcloud"}`); !strings.Contains(o, `"bindings": []`) {
		t.Fatalf("list: %s", o)
	}
	if o := r.ok("list_binding_entities", `{"q":"agenthost"}`); !strings.Contains(o, "agent:agenthost") {
		t.Fatalf("entities: %s", o)
	}
	o := r.ok("bind_node", `{"node":"nextcloud","ref":"agent:agenthost"}`)
	if !strings.Contains(o, `"ref": "agent:agenthost"`) {
		t.Fatalf("bind: %s", o)
	}
	r.ok("bind_node", `{"node":"nextcloud","ref":"agent:agenthost"}`) // again: no change
	r.refused("bind_node", `{"node":"nextcloud","ref":"agent:nope"}`, "")
	r.refused("bind_node", `{"node":"nonode","ref":"agent:agenthost"}`, "no node")
	r.refused("bind_node", `{"node":"nextcloud","ref":"bogus"}`, "")
	r.refused("unbind_node", `{"node":"nextcloud","ref":"agent:other"}`, "not bound")
	if o := r.ok("unbind_node", `{"node":"nextcloud","ref":"agent:agenthost"}`); !strings.Contains(o, `"bindings": []`) {
		t.Fatalf("unbind: %s", o)
	}
	rows := r.audit()
	if len(rows) != 7 || rows[0].Tool != "unbind_node" || rows[0].Outcome != "ok" || rows[1].Outcome != "error" {
		t.Fatalf("audit %d: %+v", len(rows), rows)
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestTestRuleReplaysHistoryAndWritesNothing(t *testing.T) {
	r := newRig(t, true)
	now := r.clock
	var rows []store.HistoryRow
	for at := r.now.Add(-24 * time.Hour); !at.After(r.now); at = at.Add(5 * time.Minute) {
		x := 40.0
		if at.After(r.now.Add(-5*time.Hour)) && at.Before(r.now.Add(-3*time.Hour)) {
			x = 95
		}
		rows = append(rows, store.HistoryRow{Item: "orion/cpu_usage", At: at, Num: &x})
	}
	if err := r.db.AppendHistory(rows); err != nil {
		t.Fatal(err)
	}
	tester := &ruletest.Tester{State: r.st, Fetch: &history.Fetcher{Sources: []history.Source{&history.Own{R: r.db, SampleEvery: 5 * time.Minute}}}, StaleAfter: 5 * time.Minute, Now: now}
	ts := &mcpwrite.Toolset{Rules: &ruleops.Ops{Engine: r.eng, Tester: tester, Now: now}, Engine: r.eng, Audit: r.db, Now: now}
	tool, ok := ts.Find("test_rule")
	if !ok || tool.Write {
		t.Fatalf("test_rule: %v write %v", ok, tool.Write)
	}
	draft := `{"rule":{"name":"CPU","selector":{"node":"*","key":"cpu_usage"},"raise":"[VALUE] > 90","raiseFor":"5m","clear":"[VALUE] < 80","clearFor":"5m"},"days":2}`
	out, err := tool.Run(context.Background(), json.RawMessage(draft))
	if err != nil || !strings.Contains(out, `"opened"`) || !strings.Contains(out, `"closed"`) {
		t.Fatalf("test: %v\n%.600s", err, out)
	}
	if _, err := tool.Run(context.Background(), json.RawMessage(`{"days":99,"rule":{"name":"x"}}`)); err == nil || !strings.Contains(err.Error(), "days") {
		t.Fatalf("days: %v", err)
	}
	if _, err := tool.Run(context.Background(), json.RawMessage(`{}`)); err == nil || !strings.Contains(err.Error(), "must carry the rule") {
		t.Fatalf("no rule: %v", err)
	}
	if ps, _ := r.eng.Issues(true); len(ps) != 0 {
		t.Fatalf("a rule test opened issues: %+v", ps)
	}
	if rows, _ := r.db.MCPAudit(10); len(rows) != 0 {
		t.Fatalf("a read-only test was audited: %+v", rows)
	}
}

func TestSnoozeIssueTool(t *testing.T) {
	r := newRig(t, true)
	r.st.SetItemMeta("orion", "fs_usage/root", "t", state.Meta{Name: "disk /", Unit: "%", Kind: state.KindNumber})
	for i := 0; i <= 20; i++ {
		r.st.Observe(state.Observation{Node: "orion", Key: "fs_usage/root", Source: "t", Raw: "92", At: r.now})
		r.eng.Evaluate()
		r.advance(time.Minute)
	}
	ps, _ := r.eng.Issues(false)
	if len(ps) == 0 {
		t.Fatal("no issue raised")
	}
	ref := engine.LocalRef(ps[0].ID)
	o := r.ok("snooze_issue", `{"issue":"`+ref+`","for":"1h"}`)
	if !strings.Contains(o, `"state": "snoozed"`) || !strings.Contains(o, `"ref": "`+ref+`"`) {
		t.Fatalf("snooze: %s", o)
	}
	p, _ := r.eng.Issue(ps[0].ID)
	if p.State != "snoozed" {
		t.Fatalf("state = %s", p.State)
	}
	found := false
	for _, row := range r.audit() {
		if row.Tool == "snooze_issue" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no audit row for snooze_issue: %+v", r.audit())
	}
	r.refused("snooze_issue", `{"issue":`+itoa(ps[0].ID)+`,"for":"1h"}`, "issue must be a string such as L27")
	r.refused("snooze_issue", `{"issue":"L99999","for":"1h"}`, "not found")
	r.refused("snooze_issue", `{"issue":"Lx","for":"1h"}`, "use L<id>")
}

func TestReserveIssueNumberTool(t *testing.T) {
	r := newRig(t, true)
	out := r.ok("reserve_issue_number", `{"seen":255}`)
	var got struct {
		Number    int       `json:"number"`
		Actor     string    `json:"actor"`
		ExpiresAt time.Time `json:"expiresAt"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%s %v", out, err)
	}
	if got.Number != 251 || got.Actor != "ops-laptop" || !got.ExpiresAt.Equal(r.now.Add(time.Hour)) {
		t.Fatalf("%s", out)
	}
	if len(r.reserved) != 1 || r.reserved[0] != "ops-laptop/255" {
		t.Fatalf("reserved %v", r.reserved)
	}
	r.ok("reserve_issue_number", `{}`)
	r.refused("reserve_issue_number", `{"seen":-1}`, "seen")
	r.refused("reserve_issue_number", `{"x":1}`, "x")
	found := 0
	for _, a := range r.audit() {
		if a.Tool == "reserve_issue_number" && a.Actor == "ops-laptop" {
			found++
		}
	}
	if found != 4 {
		t.Fatalf("audit rows %d: %+v", found, r.audit())
	}
	if d := toolMap(r)["reserve_issue_number"]["description"].(string); !strings.HasPrefix(d, "Reserve the next vault issue number for a note you are about to write in ops-notes/Issues, so Panopticon does not take it. Pass seen, the highest number in your own copy of the folder. The number is held for 1 hour or until a file with it appears.") {
		t.Fatal(d)
	}
}

func TestReserveIssueNumberToolRefusesTriage(t *testing.T) {
	r := newRig(t, true)
	ts := &mcpwrite.Toolset{Audit: r.db, Now: r.clock,
		Reserve: func(string, int) (tracker.Reservation, error) { return tracker.Reservation{}, nil }}
	tool, ok := ts.Find("reserve_issue_number")
	if !ok {
		t.Fatal("tool missing")
	}
	_, err := tool.Run(actor.With(context.Background(), triage.ActorName), json.RawMessage(`{}`))
	if err == nil || !strings.Contains(err.Error(), "triage does not write vault notes") {
		t.Fatalf("err %v", err)
	}
	var row *store.MCPAuditRow
	for _, a := range r.audit() {
		if a.Tool == "reserve_issue_number" && a.Actor == "triage" {
			a := a
			row = &a
		}
	}
	if row == nil || row.Outcome != "error" {
		t.Fatalf("audit %+v", r.audit())
	}
}

func overrideRule(t *testing.T, r *rig) int64 {
	t.Helper()
	out := r.ok("create_rule", `{"rule":{"name":"CPU high","selector":{"node":"*","key":"cpu_usage"},"raise":"[VALUE] > 90","raiseFor":"5m","clear":"[VALUE] < 80","clearFor":"5m"}}`)
	var made engine.Rule
	if err := json.Unmarshal([]byte(out), &made); err != nil || made.ID == 0 {
		t.Fatalf("%s %v", out, err)
	}
	return made.ID
}

func TestSetRuleOverrideTool(t *testing.T) {
	r := newRig(t, true)
	id := overrideRule(t, r)
	out := r.ok("set_rule_override", fmt.Sprintf(`{"id":%d,"node":"orion","raise":"[VALUE] > 95","raiseFor":"10m"}`, id))
	var got engine.Rule
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Overrides) != 1 {
		t.Fatalf("%s %v", out, err)
	}
	o := got.Overrides[0]
	if o.Node != "orion" || o.Raise != "[VALUE] > 95" || o.Source != "mcp" || o.SetBy != "ops-laptop" {
		t.Errorf("%+v", o)
	}
	var found bool
	for _, row := range r.audit() {
		if row.Tool == "set_rule_override" && row.Outcome == "ok" {
			found = true
		}
	}
	if !found {
		t.Errorf("no audit row: %+v", r.audit())
	}
	tl := toolMap(r)["set_rule_override"]
	if tl["annotations"].(map[string]any)["destructiveHint"] != true {
		t.Errorf("not destructive: %v", tl["annotations"])
	}
	r.refused("set_rule_override", fmt.Sprintf(`{"id":%d,"node":"orion"}`, id), "at least one")
}

func TestRemoveRuleOverrideTool(t *testing.T) {
	r := newRig(t, true)
	id := overrideRule(t, r)
	r.ok("set_rule_override", fmt.Sprintf(`{"id":%d,"node":"orion","raise":"[VALUE] > 95"}`, id))
	out := r.ok("remove_rule_override", fmt.Sprintf(`{"id":%d,"node":"orion"}`, id))
	var got engine.Rule
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Overrides) != 0 {
		t.Fatalf("%s %v", out, err)
	}
	r.refused("remove_rule_override", fmt.Sprintf(`{"id":%d,"node":"orion"}`, id), "not found")
}

func TestCheckRuleChangeTool(t *testing.T) {
	r := newRig(t, true)
	id := overrideRule(t, r)
	before := len(r.audit())
	out := r.ok("check_rule_change", fmt.Sprintf(`{"id":%d,"override":{"node":"orion","raise":"[VALUE] > 95"}}`, id))
	var got struct{ Summary string }
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.Summary == "" {
		t.Fatalf("%s %v", out, err)
	}
	for _, row := range r.audit()[:len(r.audit())-before] {
		if row.Tool == "check_rule_change" {
			t.Errorf("check wrote an audit row")
		}
	}
	if rows := r.audit(); len(rows) != before+1 {
		t.Logf("audit rows %d -> %d (the read call itself may be audited)", before, len(rows))
	}
	out = r.ok("get_rule", fmt.Sprintf(`{"id":%d}`, id))
	if strings.Contains(out, `"node": "orion"`) && strings.Contains(out, `"setBy"`) {
		t.Errorf("check stored an override: %s", out)
	}
}

func TestUpdateRuleNamesOverrides(t *testing.T) {
	r := newRig(t, true)
	id := overrideRule(t, r)
	r.ok("set_rule_override", fmt.Sprintf(`{"id":%d,"node":"orion","raise":"[VALUE] > 95"}`, id))
	out := r.ok("update_rule", fmt.Sprintf(`{"id":%d,"patch":{"raise":"[VALUE] > 92"}}`, id))
	if !strings.Contains(out, "Per-node limits still in force: orion (raise [VALUE] > 95).") {
		t.Errorf("%s", out)
	}
	out = r.ok("update_rule", fmt.Sprintf(`{"id":%d,"patch":{"clearFor":"6m"}}`, id))
	if strings.Contains(out, "Per-node limits") {
		t.Errorf("unrelated field named an override: %s", out)
	}
}

// clock is the rig's fake time. Background goroutines (the integration
// runner) read it while the test goroutine advances it, so both go through
// clockMu.
func (r *rig) clock() time.Time {
	r.clockMu.RLock()
	defer r.clockMu.RUnlock()
	return r.now
}

func (r *rig) advance(d time.Duration) {
	r.clockMu.Lock()
	defer r.clockMu.Unlock()
	r.now = r.now.Add(d)
}
