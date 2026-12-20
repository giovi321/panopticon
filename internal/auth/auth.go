// Package auth signs people in. Two methods, either or both:
//
//   - Basic: users with bcrypt hashes, checked on every request. For scripts
//     and as a way in when the identity provider is down
//   - OIDC: authorization code flow with PKCE against an identity provider
//     such as authentik, then a server-side session (see session.go)
//
// /api/health and /api/ingest stay outside: the watchdog reads the first,
// and ingest checks its own per-sender bearer tokens.
package auth

import (
	"context"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/store"
)

const (
	sessionCookie = "panopticon_session"
	flowCookie    = "panopticon_oidc"
	flowTTL       = 10 * time.Minute // provider tests only; a sign-in has no limit of its own
	maxFlows      = 5000             // provider tests only
	basicCacheTTL = 5 * time.Minute
)

type User struct {
	Name   string   `json:"name"`
	Method string   `json:"method"` // basic, oidc, none, token
	Groups []string `json:"groups,omitempty"`
}

type ctxKey struct{}

// UserFrom returns the signed-in user, or nil.
func UserFrom(ctx context.Context) *User {
	u, _ := ctx.Value(ctxKey{}).(*User)
	return u
}

// WithUser returns ctx carrying u, for handlers that authenticate a request
// themselves (the maintenance switch with an ingest token).
func WithUser(ctx context.Context, u *User) context.Context {
	return context.WithValue(ctx, ctxKey{}, u)
}

type Authenticator struct {
	enabled bool
	basic   map[string][]byte
	cur     atomic.Pointer[signIn] // the sign-in settings; Reload replaces them
	store   *store.Store
	log     *slog.Logger
	Now     func() time.Time
	// AnonymousName is the user name reported when auth is off; empty means
	// "local". -demo sets it to a sample name.
	AnonymousName string

	keyMu   sync.Mutex
	flowKey cipher.AEAD // seals the flow cookie; see flowAEAD

	mu       sync.Mutex
	provider *oidc.Provider
	provFor  string // the issuer provider was discovered for
	endURL   string
	okCache  map[[32]byte]time.Time // successful basic checks, so the hash runs once per 5 min
	dummy    []byte
	flows    map[string]flowData  // provider tests in progress, by state; lost on restart. Sign-ins live in the flow cookie
	tests    map[string]*oidcTest // provider tests, by id (see oidctest.go); lost on restart

	addrs  addrLimiter
	fails  failWindow
	acctMu sync.Mutex // serialises account count updates
	setup  setupState
	fwd    forwardedSeen // peers that sent forwarded headers with no trusted proxy
}

// New builds the authenticator. st holds the sessions and users; it may be
// nil only when auth is off or for basic-only use without sessions.
func New(ctx context.Context, c config.Auth, st *store.Store, log *slog.Logger) (*Authenticator, error) {
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	snap, err := newSignIn(c)
	if err != nil {
		return nil, err
	}
	a := &Authenticator{
		enabled: c.Mode != "none",
		basic:   map[string][]byte{},
		store:   st,
		log:     log,
		Now:     time.Now,
		okCache: map[[32]byte]time.Time{},
		flows:   map[string]flowData{},
		tests:   map[string]*oidcTest{},
	}
	a.cur.Store(snap)
	a.addrs.init()
	a.fails.init()
	if c.SessionKeyEnv != "" || os.Getenv("PANOPTICON_SESSION_KEY") != "" {
		log.Info("session key ignored: sessions are kept in the database; people sign in once more after the upgrade")
	}
	for _, u := range c.Basic.Users {
		a.basic[u.Name] = []byte(u.PasswordHash)
	}
	if len(a.basic) > 0 {
		// The dummy costs what the most expensive configured hash costs, so a
		// failure for any other name takes at least as long as a real check.
		d, err := newDummy(c.Basic.Users)
		if err != nil {
			return nil, err
		}
		a.dummy = d
	}
	if o := a.oidcCfg(); o != nil {
		// Reaching the provider at start is only a check: a provider that is
		// down must not stop Panopticon, and the login retries on its own.
		if _, err := a.getProvider(ctx); err != nil {
			log.Warn("oidc provider not reachable yet; sign-in retries on first use", "issuer", o.Issuer, "err", err)
		}
	}
	a.endStaleOIDCSessions()
	a.endStaleEnvSessions()
	a.IssueSetupToken()
	return a, nil
}

