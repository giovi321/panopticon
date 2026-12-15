package auth

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// sessionCookieOf returns the real session cookie the client holds.
func sessionCookieOf(t *testing.T, c *http.Client, appURL string) *http.Cookie {
	t.Helper()
	for _, ck := range c.Jar.Cookies(mustURL(t, appURL)) {
		if ck.Name == sessionCookie {
			return ck
		}
	}
	t.Fatal("no session cookie")
	return nil
}

func TestRevokedSessionCookieIsRefused(t *testing.T) {
	idp := newIdP(t, []string{"monitoring-users"})
	app, a := oidcApp(t, idp)
	c := browser()
	if _, body := get(t, c, app.URL+"/"); body != "oidc:alex" {
		t.Fatalf("sign-in: %q", body)
	}
	real := sessionCookieOf(t, c, app.URL)
	if _, ok := a.Principal(withCookie(real)); !ok {
		t.Fatal("real cookie refused before sign-out")
	}
	resp, err := c.Post(app.URL+"/auth/logout", "application/x-www-form-urlencoded", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if _, ok := a.Principal(withCookie(real)); ok {
		t.Fatal("the real cookie of a revoked session is still accepted")
	}
	r := httptest.NewRequest("GET", "/api/hosts", nil)
	r.AddCookie(real)
	w := httptest.NewRecorder()
	serve(a).ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("middleware: %d", w.Code)
	}
}

func TestCrossSiteLogoutIsRefused(t *testing.T) {
	idp := newIdP(t, []string{"monitoring-users"})
	app, a := oidcApp(t, idp)
	c := browser()
	get(t, c, app.URL+"/")
	real := sessionCookieOf(t, c, app.URL)
	h := serve(a)
	for name, set := range map[string]func(*http.Request){
		"fetch metadata cross-site": func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
		"fetch metadata same-site":  func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-site") },
		"other origin":              func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") },
	} {
		r := httptest.NewRequest("POST", "/auth/logout", nil)
		r.AddCookie(real)
		set(r)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 403 || len(w.Result().Cookies()) != 0 {
			t.Errorf("%s: %d, cookies %v", name, w.Code, w.Result().Cookies())
		}
		if _, ok := a.Principal(withCookie(real)); !ok {
			t.Fatalf("%s: session ended", name)
		}
	}
	// Same-origin still signs out.
	r := httptest.NewRequest("POST", "/auth/logout", nil)
	r.AddCookie(real)
	r.Header.Set("Origin", "http://"+r.Host)
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 303 || len(w.Result().Cookies()) == 0 {
		t.Fatalf("same-origin sign-out: %d", w.Code)
	}
	if _, ok := a.Principal(withCookie(real)); ok {
		t.Fatal("same-origin sign-out did not end the session")
	}
}

func TestLogoutWithoutSessionSetsNoCookie(t *testing.T) {
	a, _ := localSessionAuth(t, nil)
	w := do(serve(a), "POST", "/auth/logout", nil)
	if w.Code != 303 || len(w.Result().Cookies()) != 0 {
		t.Fatalf("%d %v", w.Code, w.Result().Cookies())
	}
}

// beginFlow starts an OIDC sign-in and stops before the callback; it returns
// the callback path, the state and the flow cookie the browser got.
func beginFlow(t *testing.T, app *httptest.Server) (string, string, *http.Cookie) {
	t.Helper()
	c := browser()
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := c.Get(app.URL + "/auth/login")
	if err != nil || resp.StatusCode != 302 {
		t.Fatalf("login: %v %v", resp, err)
	}
	var flow *http.Cookie
	for _, ck := range resp.Cookies() {
		if ck.Name == flowCookie {
			flow = ck
		}
	}
	if flow == nil {
		t.Fatal("login set no flow cookie")
	}
	resp, err = c.Get(resp.Header.Get("Location"))
	if err != nil || resp.StatusCode != 302 {
		t.Fatalf("authorize: %v %v", resp, err)
	}
	cb := resp.Header.Get("Location")
	cb = cb[strings.Index(cb, "/auth/callback"):]
	return cb, mustURL(t, app.URL+cb).Query().Get("state"), flow
}

func callbackStatus(t *testing.T, app *httptest.Server, cb string, cookie *http.Cookie) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", app.URL+cb, nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestCallbackIsSingleUse(t *testing.T) {
	idp := newIdP(t, []string{"monitoring-users"})
	app, a := oidcApp(t, idp)
	cb, _, flow := beginFlow(t, app)
	code, _ := callbackStatus(t, app, cb, flow)
	if code != 302 {
		t.Fatalf("first callback: %d", code)
	}
	// The browser dropped the cookie when the callback cleared it: a replay of
	// the URL starts a new sign-in and creates nothing.
	code, _ = callbackStatus(t, app, cb, nil)
	if code != 302 {
		t.Fatalf("replayed callback: %d", code)
	}
	if l, _ := a.store.UserSessions("alex", "oidc"); len(l) != 1 {
		t.Fatalf("%d sessions after a replay", len(l))
	}
}

func TestCallbackBoundToBrowser(t *testing.T) {
	idp := newIdP(t, []string{"monitoring-users"})
	app, a := oidcApp(t, idp)
	for name, cookie := range map[string]*http.Cookie{
		"another flow cookie": {Name: flowCookie, Value: "other-state"},
		"empty flow cookie":   {Name: flowCookie, Value: ""},
	} {
		cb, _, _ := beginFlow(t, app)
		code, body := callbackStatus(t, app, cb, cookie)
		if code != 400 || !strings.Contains(body, "could not be completed") {
			t.Errorf("%s: %d %q", name, code, body)
		}
	}
	// No cookie: one automatic new sign-in, not a session.
	cb, _, _ := beginFlow(t, app)
	if code, _ := callbackStatus(t, app, cb, nil); code != 302 {
		t.Errorf("no flow cookie: %d", code)
	}
	if l, _ := a.store.UserSessions("alex", "oidc"); len(l) != 0 {
		t.Fatalf("a session was created: %+v", l)
	}
}
