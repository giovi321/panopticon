package auth

import (
	"errors"
	"net/http"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/store"
)

// Audit events written when an administrator or the command line manages
// accounts. Actor is the administrator's name, or "cli"; Subject is the
// account concerned.
const (
	EventPasswordReset   = "password_reset"
	EventUserDisabled    = "user_disabled"
	EventUserEnabled     = "user_enabled"
	EventUserRole        = "user_role_changed"
	EventUserUnlocked    = "user_unlocked"
	EventUserDeleted     = "user_deleted"
	EventSessionsRevoked = "sessions_revoked"
)

// ErrUsername is the rule for a username, shown as is.
var ErrUsername = errors.New("Username: 1 to 64 letters, digits or . _ - @")

// CheckUsername applies the rule every way of creating an account shares: the
// first-run form, the API and the command line.
func CheckUsername(name string) error {
	if !usernameRe.MatchString(name) {
		return ErrUsername
	}
	return nil
}

// EnvUsers lists the names of the users defined in the environment, sorted.
func (a *Authenticator) EnvUsers() []string {
	out := make([]string, 0, len(a.basic))
	for n := range a.basic {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// IsEnvUser reports whether name is an environment user's name, ignoring case.
func (a *Authenticator) IsEnvUser(name string) bool {
	for n := range a.basic {
		if strings.EqualFold(n, name) {
			return true
		}
	}
	return false
}

// Audit appends an event to the sign-in audit log, stamped with the clock of
// the authenticator. A failed write is logged, not returned: the change it
// describes has happened.
func (a *Authenticator) Audit(e store.AuthEvent) { a.audit(e) }

// Remote is the client address of a request as the sign-in limits see it.
func (a *Authenticator) Remote(r *http.Request) string {
	return ClientAddr(r, a.trustedNets()).String()
}

// Mode is the sign-in mode in force: local, oidc, both, or none when sign-in
// is off.
func (a *Authenticator) Mode() string {
	if !a.enabled {
		return "none"
	}
	return a.effMode()
}

// ClearSessionCookies tells the browser to drop the session cookie, for a
// request that ended the session it came with.
func (a *Authenticator) ClearSessionCookies(w http.ResponseWriter, r *http.Request) {
	a.clearSessionCookies(w, r)
}

// forwardedWindow is how long a request with forwarded headers counts for the
// proxy warning.
const forwardedWindow = 10 * time.Minute

// maxForwardedPeers bounds the table of addresses that sent forwarded headers.
const maxForwardedPeers = 16

// forwardedSeen remembers which peers recently sent X-Forwarded-For or
// X-Forwarded-Proto while no proxy is trusted.
type forwardedSeen struct {
	mu    sync.Mutex
	peers map[netip.Addr]time.Time
}

func (f *forwardedSeen) prune(now time.Time) {
	for p, at := range f.peers {
		if now.Sub(at) > forwardedWindow {
			delete(f.peers, p)
		}
	}
}

// noteForwarded records a request that carries forwarded headers although
// auth.trusted_proxies is empty. It costs two header lookups for any other
// request.
func (a *Authenticator) noteForwarded(r *http.Request) {
	if r.Header.Get("X-Forwarded-For") == "" && r.Header.Get("X-Forwarded-Proto") == "" {
		return
	}
	if len(a.trustedNets()) > 0 {
		return
	}
	peer := peerAddr(r)
	if !peer.IsValid() {
		return
	}
	now := a.Now()
	f := &a.fwd
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.peers == nil {
		f.peers = map[netip.Addr]time.Time{}
	}
	f.prune(now)
	if _, known := f.peers[peer]; !known && len(f.peers) >= maxForwardedPeers {
		return
	}
	f.peers[peer] = now
}

// ProxyWarning reports that every request which carried forwarded headers in
// the last ten minutes came from one address while auth.trusted_proxies is
// empty: Panopticon is behind a reverse proxy it does not know, so every
// client looks like the proxy and the sign-in limits and audit log cannot tell
// people apart.
func (a *Authenticator) ProxyWarning() bool {
	if len(a.trustedNets()) > 0 {
		return false
	}
	now := a.Now()
	f := &a.fwd
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prune(now)
	return len(f.peers) == 1
}