func (a *Authenticator) Enabled() bool { return a.enabled }

func (a *Authenticator) Describe() string {
	if !a.enabled {
		return "none"
	}
	var m []string
	if len(a.basic) > 0 {
		m = append(m, "basic")
	}
	if a.oidcCfg() != nil {
		m = append(m, "oidc")
	}
	return strings.Join(m, "+")
}

func (a *Authenticator) getProvider(ctx context.Context) (*oidc.Provider, error) {
	o := a.oidcCfg()
	if o == nil {
		return nil, errors.New("oidc is not configured")
	}
	a.mu.Lock()
	if a.provider != nil && a.provFor == o.Issuer {
		p := a.provider
		a.mu.Unlock()
		return p, nil
	}
	a.mu.Unlock()
	// Discovery can take its whole timeout: it runs outside the lock, so
	// sign-in, logout and a reload are not held up by a provider that is down.
	dctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	p, err := oidc.NewProvider(dctx, o.Issuer)
	if err != nil {
		return nil, err
	}
	var extra struct {
		EndSession string `json:"end_session_endpoint"`
	}
	_ = p.Claims(&extra)
	a.mu.Lock()
	if cur := a.oidcCfg(); cur != nil && cur.Issuer == o.Issuer {
		a.provider, a.provFor, a.endURL = p, o.Issuer, extra.EndSession
	}
	a.mu.Unlock()
	return p, nil
}

func oauthConfig(p *oidc.Provider, o *config.OIDC) *oauth2.Config {
	scopes := o.Scopes
	if len(scopes) == 0 {
		scopes = []string{oidc.ScopeOpenID, "profile", "email"}
	}
	return &oauth2.Config{
		ClientID:     o.ClientID,
		ClientSecret: o.ClientSecret,
		RedirectURL:  o.RedirectURL,
		Endpoint:     p.Endpoint(),
		Scopes:       scopes,
	}
}

// Routes adds /auth/login, /auth/callback and /auth/logout. GET on logout
// only shows a button; the sign-out is the POST.
func (a *Authenticator) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /auth/login", a.login)
	mux.HandleFunc("GET /auth/callback", a.callback)
	mux.HandleFunc("GET /auth/logout", a.logoutPage)
	mux.HandleFunc("POST /auth/logout", a.logout)
	a.formRoutes(mux)
}

func public(method, path string) bool {
	return path == "/api/health" || path == "/api/ingest" || strings.HasPrefix(path, "/auth/") ||
		(method == http.MethodPost && isWebhookPath(path))
}

// isWebhookPath matches /api/integrations/{id}/webhook with exactly one
// non-empty segment for the id. The webhook proves itself with its own
// secret, so it needs no sign-in.
func isWebhookPath(path string) bool {
	rest, ok := strings.CutPrefix(path, "/api/integrations/")
	if !ok {
		return false
	}
	id, ok := strings.CutSuffix(rest, "/webhook")
	return ok && id != "" && !strings.Contains(id, "/")
}

// Middleware lets a request through only with a valid user.
func (a *Authenticator) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.enabled {
			name := a.AnonymousName
			if name == "" {
				name = "local"
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, &User{Name: name, Method: "none"})))
			return
		}
		a.noteForwarded(r)
		if public(r.Method, r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		if name, pw, ok := r.BasicAuth(); ok && len(a.basic) > 0 {
			if a.basicAttempt(r, name, pw) {
				ctx := context.WithValue(r.Context(), ctxKey{}, &User{Name: name, Method: "basic"})
				ctx = context.WithValue(ctx, principalKey{}, Principal{Name: name, Role: "admin", Method: "env"})
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}
			a.deny(w, r)
			return
		}
		if p, ok := a.sessionPrincipal(r); ok {
			if p.MustChangePassword {
				// Only sign-out and the change form (both under /auth/) work until the password is changed.
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprintln(w, `{"error":"password change required"}`)
				return
			}
			ctx := context.WithValue(r.Context(), ctxKey{}, &User{Name: p.Name, Method: p.Method})
			ctx = context.WithValue(ctx, principalKey{}, p)
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		}
		a.deny(w, r)
	})
}

