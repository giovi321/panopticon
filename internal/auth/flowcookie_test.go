package auth

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/config"
)

func cookieIn(cs []*http.Cookie, name string) *http.Cookie {
	for _, c := range cs {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func TestFlowCookieAttributes(t *testing.T) {
	idp := newIdP(t, []string{"monitoring-users"})
	app, _ := oidcApp(t, idp)
	_, _, flow := beginFlow(t, app)
	if flow.MaxAge != 0 || !flow.Expires.IsZero() {
		t.Errorf("flow cookie has a lifetime: %+v", flow)
	}
	if !flow.HttpOnly || flow.SameSite != http.SameSiteLaxMode || flow.Path != "/" {
		t.Errorf("flow cookie attributes: %+v", flow)
	}
	if strings.Contains(flow.Value, ".") && !strings.HasPrefix(flow.Value, flowSealedTag) {
		t.Errorf("unexpected value %q", flow.Value)
	}
}

func TestSignInCompletesWithClockAdvancedByHours(t *testing.T) {
	idp := newIdP(t, []string{"monitoring-users"})
	app, a := oidcApp(t, idp)
	cb, _, flow := beginFlow(t, app)
	now := time.Now()
	a.Now = func() time.Time { return now.Add(6 * time.Hour) }
	if code, body := callbackStatus(t, app, cb, flow); code != 302 {
		t.Fatalf("%d %q", code, body)
	}
	if l, _ := a.store.UserSessions("alex", "oidc"); len(l) != 1 {
		t.Fatalf("%d sessions", len(l))
	}
}

func TestSignInSurvivesRestartWithSameKey(t *testing.T) {
	idp := newIdP(t, []string{"monitoring-users"})
	app, a := oidcApp(t, idp)
	cb, _, flow := beginFlow(t, app)
	// A new Authenticator on the same database: same key, no memory.
	a2, err := New(context.Background(), config.Auth{SessionTTL: config.Duration{Duration: time.Hour}, OIDC: a.oidcCfg()}, a.store, quiet)
	if err != nil {
		t.Fatal(err)
	}
	if len(a2.flows) != 0 {
		t.Fatal("the new process holds flows")
	}
	if _, err := a2.openFlow(flow.Value); err != nil {
		t.Fatalf("the restarted process cannot open the cookie: %v", err)
	}
	// A process on another database has another key and refuses it.
	a3, err := New(context.Background(), config.Auth{SessionTTL: config.Duration{Duration: time.Hour}, OIDC: a.oidcCfg()}, testStore(t), quiet)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a3.openFlow(flow.Value); err == nil {
		t.Fatal("another key opened the cookie")
	}
	_ = cb
}

// callbackWith sends the callback with the given cookies and does not follow
// the answer.
func callbackWith(t *testing.T, app interface{ Client() *http.Client }, base, cb string, cookies ...*http.Cookie) (int, string, []*http.Cookie, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", base+cb, nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b := make([]byte, 8192)
	n, _ := resp.Body.Read(b)
	return resp.StatusCode, resp.Header.Get("Location"), resp.Cookies(), string(b[:n])
}

// assertRestartThenError checks one automatic new sign-in for a callback with
// the bad cookie, then the error page on the next failure, then a new
// automatic restart once the page has been shown.
func assertRestartThenError(t *testing.T, base, cb string, bad *http.Cookie) {
	t.Helper()
	code, loc, set, _ := callbackWith(t, nil, base, cb, bad)
	marker := cookieIn(set, retryCookie)
	if code != 302 || !strings.HasPrefix(loc, "/auth/login?retry=1") || marker == nil || marker.MaxAge != 0 {
		t.Fatalf("first failure: %d %q %v", code, loc, set)
	}
	code, _, set, body := callbackWith(t, nil, base, cb, bad, &http.Cookie{Name: retryCookie, Value: "1"})
	if code != 400 || !strings.Contains(body, "Sign-in could not be completed, start again") || strings.Contains(body, "expired") {
		t.Fatalf("second failure: %d %q", code, body)
	}
	if c := cookieIn(set, retryCookie); c == nil || c.MaxAge >= 0 {
		t.Fatalf("marker not cleared: %v", set)
	}
	if code, _, _, _ = callbackWith(t, nil, base, cb, bad); code != 302 {
		t.Fatalf("after the page: %d", code)
	}
}

func TestTamperedFlowCookieRestartsOnce(t *testing.T) {
	idp := newIdP(t, []string{"monitoring-users"})
	app, a := oidcApp(t, idp)
	cb, _, flow := beginFlow(t, app)
	v := flow.Value
	i := len(v) - 3
	flip := "A"
	if v[i] == 'A' {
		flip = "B"
	}
	bad := &http.Cookie{Name: flowCookie, Value: v[:i] + flip + v[i+1:]}
	if _, err := a.openFlow(bad.Value); err == nil {
		t.Fatal("tampered cookie opened")
	}
	assertRestartThenError(t, app.URL, cb, bad)
	if l, _ := a.store.UserSessions("alex", "oidc"); len(l) != 0 {
		t.Fatalf("a session was created: %+v", l)
	}
}

func TestStateMismatchRestartsOnceAndKeepsNext(t *testing.T) {
	idp := newIdP(t, []string{"monitoring-users"})
	app, a := oidcApp(t, idp)
	// Two tabs: the second login overwrote the cookie, the first tab's callback
	// carries the first state.
	cb1, _, _ := beginFlow(t, app)
	_, _, flow2 := beginFlow(t, app)
	assertRestartThenError(t, app.URL, cb1, flow2)
	// A mismatch with a known next keeps it.
	sealed, err := a.sealFlow(signInFlow{State: "other", Nonce: "n", Verifier: "v", Next: "/issues?x=1"})
	if err != nil {
		t.Fatal(err)
	}
	code, loc, _, _ := callbackWith(t, nil, app.URL, cb1, &http.Cookie{Name: flowCookie, Value: sealed})
	if code != 302 || loc != "/auth/login?retry=1&next=%2Fissues%3Fx%3D1" {
		t.Fatalf("%d %q", code, loc)
	}
	if l, _ := a.store.UserSessions("alex", "oidc"); len(l) != 0 {
		t.Fatalf("a session was created: %+v", l)
	}
}

func TestRetryFollowsToASignIn(t *testing.T) {
	idp := newIdP(t, []string{"monitoring-users"})
	app, a := oidcApp(t, idp)
	c := browser()
	req, _ := http.NewRequest("GET", app.URL+"/auth/callback?code=x&state=nope", nil)
	req.Header.Set("Accept", "text/html")
	resp, err := c.Do(req) // the redirect is followed: login, provider, callback, page
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("%d", resp.StatusCode)
	}
	if l, _ := a.store.UserSessions("alex", "oidc"); len(l) != 1 {
		t.Fatalf("%d sessions", len(l))
	}
}
