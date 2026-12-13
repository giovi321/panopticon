package api_test

import (
	"net/http"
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
	w := r.send("PUT", "/api/prefs/theme", `{"value":"dark"}`, map[string]string{"Content-Type": "application/json"})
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
