package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/integrations/demotype"
)

// intRig is the api rig with an integrations manager on a fake clock.
func intRig(t *testing.T, authn *auth.Authenticator) (*rig, *integrations.FakeClock, *integrations.Manager) {
	t.Helper()
	return intRigDir(t, authn, "")
}

// intRigDir is intRig with secrets_dir set to dir.
func intRigDir(t *testing.T, authn *auth.Authenticator, dir string) (*rig, *integrations.FakeClock, *integrations.Manager) {
	t.Helper()
	demotype.Register()
	r := newRig(t, authn)
	clk := integrations.NewFakeClock(r.now)
	env := map[string]string{"PANOPTICON_INT_DEMO": "very-secret-token"}
	m := integrations.New(integrations.Options{Repo: r.db, State: r.st, Map: r.m, Clock: clk,
		Secrets: &integrations.Secrets{Getenv: func(k string) string { return env[k] }, Dir: dir,
			Environ: func() []string {
				return []string{"PANOPTICON_INT_DEMO=very-secret-token", "PANOPTICON_MQTT_PASSWORD=x"}
			}},
		File: []integrations.FileInstance{{ID: "filed", Type: demotype.ID, Name: "Filed", Enabled: true,
			Config: integrations.Config{"url": "http://filed.demo.invalid"}}}})
	ctx, cancel := context.WithCancel(context.Background())
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); m.Wait() })
	srv := &api.Server{State: r.st, Now: func() time.Time { return r.now }, Engine: r.eng, DeleteNode: r.db.DeleteNode,
		Auth: authn, Map: r.m, Integrations: m}
	r.h = srv.Handler()
	return r, clk, m
}

func TestIntegrationsAPI(t *testing.T) {
	r, clk, _ := intRig(t, nil)

	types := decode[struct {
		Types []integrations.TypeInfo `json:"types"`
	}](t, r.do("GET", "/api/integrations/types", ""))
	found := false
	for _, ty := range types.Types {
		if ty.ID == demotype.ID {
			found = true
			keys := map[string]bool{}
			for _, f := range ty.Schema.Fields {
				keys[f.Key] = true
			}
			if !keys["url"] || !keys["token"] || !keys["forget_after"] || !keys["allow_networks"] || ty.Schema.URLField != "url" {
				t.Fatalf("schema %+v", ty.Schema)
			}
		}
	}
	if !found {
		t.Fatal("demo type not listed")
	}

	// Create, with a secret reference and a refused one.
	w := r.do("POST", "/api/integrations", `{"type":"demo","config":{"url":"http://lab.lan","token":"env:PANOPTICON_MQTT_PASSWORD"}}`)
	r.want(w, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), "config.token") {
		t.Fatalf("error names the field: %s", w.Body.String())
	}
	w = r.do("POST", "/api/integrations", `{"id":"lab","type":"demo","name":"Lab","config":{"url":"http://lab.lan","token":"env:PANOPTICON_INT_DEMO","devices":2}}`)
	r.want(w, http.StatusCreated)
	v := decode[integrations.View](t, w)
	if v.ID != "lab" || v.ManagedBy != "ui" || v.SecretHosts["token"] != "lab.lan" || v.Config["devices"] != 2.0 {
		t.Fatalf("view %+v", v)
	}
	r.want(r.do("POST", "/api/integrations", `{"id":"lab","type":"demo","config":{"url":"http://lab.lan"}}`), http.StatusConflict)
	r.want(r.do("POST", "/api/integrations", `{"id":"filed","type":"demo","config":{"url":"http://lab.lan"}}`), http.StatusConflict)

	list := decode[[]integrations.View](t, r.do("GET", "/api/integrations", ""))
	if len(list) != 2 {
		t.Fatalf("list %+v", list)
	}
	// Never a secret value in an answer.
	for _, path := range []string{"/api/integrations", "/api/integrations/lab", "/api/integrations/secret-refs", "/api/integrations/export"} {
		w := r.do("GET", path, "")
		r.want(w, http.StatusOK)
		if strings.Contains(w.Body.String(), "very-secret-token") {
			t.Fatalf("%s leaks the secret value", path)
		}
	}
	refs := decode[struct {
		Refs []integrations.RefState `json:"refs"`
	}](t, r.do("GET", "/api/integrations/secret-refs", ""))
	if len(refs.Refs) != 1 || refs.Refs[0].Ref != "env:PANOPTICON_INT_DEMO" || !refs.Refs[0].Set {
		t.Fatalf("refs %+v", refs.Refs)
	}

	// Edit: a new host needs the secret again.
	r.want(r.do("PATCH", "/api/integrations/lab", `{"config":{"url":"http://other.lan"}}`), http.StatusBadRequest)
	w = r.do("PATCH", "/api/integrations/lab", `{"name":"Lab 2","config":{"url":"http://other.lan","token":"env:PANOPTICON_INT_DEMO"}}`)
	r.want(w, http.StatusOK)
	if v := decode[integrations.View](t, w); v.Name != "Lab 2" || v.SecretHosts["token"] != "other.lan" {
		t.Fatalf("patched %+v", v)
	}
	r.want(r.do("PATCH", "/api/integrations/nosuch", `{"name":"x"}`), http.StatusNotFound)

	// Test connection, unsaved and saved, rate-limited per client.
	w = r.do("POST", "/api/integrations/test", `{"type":"demo","config":{"url":"http://x.lan","devices":3}}`)
	r.want(w, http.StatusOK)
	if res := decode[integrations.TestResult](t, w); !res.OK || res.Counts["devices"] != 3 {
		t.Fatalf("test %+v", res)
	}
	r.want(r.do("POST", "/api/integrations/lab/test", ""), http.StatusTooManyRequests)
	clk.Advance(5 * time.Second)
	r.want(r.do("POST", "/api/integrations/lab/test", ""), http.StatusOK)

	r.want(r.do("POST", "/api/integrations/lab/reload", ""), http.StatusOK)
	r.want(r.do("GET", "/api/integrations/lab/discovered", ""), http.StatusOK)
	r.want(r.do("POST", "/api/integrations/lab/bindings", `{"decisions":[{"ext":"nosuch","action":"ignore"}]}`), http.StatusNotFound)

	w = r.do("GET", "/api/integrations/export?id=lab", "")
	r.want(w, http.StatusOK)
	if !strings.Contains(w.Body.String(), "token: env:PANOPTICON_INT_DEMO") || !strings.Contains(w.Header().Get("Content-Type"), "yaml") {
		t.Fatalf("export %s", w.Body.String())
	}

	r.want(r.do("DELETE", "/api/integrations/lab?nodes=maybe", ""), http.StatusBadRequest)
	r.want(r.do("DELETE", "/api/integrations/filed", ""), http.StatusNoContent)
	r.want(r.do("DELETE", "/api/integrations/lab?nodes=forget", ""), http.StatusNoContent)
	r.want(r.do("GET", "/api/integrations/lab", ""), http.StatusNotFound)
}

