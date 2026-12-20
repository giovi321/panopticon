package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/topo"
	"github.com/giovi321/panopticon/internal/tracker"
)

type rig struct {
	t   *testing.T
	now time.Time
	st  *state.State
	db  *store.Store
	eng *engine.Engine
	m   *topo.Map
	h   http.Handler
}

func newRig(t *testing.T, authn *auth.Authenticator) *rig {
	t.Helper()
	r := &rig{t: t, now: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)}
	now := func() time.Time { return r.now }
	r.st = state.New(now, 5*time.Minute)
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	r.db = db
	m, err := topo.New(db, r.st, now)
	if err != nil {
		t.Fatal(err)
	}
	r.m = m
	r.eng = engine.New(db, r.st, now, 5*time.Minute, nil)
	r.eng.SetOverrideRepo(db)
	r.eng.SetDeps(m, engine.DefaultSettle)
	if err := r.eng.Load(); err != nil {
		t.Fatal(err)
	}
	srv := &api.Server{State: r.st, Now: now, Engine: r.eng, DeleteNode: db.DeleteNode, Auth: authn, Map: m}
	r.h = srv.Handler()
	return r
}

func (r *rig) do(method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	return w
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %q: %v", w.Body.String(), err)
	}
	return v
}

func (r *rig) want(w *httptest.ResponseRecorder, code int) {
	r.t.Helper()
	if w.Code != code {
		r.t.Fatalf("status %d, want %d: %s", w.Code, code, w.Body.String())
	}
}

func TestRulesCRUD(t *testing.T) {
	r := newRig(t, nil)
	list := decode[[]engine.Rule](t, r.do("GET", "/api/rules", ""))
	if len(list) != len(engine.DefaultRules())+len(engine.DockerRules())+len(engine.IntegrationRules())+len(engine.WebhookRules())+len(engine.UnifiRules())+len(engine.DiskRules())+len(engine.StorageRules())+len(engine.SmartRules())+len(engine.KernelRules()) {
		t.Fatalf("seeded rules over the API: %d", len(list))
	}

	w := r.do("POST", "/api/rules", `{"name":"swap","selector":{"node":"*","key":"swap_used"},"raise":"[VALUE] > 50","raiseFor":"3m","clear":"[VALUE] < 20","clearFor":"3m","severity":"warning"}`)
	r.want(w, 201)
	rule := decode[engine.Rule](t, w)
	if rule.ID == 0 || !rule.Enabled || rule.Type != "threshold" || rule.RaiseFor != "3m" {
		t.Fatalf("created = %+v", rule)
	}

	// PATCH changes only the sent fields.
	w = r.do("PATCH", "/api/rules/"+itoa(rule.ID), `{"raise":"[VALUE] > 60","selector":{"key":"swap/*"},"enabled":false}`)
	r.want(w, 200)
	p := decode[engine.Rule](t, w)
	if p.Raise != "[VALUE] > 60" || p.Selector.Key != "swap/*" || p.Enabled || p.Clear != "[VALUE] < 20" || p.Name != "swap" {
		t.Fatalf("patched = %+v", p)
	}

	r.want(r.do("DELETE", "/api/rules/"+itoa(rule.ID), ""), 204)
	r.want(r.do("DELETE", "/api/rules/"+itoa(rule.ID), ""), 404)
	r.want(r.do("PATCH", "/api/rules/"+itoa(rule.ID), `{"name":"x"}`), 404)
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestRuleValidationErrorsAre400WithMessage(t *testing.T) {
	r := newRig(t, nil)
	cases := []struct{ body, msg string }{
		{`{"name":"x","selector":{"key":"a"},"raise":"90","clear":"[VALUE] < 1"}`, "raise: condition"},
		{`{"name":"x","selector":{"key":"a"},"raise":"[VALUE] > 1","clear":"[VALUE] < 1","raiseFor":"soon"}`, "raiseFor"},
		{`{"name":"","selector":{"key":"a"},"raise":"[VALUE] > 1","clear":"[VALUE] < 1"}`, "name is required"},
		{`{"name":"x","selector":{"key":"a"},"raise":"[VALUE] > 1","clear":"[VALUE] < 1","bogus":1}`, "unknown field"},
		{`not json`, "body"},
	}
	for _, c := range cases {
		w := r.do("POST", "/api/rules", c.body)
		if w.Code != 400 || !strings.Contains(w.Body.String(), c.msg) {
			t.Errorf("%s: %d %s, want 400 containing %q", c.body, w.Code, w.Body.String(), c.msg)
		}
	}
	w := r.do("PATCH", "/api/rules/1", `{"clear":"nope"}`)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "clear: condition") {
		t.Errorf("patch: %d %s", w.Code, w.Body.String())
	}
	r.want(r.do("PATCH", "/api/rules/abc", `{}`), 400)
}