// basicAttempt checks HTTP basic credentials. Like the sign-in form, an
// attempt is counted against the client address before it is checked and given
// back when it succeeds; a blocked address is refused without a hash check.
// Only environment users sign in this way and they are never locked, so the
// address is the only thing a run of failures can block. A failure writes an
// audit row.
func (a *Authenticator) basicAttempt(r *http.Request, name, pw string) bool {
	addr := ClientAddr(r, a.trustedNets())
	ok, started := a.addrs.reserve(addr, a.Now())
	if started {
		a.audit(store.AuthEvent{Event: EventAddressBlocked, Subject: addr.String(), Method: "env", Remote: addr.String(), Outcome: "ok", Detail: "20 failures in 15 minutes"})
	}
	if !ok {
		a.audit(store.AuthEvent{Event: EventSignIn, Actor: auditName(name), Subject: auditName(name), Method: "env", Remote: addr.String(), Outcome: "failed", Detail: "http basic: address_blocked"})
		return false
	}
	if a.checkBasic(name, pw) {
		a.addrs.refund(addr)
		return true
	}
	a.log.Warn("basic auth failed", "user", auditName(name), "remote", addr.String())
	a.audit(store.AuthEvent{Event: EventSignIn, Actor: auditName(name), Subject: auditName(name), Method: "env", Remote: addr.String(), Outcome: "failed", Detail: "http basic: wrong_password"})
	return false
}

// fromBrowser reports whether the request carries the headers a browser adds
// to its own fetches and navigations. Scripts do not send them.
func fromBrowser(r *http.Request) bool {
	return r.Header.Get("Sec-Fetch-Site") != "" || r.Header.Get("Sec-Fetch-Mode") != ""
}

func (a *Authenticator) deny(w http.ResponseWriter, r *http.Request) {
	browser := r.Method == http.MethodGet && !strings.HasPrefix(r.URL.Path, "/api/") &&
		strings.Contains(r.Header.Get("Accept"), "text/html")
	if browser {
		switch a.effMode() {
		case "oidc":
			if a.oidcCfg() != nil {
				http.Redirect(w, r, "/auth/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusFound)
				return
			}
		case "local", "both":
			if a.store != nil {
				http.Redirect(w, r, "/auth/sign-in?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusFound)
				return
			}
		}
	}
	// A browser gets no challenge: its own password prompt would open over the
	// console when a session ends, and database users cannot use it. Scripts
	// send basic credentials up front and keep the challenge.
	if a.oidcCfg() == nil && !fromBrowser(r) {
		w.Header().Set("WWW-Authenticate", `Basic realm="Panopticon", charset="UTF-8"`)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusUnauthorized)
	fmt.Fprintln(w, `{"error":"sign in required"}`)
}

func (a *Authenticator) checkBasic(name, pw string) bool {
	hash, ok := a.basic[name]
	if !ok {
		// Spend the same time as a real check so names cannot be probed.
		a.spendDummy(pw)
		return false
	}
	k := sha256.Sum256(append(append([]byte(name), 0), append([]byte(pw), hash...)...))
	now := a.Now()
	a.mu.Lock()
	exp, hit := a.okCache[k]
	a.mu.Unlock()
	if hit && now.Before(exp) {
		return true
	}
	if good, _, err := Verify(string(hash), pw); err != nil || !good {
		return false
	}
	a.mu.Lock()
	for kk, e := range a.okCache {
		if now.After(e) {
			delete(a.okCache, kk)
		}
	}
	a.okCache[k] = now.Add(basicCacheTTL)
	a.mu.Unlock()
	return true
}

// flowData is a provider test in progress, kept in memory (see oidctest.go).
type flowData struct {
	Nonce    string
	Verifier string
	Next     string
	Exp      time.Time
	// Test is the id of the provider test this flow belongs to.
	Test string
}

func random() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// safeNext keeps redirects on this site: one path starting with a single
// "/", no control characters (browsers drop tabs and newlines inside a
// Location, which turns "/\t/host" into "//host") and no backslash anywhere.
func safeNext(n string) string {
	if !strings.HasPrefix(n, "/") || strings.HasPrefix(n, "//") || strings.HasPrefix(n, "/auth/") || strings.ContainsAny(n, "\\") {
		return "/"
	}
	for _, r := range n {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return "/"
		}
	}
	u, err := url.Parse(n)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || !strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") {
		return "/"
	}
	// A decoded path that starts "//" or "/\" or holds a control character is
	// as risky as the raw one.
	if p := u.Path; strings.HasPrefix(p, "//") || strings.HasPrefix(p, "/\\") || strings.ContainsAny(p, "\\\t\r\n") {
		return "/"
	}
	return n
}

