package api_test

import (
	"net/http"
	"path/filepath"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/store"
	"net/http/httptest"
	"strings"
	"testing"
)

func (r *rig) send(method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = "panopticon.example.net"
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	return w
}

func TestCrossSiteRejected(t *testing.T) {
	r := newRig(t, nil)
	w := r.send("POST", "/api/maintenance/switch", `{"on":true}`, map[string]string{
		"Sec-Fetch-Site": "cross-site", "Content-Type": "application/json"})
	r.want(w, http.StatusForbidden)
	w = r.send("POST", "/auth/sign-in", "username=a&password=b", map[string]string{
		"Sec-Fetch-Site": "cross-site", "Content-Type": "application/x-www-form-urlencoded"})
	r.want(w, http.StatusForbidden)
}

func TestOriginMismatchRejected(t *testing.T) {
	r := newRig(t, nil)
	w := r.send("POST", "/api/maintenance/switch", `{"on":true}`, map[string]string{
		"Origin": "https://evil.example.org", "Content-Type": "application/json"})
	r.want(w, http.StatusForbidden)
	w = r.send("POST", "/api/maintenance/switch", `{"on":true}`, map[string]string{
		"Origin": "https://panopticon.example.net", "Content-Type": "application/json"})
	if w.Code == http.StatusForbidden {
		t.Fatalf("same origin refused: %s", w.Body.String())
	}
}

func TestScriptNoHeadersPasses(t *testing.T) {
	r := newRig(t, nil)
	w := r.send("PUT", "/api/prefs/theme", `{"value":"dark"}`, map[string]string{"Content-Type": "application/json", "Authorization": "Basic YWxleDpzZWNyZXQ="})
	if w.Code == http.StatusForbidden || w.Code == http.StatusUnsupportedMediaType {
		t.Fatalf("script request refused: %d %s", w.Code, w.Body.String())
	}
	// A bare action without a body needs no content type.
	w = r.send("POST", "/api/issues/1/ack", "", nil)
	if w.Code == http.StatusUnsupportedMediaType || w.Code == http.StatusForbidden {
		t.Fatalf("bodiless post refused: %d", w.Code)
	}
}

func TestTextPlain415(t *testing.T) {
	r := newRig(t, nil)
	for _, ct := range []string{"text/plain", "application/x-www-form-urlencoded", ""} {
		w := r.send("POST", "/api/maintenance/switch", `{"on":true}`, map[string]string{"Content-Type": ct})
		r.want(w, http.StatusUnsupportedMediaType)
	}
	w := r.send("PUT", "/api/prefs/theme", `{"value":"dark"}`, map[string]string{"Content-Type": "application/json; charset=utf-8"})
	if w.Code == http.StatusUnsupportedMediaType {
		t.Fatal("json with charset refused")
	}
	// Routes that take another body type are exempt.
	w = r.send("POST", "/api/config/import", "a: b", map[string]string{"Content-Type": "text/yaml"})
	if w.Code == http.StatusUnsupportedMediaType {
		t.Fatal("yaml import refused")
	}
	// Reads are never checked.
	r.want(r.send("GET", "/api/health", "", map[string]string{"Content-Type": "text/plain"}), http.StatusOK)
}

func TestCSPFrameAncestors(t *testing.T) {
	r := newRig(t, nil)
	w := r.send("GET", "/api/health", "", nil)
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Fatalf("csp %q", csp)
	}
}

func TestBearerSkipsJSONRule(t *testing.T) {
	r := newRig(t, nil)
	w := r.send("POST", "/api/maintenance/switch", `on=1`, map[string]string{
		"Authorization": "Bearer example-token", "Content-Type": "text/plain"})
	if w.Code == http.StatusUnsupportedMediaType {
		t.Fatalf("bearer request hit the content-type rule: %s", w.Body.String())
	}
	w = r.send("POST", "/api/maintenance/switch", `{"on":true}`, map[string]string{
		"Authorization": "Basic YWxleDpzZWNyZXQ=", "Content-Type": "text/plain"})
	r.want(w, http.StatusUnsupportedMediaType)
}

// The cases below run on the signed-in handler, the production branch, where
// /auth/sign-in is the real route.
func localAuth(t *testing.T) *auth.Authenticator {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct horse battery"), bcrypt.MinCost)
	cfg := config.Auth{Mode: "local", SessionTTL: config.Duration{Duration: time.Hour}, SessionMax: config.Duration{Duration: 3 * time.Hour},
		Basic: config.Basic{Users: []config.BasicUser{{Name: "alex", PasswordHash: string(hash)}}}}
	a, err := auth.New(t.Context(), cfg, db, nil)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestSignedInHandlerCrossOrigin(t *testing.T) {
	r := newRig(t, localAuth(t))
	// The real sign-in route is mounted: the page answers 200, not the UI fallback.
	if w := r.send("GET", "/auth/sign-in", "", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "password") {
		t.Fatalf("sign-in page: %d", w.Code)
	}
	form := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
	with := func(h map[string]string, more map[string]string) map[string]string {
		out := map[string]string{}
		for k, v := range h {
			out[k] = v
		}
		for k, v := range more {
			out[k] = v
		}
		return out
	}
	r.want(r.send("POST", "/auth/sign-in", "username=alex&password=x", with(form, map[string]string{"Sec-Fetch-Site": "cross-site"})), http.StatusForbidden)
	r.want(r.send("POST", "/auth/sign-in", "username=alex&password=x", with(form, map[string]string{"Origin": "https://evil.example.org"})), http.StatusForbidden)
	if w := r.send("POST", "/auth/sign-in", "username=alex&password=x", with(form, map[string]string{"Sec-Fetch-Site": "same-origin"})); w.Code == http.StatusForbidden || w.Code == http.StatusUnsupportedMediaType {
		t.Fatalf("same-origin sign-in refused: %d", w.Code)
	}
	json := map[string]string{"Content-Type": "application/json", "Authorization": "Basic YWxleDpjb3JyZWN0IGhvcnNlIGJhdHRlcnk="}
	r.want(r.send("PUT", "/api/prefs/theme", `{"value":"dark"}`, with(json, map[string]string{"Sec-Fetch-Site": "cross-site"})), http.StatusForbidden)
	r.want(r.send("PUT", "/api/prefs/theme", `{"value":"dark"}`, with(json, map[string]string{"Origin": "https://evil.example.org"})), http.StatusForbidden)
	r.want(r.send("PUT", "/api/prefs/theme", `{"value":"dark"}`, with(json, map[string]string{"Content-Type": "text/plain"})), http.StatusUnsupportedMediaType)
	if w := r.send("PUT", "/api/prefs/theme", `{"value":"dark"}`, json); w.Code == http.StatusForbidden || w.Code == http.StatusUnsupportedMediaType {
		t.Fatalf("script request refused: %d", w.Code)
	}
}

func TestJSONExemptMatchesExactly(t *testing.T) {
	r := newRig(t, nil)
	for _, p := range []string{"/api/integrations/a/b/push", "/api/integrations//push", "/api/ingest/x", "/api/integrations/a/b/webhook", "/api/integrations//webhook"} {
		r.want(r.send("POST", p, "x", map[string]string{"Content-Type": "text/plain"}), http.StatusUnsupportedMediaType)
	}
	r.want(r.send("PUT", "/api/ingest", "x", map[string]string{"Content-Type": "text/plain"}), http.StatusUnsupportedMediaType)
	if w := r.send("POST", "/api/integrations/a/push", "x", map[string]string{"Content-Type": "text/plain"}); w.Code == http.StatusUnsupportedMediaType {
		t.Fatal("push refused")
	}
}
