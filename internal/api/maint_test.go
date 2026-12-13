package api_test

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/ingest"
	"github.com/giovi321/panopticon/internal/maint"
)

const haToken = "home-assistant-token-0123456789"

// withMaint rebuilds the rig's handler with maintenance windows and an
// ingest sender "home-assistant".
func withMaint(t *testing.T, authn *auth.Authenticator) *rig {
	t.Helper()
	r := newRig(t, nil)
	now := func() time.Time { return r.now }
	m := maint.New(r.db, r.st, now, nil, time.UTC, 2*time.Hour, nil)
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	wh := &ingest.Webhook{Tokens: map[string]string{haToken: "home-assistant"}, State: r.st, Now: now}
	srv := &api.Server{State: r.st, Now: now, Engine: r.eng, DeleteNode: r.db.DeleteNode, Auth: authn, Map: r.m,
		Ingest: wh, Maint: m, SwitchSender: wh.Sender}
	r.h = srv.Handler()
	return r
}

func TestMaintenanceAPI(t *testing.T) {
	r := withMaint(t, nil)
	w := r.do("POST", "/api/maintenance", `{"scope":"node:ori*","duration":"2h","reason":"UPS work"}`)
	r.want(w, 201)
	win := decode[maint.Window](t, w)
	if win.ID == 0 || win.Scope != "node:ori*" || win.State != maint.StateActive || !win.Until.Equal(r.now.Add(2*time.Hour)) ||
		win.Reason != "UPS work" || win.Source != maint.SourceAPI {
		t.Fatalf("%+v", win)
	}
	for _, body := range []string{
		`{"scope":"site:x","duration":"1h"}`,
		`{"duration":"0s"}`,
		`{}`,
		`{"until":"2026-12-07T09:00:00Z"}`,
		`{"until":"2026-12-08T09:00:00Z","duration":"1h"}`,
		`{"duration":"1h","extra":1}`,
		`{"duration":"800h"}`,
		`{"from":"2026-12-07T08:00:00Z","duration":"1h"}`,
	} {
		if w := r.do("POST", "/api/maintenance", body); w.Code != 400 {
			t.Errorf("%s: %d %s", body, w.Code, w.Body.String())
		}
	}
	w = r.do("PATCH", "/api/maintenance/1", `{"until":"2026-12-07T15:00:00Z","reason":"longer"}`)
	r.want(w, 200)
	if got := decode[maint.Window](t, w); got.Until.Hour() != 15 || got.Reason != "longer" {
		t.Fatalf("%+v", got)
	}
	r.want(r.do("PATCH", "/api/maintenance/1", `{"from":"2026-12-07T11:00:00Z"}`), 400) // started
	r.want(r.do("PATCH", "/api/maintenance/9", `{"reason":"x"}`), 404)
	r.want(r.do("GET", "/api/maintenance/1", ""), 200)
	r.want(r.do("GET", "/api/maintenance/9", ""), 404)
	r.want(r.do("GET", "/api/maintenance/x", ""), 400)

	r.now = r.now.Add(10 * time.Minute)
	w = r.do("DELETE", "/api/maintenance/1", "")
	r.want(w, 200)
	if got := decode[maint.Window](t, w); got.State != maint.StateEnded || !got.EndedAt.Equal(r.now) {
		t.Fatalf("%+v", got)
	}
	r.want(r.do("DELETE", "/api/maintenance/1", ""), 409)
	r.want(r.do("PATCH", "/api/maintenance/1", `{"reason":"x"}`), 409)

	list := decode[[]maint.Window](t, r.do("GET", "/api/maintenance", ""))
	if len(list) != 1 {
		t.Fatalf("%+v", list)
	}
	if active := decode[[]maint.Window](t, r.do("GET", "/api/maintenance?active=1", "")); len(active) != 0 {
		t.Fatalf("active %+v", active)
	}
}

type switchOut struct {
	On      bool           `json:"on"`
	Created bool           `json:"created"`
	Windows []maint.Window `json:"windows"`
}

func (r *rig) bearer(path, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	return w
}

func TestMaintenanceSwitchForHomeAssistant(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct horse battery"), bcrypt.MinCost)
	a, err := auth.New(t.Context(), config.Auth{Basic: config.Basic{Users: []config.BasicUser{{Name: "alex", PasswordHash: string(hash)}}}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := withMaint(t, a)
	r.want(r.bearer("/api/maintenance/switch", "wrong-token-0123456789", `{"on":true}`), 401)
	r.want(r.do("POST", "/api/maintenance/switch", `{"on":true}`), 401)
	// The ingest token reaches only the switch, nothing else.
	r.want(r.bearer("/api/maintenance", haToken, `{"duration":"1h"}`), 401)

	w := r.bearer("/api/maintenance/switch", haToken, `{"on":true,"reason":"planned shutdown"}`)
	r.want(w, 201)
	out := decode[switchOut](t, w)
	if !out.Created || len(out.Windows) != 1 || out.Windows[0].Scope != "all" || out.Windows[0].CreatedBy != "sender:home-assistant" ||
		!out.Windows[0].Until.Equal(r.now.Add(2*time.Hour)) {
		t.Fatalf("%+v", out)
	}
	r.now = r.now.Add(5 * time.Minute)
	w = r.bearer("/api/maintenance/switch", haToken, `{"on":true}`)
	r.want(w, 200)
	if out := decode[switchOut](t, w); out.Created || !out.Windows[0].Until.Equal(r.now.Add(2*time.Hour)) {
		t.Fatalf("%+v", out)
	}
	r.want(r.bearer("/api/maintenance/switch", haToken, `{}`), 400)
	w = r.bearer("/api/maintenance/switch", haToken, `{"on":false}`)
	r.want(w, 200)
	if out := decode[switchOut](t, w); len(out.Windows) != 1 || out.Windows[0].State != maint.StateEnded {
		t.Fatalf("%+v", out)
	}
	// Signed in with basic auth works too.
	req := httptest.NewRequest("POST", "/api/maintenance/switch", strings.NewReader(`{"on":true}`))
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth("alex", "correct horse battery")
	w = httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	r.want(w, 201)
}

func TestMaintenanceEndpointsSitBehindAuth(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct horse battery"), bcrypt.MinCost)
	a, err := auth.New(t.Context(), config.Auth{Basic: config.Basic{Users: []config.BasicUser{{Name: "alex", PasswordHash: string(hash)}}}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := withMaint(t, a)
	for _, c := range [][2]string{
		{"GET", "/api/maintenance"}, {"POST", "/api/maintenance"}, {"GET", "/api/maintenance/1"},
		{"PATCH", "/api/maintenance/1"}, {"DELETE", "/api/maintenance/1"}, {"POST", "/api/maintenance/switch"},
	} {
		if w := r.do(c[0], c[1], `{}`); w.Code != 401 {
			t.Errorf("%s %s without credentials: %d", c[0], c[1], w.Code)
		}
	}
}