func (a *Authenticator) login(w http.ResponseWriter, r *http.Request) {
	o := a.oidcCfg()
	if o == nil {
		http.NotFound(w, r)
		return
	}
	p, err := a.getProvider(r.Context())
	if err != nil {
		a.log.Error("oidc provider", "err", err)
		http.Error(w, "The identity provider at "+o.Issuer+" cannot be reached. Basic auth still works for the API.", http.StatusBadGateway)
		return
	}
	if r.URL.Query().Get("retry") != "1" {
		if _, err := r.Cookie(retryCookie); err == nil {
			a.clearCookie(w, r, retryCookie)
		}
	}
	state := random()
	f := signInFlow{State: state, Nonce: random(), Verifier: oauth2.GenerateVerifier(), Next: safeNext(r.URL.Query().Get("next"))}
	sealed, err := a.sealFlow(f)
	if err != nil {
		a.log.Error("oidc flow cookie", "err", err)
		http.Error(w, "Sign-in could not be started", http.StatusInternalServerError)
		return
	}
	// The cookie holds the whole flow, sealed, and has no expiry: the identity
	// provider decides how long a sign-in may take.
	a.setFlowCookie(w, r, sealed)
	http.Redirect(w, r, oauthConfig(p, o).AuthCodeURL(state, oidc.Nonce(f.Nonce), oauth2.S256ChallengeOption(f.Verifier)), http.StatusFound)
}

// oidcRole is the role of an OIDC user: an administrator when a group is in
// admin_groups, or when admin_groups is not set; otherwise a viewer.
func oidcRole(o *config.OIDC, groups []string) string {
	if len(o.AdminGroups) == 0 || slices.ContainsFunc(groups, func(g string) bool { return slices.Contains(o.AdminGroups, g) }) {
		return "admin"
	}
	return "viewer"
}

