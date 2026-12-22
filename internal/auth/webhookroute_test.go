package auth

import (
	"net/http"
	"strings"
	"testing"
)

func TestIsWebhookPath(t *testing.T) {
	for path, want := range map[string]bool{
		"/api/integrations/recorder/webhook":       true,
		"/api/integrations/a-b_c.1/webhook":        true,
		"/api/integrations//webhook":               false,
		"/api/integrations/a/b/webhook":            false,
		"/api/integrations/recorder/webhook/":      false,
		"/api/integrations/recorder/webhook/extra": false,
		"/api/integrations/recorder":               false,
		"/api/integrations/webhook":                false,
		"/api/integrations/recorder/test":          false,
		"/api/integration/recorder/webhook":        false,
		"/x/api/integrations/recorder/webhook":     false,
		"":                                         false,
	} {
		if got := isWebhookPath(path); got != want {
			t.Errorf("isWebhookPath(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestPublicOnlyOpensWebhookPostsWithoutSignIn(t *testing.T) {
	hook := "/api/integrations/recorder/webhook"
	for _, c := range []struct {
		method, path string
		want         bool
	}{
		{http.MethodPost, hook, true},
		{http.MethodGet, hook, false},
		{http.MethodPut, hook, false},
		{http.MethodDelete, hook, false},
		{http.MethodPost, "/api/integrations/recorder", false},
		{http.MethodPost, "/api/integrations/recorder/test", false},
		{http.MethodGet, "/api/health", true},
		{http.MethodPost, "/api/ingest", true},
		{http.MethodGet, "/auth/login", true},
		{http.MethodGet, "/api/nodes", false},
	} {
		if got := public(c.method, c.path); got != c.want {
			t.Errorf("public(%s, %q) = %v, want %v", c.method, c.path, got, c.want)
		}
	}
}

func TestOpenFlowRefusesBadValues(t *testing.T) {
	a, _ := localSessionAuth(t, nil)
	good, err := a.sealFlow(signInFlow{Next: "/"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.openFlow(good); err != nil {
		t.Fatalf("a freshly sealed flow: %v", err)
	}
	raw := strings.TrimPrefix(good, flowSealedTag)
	// Change a character inside the last full group, so the value always differs
	// and always decodes to other bytes.
	at := len(good) - 5
	swap := byte('A')
	if good[at] == swap {
		swap = 'B'
	}
	altered := good[:at] + string(swap) + good[at+1:]
	for name, v := range map[string]string{
		"empty":         "",
		"unsealed":      raw,
		"not base64":    flowSealedTag + "!!!",
		"too short":     flowSealedTag + "AAAA",
		"altered tail":  altered,
		"nonsense body": flowSealedTag + strings.Repeat("A", 64),
	} {
		if v == good {
			continue
		}
		if _, err := a.openFlow(v); err == nil {
			t.Errorf("%s: openFlow accepted %q", name, v)
		}
	}
}

func TestFlowKeyMalformedInDatabaseIsAnError(t *testing.T) {
	for name, v := range map[string]string{
		"not base64": "***",
		"too short":  "QUJD",
	} {
		a, st := localSessionAuth(t, nil)
		if err := st.SetMeta(flowKeyMeta, v); err != nil {
			t.Fatal(err)
		}
		if _, err := a.sealFlow(signInFlow{Next: "/"}); err == nil || !strings.Contains(err.Error(), "malformed") {
			t.Errorf("%s: err %v, want a malformed key error", name, err)
		}
	}
}
