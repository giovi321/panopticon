package auth

import (
	"bytes"
	"crypto/tls"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/store"
)

const goodPW = "correct horse battery staple"

var (
	hashOnce sync.Once
	goodHash string
)

// cachedHash hashes goodPW once for the whole test run.
func cachedHash(t *testing.T) string {
	t.Helper()
	hashOnce.Do(func() {
		h, err := Hash(goodPW)
		if err != nil {
			t.Fatal(err)
		}
		goodHash = h
	})
	return goodHash
}

func formApp(t *testing.T, mut func(*config.Auth)) (*Authenticator, *store.Store, http.Handler) {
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
	return a, st, serve(a)
}

func addUser(t *testing.T, st *store.Store, name string, mut func(*store.User)) store.User {
	t.Helper()
	u := store.User{Username: name, Source: "local", PasswordHash: cachedHash(t), Role: "admin"}
	if mut != nil {
		mut(&u)
	}
	id, err := st.CreateUser(u)
	if err != nil {
		t.Fatal(err)
	}
	u.ID = id
	return u
}

func postForm(h http.Handler, path, addr string, v url.Values) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", path, strings.NewReader(v.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if addr != "" {
		r.RemoteAddr = addr + ":4000"
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func signInForm(h http.Handler, addr, user, pw string) *httptest.ResponseRecorder {
	return postForm(h, "/auth/sign-in", addr, url.Values{"username": {user}, "password": {pw}})
}

var userValue = regexp.MustCompile(`name="username" type="text" value="[^"]*"`)

func normBody(s string) string { return userValue.ReplaceAllString(s, `name="username"`) }

func median(d []time.Duration) time.Duration {
	sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
	return d[len(d)/2]
}

func TestSameMessageAllFailures(t *testing.T) {
	envHash, _ := bcrypt.GenerateFromPassword([]byte(goodPW), bcrypt.MinCost)
	a, st, h := formApp(t, func(c *config.Auth) {
		c.Basic.Users = []config.BasicUser{{Name: "admin1", PasswordHash: string(envHash)}}
	})
	addUser(t, st, "wrong1", nil)
	addUser(t, st, "off1", func(u *store.User) { u.Disabled = true })
	addUser(t, st, "lock1", func(u *store.User) { u.LockedUntil = time.Now().Add(time.Hour) })
	_ = a
	cases := []struct{ name, user, pw string }{
		{"unknown", "nobody", goodPW},
		{"disabled", "off1", goodPW},
		{"locked", "lock1", goodPW}, // the right password while locked
		{"wrong", "wrong1", "not the password at all"},
		{"env", "admin1", "not the password at all"},
	}
	signInForm(h, "192.0.2.200", "nobody", "warm up") // builds the dummy hash once
	const runs = 5
	times := make([][]time.Duration, len(cases))
	var bodies []string
	for run := 0; run < runs; run++ {
		for i, c := range cases {
			addr := "192.0.2." + string(rune('1'+i)) + "0" // one address per case: no address block
			start := time.Now()
			w := signInForm(h, addr, c.user, c.pw)
			times[i] = append(times[i], time.Since(start))
			if w.Code != http.StatusUnauthorized {
				t.Fatalf("%s: status %d", c.name, w.Code)
			}
			if run == 0 {
				bodies = append(bodies, normBody(w.Body.String()))
			}
		}
	}
	for i := 1; i < len(bodies); i++ {
		if bodies[i] != bodies[0] {
			t.Fatalf("%s answers a different body than %s", cases[i].name, cases[0].name)
		}
	}
	if !strings.Contains(bodies[0], "Wrong username or password") {
		t.Fatal("message missing")
	}
	// Medians over interleaved runs, so a loaded machine slows every case alike.
	var meds []time.Duration
	for i := range cases {
		meds = append(meds, median(times[i]))
	}
	lo, hi := meds[0], meds[0]
	for _, m := range meds {
		if m < lo {
			lo = m
		}
		if m > hi {
			hi = m
		}
	}
	if float64(hi-lo) > 0.2*float64(hi) {
		t.Fatalf("medians differ by more than 20%%: %v", meds)
	}
}