func (a *Authenticator) callback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	state := q.Get("state")
	a.mu.Lock()
	f, known := a.flows[state] // provider tests only; a sign-in is in the flow cookie
	if known {
		delete(a.flows, state) // one use
	}
	a.mu.Unlock()
	// A test flow runs with the draft values it was started with, whatever
	// the mode is; a sign-in runs with the configured provider.
	isTest := known && f.Test != ""
	var te *oidcTest
	o := a.oidcCfg()
	if isTest {
		o = nil
		if te = a.testEntry(f.Test); te != nil {
			o = &te.draft
		}
	}
	if o == nil && !isTest {
		http.NotFound(w, r)
		return
	}
	// A test is marked failed only once the flow cookie proved the browser is
	// the one that started it; anyone else holding the URL changes nothing.
	own := false
	fail := func(code int, msg string, err error) {
		a.log.Warn("oidc callback", "reason", msg, "err", err)
		if isTest {
			if own {
				a.finishTest(f.Test, TestResult{}, msg)
			}
			a.page(w, code, "Test failed", msg, "")
			return
		}
		a.page(w, code, "Sign-in failed", msg, `<p><a href="/auth/login">Start again</a></p>`)
	}
	c, cerr := r.Cookie(flowCookie)
	a.clearCookie(w, r, flowCookie) // one use from the browser's side
	if isTest {
		if cerr != nil || subtleNe(c.Value, state) || a.Now().After(f.Exp) {
			fail(http.StatusBadRequest, "Sign-in expired, start again", nil)
			return
		}
	} else {
		var sf signInFlow
		err := errors.New("no flow cookie")
		if cerr == nil {
			if !strings.HasPrefix(c.Value, flowSealedTag) {
				// Not a sign-in cookie (an unknown test, or junk): no new sign-in.
				fail(http.StatusBadRequest, "Sign-in could not be completed, start again", nil)
				return
			}
			if sf, err = a.openFlow(c.Value); err == nil && (state == "" || subtleNe(state, sf.State)) {
				err = errors.New("state does not match")
			}
		}
		if err != nil {
			a.log.Warn("oidc callback", "reason", "flow cookie refused", "err", err)
			a.restartSignIn(w, r, sf.Next)
			return
		}
		f = flowData{Nonce: sf.Nonce, Verifier: sf.Verifier, Next: sf.Next}
	}
	own = true
	if e := q.Get("error"); e != "" {
		fail(http.StatusForbidden, "the identity provider refused: "+e, nil)
		return
	}
	p := (*oidc.Provider)(nil)
	if te != nil {
		p = te.provider
	} else {
		var err error
		if p, err = a.getProvider(r.Context()); err != nil {
			fail(http.StatusBadGateway, "identity provider unreachable", err)
			return
		}
	}
	tok, err := oauthConfig(p, o).Exchange(r.Context(), q.Get("code"), oauth2.VerifierOption(f.Verifier))
	if err != nil {
		fail(http.StatusBadGateway, "code exchange failed", err)
		return
	}
	raw, _ := tok.Extra("id_token").(string)
	idt, err := p.Verifier(&oidc.Config{ClientID: o.ClientID}).Verify(r.Context(), raw)
	if err != nil {
		fail(http.StatusForbidden, "id token invalid", err)
		return
	}
	if subtleNe(idt.Nonce, f.Nonce) {
		fail(http.StatusForbidden, "nonce mismatch", nil)
		return
	}
	var cl struct {
		Username string   `json:"preferred_username"`
		Email    string   `json:"email"`
		Groups   []string `json:"groups"`
	}
	if err := idt.Claims(&cl); err != nil {
		fail(http.StatusForbidden, "claims unreadable", err)
		return
	}
	name := cl.Username
	if name == "" {
		name = idt.Subject
	}
	allowed := len(o.AllowedGroups) == 0 || slices.ContainsFunc(cl.Groups, func(g string) bool { return slices.Contains(o.AllowedGroups, g) })
	if te != nil {
		// A test records what the provider said and creates nothing: no
		// session, no user row.
		a.finishTest(f.Test, TestResult{Username: name, Groups: cl.Groups, Allowed: allowed, Role: oidcRole(o, cl.Groups)}, "")
		a.page(w, http.StatusOK, "Test finished", "The sign-in test is finished. Close this tab and go back to Panopticon.", "")
		return
	}
	if !allowed {
		fail(http.StatusForbidden, "user "+name+" is not in an allowed group", nil)
		return
	}
	if a.store == nil {
		fail(http.StatusInternalServerError, "sessions are not available", nil)
		return
	}
	role := oidcRole(o, cl.Groups)
	u, found, err := a.store.UserByName(name)
	if err != nil {
		fail(http.StatusInternalServerError, "user lookup failed", err)
		return
	}
	switch {
	case !found:
		id, err := a.store.CreateUser(store.User{Username: name, Source: "oidc", Role: role, CreatedBy: "oidc"})
		if err != nil {
			fail(http.StatusInternalServerError, "user could not be created", err)
			return
		}
		u = store.User{ID: id, Username: name}
	case u.Source != "oidc":
		// A local account is never taken over by a provider user of the same name.
		fail(http.StatusForbidden, "user "+name+" is a local account", nil)
		return
	case u.Disabled:
		fail(http.StatusForbidden, "user "+name+" is disabled", nil)
		return
	case u.Role != role:
		if err := a.store.UpdateUser(u.ID, store.UserPatch{Role: &role}); err != nil {
			fail(http.StatusInternalServerError, "role could not be updated", err)
			return
		}
	}
	now := a.Now()
	method := "oidc"
	_ = a.store.UpdateUser(u.ID, store.UserPatch{LastSignInAt: &now, LastSignInMethod: &method})
	if err := a.StartSession(w, r, u.Username, "oidc"); err != nil {
		fail(http.StatusInternalServerError, "session could not be started", err)
		return
	}
	a.log.Info("signed in", "user", u.Username, "method", "oidc")
	if _, err := r.Cookie(retryCookie); err == nil {
		a.clearCookie(w, r, retryCookie)
	}
	http.Redirect(w, r, f.Next, http.StatusFound)
}

func subtleNe(a, b string) bool { return a == "" || !hmac.Equal([]byte(a), []byte(b)) }