// raise opens a disk issue on orion through the API's engine.
func (r *rig) raise() int64 {
	r.t.Helper()
	for _, x := range decode[[]engine.Rule](r.t, r.do("GET", "/api/rules", "")) {
		if x.Name != "Disk usage" {
			r.want(r.do("DELETE", "/api/rules/"+itoa(x.ID), ""), 204)
		}
	}
	r.st.EnsureNode("orion", "host", "t")
	r.st.SetNodeInfo("orion", "orion", "", "t")
	r.st.SetItemMeta("orion", "fs_usage/root", "t", state.Meta{Name: "disk /", Unit: "%", Kind: state.KindNumber})
	for i := 0; i <= 20; i++ {
		r.st.Observe(state.Observation{Node: "orion", Key: "fs_usage/root", Source: "t", Raw: "92", At: r.now})
		r.eng.Evaluate()
		r.now = r.now.Add(time.Minute)
	}
	ps := decode[[]engine.Issue](r.t, r.do("GET", "/api/issues", ""))
	if len(ps) != 1 {
		r.t.Fatalf("issues = %+v", ps)
	}
	return ps[0].ID
}

func TestIssuesAndDecisions(t *testing.T) {
	r := newRig(t, nil)
	id := r.raise()

	w := r.do("GET", "/api/issues", "")
	var raw []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"id", "title", "severity", "root", "children", "opened", "triage", "ref", "events"} {
		if _, ok := raw[0][k]; !ok {
			t.Errorf("list entry lacks %q (front end shape)", k)
		}
	}
	ev := raw[0]["events"].([]any)[0].(map[string]any)
	if ev["who"] != "core" || ev["text"] == "" || ev["at"] == "" {
		t.Errorf("event = %v", ev)
	}
	if raw[0]["title"] != "orion disk / at 92 %" {
		t.Errorf("title = %v", raw[0]["title"])
	}

	one := decode[engine.Issue](t, r.do("GET", "/api/issues/L"+itoa(id), ""))
	if one.ID != id || len(one.Events) != 1 {
		t.Fatalf("detail = %+v", one)
	}
	r.want(r.do("GET", "/api/issues/L999", ""), 404)

	until := r.now.Add(time.Hour).Format(time.RFC3339)
	w = r.do("POST", "/api/issues/L"+itoa(id)+"/decisions", `{"kind":"snooze","until":"`+until+`"}`)
	r.want(w, 200)
	sn := decode[engine.Issue](t, w)
	if sn.State != "snoozed" || sn.Events[len(sn.Events)-1].Who != "me" {
		t.Fatalf("snoozed = %+v", sn)
	}
	for _, c := range []struct{ body, msg string }{
		{`{"kind":"snooze"}`, "needs until"},
		{`{"kind":"snooze","until":"tomorrow"}`, "RFC3339"},
		{`{"kind":"snooze","until":"2020-01-01T00:00:00Z"}`, "future"},
		{`{"kind":"dance"}`, "must be snooze"},
	} {
		w := r.do("POST", "/api/issues/L"+itoa(id)+"/decisions", c.body)
		if w.Code != 400 || !strings.Contains(w.Body.String(), c.msg) {
			t.Errorf("%s: %d %s", c.body, w.Code, w.Body.String())
		}
	}
	r.want(r.do("POST", "/api/issues/L"+itoa(id)+"/decisions", `{"kind":"unsnooze"}`), 200)
	r.want(r.do("POST", "/api/issues/L999/decisions", `{"kind":"ignore"}`), 404)

	r.want(r.do("POST", "/api/issues/L"+itoa(id)+"/decisions", `{"kind":"ignore"}`), 200)
	if got := decode[[]engine.Issue](t, r.do("GET", "/api/issues", "")); len(got) != 0 {
		t.Errorf("ignored issue in the default list: %+v", got)
	}
	if got := decode[[]engine.Issue](t, r.do("GET", "/api/issues?all=1", "")); len(got) != 1 || got[0].State != "ignored" {
		t.Errorf("all=1: %+v", got)
	}
}

