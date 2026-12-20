package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/store"
)

const (
	hostCookie     = "__Host-" + sessionCookie
	touchEvery     = time.Minute
	maxUserAgent   = 256
	logoutFormHTML = `<form method="post" action="/auth/logout"><button type="submit">Sign out</button></form>`
)

// Principal is who a request acts as. Method is local, env or oidc for a
// session, and env for HTTP basic.
type Principal struct {
	Name               string
	Role               string // admin or viewer
	Method             string
	MustChangePassword bool
	SessionHash        string // empty for HTTP basic
}

type principalKey struct{}

// WithPrincipal returns ctx carrying p, for handlers and tests that stand in
// for the middleware.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// PrincipalFrom returns the principal the middleware stored, if any.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	return p, ok
}

// Principal resolves the request from HTTP basic credentials or the session
// cookie. HTTP basic creates no session.
func (a *Authenticator) Principal(r *http.Request) (Principal, bool) {
	if name, pw, ok := r.BasicAuth(); ok && len(a.basic) > 0 {
		if a.checkBasic(name, pw) {
			return Principal{Name: name, Role: "admin", Method: "env"}, true
		}
		return Principal{}, false
	}
	return a.sessionPrincipal(r)
}

func hashID(id string) string {
	h := sha256.Sum256([]byte(id))
	return hex.EncodeToString(h[:])
}

func sessionID(r *http.Request) string {
	for _, n := range []string{hostCookie, sessionCookie} {
		if c, err := r.Cookie(n); err == nil && c.Value != "" {
			return c.Value
		}
	}
	return ""
}

func (a *Authenticator) sessionPrincipal(r *http.Request) (Principal, bool) {
	if a.store == nil {
		return Principal{}, false
	}
	id := sessionID(r)
	if id == "" {
		return Principal{}, false
	}
	h := hashID(id)
	s, found, err := a.store.SessionByHash(h)
	if err != nil {
		a.log.Error("session lookup", "err", err)
		return Principal{}, false
	}
	now := a.Now()
	if !found || s.Revoked() || !now.Before(s.ExpiresAt) || now.Sub(s.LastSeenAt) > a.sessionTTL() {
		return Principal{}, false
	}
	// A session the current mode refuses is dead at lookup, whatever ended or
	// did not end it when the mode changed.
	if slices.Contains(RefusedMethods(a.effMode()), s.Method) {
		return Principal{}, false
	}
	// A provider session lives at most session_ttl from sign-in, so a role or
	// group removed at the provider is read again at the next sign-in.
	if s.Method == "oidc" && now.Sub(s.CreatedAt) > a.sessionTTL() {
		return Principal{}, false
	}
	p := Principal{Name: s.User, Method: s.Method, SessionHash: h}
	if s.Method == "env" {
		if _, ok := a.basic[s.User]; !ok {
			return Principal{}, false
		}
		p.Role = "admin"
	} else {
		u, ok, err := a.store.UserByName(s.User)
		// The row must be of the same kind as the session: a provider user
		// named like a local one never inherits the other's sessions.
		if err != nil || !ok || u.Disabled || u.Source != s.Method {
			return Principal{}, false
		}
		p.Name, p.Role, p.MustChangePassword = u.Username, u.Role, u.MustChangePassword
	}
	if now.Sub(s.LastSeenAt) >= touchEvery {
		if err := a.store.TouchSession(h, now); err != nil {
			a.log.Warn("session touch", "err", err)
		}
	}
	return p, true
}

// secure reports whether cookies get the Secure attribute: the request shows
// TLS, either here or through an X-Forwarded-Proto of https from any peer. An
// untrusted peer can only add Secure by sending the header, never remove it,
// and a plain http request gets a plain cookie whatever the redirect URL is.
func (a *Authenticator) secure(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]), "https")
}

func (a *Authenticator) setSessionCookie(w http.ResponseWriter, r *http.Request, id string, maxAge int) {
	sec := a.secure(r)
	name := sessionCookie
	if sec {
		name = hostCookie
	}
	http.SetCookie(w, &http.Cookie{Name: name, Value: id, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: sec, SameSite: http.SameSiteLaxMode})
}

