package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/checks"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/mcptoken"
	"github.com/giovi321/panopticon/internal/store"
)

// fakeChecks answers for the checks and records what it was asked. err, when
// set, is what every call that can fail returns.
type fakeChecks struct {
	rows  []checks.Row
	err   error
	res   checks.TestResult
	calls []string
	draft config.ProbeCheck
}

func (f *fakeChecks) call(format string, a ...any) {
	f.calls = append(f.calls, fmt.Sprintf(format, a...))
}

func (f *fakeChecks) List(node string, _ time.Time) []checks.Row {
	f.call("list %s", node)
	return slices.DeleteFunc(slices.Clone(f.rows), func(r checks.Row) bool { return node != "" && r.Node != node })
}

func (f *fakeChecks) Detail(ref, rng string, _ time.Time) (checks.Detail, error) {
	f.call("detail %s %s", ref, rng)
	if rng != "24h" && rng != "7d" && rng != "30d" && rng != "1y" {
		return checks.Detail{}, fmt.Errorf("%w: range %q", checks.ErrInvalid, rng)
	}
	if f.err != nil {
		return checks.Detail{}, f.err
	}
	return checks.Detail{Row: f.rows[0], Range: rng, Buckets: []checks.Bucket{},
		Changes: []store.CheckChange{{State: "down", Err: `Get "https://files.example.org/status?token=abc": refused`}}}, nil
}

func (f *fakeChecks) Changes(ref string, before time.Time, limit int) ([]store.CheckChange, error) {
	f.call("changes %s %s %d", ref, before.Format(time.RFC3339), limit)
	return []store.CheckChange{{State: "up"}}, f.err
}

func (f *fakeChecks) Beats(ref string, from, to time.Time) ([]checks.Beat, error) {
	f.call("beats %s %s %s", ref, from.Format(time.RFC3339), to.Format(time.RFC3339))
	return []checks.Beat{{S: "up"}}, f.err
}

func (f *fakeChecks) Test(_ context.Context, who string, draft config.ProbeCheck) (checks.TestResult, error) {
	f.call("test %s", who)
	f.draft = draft
	return f.res, f.err
}

func (f *fakeChecks) Pause(ref string, until time.Time, note, who, source string) (store.CheckPause, error) {
	f.call("pause %s %s %q %s %s", ref, until.Format(time.RFC3339), note, who, source)
	return store.CheckPause{Until: until, Note: note, SetBy: who, Source: source}, f.err
}

func (f *fakeChecks) Resume(ref, who, source string) error {
	f.call("resume %s %s %s", ref, who, source)
	return f.err
}

// secretTarget carries what a viewer must not read.
const secretTarget = "https://u:pw@files.example.org/status?token=abc"

// wantMaskedTarget fails when body shows the secrets of secretTarget or has
// lost the rest of it.
func wantMaskedTarget(t *testing.T, body string) {
	t.Helper()
	if strings.Contains(body, "pw") || strings.Contains(body, "abc") || !strings.Contains(body, "@files.example.org/status?token=") {
		t.Errorf("target not masked: %s", body)
	}
}

func twoRows() []checks.Row {
	ratio := 0.5
	up := checks.Uptime{Ratio: &ratio, Counted: 2}
	beat := checks.Beat{S: "down", Err: `Get "https://files.example.org/status?token=abc": refused`}
	return []checks.Row{
		{Ref: "host1/web", Node: "host1", ID: "web", State: "down", Target: secretTarget, Last: &beat, Beats: []checks.Beat{beat},
			Uptime: map[string]checks.Uptime{"24h": up}},
		{Ref: "host2/db", Node: "host2", ID: "db", State: "up", Target: "192.0.2.10:5432", Beats: []checks.Beat{}},
	}
}

func checksRig(t *testing.T, f *fakeChecks) (*rig, *api.Server) {
	r := newRig(t, nil)
	srv := &api.Server{State: r.st, Now: func() time.Time { return r.now }, Engine: r.eng, Checks: f}
	r.h = srv.Handler()
	return r, srv
}

func TestChecksListJSON(t *testing.T) {
	f := &fakeChecks{rows: twoRows()}
	r, _ := checksRig(t, f)
	w := r.do("GET", "/api/checks", "")
	r.want(w, 200)
	got := decode[[]checks.Row](t, w)
	if len(got) != 2 || got[0].Ref != "host1/web" || len(got[0].Beats) != 1 || got[0].Uptime["24h"].Ratio == nil || *got[0].Uptime["24h"].Ratio != 0.5 {
		t.Fatalf("list = %s", w.Body)
	}
	if strings.Contains(w.Body.String(), "abc") {
		t.Errorf("error text not masked: %s", w.Body)
	}
	wantMaskedTarget(t, w.Body.String())
	if got[1].Target != "192.0.2.10:5432" {
		t.Errorf("host:port target = %q", got[1].Target)
	}
	for query, want := range map[string]string{"?node=host2": "host2/db", "?state=down": "host1/web"} {
		if got := decode[[]checks.Row](t, r.do("GET", "/api/checks"+query, "")); len(got) != 1 || got[0].Ref != want {
			t.Errorf("%s = %+v", query, got)
		}
	}
	if w := r.do("GET", "/api/checks?node=host3", ""); strings.TrimSpace(w.Body.String()) != "[]" {
		t.Errorf("empty list = %s", w.Body)
	}
	// The service filters by node, so it computes no other node's rows.
	if !slices.Contains(f.calls, "list host2") {
		t.Errorf("calls %q", f.calls)
	}
}

