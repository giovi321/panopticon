package auth

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/store"
)

func cookieNamed(w *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func localSessionAuth(t *testing.T, mut func(*config.Auth)) (*Authenticator, *store.Store) {
	t.Helper()
	st := testStore(t)
	cfg := config.Auth{SessionTTL: config.Duration{Duration: time.Hour}, SessionMax: config.Duration{Duration: 3 * time.Hour}}
	if mut != nil {
		mut(&cfg)
	}
	a, err := New(t.Context(), cfg, st, quiet)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateUser(store.User{Username: "alex", Source: "local", Role: "admin"}); err != nil {
		t.Fatal(err)
	}
	return a, st
}

func startSession(t *testing.T, a *Authenticator, user string, set func(*http.Request)) *http.Cookie {
	t.Helper()
	r := httptest.NewRequest("POST", "/", nil)
	if set != nil {
		set(r)
	}
	w := httptest.NewRecorder()
	if err := a.StartSession(w, r, user, "local"); err != nil {
		t.Fatal(err)
	}
	cs := w.Result().Cookies()
	if len(cs) != 1 {
		t.Fatalf("cookies: %v", cs)
	}
	return cs[0]
}

func withCookie(c *http.Cookie) *http.Request {
	r := httptest.NewRequest("GET", "/api/hosts", nil)
	r.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
	return r
}

func TestNewSessionIDEachSignIn(t *testing.T) {
	a, st := localSessionAuth(t, nil)
	seen := map[string]bool{}
	for i := 0; i < 5; i++ {
		// The browser offers an old id each time; it is never taken over.
		c := startSession(t, a, "alex", func(r *http.Request) { r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "fixed-by-attacker"}) })
		if c.Value == "fixed-by-attacker" || seen[c.Value] || len(c.Value) < 43 {
			t.Fatalf("id %q reused or too short", c.Value)
		}
		seen[c.Value] = true
	}
	list, _ := st.UserSessions("alex", "local")
	if len(list) != 5 {
		t.Fatalf("%d sessions stored", len(list))
	}
	for _, s := range list {
		if seen[s.IDHash] || len(s.IDHash) != 64 {
			t.Fatalf("raw id stored: %q", s.IDHash)
		}
	}
	if _, ok := a.Principal(withCookie(&http.Cookie{Name: sessionCookie, Value: "fixed-by-attacker"})); ok {
		t.Fatal("an id nobody issued was accepted")
	}
}

func TestIdleAndAbsoluteExpiry(t *testing.T) {
	a, _ := localSessionAuth(t, nil)
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	a.Now = func() time.Time { return now }
	valid := func(c *http.Cookie) bool { _, ok := a.Principal(withCookie(c)); return ok }

	idle := startSession(t, a, "alex", nil)
	now = now.Add(59 * time.Minute)
	if !valid(idle) {
		t.Fatal("refused inside the idle window")
	}
	now = now.Add(61 * time.Minute) // 61 minutes with no request
	if valid(idle) {
		t.Fatal("accepted after the idle window")
	}

	abs := startSession(t, a, "alex", nil)
	for i := 0; i < 5; i++ { // active every 40 minutes, up to 3h20m
		now = now.Add(40 * time.Minute)
		if i < 4 && !valid(abs) {
			t.Fatalf("refused at step %d, inside the absolute limit", i)
		}
	}
	if valid(abs) {
		t.Fatal("accepted after the absolute limit although it was active")
	}
}

func TestLastSeenWrittenOncePerMinute(t *testing.T) {
	a, st := localSessionAuth(t, nil)
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	a.Now = func() time.Time { return now }
	c := startSession(t, a, "alex", nil)
	seen := func() time.Time { l, _ := st.UserSessions("alex", "local"); return l[0].LastSeenAt }
	start := seen()
	now = now.Add(30 * time.Second)
	a.Principal(withCookie(c))
	if !seen().Equal(start) {
		t.Error("written within the minute")
	}
	now = now.Add(31 * time.Second)
	a.Principal(withCookie(c))
	if !seen().After(start) {
		t.Error("not written after a minute")
	}
}

