package auth_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/store"
)

// start loads a config file and resolves it with the environment, the stored
// rows and the stored secrets the way the binary does.
func start(t *testing.T, file string, env map[string]string, rows []store.StoredSetting, secrets map[string]string) settings.Effective {
	t.Helper()
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := config.LoadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	open := func(name string) (string, bool, error) {
		v, ok := secrets[name]
		return v, ok, nil
	}
	e, err := settings.Resolve(cfg, func(k string) string { return env[k] }, rows, open)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func row(key, json string) store.StoredSetting {
	return store.StoredSetting{Key: key, Value: []byte(json), UpdatedAt: time.Date(2026, 12, 11, 14, 2, 0, 0, time.UTC), UpdatedBy: "admin1"}
}

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func newAuth(t *testing.T, e settings.Effective) *auth.Authenticator {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	a, err := auth.New(context.Background(), e.Config.Auth, st, quiet)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// modeOf says what a browser without a session is sent to: the provider (oidc),
// the form (local) or nothing (off).
func modeOf(a *auth.Authenticator) string {
	h := a.Middleware(http.NotFoundHandler())
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Accept", "text/html")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	switch loc := w.Header().Get("Location"); {
	case strings.HasPrefix(loc, "/auth/login"):
		return "oidc"
	case strings.HasPrefix(loc, "/auth/sign-in"):
		return "local"
	}
	return "off"
}

// The provider is not reachable in these tests: discovery fails at once and
// start-up goes on.
const deadIssuer = `"http://127.0.0.1:1"`

func oidcRows(mode string) []store.StoredSetting {
	return []store.StoredSetting{
		row("auth.mode", `"`+mode+`"`),
		row("auth.oidc.issuer", deadIssuer),
		row("auth.oidc.client_id", `"panopticon"`),
		row("auth.oidc.redirect_url", `"https://panopticon.example.net/auth/callback"`),
	}
}

func TestEnvModeWins(t *testing.T) {
	secret := map[string]string{"PANOPTICON_OIDC_CLIENT_SECRET": "s"}
	// The database alone decides.
	e := start(t, "", secret, oidcRows("oidc"), nil)
	if v := e.Values["auth.mode"]; v.Value != "oidc" || v.Source != "db" {
		t.Fatalf("database mode: %+v", v)
	}
	if got := modeOf(newAuth(t, e)); got != "oidc" {
		t.Errorf("database mode in use = %q", got)
	}
	// The environment beats it.
	env := map[string]string{"PANOPTICON_AUTH_MODE": "local", "PANOPTICON_OIDC_CLIENT_SECRET": "s"}
	e = start(t, "", env, oidcRows("oidc"), nil)
	if v := e.Values["auth.mode"]; v.Value != "local" || v.Source != "env" || !v.Overridden {
		t.Fatalf("environment mode: %+v", v)
	}
	if got := modeOf(newAuth(t, e)); got != "local" {
		t.Errorf("mode in use = %q, want the environment's local", got)
	}
}

// The client secret comes from the fixed variable, then the stored secret,
// then the variable a base config names (a config file not imported yet).
func TestClientSecretSourceOrder(t *testing.T) {
	file := "auth:\n  oidc: {issuer: http://127.0.0.1:1, client_id: panopticon, client_secret_env: MY_CLIENT_SECRET, redirect_url: 'https://panopticon.example.net/auth/callback'}\n"
	env := map[string]string{"MY_CLIENT_SECRET": "from-the-named-variable", "PANOPTICON_OIDC_CLIENT_SECRET": "from-the-fixed-variable"}
	stored := map[string]string{"auth.oidc.client_secret_env": "from-the-database"}
	e := start(t, file, env, nil, stored)
	if got := e.Config.Auth.OIDC.ClientSecret; got != "from-the-fixed-variable" {
		t.Errorf("client secret = %q, want the fixed variable", got)
	}
	e = start(t, file, map[string]string{"MY_CLIENT_SECRET": "from-the-named-variable"}, nil, stored)
	if got := e.Config.Auth.OIDC.ClientSecret; got != "from-the-database" {
		t.Errorf("client secret = %q, want the stored one", got)
	}
	e = start(t, file, map[string]string{"MY_CLIENT_SECRET": "from-the-named-variable"}, nil, nil)
	if got := e.Config.Auth.OIDC.ClientSecret; got != "from-the-named-variable" {
		t.Errorf("client secret = %q, want the base's variable", got)
	}
	// The file names no variable: the fixed one applies.
	file = "auth:\n  oidc: {issuer: http://127.0.0.1:1, client_id: panopticon, redirect_url: 'https://panopticon.example.net/auth/callback'}\n"
	e = start(t, file, map[string]string{"PANOPTICON_OIDC_CLIENT_SECRET": "from-the-fixed-variable"}, nil, nil)
	if got := e.Config.Auth.OIDC.ClientSecret; got != "from-the-fixed-variable" {
		t.Errorf("fixed variable: client secret = %q", got)
	}
}

func TestEmptyConfigStartsLocal(t *testing.T) {
	e := start(t, "listen: 127.0.0.1:8080\n", nil, nil, nil)
	if v := e.Values["auth.mode"]; v.Value != "local" || v.Source != "default" {
		t.Fatalf("mode: %+v", v)
	}
	a := newAuth(t, e)
	if !a.Enabled() || modeOf(a) != "local" {
		t.Errorf("enabled %v mode %q", a.Enabled(), modeOf(a))
	}
	// The database can still choose.
	e = start(t, "", map[string]string{"PANOPTICON_OIDC_CLIENT_SECRET": "s"}, oidcRows("both"), nil)
	if e.Config.Auth.Mode != "both" {
		t.Errorf("stored mode = %q", e.Config.Auth.Mode)
	}
}

func TestLegacyOIDCBlockStartsOIDC(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct horse battery"), bcrypt.MinCost)
	file := "auth:\n  basic:\n    users: [{name: alex, password_hash_env: HASH_ALEX}]\n  oidc: {issuer: http://127.0.0.1:1, client_id: panopticon, client_secret_env: SECRET, redirect_url: 'https://panopticon.example.net/auth/callback'}\n"
	env := map[string]string{"HASH_ALEX": string(hash), "SECRET": "s"}
	// A stored mode does not beat the derived one only when nothing is stored;
	// with a stored one the database decides.
	e := start(t, file, env, nil, nil)
	if v := e.Values["auth.mode"]; v.Value != "oidc" || v.Source != "default" {
		t.Fatalf("mode: %+v", v)
	}
	a := newAuth(t, e)
	if modeOf(a) != "oidc" {
		t.Errorf("mode = %q", modeOf(a))
	}
	h := a.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, auth.UserFrom(r.Context()).Method+":"+auth.UserFrom(r.Context()).Name)
	}))
	r := httptest.NewRequest("GET", "/api/hosts", nil)
	r.SetBasicAuth("alex", "correct horse battery")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Body.String() != "basic:alex" {
		t.Errorf("env user through basic auth: %d %q", w.Code, w.Body)
	}
	e = start(t, file, env, []store.StoredSetting{row("auth.mode", `"both"`)}, nil)
	if e.Config.Auth.Mode != "both" {
		t.Errorf("stored mode = %q", e.Config.Auth.Mode)
	}
}