func TestIntegrationsBehindAuth(t *testing.T) {
	h, _ := bcrypt.GenerateFromPassword([]byte("correct horse battery"), bcrypt.MinCost)
	authn, err := auth.New(t.Context(), config.Auth{Basic: config.Basic{Users: []config.BasicUser{{Name: "alex", PasswordHash: string(h)}}}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	r, _, _ := intRig(t, authn)
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/integrations"}, {"GET", "/api/integrations/types"}, {"POST", "/api/integrations"},
		{"POST", "/api/integrations/test"}, {"GET", "/api/integrations/export"}, {"DELETE", "/api/integrations/filed"},
	} {
		req := httptest.NewRequest(c.method, c.path, strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		w := httptest.NewRecorder()
		r.h.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without sign-in: %d", c.method, c.path, w.Code)
		}
	}
}

func TestPasteKeyEndpoint(t *testing.T) {
	dir := t.TempDir()
	r, _, _ := intRigDir(t, nil, dir)
	rd := &integrations.Secrets{Dir: dir}
	const secret = "pasted-key-0123456789"

	w := r.do("PUT", "/api/integration-secrets/lab_token", `{"value":"`+secret+`"}`)
	r.want(w, http.StatusOK)
	if strings.TrimSpace(w.Body.String()) != `{"ref":"file:lab_token"}` {
		t.Fatalf("answer %s", w.Body.String())
	}
	if strings.Contains(w.Body.String(), secret) {
		t.Fatal("the answer carries the value")
	}
	path := filepath.Join(dir, integrations.SecretsSubdir, "lab_token")
	b, err := os.ReadFile(path)
	if err != nil || string(b) != secret {
		t.Fatalf("file %q %v", b, err)
	}
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(path)
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("file mode %v", fi.Mode().Perm())
		}
		di, _ := os.Stat(filepath.Join(dir, integrations.SecretsSubdir))
		if di.Mode().Perm() != 0o700 {
			t.Errorf("dir mode %v", di.Mode().Perm())
		}
	}
	ents, _ := os.ReadDir(filepath.Join(dir, integrations.SecretsSubdir))
	if len(ents) != 1 {
		t.Errorf("temp file left behind: %v", ents)
	}

	// GET says whether it exists, never what it holds.
	w = r.do("GET", "/api/integration-secrets/lab_token", "")
	r.want(w, http.StatusOK)
	if strings.Contains(w.Body.String(), secret) || !strings.Contains(w.Body.String(), `"stored":true`) {
		t.Fatalf("exists answer %s", w.Body.String())
	}
	w = r.do("GET", "/api/integration-secrets/other", "")
	r.want(w, http.StatusOK)
	if !strings.Contains(w.Body.String(), `"stored":false`) {
		t.Fatalf("exists answer %s", w.Body.String())
	}

	// The ref is usable in an instance bound to its host, and a replaced key is read on the next use.
	r.want(r.do("POST", "/api/integrations", `{"id":"lab","type":"demo","name":"Lab","config":{"url":"http://lab.lan","token":"file:lab_token"}}`), http.StatusCreated)
	if v, err := rd.Resolve("file:lab_token"); err != nil || v != secret {
		t.Fatalf("resolve %q %v", v, err)
	}
	r.want(r.do("PUT", "/api/integration-secrets/lab_token", `{"value":"second-key\n"}`), http.StatusOK)
	if v, err := rd.Resolve("file:lab_token"); err != nil || v != "second-key" {
		t.Fatalf("replaced key %q %v", v, err)
	}

	// Refusals.
	for _, name := range []string{"..x", ".hidden", "a%2Fb", "a%20b", strings.Repeat("a", 129)} {
		if w := r.do("PUT", "/api/integration-secrets/"+name, `{"value":"x"}`); w.Code < 400 || w.Code >= 500 {
			t.Errorf("name %q: %d", name, w.Code)
		}
	}
	r.want(r.do("PUT", "/api/integration-secrets/empty", `{"value":""}`), http.StatusBadRequest)
	r.want(r.do("PUT", "/api/integration-secrets/big", `{"value":"`+strings.Repeat("x", 64<<10+1)+`"}`), http.StatusBadRequest)
	r.want(r.do("PUT", "/api/integration-secrets/huge", `{"value":"`+strings.Repeat("x", 200<<10)+`"}`), http.StatusBadRequest)
	r.want(r.do("PUT", "/api/integration-secrets/extra", `{"value":"x","other":1}`), http.StatusBadRequest)
	for _, n := range []string{"empty", "big", "huge", "extra"} {
		if _, err := os.Stat(filepath.Join(dir, integrations.SecretsSubdir, n)); err == nil {
			t.Errorf("%s was written", n)
		}
	}
}