func TestSecureCookieHostPrefix(t *testing.T) {
	a, _ := localSessionAuth(t, func(c *config.Auth) { c.TrustedProxies = []string{"192.0.2.0/24"} })
	cases := []struct {
		name, remote, proto, cookie string
		secure                      bool
	}{
		{"trusted proxy says https", "192.0.2.10:5000", "https", hostCookie, true},
		{"trusted proxy says http", "192.0.2.10:5000", "http", sessionCookie, false},
		// A header from any peer can only add Secure, never remove it.
		{"untrusted peer says https", "198.51.100.7:5000", "https", hostCookie, true},
		{"untrusted peer says http", "198.51.100.7:5000", "http", sessionCookie, false},
	}
	for _, c := range cases {
		r := httptest.NewRequest("POST", "/", nil)
		r.RemoteAddr = c.remote
		r.Header.Set("X-Forwarded-Proto", c.proto)
		w := httptest.NewRecorder()
		if err := a.StartSession(w, r, "alex", "local"); err != nil {
			t.Fatal(err)
		}
		ck := cookieNamed(w, c.cookie)
		if ck == nil || ck.Secure != c.secure || !ck.HttpOnly || ck.SameSite != http.SameSiteLaxMode || ck.Path != "/" || ck.Domain != "" {
			t.Errorf("%s: %+v", c.name, w.Result().Cookies())
		}
		if c.secure {
			// The prefixed cookie is read back.
			r2 := httptest.NewRequest("GET", "/api/hosts", nil)
			r2.AddCookie(&http.Cookie{Name: ck.Name, Value: ck.Value})
			if _, ok := a.Principal(r2); !ok {
				t.Errorf("%s: prefixed cookie not accepted", c.name)
			}
		}
	}
}

// A sign-in started before a restart finishes after it: the flow is in the
// browser, sealed with a key kept in the database.
func TestCallbackAfterRestart(t *testing.T) {
	idp := newIdP(t, []string{"monitoring-users"})
	app, a := oidcApp(t, idp)
	noFollow := browser()
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := noFollow.Get(app.URL + "/auth/login")
	if err != nil || resp.StatusCode != 302 {
		t.Fatalf("login: %v %v", resp, err)
	}
	idpURL := resp.Header.Get("Location")
	resp, err = noFollow.Get(idpURL)
	if err != nil || resp.StatusCode != 302 {
		t.Fatalf("authorize: %v %v", resp, err)
	}
	callback := resp.Header.Get("Location")

	// A new process with the same database and no memory of the flow.
	a2, err := New(t.Context(), config.Auth{SessionTTL: config.Duration{Duration: time.Hour}, OIDC: a.oidcCfg()}, a.store, quiet)
	if err != nil {
		t.Fatal(err)
	}
	srv2 := httptest.NewServer(serve(a2))
	defer srv2.Close()
	u := srv2.URL + callback[strings.Index(callback, "/auth/callback"):]
	req, _ := http.NewRequest("GET", u, nil)
	for _, c := range noFollow.Jar.Cookies(mustURL(t, app.URL)) {
		req.AddCookie(c)
	}
	resp, err = http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 302 || resp.Header.Get("Location") != "/" {
		t.Fatalf("%d %q", resp.StatusCode, b)
	}
	if l, _ := a.store.UserSessions("alex", "oidc"); len(l) != 1 {
		t.Fatalf("%d sessions after the restart", len(l))
	}
}

