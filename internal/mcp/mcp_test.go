package mcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/integrations/demotype"
	"github.com/giovi321/panopticon/internal/integrations/inttest"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/topo"
	"github.com/giovi321/panopticon/internal/triage"
)

type probs struct{}

func (probs) Issue(id int64) (engine.Issue, error) {
	if id != 3 {
		return engine.Issue{}, engine.ErrNotFound
	}
	return engine.Issue{ID: 3, Title: "orion unreachable", Node: "orion", State: "open", RuleID: 1,
		Events: []engine.Event{{Kind: "raised", Who: "core", Text: "Raised: node down"}}}, nil
}
func (p probs) Issues(all bool) ([]engine.Issue, error) {
	x, _ := p.Issue(3)
	return []engine.Issue{x}, nil
}
func (probs) Rules() ([]engine.Rule, error) {
	return []engine.Rule{{ID: 1, Name: "Host unreachable"}}, nil
}

func server(t *testing.T) *httptest.Server {
	t.Helper()
	root := t.TempDir()
	docs := filepath.Join(root, "ops-notes")
	os.MkdirAll(filepath.Join(docs, "Issues"), 0o755)
	os.WriteFile(filepath.Join(docs, "ORION.md"), []byte("# ORION\nmd0 RAID1\npassword: nope\n"), 0o644)
	os.WriteFile(filepath.Join(root, "outside.txt"), []byte("x"), 0o644)
	st := state.New(func() time.Time { return time.Unix(0, 0) }, time.Minute)
	st.PutNode(state.Node{ID: "orion", Name: "ORION", Kind: "host", Origin: state.OriginManual})
	st.Observe(state.Observation{Node: "orion", Key: "fs_usage/root", Source: "mqtt", Raw: "42", At: time.Unix(0, 0)})
	tb := &triage.Toolbox{
		Src:   triage.Sources{Issues: probs{}, State: st, Links: func() []topo.Link { return []topo.Link{{ID: 1, From: "wren", To: "orion", Type: "runs_on"}} }},
		Vault: triage.Vault{VaultDir: root, DocsDir: docs, IssuesDir: filepath.Join(docs, "Issues")},
	}
	srv := httptest.NewServer(&Server{Tools: tb, Version: "test"})
	t.Cleanup(srv.Close)
	return srv
}

func call(t *testing.T, url, body string) (int, map[string]any) {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func toolText(t *testing.T, url, name, args string) (string, bool) {
	t.Helper()
	code, out := call(t, url, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"`+name+`","arguments":`+args+`}}`)
	if code != 200 || out["result"] == nil {
		t.Fatalf("%s: %d %v", name, code, out)
	}
	res := out["result"].(map[string]any)
	return res["content"].([]any)[0].(map[string]any)["text"].(string), res["isError"].(bool)
}

func TestInitializeAndList(t *testing.T) {
	srv := server(t)
	code, out := call(t, srv.URL, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`)
	res := out["result"].(map[string]any)
	if code != 200 || res["protocolVersion"] != "2025-03-26" || res["serverInfo"].(map[string]any)["name"] != "panopticon" {
		t.Fatalf("initialize: %d %v", code, out)
	}
	resp, _ := http.Post(srv.URL, "application/json", strings.NewReader(`{"jsonrpc":"2.0","method":"notifications/initialized"}`))
	if resp.StatusCode != http.StatusAccepted {
		t.Errorf("notification: %d", resp.StatusCode)
	}
	_, out = call(t, srv.URL, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	tools := out["result"].(map[string]any)["tools"].([]any)
	var names []string
	for _, x := range tools {
		m := x.(map[string]any)
		names = append(names, m["name"].(string))
		if m["annotations"].(map[string]any)["readOnlyHint"] != true {
			t.Errorf("%s not read-only", m["name"])
		}
	}
	if strings.Join(names, ",") != "list_issues,get_issue,get_map,get_node,get_items,read_doc,search_docs,list_integrations,get_integration,get_storage_layout" {
		t.Errorf("tools %v", names)
	}
	_, out = call(t, srv.URL, `{"jsonrpc":"2.0","id":3,"method":"resources/list"}`)
	if out["error"].(map[string]any)["code"].(float64) != codeNoMethod {
		t.Errorf("unknown method: %v", out)
	}
	if resp, _ := http.Get(srv.URL); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", resp.StatusCode)
	}
}

