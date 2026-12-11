// Package auth signs people in. Two methods, either or both:
//
//   - Basic: users with bcrypt hashes, checked on every request. For scripts
//     and as a way in when the identity provider is down
//   - OIDC: authorization code flow with PKCE against an identity provider
//     such as authentik, then a signed session cookie
//
// /api/health and /api/ingest stay outside: the watchdog reads the first,
// and ingest checks its own per-sender bearer tokens.
package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/oauth2"

	"github.com/giovi321/panopticon/internal/config"
)

const (
	sessionCookie = "panopticon_session"
	flowCookie    = "panopticon_oidc"
	flowTTL       = 10 * time.Minute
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
	oidc    *config.OIDC
	key     []byte
	ttl     time.Duration
	log     *slog.Logger
	Now     func() time.Time
	// AnonymousName is the user name reported when auth is off; empty means
	// "local". -demo sets it to a sample name.
	AnonymousName string

	mu       sync.Mutex
	provider *oidc.Provider
	endURL   string
	okCache  map[[32]byte]time.Time // successful basic checks, so bcrypt runs once per 5 min
	dummy    []byte
}

func New(ctx context.Context, c config.Auth, log *slog.Logger) (*Authenticator, error) {
	a := &Authenticator{
		enabled: c.Mode != "none",
		basic:   map[string][]byte{},
		oidc:    c.OIDC,
		key:     []byte(c.SessionKey),
		ttl:     c.SessionTTL.Duration,
		log:     log,
		Now:     time.Now,
		okCache: map[[32]byte]time.Time{},
	}
	for _, u := range c.Basic.Users {
		a.basic[u.Name] = []byte(u.PasswordHash)
	}
	if len(a.basic) > 0 {
		d, err := bcrypt.GenerateFromPassword([]byte(random()[:32]), 12)
		if err != nil {
			return nil, err
		}
		a.dummy = d
	}
	if a.oidc != nil {
		// Reaching the provider at start is only a check: a provider that is
		// down must not stop Panopticon, and the login retries on its own.
		if _, err := a.getProvider(ctx); err != nil {
			log.Warn("oidc provider not reachable yet; sign-in retries on first use", "issuer", a.oidc.Issuer, "err", err)
		}
	}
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
	if a.oidc != nil {
		m = append(m, "oidc")
	}
	return strings.Join(m, "+")
}

func (a *Authenticator) getProvider(ctx context.Context) (*oidc.Provider, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.provider != nil {
		return a.provider, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	p, err := oidc.NewProvider(ctx, a.oidc.Issuer)
	if err != nil {
		return nil, err
	}
	var extra struct {
		EndSession string `json:"end_session_endpoint"`
	}
	_ = p.Claims(&extra)
	a.provider, a.endURL = p, extra.EndSession
	return p, nil
}

func (a *Authenticator) oauthConfig(p *oidc.Provider) *oauth2.Config {
	scopes := a.oidc.Scopes
	if len(scopes) == 0 {
		scopes = []string{oidc.ScopeOpenID, "profile", "email"}
	}
	return &oauth2.Config{
		ClientID:     a.oidc.ClientID,
		ClientSecret: a.oidc.ClientSecret,
		RedirectURL:  a.oidc.RedirectURL,
		Endpoint:     p.Endpoint(),
		Scopes:       scopes,
	}
}

// Routes adds /auth/login, /auth/callback and /auth/logout.
func (a *Authenticator) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /auth/login", a.login)
	mux.HandleFunc("GET /auth/callback", a.callback)
	mux.HandleFunc("GET /auth/logout", a.logout)
}

func public(path string) bool {
	return path == "/api/health" || path == "/api/ingest" || strings.HasPrefix(path, "/auth/")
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
		if public(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		if name, pw, ok := r.BasicAuth(); ok && len(a.basic) > 0 {
			if a.checkBasic(name, pw) {
				next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, &User{Name: name, Method: "basic"})))
				return
			}
			a.log.Warn("basic auth failed", "user", name, "remote", r.RemoteAddr)
			a.deny(w, r)
			return
		}
		if u := a.session(r); u != nil {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, u)))
			return
		}
		a.deny(w, r)
	})
}