func TestGetLogoutDoesNotSignOut(t *testing.T) {
	idp := newIdP(t, []string{"monitoring-users"})
	app, a := oidcApp(t, idp)
	c := browser()
	if _, body := get(t, c, app.URL+"/"); body != "oidc:alex" {
		t.Fatalf("sign-in: %q", body)
	}
	code, body := get(t, c, app.URL+"/auth/logout")
	if code != 200 || !strings.Contains(body, `method="post"`) || !strings.Contains(body, `action="/auth/logout"`) {
		t.Fatalf("%d %q", code, body)
	}
	if strings.Contains(body, "http://") || strings.Contains(body, "https://") || strings.Contains(body, "<script") {
		t.Errorf("page reaches outside: %q", body)
	}
	if _, body = get(t, c, app.URL+"/api/hosts"); body != "oidc:alex" {
		t.Fatalf("GET signed the user out: %q", body)
	}
	list, _ := a.store.UserSessions("alex", "oidc")
	if len(list) != 1 || list[0].Revoked() {
		t.Fatalf("session after GET: %+v", list)
	}
	resp, err := c.Post(app.URL+"/auth/logout", "application/x-www-form-urlencoded", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if list, _ = a.store.UserSessions("alex", "oidc"); !list[0].Revoked() {
		t.Fatal("POST did not revoke the session on the server")
	}
}

func TestAdminGroups(t *testing.T) {
	cases := []struct {
		name        string
		admin, user []string
		want        string
	}{
		{"no admin_groups", nil, []string{"monitoring-users"}, "admin"},
		{"admin_groups set, user not in it", []string{"ops"}, []string{"monitoring-users"}, "viewer"},
		{"admin_groups set, user in it", []string{"ops"}, []string{"monitoring-users", "ops"}, "admin"},
	}
	for _, c := range cases {
		idp := newIdP(t, c.user)
		app, a := oidcAppWith(t, idp, func(cfg *config.Auth) { cfg.OIDC.AdminGroups = c.admin })
		if _, body := get(t, browser(), app.URL+"/"); body != "oidc:alex" {
			t.Fatalf("%s: %q", c.name, body)
		}
		u, ok, _ := a.store.UserByName("alex")
		if !ok || u.Source != "oidc" || u.Role != c.want || u.PasswordHash != "" {
			t.Errorf("%s: %+v", c.name, u)
		}
	}
}

func TestOIDCNeverTakesOverLocalOrDisabledAccount(t *testing.T) {
	idp := newIdP(t, []string{"monitoring-users"})
	app, a := oidcApp(t, idp)
	id, _ := a.store.CreateUser(store.User{Username: "Alex", Source: "local", Role: "viewer"})
	if code, _ := get(t, browser(), app.URL+"/"); code != 403 {
		t.Fatalf("local account of the same name: %d", code)
	}
	if err := a.store.DeleteUser(id); err != nil {
		t.Fatal(err)
	}
	if _, err := a.store.CreateUser(store.User{Username: "alex", Source: "oidc", Role: "admin", Disabled: true}); err != nil {
		t.Fatal(err)
	}
	if code, _ := get(t, browser(), app.URL+"/"); code != 403 {
		t.Fatalf("disabled account: %d", code)
	}
	if l, _ := a.store.UserSessions("alex", "oidc"); len(l) != 0 {
		t.Fatalf("sessions: %+v", l)
	}
}

func TestBasicCreatesNoSession(t *testing.T) {
	st := testStore(t)
	hash := mustBcrypt(t, "correct horse battery")
	a, err := New(t.Context(), config.Auth{Basic: config.Basic{Users: []config.BasicUser{{Name: "alex", PasswordHash: hash}}}}, st, quiet)
	if err != nil {
		t.Fatal(err)
	}
	w := do(serve(a), "GET", "/api/hosts", func(r *http.Request) { r.SetBasicAuth("alex", "correct horse battery") })
	if w.Body.String() != "basic:alex" || len(w.Result().Cookies()) != 0 {
		t.Fatalf("%q %v", w.Body, w.Result().Cookies())
	}
	r := httptest.NewRequest("GET", "/api/hosts", nil)
	r.SetBasicAuth("alex", "correct horse battery")
	if p, ok := a.Principal(r); !ok || p.Method != "env" || p.Role != "admin" || p.SessionHash != "" {
		t.Fatalf("%+v", p)
	}
	if l, _ := st.UserSessions("alex", "env"); len(l) != 0 {
		t.Fatalf("sessions: %+v", l)
	}
}

func TestSessionEndsWithDisabledUser(t *testing.T) {
	a, st := localSessionAuth(t, nil)
	c := startSession(t, a, "alex", nil)
	u, _, _ := st.UserByName("alex")
	dis := true
	st.UpdateUser(u.ID, store.UserPatch{Disabled: &dis})
	if _, ok := a.Principal(withCookie(c)); ok {
		t.Fatal("disabled user keeps the session")
	}
}

func TestLongUserAgentIsShortened(t *testing.T) {
	a, st := localSessionAuth(t, nil)
	startSession(t, a, "alex", func(r *http.Request) { r.Header.Set("User-Agent", strings.Repeat("a", 1000)) })
	l, _ := st.UserSessions("alex", "local")
	if len(l[0].UserAgent) != 256 {
		t.Fatalf("%d", len(l[0].UserAgent))
	}
}

func mustBcrypt(t *testing.T, pw string) string {
	t.Helper()
	h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	return string(h)
}

func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}
