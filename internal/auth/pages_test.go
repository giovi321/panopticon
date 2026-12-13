package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A refused setup form shows the token again, so one mistake elsewhere does
// not send the person back to the log.
func TestSetupFormKeepsTheTokenAfterAnError(t *testing.T) {
	_, _, h, buf := logApp(t, nil)
	tok := logToken(t, buf)
	for name, w := range map[string]*httptest.ResponseRecorder{
		"bad username": setupPost(h, tok, "bad name!", goodPW),
		"short":        setupPost(h, tok, "admin1", "short"),
	} {
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `name="token" type="text" value="`+tok+`"`) {
			t.Errorf("%s: %d, token not kept", name, w.Code)
		}
	}
}

// The pages state the rule the server enforces.
func TestPagesStateThePasswordRule(t *testing.T) {
	_, _, h, _ := logApp(t, nil)
	body := do(h, "GET", "/auth/setup", nil).Body.String()
	if !strings.Contains(body, "12 to 256 characters, not the username, not a common password") {
		t.Errorf("setup page rule: %q", body)
	}
	if !strings.Contains(body, `maxlength="256"`) {
		t.Error("no maxlength")
	}
}

// The pages use the console's typeface, served from this origin.
func TestPagesServeTheConsoleFont(t *testing.T) {
	_, _, h, _ := logApp(t, nil)
	w := do(h, "GET", "/auth/setup", nil)
	if !strings.Contains(w.Body.String(), "/auth/fonts/next.woff2") || !strings.Contains(w.Header().Get("Content-Security-Policy"), "font-src 'self'") {
		t.Fatalf("font not referenced or not allowed: %q", w.Header().Get("Content-Security-Policy"))
	}
	for _, f := range []string{"next.woff2", "mono.woff2"} {
		w := do(h, "GET", "/auth/fonts/"+f, nil)
		if w.Code != 200 || w.Header().Get("Content-Type") != "font/woff2" || w.Body.Len() < 1000 || !strings.HasPrefix(w.Body.String(), "wOF2") {
			t.Errorf("%s: %d %s %d bytes", f, w.Code, w.Header().Get("Content-Type"), w.Body.Len())
		}
	}
	if w := do(h, "GET", "/auth/fonts/missing.woff2", nil); w.Code != 404 {
		t.Errorf("unknown font: %d", w.Code)
	}
}