func (a *Authenticator) deny(w http.ResponseWriter, r *http.Request) {
	browser := r.Method == http.MethodGet && !strings.HasPrefix(r.URL.Path, "/api/") &&
		strings.Contains(r.Header.Get("Accept"), "text/html")
	if a.oidc != nil && browser {
		http.Redirect(w, r, "/auth/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusFound)
		return
	}
	if a.oidc == nil {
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
		bcrypt.CompareHashAndPassword(a.dummy, []byte(pw))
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
	if bcrypt.CompareHashAndPassword(hash, []byte(pw)) != nil {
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

// Signed values: base64url(json) "." base64url(hmac-sha256).

func (a *Authenticator) sign(v any) (string, error) {
	body, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	m := hmac.New(sha256.New, a.key)
	m.Write(body)
	enc := base64.RawURLEncoding
	return enc.EncodeToString(body) + "." + enc.EncodeToString(m.Sum(nil)), nil
}

func (a *Authenticator) verify(s string, v any) error {
	b64, sig, ok := strings.Cut(s, ".")
	if !ok {
		return errors.New("malformed")
	}
	enc := base64.RawURLEncoding
	body, err := enc.DecodeString(b64)
	if err != nil {
		return err
	}
	got, err := enc.DecodeString(sig)
	if err != nil {
		return err
	}
	m := hmac.New(sha256.New, a.key)
	m.Write(body)
	if !hmac.Equal(got, m.Sum(nil)) {
		return errors.New("bad signature")
	}
	return json.Unmarshal(body, v)
}

type sessionData struct {
	User   string   `json:"u"`
	Groups []string `json:"g,omitempty"`
	Exp    int64    `json:"e"`
}

type flowData struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	Next     string `json:"x"`
	Exp      int64  `json:"e"`
}

func (a *Authenticator) session(r *http.Request) *User {
	if a.oidc == nil {
		return nil
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil
	}
	var s sessionData
	if a.verify(c.Value, &s) != nil || a.Now().Unix() > s.Exp {
		return nil
	}
	return &User{Name: s.User, Method: "oidc", Groups: s.Groups}
}

func (a *Authenticator) setCookie(w http.ResponseWriter, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: strings.HasPrefix(a.oidc.RedirectURL, "https://"), SameSite: http.SameSiteLaxMode,
	})
}

func random() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// safeNext keeps redirects on this site.
func safeNext(n string) string {
	if !strings.HasPrefix(n, "/") || strings.HasPrefix(n, "//") || strings.HasPrefix(n, "/\\") || strings.HasPrefix(n, "/auth/") {
		return "/"
	}
	return n
}

func (a *Authenticator) login(w http.ResponseWriter, r *http.Request) {
	if a.oidc == nil {
		http.NotFound(w, r)
		return
	}
	p, err := a.getProvider(r.Context())
	if err != nil {
		a.log.Error("oidc provider", "err", err)
		http.Error(w, "The identity provider at "+a.oidc.Issuer+" cannot be reached. Basic auth still works for the API.", http.StatusBadGateway)
		return
	}
	f := flowData{State: random(), Nonce: random(), Verifier: oauth2.GenerateVerifier(),
		Next: safeNext(r.URL.Query().Get("next")), Exp: a.Now().Add(flowTTL).Unix()}
	v, err := a.sign(f)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	a.setCookie(w, flowCookie, v, int(flowTTL.Seconds()))
	http.Redirect(w, r, a.oauthConfig(p).AuthCodeURL(f.State, oidc.Nonce(f.Nonce), oauth2.S256ChallengeOption(f.Verifier)), http.StatusFound)
}

func (a *Authenticator) callback(w http.ResponseWriter, r *http.Request) {
	if a.oidc == nil {
		http.NotFound(w, r)
		return
	}
	fail := func(code int, msg string, err error) {
		a.log.Warn("oidc callback", "reason", msg, "err", err)
		http.Error(w, msg+". Start again at /auth/login", code)
	}
	c, err := r.Cookie(flowCookie)
	if err != nil {
		fail(http.StatusBadRequest, "sign-in state missing or expired", err)
		return
	}
	a.setCookie(w, flowCookie, "", -1)
	var f flowData
	if err := a.verify(c.Value, &f); err != nil || a.Now().Unix() > f.Exp {
		fail(http.StatusBadRequest, "sign-in state invalid or expired", err)
		return
	}
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		fail(http.StatusForbidden, "the identity provider refused: "+e, nil)
		return
	}
	if subtleNe(q.Get("state"), f.State) {
		fail(http.StatusBadRequest, "state mismatch", nil)
		return
	}
	p, err := a.getProvider(r.Context())
	if err != nil {
		fail(http.StatusBadGateway, "identity provider unreachable", err)
		return
	}
	tok, err := a.oauthConfig(p).Exchange(r.Context(), q.Get("code"), oauth2.VerifierOption(f.Verifier))
	if err != nil {
		fail(http.StatusBadGateway, "code exchange failed", err)
		return
	}
	raw, _ := tok.Extra("id_token").(string)
	idt, err := p.Verifier(&oidc.Config{ClientID: a.oidc.ClientID}).Verify(r.Context(), raw)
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
	if len(a.oidc.AllowedGroups) > 0 && !slices.ContainsFunc(cl.Groups, func(g string) bool { return slices.Contains(a.oidc.AllowedGroups, g) }) {
		fail(http.StatusForbidden, "user "+name+" is not in an allowed group", nil)
		return
	}
	v, err := a.sign(sessionData{User: name, Groups: cl.Groups, Exp: a.Now().Add(a.ttl).Unix()})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	a.setCookie(w, sessionCookie, v, int(a.ttl.Seconds()))
	a.log.Info("signed in", "user", name, "method", "oidc")
	http.Redirect(w, r, f.Next, http.StatusFound)
}

func (a *Authenticator) logout(w http.ResponseWriter, r *http.Request) {
	if a.oidc == nil {
		http.NotFound(w, r)
		return
	}
	a.setCookie(w, sessionCookie, "", -1)
	a.mu.Lock()
	end := a.endURL
	a.mu.Unlock()
	if end == "" {
		end = "/"
	}
	http.Redirect(w, r, end, http.StatusFound)
}

func subtleNe(a, b string) bool { return a == "" || !hmac.Equal([]byte(a), []byte(b)) }