func TestTools(t *testing.T) {
	srv := server(t)
	if s, bad := toolText(t, srv.URL, "list_issues", `{}`); bad || !strings.Contains(s, "orion unreachable") {
		t.Errorf("list_issues: %s", s)
	}
	if s, bad := toolText(t, srv.URL, "get_issue", `{"issue":"L3"}`); bad || !strings.Contains(s, "Host unreachable") || !strings.Contains(s, "Raised: node down") {
		t.Errorf("get_issue: %s", s)
	}
	if s, bad := toolText(t, srv.URL, "get_issue", `{"issue":"L4"}`); !bad {
		t.Errorf("missing issue: %s", s)
	}
	if s, bad := toolText(t, srv.URL, "get_map", `{}`); bad || !strings.Contains(s, `"runs_on"`) {
		t.Errorf("get_map: %s", s)
	}
	if s, bad := toolText(t, srv.URL, "get_node", `{"id":"orion"}`); bad || !strings.Contains(s, "fs_usage/root") || !strings.Contains(s, "dependedOnBy") {
		t.Errorf("get_node: %s", s)
	}
	if s, bad := toolText(t, srv.URL, "get_items", `{"node":"orion"}`); bad || !strings.Contains(s, `"42"`) {
		t.Errorf("get_items: %s", s)
	}
	s, bad := toolText(t, srv.URL, "read_doc", `{"path":"ops-notes/ORION.md"}`)
	if bad || !strings.Contains(s, "md0 RAID1") || strings.Contains(s, "nope") {
		t.Errorf("read_doc: %s", s)
	}
	for _, p := range []string{"../etc/passwd.md", "/etc/x.md", "outside.txt", "ops-notes/../outside.md", ".obsidian/x.md"} {
		if s, bad := toolText(t, srv.URL, "read_doc", `{"path":"`+p+`"}`); !bad {
			t.Errorf("read_doc %s allowed: %s", p, s)
		}
	}
	if s, bad := toolText(t, srv.URL, "search_docs", `{"query":"raid1"}`); bad || !strings.Contains(s, "ops-notes/ORION.md:2: md0 RAID1") {
		t.Errorf("search_docs: %s", s)
	}
	if s, bad := toolText(t, srv.URL, "get_node", `{"id":"x","extra":1}`); !bad {
		t.Errorf("unknown argument accepted: %s", s)
	}
}

const secretValue = "hunter2-very-secret-value"

func integrationServer(t *testing.T) (*httptest.Server, *inttest.Rig) {
	t.Helper()
	demotype.Register()
	rig := inttest.New(t, map[string]string{"PANOPTICON_INT_DEMO": secretValue})
	if _, err := rig.M.Create(integrations.Input{ID: "demo1", Type: "demo", Name: "Demo one",
		Config: integrations.Config{"url": "http://demo.invalid", "token": "env:PANOPTICON_INT_DEMO"}}, "tester"); err != nil {
		t.Fatal(err)
	}
	tb := &triage.Toolbox{Src: triage.Sources{Issues: probs{}, State: rig.State, Integrations: rig.M}}
	srv := httptest.NewServer(&Server{Tools: tb, Version: "test"})
	t.Cleanup(srv.Close)
	return srv, rig
}

func TestIntegrationTools(t *testing.T) {
	srv, _ := integrationServer(t)
	s, bad := toolText(t, srv.URL, "list_integrations", `{}`)
	if bad {
		t.Fatalf("list_integrations: %s", s)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(s), &rows); err != nil || len(rows) != 1 {
		t.Fatalf("list_integrations: %v %s", err, s)
	}
	r := rows[0]
	if r["id"] != "demo1" || r["type"] != "demo" || r["name"] != "Demo one" || r["enabled"] != true || r["managedBy"] != "ui" || r["keyPrefix"] == "" {
		t.Errorf("row: %v", r)
	}
	for _, k := range []string{"status", "objects", "objectsNote"} {
		if _, ok := r[k]; !ok {
			t.Errorf("row lacks %s: %v", k, r)
		}
	}
	s, bad = toolText(t, srv.URL, "get_integration", `{"id":"demo1"}`)
	if bad {
		t.Fatalf("get_integration: %s", s)
	}
	var d map[string]any
	if err := json.Unmarshal([]byte(s), &d); err != nil {
		t.Fatal(err)
	}
	cfg := d["config"].(map[string]any)
	if cfg["token"] != "env:PANOPTICON_INT_DEMO" {
		t.Errorf("token reference: %v", cfg["token"])
	}
	if sf := d["secretFields"].([]any); len(sf) != 1 || sf[0] != "token" {
		t.Errorf("secretFields: %v", sf)
	}
	objs := d["objects"].(map[string]any)
	for _, k := range []string{"total", "active", "inbox", "gone", "dismissed"} {
		if _, ok := objs[k]; !ok {
			t.Errorf("objects lacks %s: %v", k, objs)
		}
	}
	if _, ok := d["health"].(map[string]any); !ok {
		t.Errorf("no health detail: %v", d)
	}
	if _, ok := d["recentErrors"].([]any); !ok {
		t.Errorf("no recentErrors: %v", d)
	}
}

func TestIntegrationToolsNeverShowSecretValues(t *testing.T) {
	srv, _ := integrationServer(t)
	for _, c := range []struct{ name, args string }{{"list_integrations", `{}`}, {"get_integration", `{"id":"demo1"}`}} {
		s, bad := toolText(t, srv.URL, c.name, c.args)
		if bad || strings.Contains(s, secretValue) {
			t.Errorf("%s (error %v) shows the resolved secret: %s", c.name, bad, s)
		}
	}
}