func TestCheckViews(t *testing.T) {
	_, srv := checksRig(t, &fakeChecks{rows: twoRows()})
	d, err := srv.CheckDetail("host1/web")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []any{srv.CheckList("host1", ""), d} {
		b, err := json.Marshal(v)
		if err != nil || !strings.Contains(string(b), "host1/web") || strings.Contains(string(b), "abc") || strings.Contains(string(b), "host2") {
			t.Errorf("view = %s, %v", b, err)
		}
	}
	off := &api.Server{}
	if _, err := off.CheckDetail("host1/web"); err == nil {
		t.Error("detail without a service: no error")
	}
	if b, _ := json.Marshal(off.CheckList("", "")); string(b) != "[]" {
		t.Errorf("list without a service = %s", b)
	}
}

func TestCheckDetailRange(t *testing.T) {
	f := &fakeChecks{rows: twoRows()}
	r, _ := checksRig(t, f)
	w := r.do("GET", "/api/checks/host1/web?range=1y", "")
	r.want(w, 200)
	if strings.Contains(w.Body.String(), "abc") {
		t.Errorf("error text not masked: %s", w.Body)
	}
	wantMaskedTarget(t, w.Body.String())
	r.want(r.do("GET", "/api/checks/host1/web", ""), 200)
	r.want(r.do("GET", "/api/checks/host1/web?range=2d", ""), 400)
	if got := strings.Join(f.calls, ","); got != "detail host1/web 1y,detail host1/web 24h,detail host1/web 2d" {
		t.Errorf("calls = %s", got)
	}
}

func TestCheckDetailNotFound(t *testing.T) {
	r, _ := checksRig(t, &fakeChecks{err: checks.ErrNotFound})
	for _, p := range []string{"", "/changes", "/beats"} {
		r.want(r.do("GET", "/api/checks/host1/nope"+p, ""), 404)
	}
	r.want(r.do("DELETE", "/api/checks/host1/nope/pause", ""), 404)
	r.want(r.do("POST", "/api/checks/host1/nope/pause", `{}`), 404)
}

func TestCheckChangesAndBeats(t *testing.T) {
	f := &fakeChecks{}
	r, _ := checksRig(t, f)
	r.want(r.do("GET", "/api/checks/host1/web/changes", ""), 200)
	r.want(r.do("GET", "/api/checks/host1/web/changes?before=2026-12-07T09:00:00Z&limit=10", ""), 200)
	r.want(r.do("GET", "/api/checks/host1/web/beats?from=2026-12-07T08:00:00Z&to=2026-12-07T09:00:00Z", ""), 200)
	want := "changes host1/web 0001-01-01T00:00:00Z 50," +
		"changes host1/web 2026-12-07T09:00:00Z 10," +
		"beats host1/web 2026-12-07T08:00:00Z 2026-12-07T09:00:00Z"
	if got := strings.Join(f.calls, ","); got != want {
		t.Errorf("calls = %s", got)
	}
	for _, p := range []string{"changes?before=yesterday", "changes?limit=x", "changes?limit=-1", "beats?from=1", "beats?to=1"} {
		r.want(r.do("GET", "/api/checks/host1/web/"+p, ""), 400)
	}
}

func TestCheckTestBody(t *testing.T) {
	f := &fakeChecks{res: checks.TestResult{Err: `Get "https://files.example.org/?key=abc": refused`, LatencyMS: 3}}
	r, _ := checksRig(t, f)
	w := r.do("POST", "/api/checks/test",
		`{"id":"web","node":"host1","type":"http","target":"https://files.example.org/","interval":"30s","down_after":2,"affects_node":true}`)
	r.want(w, 200)
	if got := decode[map[string]any](t, w); got["ok"] != false || strings.Contains(w.Body.String(), "abc") {
		t.Errorf("answer = %s", w.Body)
	}
	d := f.draft
	if d.ID != "web" || d.Node != "host1" || d.Type != "http" || d.Target != "https://files.example.org/" ||
		d.Interval.Duration != 30*time.Second || d.DownAfter != 2 || d.AffectsNode == nil || !*d.AffectsNode {
		t.Errorf("draft = %+v", d)
	}
	for _, body := range []string{`{"id":"web","nope":1}`, `[]`, `{"interval":"soon"}`, ``} {
		r.want(r.do("POST", "/api/checks/test", body), 400)
	}
}