func TestAccountLockSchedule(t *testing.T) {
	a, st, h := formApp(t, nil)
	clock := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	a.Now = func() time.Time { return clock }
	addUser(t, st, "alex", nil)
	until := func() time.Time {
		u, _, _ := st.UserByName("alex")
		return u.LockedUntil
	}
	for i := 1; i <= 4; i++ {
		clock = clock.Add(time.Second)
		signInForm(h, "192.0.2.1", "alex", "wrong password here")
		if !until().IsZero() {
			t.Fatalf("locked after %d failures", i)
		}
	}
	clock = clock.Add(time.Second)
	signInForm(h, "192.0.2.1", "alex", "wrong password here")
	first := until()
	if d := first.Sub(clock); d != 15*time.Minute {
		t.Fatalf("5th failure locks for %v, want 15m", d)
	}
	if w := signInForm(h, "192.0.2.1", "alex", goodPW); w.Code != http.StatusUnauthorized {
		t.Fatalf("correct password while locked: %d", w.Code)
	}
	second := until()
	if !second.After(first) {
		t.Fatalf("6th failure did not extend: %v -> %v", first, second)
	}
	for i := 0; i < 6; i++ {
		signInForm(h, "192.0.2.1", "alex", "wrong password here")
	}
	if d := until().Sub(clock); d != time.Hour {
		t.Fatalf("lock capped at %v, want 1h", d)
	}
	// After the lock ends the right password works again and clears the count.
	clock = clock.Add(61 * time.Minute)
	if w := signInForm(h, "192.0.2.1", "alex", goodPW); w.Code != http.StatusSeeOther {
		t.Fatalf("after the lock: %d", w.Code)
	}
	if u, _, _ := st.UserByName("alex"); u.FailedCount != 0 || !u.LockedUntil.IsZero() {
		t.Fatalf("not cleared: %+v", u)
	}
}

func TestFailuresOutsideWindowDoNotAccumulate(t *testing.T) {
	a, st, h := formApp(t, nil)
	clock := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	a.Now = func() time.Time { return clock }
	addUser(t, st, "alex", nil)
	for i := 0; i < 8; i++ {
		signInForm(h, "192.0.2.1", "alex", "wrong password here")
		clock = clock.Add(16 * time.Minute)
	}
	if u, _, _ := st.UserByName("alex"); !u.LockedUntil.IsZero() {
		t.Fatalf("locked by failures spread over two hours: %+v", u)
	}
}

func TestEnvUserNeverLocked(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte(goodPW), bcrypt.MinCost)
	a, _, h := formApp(t, func(c *config.Auth) {
		c.Basic.Users = []config.BasicUser{{Name: "admin1", PasswordHash: string(hash)}}
	})
	_ = a
	for i := 0; i < 12; i++ {
		addr := "192.0.2." + string(rune('1'+i%9)) // spread: the address limit is not under test
		signInForm(h, addr, "admin1", "wrong password here")
	}
	w := signInForm(h, "192.0.2.99", "admin1", goodPW)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("env user after 12 failures: %d", w.Code)
	}
	if c := cookieNamed(w, sessionCookie); c == nil {
		t.Fatal("no session cookie")
	}
}

func TestAddressBlock20(t *testing.T) {
	a, st, h := formApp(t, nil)
	clock := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	a.Now = func() time.Time { return clock }
	addUser(t, st, "alex", nil)
	for i := 0; i < 19; i++ {
		signInForm(h, "192.0.2.7", "user"+string(rune('a'+i)), "wrong password here")
	}
	if w := signInForm(h, "192.0.2.7", "alex", goodPW); w.Code != http.StatusSeeOther {
		t.Fatalf("19 failures must not block: %d", w.Code)
	}
	for i := 0; i < 20; i++ {
		signInForm(h, "192.0.2.8", "user"+string(rune('a'+i)), "wrong password here")
	}
	w := signInForm(h, "192.0.2.8", "alex", goodPW)
	if w.Code != http.StatusTooManyRequests || !strings.Contains(w.Body.String(), "Wrong username or password") {
		t.Fatalf("blocked address: %d", w.Code)
	}
	if w := signInForm(h, "192.0.2.9", "alex", goodPW); w.Code != http.StatusSeeOther {
		t.Fatalf("other address blocked too: %d", w.Code)
	}
	clock = clock.Add(16 * time.Minute)
	if w := signInForm(h, "192.0.2.8", "alex", goodPW); w.Code != http.StatusSeeOther {
		t.Fatalf("block did not end: %d", w.Code)
	}
	evs, _ := st.AuthEvents(store.AuthEventFilter{Event: EventAddressBlocked})
	if len(evs) == 0 {
		t.Fatal("no address_blocked event")
	}
}

