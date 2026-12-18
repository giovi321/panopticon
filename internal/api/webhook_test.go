package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/integrations/declarative"
	"github.com/giovi321/panopticon/internal/integrations/push"
)

const hookSecret = "fake-hook-secret-0001"

const hookBody = `{"source":"plaud-sync","host":"host1","status":"failure","detail":"auth: HTTP 401"}`

func hookRig(t *testing.T) (*rig, *integrations.Manager) {
	t.Helper()
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct horse battery"), bcrypt.MinCost)
	a, err := auth.New(t.Context(), config.Auth{Basic: config.Basic{Users: []config.BasicUser{{Name: "alex", PasswordHash: string(hash)}}}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := newRig(t, nil)
	now := func() time.Time { return r.now }
	m := integrations.New(integrations.Options{Repo: r.db, State: r.st, Map: r.m, Clock: integrations.NewFakeClock(r.now),
		Secrets: &integrations.Secrets{Getenv: func(k string) string {
			if k == "PANOPTICON_INT_HOOK" {
				return hookSecret
			}
			return ""
		}}})
	ctx, cancel := context.WithCancel(context.Background())
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); m.Wait() })
	nodes := []any{map[string]any{"ext": "{{ .host }}", "node_id": "{{ .host }}",
		"items": []any{map[string]any{"key": "{{ .source }}/failing", "value": "status",
			"map": map[string]any{"failure": true, "ok": false}, "message": "{{ .detail }}"}}}}
	if _, err := m.Create(integrations.Input{ID: "hook", Type: declarative.WebhookID, Config: integrations.Config{
		"auth": "header", "auth_header": "X-Auth-Token", "secret": "env:PANOPTICON_INT_HOOK", "mode": "issue", "nodes": nodes}}, "tester"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(integrations.Input{ID: "nas", Type: push.ID, Config: integrations.Config{"sender": "nas-reporter"}}, "tester"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(integrations.Input{ID: "off", Type: declarative.WebhookID, Enabled: boolp(false), Config: integrations.Config{
		"auth": "header", "auth_header": "X-Auth-Token", "secret": "env:PANOPTICON_INT_HOOK", "mode": "issue", "nodes": nodes}}, "tester"); err != nil {
		t.Fatal(err)
	}
	srv := &api.Server{State: r.st, Now: now, Engine: r.eng, DeleteNode: r.db.DeleteNode, Auth: a, Map: r.m, Integrations: m}
	r.h = srv.Handler()
	return r, m
}

func boolp(b bool) *bool { return &b }

func (r *rig) hook(method, path, secret, ctype, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if secret != "" {
		req.Header.Set("X-Auth-Token", secret)
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	return w
}

func TestWebhookEndpointNoSignInNeeded(t *testing.T) {
	r, _ := hookRig(t)
	r.st.EnsureNode("host1", "host", "manual")
	w := r.hook("POST", "/api/integrations/hook/webhook", hookSecret, "application/json", hookBody)
	r.want(w, http.StatusAccepted)
	if got := decode[map[string]any](t, w); got["items"] != float64(1) {
		t.Fatalf("body %s", w.Body.String())
	}
}

func TestWebhookEndpointWithoutContentType(t *testing.T) {
	r, _ := hookRig(t)
	r.st.EnsureNode("host1", "host", "manual")
	r.want(r.hook("POST", "/api/integrations/hook/webhook", hookSecret, "", hookBody), http.StatusAccepted)
	r.want(r.hook("POST", "/api/integrations/hook/webhook", hookSecret, "text/plain", hookBody), http.StatusAccepted)
}

func TestWebhookEndpointStatuses(t *testing.T) {
	r, _ := hookRig(t)
	r.st.EnsureNode("host1", "host", "manual")
	big := `{"x":"` + strings.Repeat("a", (1<<20)-8) + `"}`
	if len(big) != 1<<20 {
		t.Fatalf("test body is %d bytes", len(big))
	}
	cases := []struct {
		name, path, secret, body string
		want                     int
	}{
		{"bad secret", "/api/integrations/hook/webhook", "wrong", hookBody, 401},
		{"no secret", "/api/integrations/hook/webhook", "", hookBody, 401},
		{"unknown id", "/api/integrations/nope/webhook", hookSecret, hookBody, 404},
		{"push instance", "/api/integrations/nas/webhook", hookSecret, hookBody, 400},
		{"disabled", "/api/integrations/off/webhook", hookSecret, hookBody, 409},
		{"exactly 1 MiB", "/api/integrations/hook/webhook", hookSecret, big, 202},
		{"1 MiB plus 1 byte", "/api/integrations/hook/webhook", hookSecret, big + " ", 413},
		{"not json", "/api/integrations/hook/webhook", hookSecret, "not json", 400},
	}
	for _, c := range cases {
		w := r.hook("POST", c.path, c.secret, "", c.body)
		if w.Code != c.want {
			t.Errorf("%s: status %d, want %d: %s", c.name, w.Code, c.want, w.Body.String())
		}
		if w.Code == 401 && w.Header().Get("WWW-Authenticate") != "" {
			t.Errorf("%s: 401 carries WWW-Authenticate %q", c.name, w.Header().Get("WWW-Authenticate"))
		}
	}
}

func TestWebhookEndpointToPushInstanceLeavesNoReceipt(t *testing.T) {
	r, m := hookRig(t)
	r.want(r.hook("POST", "/api/integrations/nas/webhook", "anything", "", hookBody), http.StatusBadRequest)
	r.want(r.hook("POST", "/api/integrations/nope/webhook", "anything", "", hookBody), http.StatusNotFound)
	if rc, err := m.Receipts("nas"); err != nil || len(rc) != 0 {
		t.Fatalf("receipts of the push instance: %+v, %v", rc, err)
	}
}

func TestWebhookEndpointReportsUnmapped(t *testing.T) {
	r, _ := hookRig(t)
	r.st.EnsureNode("host1", "host", "manual")
	w := r.hook("POST", "/api/integrations/hook/webhook", hookSecret, "", strings.Replace(hookBody, "failure", "weird", 1))
	r.want(w, http.StatusAccepted)
	got := decode[map[string]any](t, w)
	if u, _ := got["unmapped"].([]any); len(u) != 1 || u[0] != "plaud-sync/failing=weird" {
		t.Fatalf("body %s", w.Body.String())
	}
}

func TestWebhookPathDoesNotOpenOtherRoutes(t *testing.T) {
	r, _ := hookRig(t)
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/integrations"},
		{"GET", "/api/integrations/hook/webhook"},
		{"POST", "/api/integrations/hook/webhook/extra"},
		{"POST", "/api/integrations/a/b/webhook"},
		{"POST", "/api/integrations//webhook"},
		{"POST", "/api/integrations/hook/reload"},
		{"POST", "/api/integrations/hook/push"},
	} {
		w := r.hook(c.method, c.path, hookSecret, "application/json", hookBody)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s: status %d, want 401", c.method, c.path, w.Code)
		}
	}
}
