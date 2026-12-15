package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"golang.org/x/crypto/bcrypt"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/store"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func protected() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := UserFrom(r.Context())
		if u == nil {
			io.WriteString(w, "public")
			return
		}
		io.WriteString(w, u.Method+":"+u.Name)
	})
}

func serve(a *Authenticator) http.Handler {
	mux := http.NewServeMux()
	a.Routes(mux)
	mux.Handle("/", protected())
	return a.Middleware(mux)
}

func do(h http.Handler, method, path string, set func(*http.Request)) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, nil)
	if set != nil {
		set(r)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestNoneLetsEverythingThrough(t *testing.T) {
	a, _ := New(context.Background(), config.Auth{Mode: "none"}, nil, quiet)
	if w := do(serve(a), "GET", "/api/hosts", nil); w.Body.String() != "none:local" {
		t.Fatal(w.Body.String())
	}
}

func TestBasic(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct horse battery"), bcrypt.MinCost)
	a, err := New(context.Background(), config.Auth{Basic: config.Basic{Users: []config.BasicUser{{Name: "alex", PasswordHash: string(hash)}}}}, nil, quiet)
	if err != nil {
		t.Fatal(err)
	}
	h := serve(a)
	cases := []struct {
		name, path string
		set        func(*http.Request)
		code       int
		body       string
	}{
		{"health is open", "/api/health", nil, 200, "public"},
		{"ingest is open to its own tokens", "/api/ingest", nil, 200, "public"},
		{"no credentials", "/api/hosts", nil, 401, "sign in"},
		{"right password", "/api/hosts", func(r *http.Request) { r.SetBasicAuth("alex", "correct horse battery") }, 200, "basic:alex"},
		{"cached second check", "/", func(r *http.Request) { r.SetBasicAuth("alex", "correct horse battery") }, 200, "basic:alex"},
		{"wrong password", "/api/hosts", func(r *http.Request) { r.SetBasicAuth("alex", "wrong") }, 401, "sign in"},
		{"unknown user", "/api/hosts", func(r *http.Request) { r.SetBasicAuth("eve", "correct horse battery") }, 401, "sign in"},
		{"browser without oidc gets the basic prompt", "/", func(r *http.Request) { r.Header.Set("Accept", "text/html") }, 401, "sign in"},
	}
	for _, c := range cases {
		w := do(h, "GET", c.path, c.set)
		if w.Code != c.code || !strings.Contains(w.Body.String(), c.body) {
			t.Errorf("%s: %d %q", c.name, w.Code, w.Body)
		}
		if c.code == 401 && w.Header().Get("WWW-Authenticate") == "" {
			t.Errorf("%s: no WWW-Authenticate", c.name)
		}
	}
}

// fakeIdP is a minimal OpenID provider: discovery, keys, authorize, token.
type fakeIdP struct {
	srv    *httptest.Server
	key    *rsa.PrivateKey
	groups []string
	codes  map[string]string // code -> nonce
}

func newIdP(t *testing.T, groups []string) *fakeIdP {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &fakeIdP{key: k, groups: groups, codes: map[string]string{}}
	mux := http.NewServeMux()
	p.srv = httptest.NewServer(mux)
	iss := p.srv.URL
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"issuer": iss, "authorization_endpoint": iss + "/authorize", "token_endpoint": iss + "/token",
			"jwks_uri": iss + "/keys", "end_session_endpoint": iss + "/end", "id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &k.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" {
			http.Error(w, "PKCE required", 400)
			return
		}
		code := "code-" + q.Get("state")[:8]
		p.codes[code] = q.Get("nonce")
		http.Redirect(w, r, q.Get("redirect_uri")+"?code="+code+"&state="+url.QueryEscape(q.Get("state")), http.StatusFound)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		nonce, ok := p.codes[r.PostForm.Get("code")]
		if !ok || r.PostForm.Get("code_verifier") == "" {
			http.Error(w, `{"error":"invalid_grant"}`, 400)
			return
		}
		sig, _ := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: k}, (&jose.SignerOptions{}).WithHeader("kid", "k1"))
		raw, _ := jwt.Signed(sig).Claims(map[string]any{
			"iss": iss, "aud": "panopticon", "sub": "u1", "nonce": nonce,
			"exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(),
			"preferred_username": "alex", "groups": p.groups,
		}).Serialize()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "token_type": "Bearer", "id_token": raw, "expires_in": 3600})
	})
	t.Cleanup(p.srv.Close)
	return p
}

func testStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func oidcApp(t *testing.T, idp *fakeIdP) (*httptest.Server, *Authenticator) {
	return oidcAppWith(t, idp, nil)
}

func oidcAppWith(t *testing.T, idp *fakeIdP, mut func(*config.Auth)) (*httptest.Server, *Authenticator) {
	var app *httptest.Server
	cfg := config.Auth{
		SessionTTL: config.Duration{Duration: time.Hour},
		OIDC:       &config.OIDC{Issuer: idp.srv.URL, ClientID: "panopticon", ClientSecret: "s", AllowedGroups: []string{"monitoring-users"}},
	}
	if mut != nil {
		mut(&cfg)
	}
	a, err := New(context.Background(), cfg, testStore(t), quiet)
	if err != nil {
		t.Fatal(err)
	}
	app = httptest.NewServer(serve(a))
	a.oidcCfg().RedirectURL = app.URL + "/auth/callback"
	t.Cleanup(app.Close)
	return app, a
}

func browser() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar}
}

func get(t *testing.T, c *http.Client, u string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", u, nil)
	req.Header.Set("Accept", "text/html")
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestOIDCSignIn(t *testing.T) {
	idp := newIdP(t, []string{"monitoring-users"})
	app, _ := oidcApp(t, idp)
	c := browser()

	// The API answers 401 rather than redirecting.
	resp, err := c.Get(app.URL + "/api/hosts")
	if err != nil || resp.StatusCode != 401 || resp.Header.Get("WWW-Authenticate") != "" {
		t.Fatalf("api before sign-in: %v %v", resp.StatusCode, err)
	}
	// A page follows login, provider, callback and lands where it started.
	code, body := get(t, c, app.URL+"/issues?x=1")
	if code != 200 || body != "oidc:alex" {
		t.Fatalf("after sign-in: %d %q", code, body)
	}
	if code, body = get(t, c, app.URL+"/api/hosts"); body != "oidc:alex" {
		t.Fatalf("session not kept: %d %q", code, body)
	}
	// Sign-out is a POST; it ends the session and hands over to the provider's end-session.
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, _ = c.Post(app.URL+"/auth/logout", "application/x-www-form-urlencoded", nil)
	if loc := resp.Header.Get("Location"); loc != idp.srv.URL+"/end" {
		t.Fatalf("logout went to %q", loc)
	}
	c.CheckRedirect = nil
	if resp, _ = c.Get(app.URL + "/api/hosts"); resp.StatusCode != 401 {
		t.Fatalf("still signed in after logout")
	}
}

func TestOIDCGroupRequired(t *testing.T) {
	idp := newIdP(t, []string{"family"})
	app, _ := oidcApp(t, idp)
	code, body := get(t, browser(), app.URL+"/")
	if code != 403 || !strings.Contains(body, "not in an allowed group") {
		t.Fatalf("%d %q", code, body)
	}
}

func TestOIDCForgedOrReplayedState(t *testing.T) {
	idp := newIdP(t, []string{"monitoring-users"})
	app, a := oidcApp(t, idp)
	// Callback with no flow cookie.
	if code, _ := callbackStatus(t, app, "/auth/callback?code=x&state=y", nil); code != 302 {
		t.Fatalf("callback without state cookie: %d", code)
	}
	// A cookie value the server never stored is refused.
	r := httptest.NewRequest("GET", "/api/hosts", nil)
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "forged"})
	if _, ok := a.Principal(r); ok {
		t.Fatal("forged session accepted")
	}
}

func TestSafeNext(t *testing.T) {
	for in, want := range map[string]string{"/issues?x=1": "/issues?x=1", "//evil.example": "/", "https://evil.example": "/", "/\\evil": "/", "/auth/login": "/", "": "/"} {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNoneReportsAnonymousName(t *testing.T) {
	a, _ := New(context.Background(), config.Auth{Mode: "none"}, nil, quiet)
	a.AnonymousName = "alex"
	if w := do(serve(a), "GET", "/api/hosts", nil); w.Body.String() != "none:alex" {
		t.Fatal(w.Body.String())
	}
}
