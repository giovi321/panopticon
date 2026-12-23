package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/disklayout"
	"github.com/giovi321/panopticon/internal/mcptoken"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

type fakeReviewer struct {
	component, actor string
	calls            int
}

func (f *fakeReviewer) Manual(component, actor string) (int64, error) {
	f.component, f.actor = component, actor
	f.calls++
	return 41, nil
}

type smartRig struct {
	*rig
	sent     []string // node + " " + payload
	reviewer *fakeReviewer
	// user is the signed-in account the requests of do carry: alex (admin) or
	// sam (viewer); empty sends no cookie.
	user    string
	cookies map[string]*http.Cookie
}

// newSmartRig serves host1 (the layout fixture: md0, two zfs pools, disks
// SER0001 to SER0007) with the store, a reviewer and a command sender.
func newSmartRig(t *testing.T) *smartRig {
	t.Helper()
	r := newRig(t, nil)
	now := func() time.Time { return r.now }
	tr := &disklayout.Tracker{State: r.st, Now: now}
	obs := func(node, key, raw string) {
		r.st.Observe(state.Observation{Node: node, Key: key, Source: "server-status", Raw: raw, At: r.now})
	}
	for _, s := range []string{"ser0001", "ser0002", "ser0003"} {
		obs("host1", "disk-"+s+"/disk_temperature", "34")
		obs("host1", "disk-"+s+"/disk_serial", strings.ToUpper(s))
	}
	obs("host2", "cpu_usage", "4")
	r.st.PutNode(state.Node{ID: "host2", Name: "host2", Kind: "host", Origin: state.OriginManual})
	r.st.PutNode(state.Node{ID: "ctr1", Name: "ctr1", Kind: "container", Origin: state.OriginManual})
	b, err := os.ReadFile("../disklayout/testdata/host1.json")
	if err != nil {
		t.Fatal(err)
	}
	tr.Topic("host1", b, false)
	sr := &smartRig{rig: r, reviewer: &fakeReviewer{}, user: "alex", cookies: map[string]*http.Cookie{}}
	adb, err := store.Open(filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { adb.Close() })
	a, err := auth.New(t.Context(), config.Auth{SessionTTL: config.Duration{Duration: time.Hour}, SessionMax: config.Duration{Duration: 3 * time.Hour}}, adb, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, role := range map[string]string{"alex": "admin", "sam": "viewer"} {
		if _, err := adb.CreateUser(store.User{Username: name, Source: "local", Role: role}); err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		if err := a.StartSession(w, httptest.NewRequest("POST", "/", nil), name, "local"); err != nil {
			t.Fatal(err)
		}
		sr.cookies[name] = w.Result().Cookies()[0]
	}
	srv := &api.Server{State: r.st, Now: now, Engine: r.eng, Storage: tr, Smart: r.db, SmartReviewer: sr.reviewer,
		SmartRun: func(node string, payload []byte) (string, error) {
			sr.sent = append(sr.sent, node+" "+string(payload))
			return "panopticon/" + node + "/cmd/smart-test-run", nil
		},
		Auth: a, MCPTokens: &mcptoken.Service{Store: r.db, Now: now}}
	r.h = srv.Handler()
	return sr
}

// do sends the request as the signed-in user of the rig, through the full
// chain: content type, cross-origin check, sign-in and role guard.
func (r *smartRig) do(method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if ck := r.cookies[r.user]; ck != nil {
		req.AddCookie(&http.Cookie{Name: ck.Name, Value: ck.Value})
	}
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	return w
}

func (r *smartRig) manifest(node, version string, features ...string) {
	r.st.SetAgentManifest(node, state.AgentManifest{Version: version, Hostname: node, Kind: "host", Features: features, At: r.now})
}

type hostsAnswer struct {
	Hosts []struct {
		Node         string `json:"node"`
		AgentVersion string `json:"agentVersion"`
		Feature      bool   `json:"feature"`
		Schedule     *struct {
			Type   string `json:"type"`
			Every  string `json:"every"`
			Day    any    `json:"day"`
			Window string `json:"window"`
			Disks  string `json:"disks"`
		} `json:"schedule"`
		LastRun *struct {
			EndedAt string         `json:"endedAt"`
			Counts  map[string]int `json:"counts"`
		} `json:"lastRun"`
		NextRun   string `json:"nextRun"`
		LastError string `json:"lastError"`
		Run       *struct {
			RunID string `json:"runId"`
		} `json:"run"`
		Groups []struct {
			Name           string `json:"name"`
			FirstCycleDone bool   `json:"firstCycleDone"`
		} `json:"groups"`
		Setup struct {
			Reason     string `json:"reason"`
			Version    string `json:"version"`
			Snippet    string `json:"snippet"`
			ConfigPath string `json:"configPath"`
		} `json:"setup"`
	} `json:"hosts"`
	LeftOut int `json:"leftOut"`
}

func TestHostsScheduleFromAgentConfig(t *testing.T) {
	r := newSmartRig(t)
	r.manifest("host1", "1.7.0", "config", "smart-tests")
	r.st.SetAgentConfig("host1", []byte(`{"v":1,"version":"1.7.0","config_path":"/etc/server-status/config.yaml","config":{"smart_tests":{"enabled":true,"type":"long","schedule":{"every":"monthly","day":15,"window":"01:00-05:00"},"disks":"arrays","arrays":["md0"]}}}`), r.now)
	r.st.SetSmartState("host1", state.RunView{Enabled: true, NextRun: "2026-12-15T01:00:00Z", RunID: "run1", RunState: "running", LastError: "boom"})
	end := r.now.Add(-48 * time.Hour)
	for i, res := range []string{"passed", "failed"} {
		if _, _, err := r.db.InsertSmartTest(store.SmartTest{Node: "host1", Component: "disk-ser0001", Type: "long", Result: res, RunID: "run0",
			StartedAt: end.Add(-time.Hour).Add(time.Duration(i) * time.Minute), EndedAt: end.Add(time.Duration(i) * time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	w := r.do("GET", "/api/smart/hosts", "")
	r.want(w, 200)
	got := decode[hostsAnswer](t, w)
	if len(got.Hosts) != 1 || got.Hosts[0].Node != "host1" {
		t.Fatalf("hosts: %s", w.Body.String())
	}
	h := got.Hosts[0]
	if !h.Feature || h.AgentVersion != "1.7.0" || h.Setup.Reason != "" {
		t.Errorf("row: %+v", h)
	}
	if h.Schedule == nil || h.Schedule.Every != "monthly" || h.Schedule.Window != "01:00-05:00" || h.Schedule.Type != "long" || h.Schedule.Disks != "arrays" || h.Schedule.Day.(float64) != 15 {
		t.Errorf("schedule: %+v", h.Schedule)
	}
	if h.NextRun != "2026-12-15T01:00:00Z" || h.LastError != "boom" || h.Run == nil || h.Run.RunID != "run1" {
		t.Errorf("run fields: %+v", h)
	}
	if h.LastRun == nil || h.LastRun.Counts["passed"] != 1 || h.LastRun.Counts["failed"] != 1 {
		t.Errorf("lastRun: %+v", h.LastRun)
	}
	if got.LeftOut != 1 {
		t.Errorf("leftOut = %d, want 1 (host2 reports no disk; the container is not a host)", got.LeftOut)
	}
}

func TestHostsSetupReasons(t *testing.T) {
	r := newSmartRig(t)
	// no manifest: the panopticon section is off
	got := decode[hostsAnswer](t, r.do("GET", "/api/smart/hosts", ""))
	if got.Hosts[0].Setup.Reason != "panopticon_off" || got.Hosts[0].Setup.Snippet != "" {
		t.Errorf("no manifest: %+v", got.Hosts[0].Setup)
	}
	// agent older than 1.7.0
	r.manifest("host1", "1.6.2")
	got = decode[hostsAnswer](t, r.do("GET", "/api/smart/hosts", ""))
	if s := got.Hosts[0].Setup; s.Reason != "update" || s.Version != "1.6.2" || s.Snippet != "" {
		t.Errorf("old agent: %+v", s)
	}
	// the config topic shows smart_tests but the manifest lacks the feature and the agent is old
	r.st.SetAgentConfig("host1", []byte(`{"v":1,"config":{"smart_tests":{"enabled":true}}}`), r.now)
	got = decode[hostsAnswer](t, r.do("GET", "/api/smart/hosts", ""))
	if got.Hosts[0].Setup.Reason != "update" {
		t.Errorf("old agent with a smart_tests config: %+v", got.Hosts[0].Setup)
	}
	// 1.7.0 without the feature: a snippet for this host
	r.manifest("host1", "1.7.0", "config")
	r.st.SetAgentConfig("host1", []byte(`{"v":1,"config_path":"/etc/server-status/config.yaml","config":{}}`), r.now)
	got = decode[hostsAnswer](t, r.do("GET", "/api/smart/hosts", ""))
	s := got.Hosts[0].Setup
	if s.Reason != "snippet" || s.ConfigPath != "/etc/server-status/config.yaml" {
		t.Fatalf("snippet: %+v", s)
	}
	for _, want := range []string{"smart_tests:", "enabled: true", "day: 15", "disks: arrays", "md0", "tank"} {
		if !strings.Contains(s.Snippet, want) {
			t.Errorf("snippet lacks %q:\n%s", want, s.Snippet)
		}
	}
}

func TestHostsFirstCycleDone(t *testing.T) {
	r := newSmartRig(t)
	r.manifest("host1", "1.7.0", "smart-tests")
	group := func() bool {
		got := decode[hostsAnswer](t, r.do("GET", "/api/smart/hosts", ""))
		for _, g := range got.Hosts[0].Groups {
			if g.Name == "md0" {
				return g.FirstCycleDone
			}
		}
		t.Fatalf("no md0 group: %+v", got.Hosts[0].Groups)
		return false
	}
	if group() {
		t.Fatal("done with no tests")
	}
	ids := map[string]int64{}
	for _, c := range []string{"disk-ser0001", "disk-ser0002"} {
		id, _, err := r.db.InsertSmartTest(store.SmartTest{Node: "host1", Component: c, Type: "long", Result: "passed",
			StartedAt: r.now.Add(-2 * time.Hour), EndedAt: r.now.Add(-time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		ids[c] = id
	}
	if group() {
		t.Fatal("done without reviews")
	}
	finish := func(c string, trigger string, testID *int64) {
		id, err := r.db.EnqueueReview(store.SmartReview{Node: "host1", Component: c, TestID: testID, Trigger: trigger, CreatedAt: r.now})
		if err != nil {
			t.Fatal(err)
		}
		if err := r.db.FinishReview(id, store.ReviewOutcome{State: "done", Verdict: "healthy", FinishedAt: r.now}); err != nil {
			t.Fatal(err)
		}
	}
	// a manual review that judges no test does not close the cycle
	finish("disk-ser0001", "manual", nil)
	finish("disk-ser0002", "manual", nil)
	if group() {
		t.Fatal("done with reviews that judge no test")
	}
	for c, id := range ids {
		id := id
		finish(c, "test", &id)
	}
	if !group() {
		t.Fatal("not done with every member tested and its test reviewed")
	}
}

func TestRunSendsCommandPayload(t *testing.T) {
	r := newSmartRig(t)
	r.manifest("host1", "1.7.0", "smart-tests")
	w := r.do("POST", "/api/smart/hosts/host1/run", `{"disks":["disk-ser0001"],"type":"short"}`)
	r.want(w, 202)
	if len(r.sent) != 1 || r.sent[0] != `host1 {"disks":["sda"],"type":"short"}` {
		t.Fatalf("sent %q", r.sent)
	}
	// a device name of the layout is accepted as well, no body runs everything
	r.sent = nil
	r.want(r.do("POST", "/api/smart/hosts/host1/run", `{"disks":["sdb"]}`), 202)
	r.want(r.do("POST", "/api/smart/hosts/host1/run", ``), 202)
	if len(r.sent) != 2 || r.sent[0] != `host1 {"disks":["sdb"]}` || r.sent[1] != `host1 {}` {
		t.Fatalf("sent %q", r.sent)
	}
	// refused: unknown type, unknown disk, unknown node
	r.sent = nil
	r.want(r.do("POST", "/api/smart/hosts/host1/run", `{"type":"conveyance"}`), 400)
	r.want(r.do("POST", "/api/smart/hosts/host1/run", `{"disks":["disk-nope"]}`), 400)
	r.want(r.do("POST", "/api/smart/hosts/nope/run", `{}`), 404)
	if len(r.sent) != 0 {
		t.Errorf("a refused run was sent: %q", r.sent)
	}
}

func TestViewerReadsSmartButCannotWrite(t *testing.T) {
	r := newSmartRig(t)
	r.manifest("host1", "1.7.0", "smart-tests")
	r.user = "sam"
	r.want(r.do("GET", "/api/smart/hosts", ""), 200)
	r.want(r.do("GET", "/api/smart/tests", ""), 200)
	r.want(r.do("GET", "/api/smart/reviews?component=disk-ser0001", ""), 200)
	r.want(r.do("POST", "/api/smart/hosts/host1/run", `{"type":"long"}`), 403)
	r.want(r.do("POST", "/api/smart/reviews", `{"component":"disk-ser0001"}`), 403)
	if len(r.sent) != 0 || r.reviewer.calls != 0 {
		t.Errorf("a viewer started something: sent %q, reviews %d", r.sent, r.reviewer.calls)
	}
}

func TestAdminWritesSmart(t *testing.T) {
	r := newSmartRig(t)
	r.manifest("host1", "1.7.0", "smart-tests")
	r.want(r.do("POST", "/api/smart/hosts/host1/run", `{"type":"long"}`), 202)
	r.want(r.do("POST", "/api/smart/reviews", `{"component":"disk-ser0001"}`), 202)
	if len(r.sent) != 1 || r.reviewer.calls != 1 {
		t.Errorf("admin: sent %q, reviews %d", r.sent, r.reviewer.calls)
	}
}

// A JSON write needs its content type: the rule sits in front of the SMART
// handlers.
func TestSmartWriteNeedsJSONContentType(t *testing.T) {
	r := newSmartRig(t)
	req := httptest.NewRequest("POST", "/api/smart/reviews", strings.NewReader(`{"component":"disk-ser0001"}`))
	req.AddCookie(&http.Cookie{Name: r.cookies["alex"].Name, Value: r.cookies["alex"].Value})
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	r.want(w, http.StatusUnsupportedMediaType)
	if r.reviewer.calls != 0 {
		t.Error("a write without a content type reached the reviewer")
	}
}

// A browser write from another site is refused before the handler.
func TestSmartWriteRefusesCrossSite(t *testing.T) {
	r := newSmartRig(t)
	req := httptest.NewRequest("POST", "/api/smart/reviews", strings.NewReader(`{"component":"disk-ser0001"}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: r.cookies["alex"].Name, Value: r.cookies["alex"].Value})
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	r.want(w, http.StatusForbidden)
	req = httptest.NewRequest("POST", "/api/smart/reviews", strings.NewReader(`{"component":"disk-ser0001"}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: r.cookies["alex"].Name, Value: r.cookies["alex"].Value})
	req.Header.Set("Origin", "https://evil.example.org")
	w = httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	r.want(w, http.StatusForbidden)
	if r.reviewer.calls != 0 {
		t.Error("a cross-site write reached the reviewer")
	}
}

func TestManualReview(t *testing.T) {
	r := newSmartRig(t)
	w := r.do("POST", "/api/smart/reviews", `{"component":"disk-ser0001"}`)
	r.want(w, 202)
	if r.reviewer.component != "disk-ser0001" || r.reviewer.calls != 1 || !strings.Contains(w.Body.String(), "41") {
		t.Errorf("reviewer %+v, body %s", r.reviewer, w.Body.String())
	}
	r.want(r.do("POST", "/api/smart/reviews", `{}`), 400)
}

func TestTestsOmitPayloadByDefault(t *testing.T) {
	r := newSmartRig(t)
	for i, c := range []string{"disk-ser0001", "disk-ser0002"} {
		if _, _, err := r.db.InsertSmartTest(store.SmartTest{Node: "host1", Component: c, Type: "long", Result: "passed",
			StartedAt: r.now.Add(-time.Duration(i+2) * time.Hour), EndedAt: r.now.Add(-time.Duration(i+1) * time.Hour),
			Payload: []byte(`{"smartctl":{"x":1}}`)}); err != nil {
			t.Fatal(err)
		}
	}
	w := r.do("GET", "/api/smart/tests?node=host1", "")
	r.want(w, 200)
	if strings.Contains(w.Body.String(), "payload") || strings.Contains(w.Body.String(), "smartctl") {
		t.Errorf("payload sent by default: %s", w.Body.String())
	}
	rows := decode[[]map[string]any](t, w)
	if len(rows) != 2 || rows[0]["component"] != "disk-ser0001" || rows[0]["result"] != "passed" {
		t.Errorf("rows (newest first): %v", rows)
	}
	w = r.do("GET", "/api/smart/tests?component=disk-ser0002&payload=1&limit=5", "")
	rows = decode[[]map[string]any](t, w)
	if len(rows) != 1 || rows[0]["payload"] == nil {
		t.Errorf("payload=1: %s", w.Body.String())
	}
	if rows = decode[[]map[string]any](t, r.do("GET", "/api/smart/tests?limit=1", "")); len(rows) != 1 {
		t.Errorf("limit: %v", rows)
	}
	if rows = decode[[]map[string]any](t, r.do("GET", "/api/smart/tests?node=nope", "")); rows == nil || len(rows) != 0 {
		t.Errorf("empty must be a list: %v", rows)
	}
}

func TestReviewsList(t *testing.T) {
	r := newSmartRig(t)
	id, err := r.db.EnqueueReview(store.SmartReview{Node: "host1", Component: "disk-ser0001", Trigger: "manual", CreatedAt: r.now})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.db.FinishReview(id, store.ReviewOutcome{State: "done", Verdict: "watch", BaseVerdict: "healthy", ArrayRisk: "at_risk", Summary: "one reallocated sector",
		Reasons: json.RawMessage(`["reallocated 1"]`), RawText: "secret raw", FinishedAt: r.now}); err != nil {
		t.Fatal(err)
	}
	w := r.do("GET", "/api/smart/reviews?component=disk-ser0001", "")
	r.want(w, 200)
	rows := decode[[]map[string]any](t, w)
	if len(rows) != 1 || rows[0]["verdict"] != "watch" || rows[0]["baseVerdict"] != "healthy" || rows[0]["summary"] != "one reallocated sector" {
		t.Fatalf("rows: %s", w.Body.String())
	}
	if strings.Contains(w.Body.String(), "secret raw") {
		t.Error("raw reply text is served")
	}
	r.want(r.do("GET", "/api/smart/reviews", ""), 400)
}

func TestDisksCarryVerdict(t *testing.T) {
	r := newSmartRig(t)
	if _, _, err := r.db.InsertSmartTest(store.SmartTest{Node: "host1", Component: "disk-ser0001", Type: "long", Result: "passed",
		StartedAt: r.now.Add(-2 * time.Hour), EndedAt: r.now.Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	id, err := r.db.EnqueueReview(store.SmartReview{Node: "host1", Component: "disk-ser0001", Trigger: "test", CreatedAt: r.now})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.db.FinishReview(id, store.ReviewOutcome{State: "done", Verdict: "replace_soon", FinishedAt: r.now}); err != nil {
		t.Fatal(err)
	}
	type d struct {
		ID        string `json:"id"`
		Verdict   string `json:"verdict"`
		VerdictAt string `json:"verdict_at"`
		LastTest  *struct {
			Type   string `json:"type"`
			Result string `json:"result"`
			At     string `json:"at"`
		} `json:"last_test"`
	}
	by := map[string]d{}
	for _, x := range decode[[]d](t, r.do("GET", "/api/disks?host=host1", "")) {
		by[x.ID] = x
	}
	a := by["disk-ser0001"]
	if a.Verdict != "replace_soon" || a.VerdictAt == "" || a.LastTest == nil || a.LastTest.Type != "long" || a.LastTest.Result != "passed" || a.LastTest.At == "" {
		t.Errorf("reviewed disk: %+v", a)
	}
	if b := by["disk-ser0002"]; b.Verdict != "" || b.LastTest != nil {
		t.Errorf("disk without tests: %+v", b)
	}
}

func TestMCPTokenCannotWrite(t *testing.T) {
	r := newSmartRig(t)
	r.manifest("host1", "1.7.0", "smart-tests")
	_, secret, err := (&mcptoken.Service{Store: r.db, Now: func() time.Time { return r.now }}).Create("reader", "alex")
	if err != nil {
		t.Fatal(err)
	}
	send := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+secret)
		w := httptest.NewRecorder()
		r.h.ServeHTTP(w, req)
		return w
	}
	// A token is checked on /mcp only: anywhere else it is no identity.
	r.want(send("POST", "/api/smart/hosts/host1/run", `{}`), 401)
	r.want(send("POST", "/api/smart/reviews", `{"component":"disk-ser0001"}`), 401)
	r.want(send("GET", "/api/smart/hosts", ""), 401)
	if len(r.sent) != 0 || r.reviewer.calls != 0 {
		t.Errorf("a token started something: %q %d", r.sent, r.reviewer.calls)
	}
}

func TestRunNeedsAgentWithTests(t *testing.T) {
	r := newSmartRig(t)
	r.want(r.do("POST", "/api/smart/hosts/host1/run", `{}`), 409) // no manifest
	r.manifest("host1", "1.6.0")
	r.want(r.do("POST", "/api/smart/hosts/host1/run", `{}`), 409) // agent without the feature
	if len(r.sent) != 0 {
		t.Errorf("sent %q", r.sent)
	}
}

func TestManualReviewUnknownDisk(t *testing.T) {
	r := newSmartRig(t)
	r.want(r.do("POST", "/api/smart/reviews", `{"component":"disk-nope"}`), 404)
	if r.reviewer.calls != 0 {
		t.Error("reviewer called for an unknown disk")
	}
}

func TestLastRunWithoutRunIDStandsAlone(t *testing.T) {
	r := newSmartRig(t)
	r.manifest("host1", "1.7.0", "smart-tests")
	for i := 0; i < 3; i++ {
		if _, _, err := r.db.InsertSmartTest(store.SmartTest{Node: "host1", Component: "disk-ser0001", Type: "short", Result: "passed",
			StartedAt: r.now.Add(-time.Duration(i+1) * 24 * time.Hour), EndedAt: r.now.Add(-time.Duration(i+1)*24*time.Hour + time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	got := decode[hostsAnswer](t, r.do("GET", "/api/smart/hosts", ""))
	if lr := got.Hosts[0].LastRun; lr == nil || lr.Counts["passed"] != 1 {
		t.Errorf("lastRun: %+v", lr)
	}
}

// A disk row says whether its host's agent can run self-tests, so a drive
// block needs no second request to know.
func TestDisksCarrySmartTests(t *testing.T) {
	r := newSmartRig(t)
	type d struct {
		ID         string `json:"id"`
		SmartTests bool   `json:"smartTests"`
	}
	rows := decode[[]d](t, r.do("GET", "/api/disks?host=host1", ""))
	if len(rows) == 0 || rows[0].SmartTests {
		t.Fatalf("no agent feature: %+v", rows)
	}
	r.manifest("host1", "1.7.0", "smart-tests")
	for _, x := range decode[[]d](t, r.do("GET", "/api/disks?host=host1", "")) {
		if !x.SmartTests {
			t.Errorf("%s: smartTests false with the feature on", x.ID)
		}
	}
}

func TestVirtualDiskGetsNoReviewOrTest(t *testing.T) {
	r := newSmartRig(t)
	r.manifest("host1", "1.7.0", "smart-tests")
	for k, v := range map[string]string{"disk-virt1/disk_model": "QEMU HARDDISK", "disk-virt1/disk_serial": "SER0009", "disk-virt1/disk_temperature": "30"} {
		r.st.Observe(state.Observation{Node: "host1", Key: k, Source: "server-status", Raw: v, At: r.now})
	}
	r.want(r.do("POST", "/api/smart/reviews", `{"component":"disk-virt1"}`), 404)
	if r.reviewer.calls != 0 {
		t.Error("reviewer called for a virtual disk")
	}
	if w := r.do("POST", "/api/smart/hosts/host1/run", `{"disks":["disk-virt1"],"type":"short"}`); w.Code == 202 {
		t.Errorf("a self-test was started on a virtual disk: %d %s", w.Code, w.Body.String())
	}
	if len(r.sent) != 0 {
		t.Errorf("sent %q", r.sent)
	}
}
