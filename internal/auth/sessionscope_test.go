package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/store"
)

func idpAuth(groups ...string) config.OIDC {
	return config.OIDC{Issuer: "http://127.0.0.1:1", ClientID: "panopticon", ClientSecret: "s",
		RedirectURL: "http://127.0.0.1/auth/callback", AdminGroups: groups}
}

func startAs(t *testing.T, a *Authenticator, user, method string) *http.Cookie {
	t.Helper()
	w := httptest.NewRecorder()
	if err := a.StartSession(w, httptest.NewRequest("POST", "/", nil), user, method); err != nil {
		t.Fatal(err)
	}
	return w.Result().Cookies()[0]
}

// An environment user and a provider user of the same name are two people as
// far as sessions go: neither lists, ends or acts through the other's.
func TestSessionsScopedByMethodNotName(t *testing.T) {
	st := testStore(t)
	o := idpAuth("ops")
	a, err := New(t.Context(), config.Auth{Mode: "both", OIDC: &o,
		Basic: config.Basic{Users: []config.BasicUser{{Name: "boss", PasswordHash: mustBcrypt(t, goodPW)}}}}, st, quiet)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateUser(store.User{Username: "Boss", Source: "oidc", Role: "viewer", CreatedBy: "oidc"}); err != nil {
		t.Fatal(err)
	}
	envC := startAs(t, a, "boss", "env")
	oidcC := startAs(t, a, "Boss", "oidc")
	if p, ok := a.Principal(withCookie(envC)); !ok || p.Method != "env" || p.Role != "admin" {
		t.Fatalf("env session: %+v %v", p, ok)
	}
	if p, ok := a.Principal(withCookie(oidcC)); !ok || p.Method != "oidc" || p.Role != "viewer" {
		t.Fatalf("oidc session: %+v %v", p, ok)
	}
	if l, _ := st.UserSessions("boss", "env"); len(l) != 1 {
		t.Errorf("env list: %+v", l)
	}
	if l, _ := st.UserSessions("boss", "oidc"); len(l) != 1 {
		t.Errorf("oidc list: %+v", l)
	}
	// Ending the provider row's sessions leaves the environment user's alone.
	if n, _ := st.RevokeSessions("boss", "oidc", ""); n != 1 {
		t.Fatalf("revoked %d", n)
	}
	if _, ok := a.Principal(withCookie(envC)); !ok {
		t.Error("env session ended by an action on the provider row")
	}
	// And the other way round.
	oidcC = startAs(t, a, "Boss", "oidc")
	if n, _ := st.RevokeSessions("BOSS", "env", ""); n != 1 {
		t.Fatalf("revoked %d", n)
	}
	if _, ok := a.Principal(withCookie(oidcC)); !ok {
		t.Error("provider session ended by an action on the env user")
	}
}

func TestSessionOfAnotherKindOfRowIsRefused(t *testing.T) {
	a, st := localSessionAuth(t, nil)
	if _, err := st.CreateUser(store.User{Username: "viv", Source: "oidc", Role: "admin", CreatedBy: "oidc"}); err != nil {
		t.Fatal(err)
	}
	// A local session for a name whose row is a provider user, as a leftover would be.
	c := startAs(t, a, "viv", "local")
	if _, ok := a.Principal(withCookie(c)); ok {
		t.Fatal("local session accepted for a provider row")
	}
}

func TestProviderSessionRefusedInLocalMode(t *testing.T) {
	a, st := localSessionAuth(t, func(c *config.Auth) { c.Mode = "local" })
	if _, err := st.CreateUser(store.User{Username: "viv", Source: "oidc", Role: "admin", CreatedBy: "oidc"}); err != nil {
		t.Fatal(err)
	}
	c := startAs(t, a, "viv", "oidc")
	if _, ok := a.Principal(withCookie(c)); ok {
		t.Fatal("provider session accepted in mode local")
	}
}

func sessionEnded(t *testing.T, st *store.Store, c *http.Cookie) bool {
	t.Helper()
	s, found, err := st.SessionByHash(hashID(c.Value))
	if err != nil || !found {
		t.Fatalf("session: %v %v", found, err)
	}
	return s.Revoked()
}

func TestRestartInLocalModeEndsProviderSessions(t *testing.T) {
	st := testStore(t)
	o := idpAuth("ops")
	a, err := New(t.Context(), config.Auth{Mode: "both", OIDC: &o}, st, quiet)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateUser(store.User{Username: "viv", Source: "oidc", Role: "admin", CreatedBy: "oidc"}); err != nil {
		t.Fatal(err)
	}
	c := startAs(t, a, "viv", "oidc")
	// Same values at the next start: the session stays.
	if _, err := New(t.Context(), config.Auth{Mode: "both", OIDC: &o}, st, quiet); err != nil {
		t.Fatal(err)
	}
	if sessionEnded(t, st, c) {
		t.Fatal("session ended by a restart with the same values")
	}
	// PANOPTICON_AUTH_MODE=local at the next start.
	if _, err := New(t.Context(), config.Auth{Mode: "local", OIDC: &o}, st, quiet); err != nil {
		t.Fatal(err)
	}
	if !sessionEnded(t, st, c) {
		t.Fatal("provider session survived a restart in mode local")
	}
}

func TestRestartWithNarrowerGroupsEndsProviderSessions(t *testing.T) {
	st := testStore(t)
	o := idpAuth("ops", "dev")
	a, err := New(t.Context(), config.Auth{Mode: "oidc", OIDC: &o}, st, quiet)
	if err != nil {
		t.Fatal(err)
	}
	st.CreateUser(store.User{Username: "viv", Source: "oidc", Role: "admin", CreatedBy: "oidc"})
	c := startAs(t, a, "viv", "oidc")
	narrow := idpAuth("ops")
	if _, err := New(t.Context(), config.Auth{Mode: "oidc", OIDC: &narrow}, st, quiet); err != nil {
		t.Fatal(err)
	}
	if !sessionEnded(t, st, c) {
		t.Fatal("session survived narrower admin_groups at restart")
	}
}

func TestSavingProviderAccessValuesEndsProviderSessions(t *testing.T) {
	cases := map[string]struct {
		change func(*config.OIDC)
		ends   bool
	}{
		"admin groups":   {func(o *config.OIDC) { o.AdminGroups = []string{"ops"} }, true},
		"allowed groups": {func(o *config.OIDC) { o.AllowedGroups = []string{"staff"} }, true},
		"issuer":         {func(o *config.OIDC) { o.Issuer = "http://127.0.0.1:2" }, true},
		"client id":      {func(o *config.OIDC) { o.ClientID = "other" }, true},
		"client secret":  {func(o *config.OIDC) { o.ClientSecret = "new" }, false},
		"label":          {func(o *config.OIDC) { o.Name = "SSO" }, false},
	}
	for name, c := range cases {
		st := testStore(t)
		o := idpAuth("ops", "dev")
		a, err := New(t.Context(), config.Auth{Mode: "oidc", OIDC: &o}, st, quiet)
		if err != nil {
			t.Fatal(err)
		}
		st.CreateUser(store.User{Username: "viv", Source: "oidc", Role: "admin", CreatedBy: "oidc"})
		ck := startAs(t, a, "viv", "oidc")
		next := o
		c.change(&next)
		if err := a.Reload(context.Background(), config.Auth{Mode: "oidc", OIDC: &next}); err != nil {
			t.Fatal(err)
		}
		if got := sessionEnded(t, st, ck); got != c.ends {
			t.Errorf("%s: ended %v, want %v", name, got, c.ends)
		}
	}
}