func TestPasteKeyNeedsSecretsDir(t *testing.T) {
	r, _, _ := intRig(t, nil)
	w := r.do("PUT", "/api/integration-secrets/x", `{"value":"abc"}`)
	r.want(w, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), "secrets_dir") || strings.Contains(w.Body.String(), "abc\"") {
		t.Fatalf("message %s", w.Body.String())
	}
}

func TestPasteKeyRefusesBearerToken(t *testing.T) {
	dir := t.TempDir()
	r, _, _ := intRigDir(t, basicAuth(t), dir)
	if w := r.as("PUT", "/api/integration-secrets/x", "pnp_sometoken", `{"value":"abc"}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("bearer: %d", w.Code)
	}
	if _, err := os.Stat(filepath.Join(dir, integrations.SecretsSubdir, "x")); err == nil {
		t.Fatal("written with a bearer token")
	}
	r.want(r.as("PUT", "/api/integration-secrets/x", "", `{"value":"abc"}`), http.StatusOK)
}

// A viewer reads an instance without its secret references; an admin sees
// them.
func TestIntegrationSecretRefsHiddenFromViewers(t *testing.T) {
	r, _, _ := intRigDir(t, nil, t.TempDir())
	r.want(r.do("POST", "/api/integrations", `{"id":"lab","type":"demo","name":"Lab","config":{"url":"http://lab.lan","token":"file:lab_token"}}`), http.StatusCreated)
	as := func(role, path string) string {
		req := httptest.NewRequest("GET", path, nil)
		req = req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{Name: "sam", Role: role, Method: "local"}))
		w := httptest.NewRecorder()
		r.h.ServeHTTP(w, req)
		r.want(w, http.StatusOK)
		return w.Body.String()
	}
	for _, path := range []string{"/api/integrations", "/api/integrations/lab"} {
		if b := as("viewer", path); strings.Contains(b, "lab_token") || !strings.Contains(b, "lab.lan") {
			t.Errorf("viewer %s: %s", path, b)
		}
		if b := as("admin", path); !strings.Contains(b, "file:lab_token") {
			t.Errorf("admin %s: %s", path, b)
		}
	}
}