// A saved mode none would open the service to everyone: only the file or the
// environment may say it.
func TestStoredModeNoneRefused(t *testing.T) {
	e := start(t, "", nil, []store.StoredSetting{row("auth.mode", `"none"`)}, nil)
	v := e.Values["auth.mode"]
	if v.Error == "" || e.Config.Auth.Mode != "local" {
		t.Errorf("mode %q, %+v", e.Config.Auth.Mode, v)
	}
	if !newAuth(t, e).Enabled() {
		t.Error("sign-in is off")
	}
	e = start(t, "", map[string]string{"PANOPTICON_AUTH_MODE": "none"}, nil, nil)
	if e.Config.Auth.Mode != "none" || newAuth(t, e).Enabled() {
		t.Error("the environment's none is refused")
	}
}

// A partial OIDC block is a draft while the mode does not use it, and an error
// where it does.
func TestPartialOIDCBlock(t *testing.T) {
	e := start(t, "", nil, []store.StoredSetting{row("auth.oidc.issuer", deadIssuer)}, nil)
	if e.Config.Auth.Mode != "local" || modeOf(newAuth(t, e)) != "local" {
		t.Errorf("draft in use: mode %q", e.Config.Auth.Mode)
	}
	// The stored mode oidc without the rest is dropped, not a failed start.
	e = start(t, "", nil, []store.StoredSetting{row("auth.mode", `"oidc"`), row("auth.oidc.issuer", deadIssuer)}, nil)
	if e.Config.Auth.Mode != "local" || e.Values["auth.mode"].Error == "" {
		t.Errorf("mode %q, %+v", e.Config.Auth.Mode, e.Values["auth.mode"])
	}
}