func TestForgetNodeOverAPI(t *testing.T) {
	r := newRig(t, nil)
	id := r.raise()
	r.want(r.do("DELETE", "/api/nodes/nosuch", ""), 404)
	r.want(r.do("DELETE", "/api/nodes/orion", ""), 204)
	if got := decode[[]state.Node](t, r.do("GET", "/api/nodes", "")); len(got) != 0 {
		t.Errorf("nodes after forget: %+v", got)
	}
	p := decode[engine.Issue](t, r.do("GET", "/api/issues/L"+itoa(id), ""))
	if p.State != "resolved" || p.Events[len(p.Events)-1].Text != "node forgotten" {
		t.Errorf("issue = %+v", p)
	}
	if got := decode[[]engine.Issue](t, r.do("GET", "/api/issues", "")); len(got) != 0 {
		t.Errorf("default list after forget: %+v", got)
	}
	if got := decode[[]engine.Issue](t, r.do("GET", "/api/issues?all=1", "")); len(got) != 1 {
		t.Errorf("all=1 after forget: %+v", got)
	}
}

func TestEventsStreamFiresOnIssueChange(t *testing.T) {
	r := newRig(t, nil)
	srv := httptest.NewServer(r.h)
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/api/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	buf := make([]byte, 256)
	if n, _ := resp.Body.Read(buf); !strings.Contains(string(buf[:n]), "retry") {
		t.Fatalf("no preamble: %q", buf[:n])
	}
	got := make(chan string, 1)
	go func() {
		n, _ := resp.Body.Read(buf)
		got <- string(buf[:n])
	}()
	time.Sleep(100 * time.Millisecond)
	// A rule change (no state change) notifies through the engine.
	r.do("POST", "/api/rules", `{"name":"x","selector":{"key":"a"},"raise":"[VALUE] > 1","clear":"[VALUE] < 1"}`)
	select {
	case s := <-got:
		if !strings.Contains(s, "event: change") {
			t.Fatalf("stream = %q", s)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no change event on a rule change")
	}
}

func TestEndpointsSitBehindAuth(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct horse battery"), bcrypt.MinCost)
	a, err := auth.New(t.Context(), config.Auth{Basic: config.Basic{Users: []config.BasicUser{{Name: "alex", PasswordHash: string(hash)}}}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := newRig(t, a)
	for _, c := range [][2]string{
		{"GET", "/api/rules"}, {"POST", "/api/rules"}, {"PATCH", "/api/rules/1"}, {"DELETE", "/api/rules/1"},
		{"GET", "/api/issues"}, {"GET", "/api/issues/1"}, {"POST", "/api/issues/1/decisions"}, {"DELETE", "/api/nodes/x"},
		{"GET", "/api/map"}, {"POST", "/api/map/nodes"}, {"PATCH", "/api/map/nodes/x"}, {"DELETE", "/api/map/nodes/x"},
		{"POST", "/api/map/links"}, {"PATCH", "/api/map/links/1"}, {"DELETE", "/api/map/links/1"}, {"POST", "/api/map/import"},
		{"GET", "/api/holds"}, {"PUT", "/api/holds/x"}, {"DELETE", "/api/holds/x"},
		{"GET", "/api/events"}, {"POST", "/api/nodes/x/refresh"}, {"GET", "/api/nodes/x/agent"},
	} {
		if w := r.do(c[0], c[1], `{}`); w.Code != 401 {
			t.Errorf("%s %s without credentials: %d", c[0], c[1], w.Code)
		}
	}
	req := httptest.NewRequest("GET", "/api/rules", nil)
	req.SetBasicAuth("alex", "correct horse battery")
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Errorf("with credentials: %d", w.Code)
	}
}

func TestRuleSelectorKindLists(t *testing.T) {
	r := newRig(t, nil)
	w := r.do("POST", "/api/rules", `{"name":"machines","type":"availability","selector":{"node":"*","kinds":["host","vm","vm"],"tags":["prod"]}}`)
	r.want(w, 201)
	rule := decode[engine.Rule](t, w)
	if !reflect.DeepEqual(rule.Selector.Kinds, []string{"host", "vm"}) || !reflect.DeepEqual(rule.Selector.Tags, []string{"prod"}) {
		t.Fatalf("created %+v", rule.Selector)
	}
	if !strings.Contains(w.Body.String(), `"kinds":["host","vm"]`) || strings.Contains(w.Body.String(), `"kind":`) {
		t.Fatalf("body %s", w.Body.String())
	}
	// The single form still works and replaces the list; the rest is kept.
	w = r.do("PATCH", "/api/rules/"+itoa(rule.ID), `{"selector":{"kind":"lxc"}}`)
	r.want(w, 200)
	if got := decode[engine.Rule](t, w).Selector; !reflect.DeepEqual(got.Kinds, []string{"lxc"}) || !reflect.DeepEqual(got.Tags, []string{"prod"}) {
		t.Fatalf("patched %+v", got)
	}
	w = r.do("POST", "/api/rules", `{"name":"old","type":"availability","selector":{"node":"*","kind":"vm"}}`)
	r.want(w, 201)
	if got := decode[engine.Rule](t, w).Selector.Kinds; !reflect.DeepEqual(got, []string{"vm"}) {
		t.Fatalf("single kind %v", got)
	}
	r.want(r.do("POST", "/api/rules", `{"name":"bad","type":"availability","selector":{"kinds":["vm",""]}}`), 400)
	r.want(r.do("POST", "/api/rules", `{"name":"bad","type":"availability","selector":{"kind":"vm","kinds":["host"]}}`), 400)
	var all []engine.Rule
	for _, x := range decode[[]engine.Rule](t, r.do("GET", "/api/rules", "")) {
		all = append(all, x)
	}
	if len(all) < 3 {
		t.Fatalf("rules %d", len(all))
	}
}

func TestRuleMuteOverTheAPI(t *testing.T) {
	r := newRig(t, nil)
	list := decode[[]engine.Rule](t, r.do("GET", "/api/rules", ""))
	id := itoa(list[0].ID)
	if list[0].MutedUntil != nil {
		t.Fatalf("a new rule is muted: %+v", list[0])
	}
	until := r.now.Add(time.Hour).UTC().Format(time.RFC3339)
	w := r.do("PATCH", "/api/rules/"+id, `{"mutedUntil":"`+until+`","mutedBy":"someone else"}`)
	r.want(w, 200)
	got := decode[engine.Rule](t, w)
	if got.MutedUntil == nil || got.MutedUntil.UTC().Format(time.RFC3339) != until || got.MutedBy != "me" {
		t.Fatalf("muted = %+v", got)
	}
	// A later PATCH of other fields keeps the mute and its author.
	w = r.do("PATCH", "/api/rules/"+id, `{"enabled":false,"mutedBy":"x"}`)
	r.want(w, 200)
	if got = decode[engine.Rule](t, w); got.MutedUntil == nil || got.MutedBy != "me" || got.Enabled {
		t.Fatalf("after a patch of another field = %+v", got)
	}
	// GET returns it.
	for _, x := range decode[[]engine.Rule](t, r.do("GET", "/api/rules", "")) {
		if itoa(x.ID) == id && (x.MutedUntil == nil || x.MutedBy != "me") {
			t.Fatalf("GET lost the mute: %+v", x)
		}
	}
	r.want(r.do("PATCH", "/api/rules/"+id, `{"mutedUntil":"`+r.now.Add(-time.Minute).UTC().Format(time.RFC3339)+`"}`), 400)
	r.want(r.do("PATCH", "/api/rules/"+id, `{"mutedUntil":"tomorrow"}`), 400)
	w = r.do("PATCH", "/api/rules/"+id, `{"mutedUntil":null}`)
	r.want(w, 200)
	if got = decode[engine.Rule](t, w); got.MutedUntil != nil || got.MutedBy != "" {
		t.Fatalf("unmuted = %+v", got)
	}
}

func TestInformationalIssuesFieldAndFilter(t *testing.T) {
	r := newRig(t, nil)
	disk := r.raise()
	w := r.do("POST", "/api/rules", `{"name":"swap","selector":{"node":"*","key":"swap_used"},"raise":"[VALUE] > 50","raiseFor":"0s","clear":"[VALUE] < 20","clearFor":"3m","severity":"warning","informational":true}`)
	r.want(w, 201)
	if !decode[engine.Rule](t, w).Informational {
		t.Fatal("rule did not keep informational")
	}
	r.st.SetItemMeta("orion", "swap_used", "t", state.Meta{Name: "swap", Unit: "%", Kind: state.KindNumber})
	for i := 0; i < 5; i++ {
		r.st.Observe(state.Observation{Node: "orion", Key: "swap_used", Source: "t", Raw: "90", At: r.now})
		r.eng.Evaluate()
		r.now = r.now.Add(time.Minute)
	}
	all := decode[[]engine.Issue](t, r.do("GET", "/api/issues", ""))
	if len(all) != 2 {
		t.Fatalf("default list keeps both: %+v", all)
	}
	for _, p := range all {
		if p.Informational != (p.ID != disk) {
			t.Errorf("issue %d informational = %v", p.ID, p.Informational)
		}
	}
	ex := decode[[]engine.Issue](t, r.do("GET", "/api/issues?informational=exclude", ""))
	if len(ex) != 1 || ex[0].ID != disk {
		t.Errorf("exclude: %+v", ex)
	}
	only := decode[[]engine.Issue](t, r.do("GET", "/api/issues?informational=only", ""))
	if len(only) != 1 || !only[0].Informational {
		t.Errorf("only: %+v", only)
	}
	// The map counts only the non-informational issue.
	open, _ := r.eng.NodeSummary()
	if open["orion"] != 1 {
		t.Errorf("node open count = %d, want 1", open["orion"])
	}
}

func TestIssueRoutesTakeRef(t *testing.T) {
	r := newRig(t, nil)
	id := r.raise()
	ref := "L" + itoa(id)
	for _, p := range []string{ref, strings.ToLower(ref)} {
		w := r.do("GET", "/api/issues/"+p, "")
		r.want(w, 200)
		if got := decode[engine.Issue](t, w); got.Ref != ref {
			t.Errorf("%s: ref = %q", p, got.Ref)
		}
	}
	r.want(r.do("POST", "/api/issues/"+ref+"/decisions", `{"kind":"ignore"}`), 200)
	// An issue without a note has no number: its id is not a vault number.
	r.want(r.do("GET", "/api/issues/"+itoa(id), ""), 404)
	w := r.do("GET", "/api/issues/L99", "")
	r.want(w, 404)
	if !strings.Contains(w.Body.String(), `"error":"issue not found"`) {
		t.Errorf("unknown: %s", w.Body.String())
	}
	r.want(r.do("GET", "/api/issues/Lx", ""), 400)
	r.want(r.do("GET", "/api/problems", ""), 404)
	r.want(r.do("GET", "/api/problems/"+itoa(id), ""), 404)
}

// numbered inserts two issues of one fingerprint family and gives both the
// vault number 246 (a reopen shares its note).
func (r *rig) numbered() (a, b engine.Issue) {
	r.t.Helper()
	mk := func(fp string) engine.Issue {
		p, err := r.db.InsertIssue(engine.Issue{Fingerprint: fp, Node: "n", Title: "t", State: "open", Severity: "warning", Opened: r.now},
			engine.Event{At: r.now, Kind: "raised", Who: "core", Text: "x"})
		if err != nil {
			r.t.Fatal(err)
		}
		return p
	}
	a, b = mk("fp-a"), mk("fp-b")
	if err := r.db.SetNote(a.ID, 246, "246 a.md"); err != nil {
		r.t.Fatal(err)
	}
	if err := r.db.SetNote(b.ID, 246, "246 a.md"); err != nil {
		r.t.Fatal(err)
	}
	return a, b
}

func TestResolveNumber(t *testing.T) {
	r := newRig(t, nil)
	a, b := r.numbered()
	for _, p := range []string{"246", "%23246"} {
		w := r.do("GET", "/api/issues/"+p, "")
		r.want(w, 200)
		got := decode[engine.Issue](t, w)
		if got.ID != b.ID || got.Ref != "#246" || got.Local != "L"+itoa(b.ID) || got.Number != 246 || got.Note != "246 a.md" {
			t.Errorf("%s: %+v", p, got)
		}
	}
	w := r.do("GET", "/api/issues/L"+itoa(a.ID), "")
	r.want(w, 200)
	if got := decode[engine.Issue](t, w); got.ID != a.ID || got.Ref != "#246" {
		t.Errorf("local ref of the older issue: %+v", got)
	}
	r.want(r.do("GET", "/api/issues/999", ""), 404)
	w = r.do("GET", "/api/issues?number=246", "")
	r.want(w, 200)
	ps := decode[[]engine.Issue](t, w)
	if len(ps) != 2 || ps[0].ID != b.ID || ps[1].ID != a.ID || len(ps[0].Events) == 0 {
		t.Errorf("by number: %+v", ps)
	}
	r.want(r.do("GET", "/api/issues?number=x", ""), 400)
	ps = decode[[]engine.Issue](t, r.do("GET", "/api/issues?number=999", ""))
	if len(ps) != 0 {
		t.Errorf("unknown number: %+v", ps)
	}
}

func TestNoteLinkInIssueJSON(t *testing.T) {
	r := newRig(t, nil)
	_, b := r.numbered()
	srv := &api.Server{State: r.st, Now: func() time.Time { return r.now }, Engine: r.eng, Map: r.m,
		NoteLinkTemplate: "obsidian://open?vault=Notes&file=Issues/{file}"}
	req := httptest.NewRequest("GET", "/api/issues/%23246", nil)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	r.want(w, 200)
	if got := decode[engine.Issue](t, w); got.ID != b.ID || got.NoteLink != "obsidian://open?vault=Notes&file=Issues/246%20a" {
		t.Errorf("noteLink = %q", got.NoteLink)
	}
	w = httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/api/issues", nil))
	if ps := decode[[]engine.Issue](t, w); len(ps) != 2 || ps[0].NoteLink == "" {
		t.Errorf("list noteLink: %+v", ps)
	}
	// Without a template the field is left out.
	w = r.do("GET", "/api/issues/%23246", "")
	r.want(w, 200)
	if strings.Contains(w.Body.String(), "noteLink") {
		t.Error("noteLink present without a template")
	}
}

func TestIssueNoteFields(t *testing.T) {
	r := newRig(t, nil)
	a, _ := r.numbered()
	dir := t.TempDir()
	body := "---\nid: 246\nstatus: open\npriority: high\nnext_action: replace the fan\npanopticon: " + itoa(a.ID) + "\n---\n\n# x\n"
	if err := os.WriteFile(filepath.Join(dir, "246 a.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	v := tracker.New(dir, time.UTC, r.db, r.eng, func() time.Time { return r.now }, nil)
	srv := &api.Server{State: r.st, Now: func() time.Time { return r.now }, Engine: r.eng, Map: r.m, NoteFields: v.ReadFields}
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/api/issues/246", nil))
	r.want(w, 200)
	if !strings.Contains(w.Body.String(), `"noteFields":{"status":"open","priority":"high","nextAction":"replace the fan"}`) {
		t.Errorf("body %s", w.Body.String())
	}
	// Without a vault or a note the field is left out.
	w = r.do("GET", "/api/issues/246", "")
	r.want(w, 200)
	if strings.Contains(w.Body.String(), "noteFields") {
		t.Error("noteFields without a vault")
	}
	srv.NoteFields = func(int64) (tracker.NoteFields, bool, error) { return tracker.NoteFields{}, false, nil }
	w = httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/api/issues/246", nil))
	if strings.Contains(w.Body.String(), "noteFields") {
		t.Error("noteFields without a note")
	}
}