func TestSafeNextOnForm(t *testing.T) {
	_, st, h := formApp(t, nil)
	addUser(t, st, "alex", nil)
	w := do(h, "GET", "/auth/sign-in?next="+url.QueryEscape("https://evil.example.net"), nil)
	if strings.Contains(w.Body.String(), "evil.example.net") {
		t.Fatal("next echoed into the page")
	}
	w = postForm(h, "/auth/sign-in", "", url.Values{"username": {"alex"}, "password": {goodPW}, "next": {"https://evil.example.net"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
		t.Fatalf("%d %q", w.Code, w.Header().Get("Location"))
	}
	w = postForm(h, "/auth/sign-in", "", url.Values{"username": {"alex"}, "password": {goodPW}, "next": {"/issues?x=1"}})
	if w.Header().Get("Location") != "/issues?x=1" {
		t.Fatalf("own path dropped: %q", w.Header().Get("Location"))
	}
}

func TestSignInWorksWithoutJS(t *testing.T) {
	_, st, h := formApp(t, nil)
	addUser(t, st, "alex", nil)
	w := do(h, "GET", "/auth/sign-in", nil)
	body := w.Body.String()
	if w.Code != 200 || strings.Contains(strings.ToLower(body), "<script") || regexp.MustCompile(`(?i)(src|href)="https?://`).MatchString(body) {
		t.Fatalf("page needs script or an outside origin: %d", w.Code)
	}
	csp := w.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "frame-ancestors 'none'") || strings.Contains(csp, "script-src") || !strings.Contains(csp, "style-src 'sha256-") {
		t.Fatalf("csp %q", csp)
	}
	// A plain form post, as a browser with scripting off sends it.
	w = signInForm(h, "", "alex", goodPW)
	if w.Code != http.StatusSeeOther || cookieNamed(w, sessionCookie) == nil {
		t.Fatalf("form post: %d", w.Code)
	}
	// The session works.
	r := httptest.NewRequest("GET", "/api/hosts", nil)
	r.AddCookie(cookieNamed(w, sessionCookie))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Body.String() != "local:alex" {
		t.Fatalf("session: %q", rec.Body.String())
	}
}

func TestPlainHTTPWarning(t *testing.T) {
	_, st, h := formApp(t, nil)
	addUser(t, st, "alex", nil)
	const msg = "This connection is not encrypted: the password crosses the network in clear"
	if w := do(h, "GET", "/auth/sign-in", nil); !strings.Contains(w.Body.String(), msg) {
		t.Fatal("no warning for a non-loopback address over http")
	}
	if w := do(h, "GET", "/auth/sign-in", func(r *http.Request) { r.RemoteAddr = "127.0.0.1:5000" }); strings.Contains(w.Body.String(), msg) {
		t.Fatal("warning on loopback")
	}
	if w := do(h, "GET", "/auth/sign-in", func(r *http.Request) { r.TLS = &tls.ConnectionState{} }); strings.Contains(w.Body.String(), msg) {
		t.Fatal("warning over https")
	}
}

func TestCrossSiteFormRefused(t *testing.T) {
	_, st, h := formApp(t, nil)
	addUser(t, st, "alex", nil)
	r := httptest.NewRequest("POST", "/auth/sign-in", strings.NewReader("username=alex&password="+url.QueryEscape(goodPW)))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden || len(w.Result().Cookies()) != 0 {
		t.Fatalf("%d", w.Code)
	}
}

func TestSignInUpgradesOldHash(t *testing.T) {
	_, st, h := formApp(t, nil)
	old, _ := bcrypt.GenerateFromPassword([]byte(goodPW), bcrypt.MinCost)
	addUser(t, st, "alex", func(u *store.User) { u.PasswordHash = string(old) })
	if w := signInForm(h, "", "alex", goodPW); w.Code != http.StatusSeeOther {
		t.Fatal(w.Code)
	}
	if u, _, _ := st.UserByName("alex"); !strings.HasPrefix(u.PasswordHash, "$argon2id$") {
		t.Fatalf("hash not upgraded: %.10s", u.PasswordHash)
	}
}

func TestAuditNeverHoldsPassword(t *testing.T) {
	_, st, h := formApp(t, nil)
	addUser(t, st, "alex", nil)
	signInForm(h, "", "alex", "wrong password here")
	signInForm(h, "", "my secret passphrase typed here", "x")
	signInForm(h, "", "alex", goodPW)
	evs, _ := st.AuthEvents(store.AuthEventFilter{})
	if len(evs) != 3 {
		t.Fatalf("%d events", len(evs))
	}
	for _, e := range evs {
		all := e.Subject + e.Actor + e.Detail + e.Event
		if strings.Contains(all, "wrong password") || strings.Contains(all, "secret") || strings.Contains(all, goodPW) {
			t.Fatalf("event holds input: %+v", e)
		}
	}
}

func TestMustChangePassword(t *testing.T) {
	_, st, h := formApp(t, nil)
	addUser(t, st, "alex", func(u *store.User) { u.MustChangePassword = true })
	w := signInForm(h, "", "alex", goodPW)
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/auth/change-password") {
		t.Fatalf("%d %q", w.Code, w.Header().Get("Location"))
	}
	c := cookieNamed(w, sessionCookie)
	with := func(method, path string, v url.Values) *httptest.ResponseRecorder {
		var r *http.Request
		if v != nil {
			r = httptest.NewRequest(method, path, strings.NewReader(v.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		} else {
			r = httptest.NewRequest(method, path, nil)
		}
		r.AddCookie(c)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}
	if rec := with("GET", "/api/hosts", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("api before change: %d", rec.Code)
	}
	if rec := with("GET", "/", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("console before change: %d", rec.Code)
	}
	if rec := with("GET", "/auth/change-password", nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), "Change password") {
		t.Fatalf("form: %d", rec.Code)
	}
	if rec := with("POST", "/auth/change-password", url.Values{"current": {"not it at all!!"}, "password": {"a brand new long one"}, "password2": {"a brand new long one"}}); rec.Code != http.StatusForbidden {
		t.Fatalf("wrong current: %d", rec.Code)
	}
	if rec := with("POST", "/auth/change-password", url.Values{"current": {goodPW}, "password": {"short"}, "password2": {"short"}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("weak new: %d", rec.Code)
	}
	if rec := with("GET", "/api/hosts", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("api after failed change: %d", rec.Code)
	}
	rec := with("POST", "/auth/change-password", url.Values{"current": {goodPW}, "password": {"a brand new long one"}, "password2": {"a brand new long one"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("change: %d %s", rec.Code, rec.Body.String())
	}
	if rec := with("GET", "/api/hosts", nil); rec.Code == 200 {
		t.Fatal("the old session id survived the password change")
	}
	nc := cookieNamed(rec, sessionCookie)
	if nc == nil || nc.Value == c.Value {
		t.Fatal("no new session id after the password change")
	}
	c = nc
	if rec := with("GET", "/api/hosts", nil); rec.Code != 200 || rec.Body.String() != "local:alex" {
		t.Fatalf("api after change: %d", rec.Code)
	}
	if u, _, _ := st.UserByName("alex"); u.MustChangePassword || u.PasswordChangedAt.IsZero() {
		t.Fatalf("flag not cleared: %+v", u)
	}
}

func TestBrowserGoesToSignInForm(t *testing.T) {
	_, st, h := formApp(t, func(c *config.Auth) { c.Mode = "local" })
	addUser(t, st, "alex", nil)
	w := do(h, "GET", "/issues", func(r *http.Request) { r.Header.Set("Accept", "text/html") })
	if w.Code != http.StatusFound || !strings.HasPrefix(w.Header().Get("Location"), "/auth/sign-in?next=") {
		t.Fatalf("%d %q", w.Code, w.Header().Get("Location"))
	}
	if w := do(h, "GET", "/api/hosts", nil); w.Code != 401 {
		t.Fatalf("api: %d", w.Code)
	}
}

func TestOIDCModeFormOnlyWithLocal(t *testing.T) {
	_, _, h := formApp(t, func(c *config.Auth) {
		c.Mode = "oidc"
		c.OIDC = &config.OIDC{Issuer: "https://idp.example.net", ClientID: "x", Name: "Example SSO"}
		c.Basic.Users = []config.BasicUser{{Name: "admin1", PasswordHash: "$2a$04$abcdefghijklmnopqrstuuABCDEFGHIJKLMNOPQRSTUVWXYZ01234"}}
	})
	if w := do(h, "GET", "/auth/sign-in", nil); w.Code != http.StatusFound || !strings.HasPrefix(w.Header().Get("Location"), "/auth/login") {
		t.Fatalf("oidc mode: %d %q", w.Code, w.Header().Get("Location"))
	}
	w := do(h, "GET", "/auth/sign-in?local=1", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `name="username"`) || !strings.Contains(w.Body.String(), "Sign in with Example SSO") {
		t.Fatalf("local=1: %d", w.Code)
	}
}

// Setup

func logApp(t *testing.T, mut func(*config.Auth)) (*Authenticator, *store.Store, http.Handler, *bytes.Buffer) {
	t.Helper()
	st := testStore(t)
	var buf bytes.Buffer
	var mu sync.Mutex
	log := slog.New(slog.NewTextHandler(lockedWriter{&mu, &buf}, nil))
	cfg := config.Auth{SessionTTL: config.Duration{Duration: time.Hour}}
	if mut != nil {
		mut(&cfg)
	}
	a, err := New(t.Context(), cfg, st, log)
	if err != nil {
		t.Fatal(err)
	}
	return a, st, serve(a), &buf
}

type lockedWriter struct {
	mu *sync.Mutex
	b  *bytes.Buffer
}

func (w lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

var tokenLine = regexp.MustCompile(`no administrator: open /auth/setup and enter setup token (\S+)`)

func logToken(t *testing.T, buf *bytes.Buffer) string {
	t.Helper()
	m := tokenLine.FindStringSubmatch(buf.String())
	if m == nil {
		t.Fatalf("no setup token line in log: %q", buf.String())
	}
	return strings.Trim(m[1], `"`)
}

func setupPost(h http.Handler, token, user, pw string) *httptest.ResponseRecorder {
	return postForm(h, "/auth/setup", "", url.Values{"token": {token}, "username": {user}, "password": {pw}, "password2": {pw}})
}

func TestSetupTokenSingleUse(t *testing.T) {
	a, st, h, buf := logApp(t, nil)
	tok := logToken(t, buf)
	if n := strings.Count(buf.String(), "setup token"); n != 1 {
		t.Fatalf("%d token lines", n)
	}
	if len(tok) < 43 {
		t.Fatalf("token %q is not 32 bytes", tok)
	}
	if w := do(h, "GET", "/auth/sign-in", nil); w.Code != http.StatusFound || w.Header().Get("Location") != "/auth/setup" {
		t.Fatalf("sign-in with no admin: %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := do(h, "GET", "/auth/setup", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "Setup token") {
		t.Fatalf("setup page: %d", w.Code)
	}
	if w := setupPost(h, "not-the-token", "admin1", goodPW); w.Code != http.StatusForbidden {
		t.Fatalf("wrong token: %d", w.Code)
	}
	if w := setupPost(h, tok, "bad name!", goodPW); w.Code != http.StatusBadRequest {
		t.Fatalf("bad username: %d", w.Code)
	}
	if w := setupPost(h, tok, "admin1", "short"); w.Code != http.StatusBadRequest {
		t.Fatalf("weak password: %d", w.Code)
	}
	w := setupPost(h, tok, "admin1", goodPW)
	if w.Code != http.StatusSeeOther || cookieNamed(w, sessionCookie) == nil {
		t.Fatalf("setup: %d %s", w.Code, w.Body.String())
	}
	u, found, _ := st.UserByName("admin1")
	if !found || u.Role != "admin" || u.Source != "local" || u.MustChangePassword {
		t.Fatalf("user %+v", u)
	}
	// Used once: with the admin gone, setup is open again but the old token is dead.
	if err := st.DeleteUser(u.ID); err != nil {
		t.Fatal(err)
	}
	if w := setupPost(h, tok, "admin2", goodPW); w.Code != http.StatusForbidden {
		t.Fatalf("reused token: %d", w.Code)
	}
	_ = a
	evs, _ := st.AuthEvents(store.AuthEventFilter{Event: EventSetupTokenUsed})
	ok := 0
	for _, e := range evs {
		if e.Outcome == "ok" {
			ok++
		}
		if strings.Contains(e.Detail+e.Subject, tok) {
			t.Fatal("token in audit log")
		}
	}
	if ok != 1 {
		t.Fatalf("%d ok setup events", ok)
	}
}

func TestSetupTokenExpires(t *testing.T) {
	a, _, h, buf := logApp(t, nil)
	tok := logToken(t, buf)
	now := time.Now()
	a.Now = func() time.Time { return now.Add(61 * time.Minute) }
	w := setupPost(h, tok, "admin1", goodPW)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "expired") {
		t.Fatalf("%d", w.Code)
	}
}

func TestSetupClosedWhenAdminExists(t *testing.T) {
	cases := map[string]func(*testing.T, *store.Store, *config.Auth){
		"local admin": func(t *testing.T, st *store.Store, _ *config.Auth) { addUser(t, st, "admin1", nil) },
		"env user": func(t *testing.T, _ *store.Store, c *config.Auth) {
			c.Basic.Users = []config.BasicUser{{Name: "admin1", PasswordHash: "x"}}
		},
		"oidc": func(t *testing.T, _ *store.Store, c *config.Auth) {
			c.OIDC = &config.OIDC{Issuer: "https://idp.example.net", ClientID: "x"}
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			st := testStore(t)
			cfg := config.Auth{}
			setup(t, st, &cfg)
			var buf bytes.Buffer
			a, err := New(t.Context(), cfg, st, slog.New(slog.NewTextHandler(&buf, nil)))
			if err != nil {
				t.Fatal(err)
			}
			h := serve(a)
			if strings.Contains(buf.String(), "setup token") {
				t.Fatal("token logged although someone can sign in")
			}
			if w := do(h, "GET", "/auth/setup", nil); w.Code != http.StatusNotFound {
				t.Fatalf("GET: %d", w.Code)
			}
			if w := setupPost(h, "anything", "admin2", goodPW); w.Code != http.StatusNotFound {
				t.Fatalf("POST: %d", w.Code)
			}
		})
	}
}

func TestSetupIgnoresDisabledAdmin(t *testing.T) {
	st := testStore(t)
	addUser(t, st, "admin1", func(u *store.User) { u.Disabled = true })
	var buf bytes.Buffer
	if _, err := New(t.Context(), config.Auth{}, st, slog.New(slog.NewTextHandler(&buf, nil))); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "setup token") {
		t.Fatal("a disabled admin must not close setup")
	}
}

func TestSafeNextTable(t *testing.T) {
	for in, want := range map[string]string{
		"/\t/evil.example.net":     "/",
		"/%09/evil.example.net":    "/",
		"/\n/evil.example.net":     "/",
		"//evil":                   "/",
		"/\\evil":                  "/",
		"/%5Cevil":                 "/",
		"/%2F/evil":                "/",
		"https://evil.example.net": "/",
		"javascript:alert(1)":      "/",
		"/auth/setup":              "/",
		"/issues?x=1":              "/issues?x=1",
		"/hosts/host1":             "/hosts/host1",
		"":                         "/",
	} {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestConcurrentGuessesAtOneAccount(t *testing.T) {
	_, st, h := formApp(t, nil)
	addUser(t, st, "alex", func(u *store.User) { u.FailedCount = 4 }) // the next attempt is the fifth
	signInForm(h, "192.0.2.200", "nobody", "warm up")
	var verifies, argons atomic.Int32
	realVerifyHook = func() { verifies.Add(1) }
	argonHook = func() { argons.Add(1) }
	t.Cleanup(func() { realVerifyHook, argonHook = nil, nil })
	const n = 12
	var wg sync.WaitGroup
	var ok atomic.Int32
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			pw := "wrong password here"
			if i == n-1 {
				pw = goodPW
			}
			// Distinct addresses: only the account limit is under test.
			if signInForm(h, "192.0.2."+string(rune('1'+i)), "alex", pw).Code == http.StatusSeeOther {
				ok.Add(1)
			}
		}(i)
	}
	close(start)
	wg.Wait()
	if v := verifies.Load(); v != 1 {
		t.Fatalf("%d guesses reached a real check, want 1 (the fifth)", v)
	}
	if ok.Load() > 1 {
		t.Fatalf("%d sign-ins", ok.Load())
	}
	if ok.Load() == 0 {
		u, _, _ := st.UserByName("alex")
		if !u.LockedUntil.After(time.Now()) || u.FailedCount < 5 {
			t.Fatalf("account not locked after the burst: %+v", u)
		}
	}
}

func TestConcurrentGuessesFromOneAddress(t *testing.T) {
	_, st, h := formApp(t, nil)
	addUser(t, st, "alex", nil)
	signInForm(h, "192.0.2.200", "nobody", "warm up")
	var argons atomic.Int32
	argonHook = func() { argons.Add(1) }
	t.Cleanup(func() { argonHook = nil })
	const n = 40
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			user, pw := "user"+string(rune('a'+i%26))+string(rune('a'+i/26)), "wrong password here"
			if i == n-1 {
				user, pw = "alex", goodPW
			}
			signInForm(h, "192.0.2.7", user, pw)
		}(i)
	}
	close(start)
	wg.Wait()
	if got := argons.Load(); got > addrMaxFails {
		t.Fatalf("%d hash runs from one address in one burst, limit %d", got, addrMaxFails)
	}
	// Whatever the order, the address is blocked now, the right password included.
	if w := signInForm(h, "192.0.2.7", "alex", goodPW); w.Code != http.StatusTooManyRequests {
		t.Fatalf("after the burst: %d", w.Code)
	}
}

func TestBlockedAddressRunsNoHash(t *testing.T) {
	_, st, h := formApp(t, nil)
	addUser(t, st, "alex", nil)
	for i := 0; i < addrMaxFails; i++ {
		signInForm(h, "192.0.2.7", "user"+string(rune('a'+i)), "wrong password here")
	}
	var argons atomic.Int32
	argonHook = func() { argons.Add(1) }
	t.Cleanup(func() { argonHook = nil })
	for i := 0; i < 5; i++ {
		w := signInForm(h, "192.0.2.7", "alex", goodPW)
		if w.Code != http.StatusTooManyRequests || !strings.Contains(w.Body.String(), "Wrong username or password") {
			t.Fatalf("blocked: %d", w.Code)
		}
	}
	if argons.Load() != 0 {
		t.Fatalf("%d hash runs for a blocked address", argons.Load())
	}
}

func TestCrossSiteSetupAndChangeRefused(t *testing.T) {
	_, st, h, buf := logApp(t, nil)
	tok := logToken(t, buf)
	cross := func(path string, v url.Values, c *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", path, strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "https://evil.example.net")
		if c != nil {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	w := cross("/auth/setup", url.Values{"token": {tok}, "username": {"admin1"}, "password": {goodPW}, "password2": {goodPW}}, nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("setup: %d", w.Code)
	}
	if _, found, _ := st.UserByName("admin1"); found {
		t.Fatal("cross-site setup created the admin")
	}
	// The token is still good for a same-site post.
	if w := setupPost(h, tok, "admin1", goodPW); w.Code != http.StatusSeeOther {
		t.Fatalf("same-site setup: %d", w.Code)
	}
	login := signInForm(h, "", "admin1", goodPW)
	sc := cookieNamed(login, sessionCookie)
	w = cross("/auth/change-password", url.Values{"current": {goodPW}, "password": {"a brand new long one"}, "password2": {"a brand new long one"}}, sc)
	if w.Code != http.StatusForbidden {
		t.Fatalf("change: %d", w.Code)
	}
	if w := signInForm(h, "", "admin1", goodPW); w.Code != http.StatusSeeOther {
		t.Fatalf("old password no longer works: %d", w.Code)
	}
}