func (a *Authenticator) clearSessionCookies(w http.ResponseWriter, r *http.Request) {
	// Both names are cleared; the prefixed one needs Secure to be accepted.
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: a.secure(r), SameSite: http.SameSiteLaxMode})
	http.SetCookie(w, &http.Cookie{Name: hostCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
}

// StartSession stores a new session for user with a fresh random id and sets
// the cookie. Every sign-in gets a new id; an id sent by the client is never
// reused.
func (a *Authenticator) StartSession(w http.ResponseWriter, r *http.Request, user, method string) error {
	_, err := a.startSession(w, r, user, method)
	return err
}

// startSession is StartSession returning the hash of the new session id.
func (a *Authenticator) startSession(w http.ResponseWriter, r *http.Request, user, method string) (string, error) {
	if a.store == nil {
		return "", errors.New("no session store")
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	id := base64.RawURLEncoding.EncodeToString(b)
	now := a.Now()
	life := a.sessionMax()
	if method == "oidc" && a.sessionTTL() < life {
		life = a.sessionTTL() // the provider is asked again after that long
	}
	ua := r.UserAgent()
	if len(ua) > maxUserAgent {
		ua = strings.ToValidUTF8(ua[:maxUserAgent], "")
	}
	hash := hashID(id)
	err := a.store.CreateSession(store.Session{
		IDHash: hash, User: user, Method: method,
		CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(life),
		Remote: ClientAddr(r, a.trustedNets()).String(), UserAgent: ua,
	})
	if err != nil {
		return "", fmt.Errorf("create session: %w", err)
	}
	a.setSessionCookie(w, r, id, int(life.Seconds()))
	return hash, nil
}

// page writes a small server-rendered page with no script and no outside
// origin. body is trusted markup; msg is escaped.
func (a *Authenticator) page(w http.ResponseWriter, code int, title, msg, body string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	fmt.Fprintf(w, "<!doctype html><html lang=\"en\"><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width,initial-scale=1\"><title>%s</title></head><body><main><h1>%s</h1><p>%s</p>%s</main></body></html>\n",
		html.EscapeString(title), html.EscapeString(title), html.EscapeString(msg), body)
}

// logoutPage only shows a button. Signing out on GET would let a link on
// another site end the session.
func (a *Authenticator) logoutPage(w http.ResponseWriter, r *http.Request) {
	a.page(w, http.StatusOK, "Sign out", "Sign out of Panopticon?", logoutFormHTML)
}

// sameSite reports whether a request comes from this site. Sec-Fetch-Site is
// decisive when the browser sends it; otherwise Origin, when present, must
// name this host. A request with neither is not from a browser form.
func (a *Authenticator) sameSite(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
		return true
	case "":
	default:
		return false
	}
	o := r.Header.Get("Origin")
	if o == "" {
		return true
	}
	u, err := url.Parse(o)
	if err != nil {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	return viaTrustedProxy(r, a.trustedNets()) && strings.EqualFold(u.Host, r.Header.Get("X-Forwarded-Host"))
}

func (a *Authenticator) logout(w http.ResponseWriter, r *http.Request) {
	if !a.sameSite(r) {
		// No Set-Cookie: a form on another site must not clear anything either.
		http.Error(w, "Cross-site sign-out refused", http.StatusForbidden)
		return
	}
	end := "/"
	id := sessionID(r)
	if a.store != nil {
		if id != "" {
			h := hashID(id)
			if s, found, err := a.store.SessionByHash(h); err == nil && found {
				if _, err := a.store.RevokeSession(h); err != nil {
					a.log.Error("revoke session", "err", err)
				}
				if s.Method == "oidc" && a.oidcCfg() != nil {
					a.mu.Lock()
					if a.endURL != "" {
						end = a.endURL
					}
					a.mu.Unlock()
				}
			}
		}
	}
	if id != "" {
		a.clearSessionCookies(w, r)
	}
	http.Redirect(w, r, end, http.StatusSeeOther)
}