func TestGetIntegrationUnknownID(t *testing.T) {
	srv, _ := integrationServer(t)
	s, bad := toolText(t, srv.URL, "get_integration", `{"id":"nope"}`)
	if !bad || !strings.Contains(s, "nope") || !strings.Contains(s, "list_integrations") {
		t.Errorf("unknown id: error %v %s", bad, s)
	}
}

func TestIntegrationToolsWithoutManager(t *testing.T) {
	srv := server(t)
	if s, bad := toolText(t, srv.URL, "list_integrations", `{}`); !bad {
		t.Errorf("no manager: %s", s)
	}
}

func (probs) Resolve(ref string) (int64, error) {
	r, err := engine.ParseRef(ref)
	if err != nil || r.Local == 0 {
		return 0, engine.ErrInvalid
	}
	return r.Local, nil
}

type smartFake struct{}

func (smartFake) SmartTests(f store.SmartTestFilter) ([]store.SmartTest, error) {
	if f.Component != "disk-abc123" && f.Node != "host1" {
		return nil, nil
	}
	return []store.SmartTest{{ID: 7, Node: "host1", Component: "disk-abc123", Type: "long", Result: "passed",
		EndedAt: time.Unix(100, 0), Payload: []byte(`{"smartctl":{"big":true}}`)}}, nil
}

func (smartFake) SmartReviews(c string, _ int) ([]store.SmartReview, error) {
	switch c {
	case "disk-abc123":
		return []store.SmartReview{{ID: 3, Component: c, State: "done", Verdict: "watch", Confidence: "medium", Summary: "one pending sector",
			Reasons: json.RawMessage(`["pending sectors 1"]`), RawText: "raw reply"}}, nil
	case "disk-newer":
		return []store.SmartReview{
			{ID: 9, Component: c, State: "deferred", CreatedAt: time.Unix(300, 0)},
			{ID: 8, Component: c, State: "done", Verdict: "replace_soon", Summary: "reallocated sectors", CreatedAt: time.Unix(200, 0)},
		}, nil
	case "disk-pending":
		return []store.SmartReview{{ID: 5, Component: c, State: "pending", CreatedAt: time.Unix(100, 0)}}, nil
	}
	return nil, nil
}

func TestSmartReadToolsOnly(t *testing.T) {
	tb := &triage.Toolbox{Src: triage.Sources{Issues: probs{}, State: state.New(time.Now, time.Minute)}}
	srv := httptest.NewServer(&Server{Tools: tb, Smart: smartFake{}, Version: "test"})
	t.Cleanup(srv.Close)
	_, out := call(t, srv.URL, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	have := map[string]bool{}
	for _, x := range out["result"].(map[string]any)["tools"].([]any) {
		m := x.(map[string]any)
		have[m["name"].(string)] = true
		if strings.Contains(m["name"].(string), "smart") && m["annotations"].(map[string]any)["readOnlyHint"] != true {
			t.Errorf("%s is not read-only", m["name"])
		}
	}
	if !have["list_smart_tests"] || !have["get_smart_review"] {
		t.Fatalf("smart read tools missing: %v", have)
	}
	for name := range have {
		if strings.Contains(name, "smart") && (strings.HasPrefix(name, "run_") || strings.HasPrefix(name, "start_") || strings.HasPrefix(name, "review_") || strings.HasPrefix(name, "create_") || strings.HasPrefix(name, "set_")) {
			t.Errorf("SMART write tool %s", name)
		}
	}
	s, bad := toolText(t, srv.URL, "list_smart_tests", `{"component":"disk-abc123"}`)
	if bad || !strings.Contains(s, `"passed"`) || strings.Contains(s, "smartctl") {
		t.Errorf("list_smart_tests: %s", s)
	}
	if _, bad := toolText(t, srv.URL, "list_smart_tests", `{}`); !bad {
		t.Error("list_smart_tests without node or component")
	}
	s, bad = toolText(t, srv.URL, "get_smart_review", `{"component":"disk-abc123"}`)
	if bad || !strings.Contains(s, "pending sectors 1") || !strings.Contains(s, `"watch"`) || strings.Contains(s, "raw reply") {
		t.Errorf("get_smart_review: %s", s)
	}
	if strings.Contains(s, "newer") {
		t.Errorf("newer field without a later review: %s", s)
	}
	if s, bad = toolText(t, srv.URL, "get_smart_review", `{"component":"disk-none"}`); !bad {
		t.Errorf("no review: %s", s)
	}
	// A later review that has no verdict does not hide the verdict of the
	// newest done one; it is reported next to it.
	s, bad = toolText(t, srv.URL, "get_smart_review", `{"component":"disk-newer"}`)
	if bad || !strings.Contains(s, `"replace_soon"`) || !strings.Contains(s, `"newer"`) || !strings.Contains(s, `"deferred"`) {
		t.Errorf("newer review: %s", s)
	}
	// With no done review the newest one is returned as it is.
	s, bad = toolText(t, srv.URL, "get_smart_review", `{"component":"disk-pending"}`)
	if bad || !strings.Contains(s, `"pending"`) || strings.Contains(s, `"newer"`) {
		t.Errorf("only pending: %s", s)
	}
}