func TestCheckTestLimits(t *testing.T) {
	for err, code := range map[error]int{
		checks.ErrBusy:        429,
		checks.ErrRateLimited: 429,
		fmt.Errorf("%w: target %q", checks.ErrInvalid, "https://files.example.org/?key=abc"): 400,
		errors.New(`Get "https://files.example.org/?key=abc": broken`):                       500,
	} {
		r, _ := checksRig(t, &fakeChecks{err: err})
		w := r.do("POST", "/api/checks/test", `{"id":"web"}`)
		r.want(w, code)
		if decode[map[string]string](t, w)["error"] == "" || strings.Contains(w.Body.String(), "abc") {
			t.Errorf("%v: %s", err, w.Body)
		}
	}
}

func TestCheckPauseResume(t *testing.T) {
	f := &fakeChecks{}
	r, _ := checksRig(t, f)
	as := func(method, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/checks/host1/web/pause", strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req = req.WithContext(auth.WithUser(req.Context(), &auth.User{Name: "alex", Method: "basic"}))
		w := httptest.NewRecorder()
		r.h.ServeHTTP(w, req)
		return w
	}
	w := as("POST", `{"until":"2026-12-08T09:00:00Z","note":"moving"}`)
	r.want(w, 200)
	if p := decode[map[string]any](t, w); p["setBy"] != "alex" || p["until"] != "2026-12-08T09:00:00Z" {
		t.Errorf("pause = %s", w.Body)
	}
	r.want(as("POST", `{"until":"","note":""}`), 200)
	r.want(as("DELETE", ""), 204)
	want := `pause host1/web 2026-12-08T09:00:00Z "moving" alex web,pause host1/web 0001-01-01T00:00:00Z "" alex web,resume host1/web alex web`
	if got := strings.Join(f.calls, ","); got != want {
		t.Errorf("calls = %s", got)
	}
	for _, body := range []string{`{"until":"tomorrow"}`, `{"for":"1h"}`, ``} {
		r.want(as("POST", body), 400)
	}
	// A pause that is stored and fails at a later step answers the error.
	f.err = errors.New("audit failed")
	r.want(as("POST", `{}`), 500)
}

func TestChecksRoutesRoles(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	db, err := store.Open(filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	a, err := auth.New(t.Context(), config.Auth{SessionTTL: config.Duration{Duration: time.Hour}, SessionMax: config.Duration{Duration: 3 * time.Hour}}, db, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateUser(store.User{Username: "sam", Source: "local", Role: "viewer"}); err != nil {
		t.Fatal(err)
	}
	login := httptest.NewRecorder()
	if err := a.StartSession(login, httptest.NewRequest("POST", "/", nil), "sam", "local"); err != nil {
		t.Fatal(err)
	}
	tokens := &mcptoken.Service{Store: db, Now: func() time.Time { return now }}
	_, token, err := tokens.Create("agent1", "alex")
	if err != nil {
		t.Fatal(err)
	}

	f := &fakeChecks{rows: twoRows()}
	r := newRig(t, a)
	srv := &api.Server{State: r.st, Now: func() time.Time { return now }, Engine: r.eng, Checks: f, Auth: a, MCPTokens: tokens}
	r.h = srv.Handler()
	as := func(bearer, method, path string) int {
		req := httptest.NewRequest(method, path, strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		} else {
			for _, c := range login.Result().Cookies() {
				req.AddCookie(c)
			}
		}
		w := httptest.NewRecorder()
		r.h.ServeHTTP(w, req)
		return w.Code
	}
	reads := []string{"/api/checks", "/api/checks/host1/web", "/api/checks/host1/web/changes", "/api/checks/host1/web/beats"}
	writes := [][2]string{{"POST", "/api/checks/test"}, {"POST", "/api/checks/host1/web/pause"}, {"DELETE", "/api/checks/host1/web/pause"}}
	for _, p := range reads {
		if got := as("", "GET", p); got != 200 {
			t.Errorf("viewer GET %s = %d", p, got)
		}
	}
	f.calls = nil
	for _, x := range writes {
		if got := as("", x[0], x[1]); got != 403 {
			t.Errorf("viewer %s %s = %d", x[0], x[1], got)
		}
	}
	// A token outside /mcp is refused with 401, as on every route.
	for _, p := range reads {
		writes = append(writes, [2]string{"GET", p})
	}
	for _, x := range writes {
		if got := as(token, x[0], x[1]); got != http.StatusUnauthorized {
			t.Errorf("token %s %s = %d", x[0], x[1], got)
		}
	}
	if len(f.calls) != 0 {
		t.Errorf("refused requests reached the service: %v", f.calls)
	}
}

func TestChecksNilService(t *testing.T) {
	r := newRig(t, nil)
	for _, x := range [][3]string{
		{"GET", "/api/checks", ""}, {"GET", "/api/checks/host1/web", ""}, {"GET", "/api/checks/host1/web/changes", ""},
		{"GET", "/api/checks/host1/web/beats", ""}, {"POST", "/api/checks/test", `{}`},
		{"POST", "/api/checks/host1/web/pause", `{}`}, {"DELETE", "/api/checks/host1/web/pause", ""},
	} {
		r.want(r.do(x[0], x[1], x[2]), 503)
	}
}
