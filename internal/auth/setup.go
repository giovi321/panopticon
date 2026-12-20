package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/store"
)

const setupTokenTTL = time.Hour

// setupState holds the one-time token. It lives in memory: a restart issues
// a new one.
type setupState struct {
	mu      sync.Mutex
	token   string
	expires time.Time
	issued  bool // a token is live or expired; cleared when it is used
}

// setupOpen reports whether first-run setup is available: sign-in is on and
// nobody can sign in (no environment user, no OIDC, no enabled local admin).
func (a *Authenticator) setupOpen() bool {
	if !a.enabled || a.store == nil || len(a.basic) > 0 || a.oidcCfg() != nil {
		return false
	}
	users, err := a.store.Users()
	if err != nil {
		a.log.Error("setup check", "err", err)
		return false
	}
	for _, u := range users {
		if u.Role == "admin" && !u.Disabled && u.Source == "local" && u.PasswordHash != "" {
			return false
		}
	}
	return true
}

// IssueSetupToken creates the token and logs it, when setup is open and no
// live token exists. It is called at start and again when a request finds
// setup open without a token (after the token was used and the admin deleted).
// An expired token is not replaced: restart to get a new one.
func (a *Authenticator) IssueSetupToken() {
	if !a.setupOpen() {
		return
	}
	a.setup.mu.Lock()
	defer a.setup.mu.Unlock()
	a.issueLocked()
}

func (a *Authenticator) issueLocked() {
	if a.setup.token != "" || a.setup.issued {
		return
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		a.log.Error("setup token", "err", err)
		return
	}
	a.setup.token = base64.RawURLEncoding.EncodeToString(b)
	a.setup.expires = a.Now().Add(setupTokenTTL)
	a.setup.issued = true
	a.log.Warn("no administrator: open /auth/setup and enter setup token " + a.setup.token)
}

func tokenEqual(a, b string) bool {
	x, y := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(x[:], y[:]) == 1
}

func (a *Authenticator) setupPage(w http.ResponseWriter, r *http.Request) {
	if !a.setupOpen() {
		http.NotFound(w, r)
		return
	}
	a.setup.mu.Lock()
	a.issueLocked()
	a.setup.mu.Unlock()
	a.render(w, r, http.StatusOK, pageData{View: "setup", Title: "First run", Heading: "Create the administrator"})
}

func (a *Authenticator) setupSubmit(w http.ResponseWriter, r *http.Request) {
	if !a.setupOpen() {
		http.NotFound(w, r)
		return
	}
	if !a.parseForm(w, r) {
		return
	}
	addr := ClientAddr(r, a.trustedNets())
	now := a.Now()
	d := pageData{View: "setup", Title: "First run", Heading: "Create the administrator"}
	d.Username = strings.TrimSpace(r.PostForm.Get("username"))
	d.Token = strings.TrimSpace(r.PostForm.Get("token"))
	refuse := func(code int, msg string) {
		d.Error = msg
		a.render(w, r, code, d)
	}
	ok, started := a.addrs.reserve(addr, now)
	if started {
		a.audit(store.AuthEvent{Event: EventAddressBlocked, Subject: addr.String(), Remote: addr.String(), Outcome: "ok", Detail: "20 failures in 15 minutes"})
	}
	if !ok {
		refuse(http.StatusTooManyRequests, "Too many attempts. Try again later")
		return
	}
	a.setup.mu.Lock()
	defer a.setup.mu.Unlock()
	tok := strings.TrimSpace(r.PostForm.Get("token"))
	if a.setup.token == "" || !now.Before(a.setup.expires) || !tokenEqual(tok, a.setup.token) {
		a.audit(store.AuthEvent{Event: EventSetupTokenUsed, Remote: addr.String(), Outcome: "failed", Detail: "wrong or expired token"})
		msg := "The setup token is wrong"
		if a.setup.token != "" && !now.Before(a.setup.expires) {
			msg = "The setup token has expired: restart Panopticon to get a new one"
		}
		refuse(http.StatusForbidden, msg)
		return
	}
	a.addrs.refund(addr) // a right token is not a failure
	pw, pw2 := r.PostForm.Get("password"), r.PostForm.Get("password2")
	switch {
	case !usernameRe.MatchString(d.Username):
		refuse(http.StatusBadRequest, "Username: 1 to 64 letters, digits or . _ - @")
		return
	case pw != pw2:
		refuse(http.StatusBadRequest, "The two passwords differ")
		return
	}
	if err := CheckRules(d.Username, pw); err != nil {
		refuse(http.StatusBadRequest, "Password: "+err.Error())
		return
	}
	hash, err := Hash(pw)
	if err != nil {
		a.log.Error("hash", "err", err)
		refuse(http.StatusInternalServerError, "The account could not be created")
		return
	}
	if _, err := a.store.CreateUser(store.User{Username: d.Username, Source: "local", PasswordHash: hash, Role: "admin",
		CreatedAt: now, CreatedBy: "setup", PasswordChangedAt: now, LastSignInAt: now, LastSignInMethod: "local"}); err != nil {
		msg := "The account could not be created"
		if errors.Is(err, store.ErrUserExists) {
			msg = "That username is taken"
		}
		a.log.Warn("setup create user", "err", err)
		refuse(http.StatusConflict, msg)
		return
	}
	a.setup.token, a.setup.expires, a.setup.issued = "", time.Time{}, false // single use
	a.audit(store.AuthEvent{Event: EventSetupTokenUsed, Actor: d.Username, Subject: d.Username, Method: "local", Remote: addr.String(), Outcome: "ok"})
	a.audit(store.AuthEvent{Event: EventUserAdded, Actor: "setup", Subject: d.Username, Method: "local", Remote: addr.String(), Outcome: "ok", Detail: "role admin"})
	if err := a.StartSession(w, r, d.Username, "local"); err != nil {
		a.log.Error("start session", "err", err)
		http.Redirect(w, r, "/auth/sign-in", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// changePrincipal returns the signed-in local user for the change form.
func (a *Authenticator) changePrincipal(w http.ResponseWriter, r *http.Request) (Principal, store.User, bool) {
	if !a.enabled || a.store == nil {
		http.NotFound(w, r)
		return Principal{}, store.User{}, false
	}
	p, ok := a.sessionPrincipal(r)
	if !ok {
		http.Redirect(w, r, "/auth/sign-in", http.StatusSeeOther)
		return Principal{}, store.User{}, false
	}
	u, found, err := a.store.UserByName(p.Name)
	if err != nil || !found || u.Source != "local" || p.Method != "local" {
		a.page(w, http.StatusForbidden, "Password", "This account has no password here: it is set in the environment or at the identity provider.", logoutFormHTML)
		return Principal{}, store.User{}, false
	}
	return p, u, true
}

func (a *Authenticator) changePage(w http.ResponseWriter, r *http.Request) {
	p, _, ok := a.changePrincipal(w, r)
	if !ok {
		return
	}
	d := pageData{View: "change", Title: "Change password", Heading: "Change password", Next: safeNext(r.URL.Query().Get("next"))}
	if p.MustChangePassword {
		d.Notice = "Choose a new password before you continue."
	}
	a.render(w, r, http.StatusOK, d)
}

func (a *Authenticator) changeSubmit(w http.ResponseWriter, r *http.Request) {
	_, u, ok := a.changePrincipal(w, r)
	if !ok {
		return
	}
	if !a.parseForm(w, r) {
		return
	}
	next := safeNext(r.PostForm.Get("next"))
	d := pageData{View: "change", Title: "Change password", Heading: "Change password", Next: next}
	addr := ClientAddr(r, a.trustedNets())
	now := a.Now()
	refuse := func(code int, msg string) {
		d.Error = msg
		a.render(w, r, code, d)
	}
	ok, started := a.addrs.reserve(addr, now)
	if started {
		a.audit(store.AuthEvent{Event: EventAddressBlocked, Subject: addr.String(), Remote: addr.String(), Outcome: "ok", Detail: "20 failures in 15 minutes"})
	}
	if !ok {
		refuse(http.StatusTooManyRequests, "Too many attempts. Try again later")
		return
	}
	cur, pw, pw2 := r.PostForm.Get("current"), r.PostForm.Get("password"), r.PostForm.Get("password2")
	// The attempt counts against the account as on the sign-in form, from a
	// fresh read of the row.
	fresh, locked, justLocked, err := a.reserveAccount(u.ID, u.Username, now)
	if err != nil {
		a.log.Error("reserve attempt", "err", err)
	}
	if locked {
		DummyVerify()
		a.fillCost()
		refuse(http.StatusTooManyRequests, "Too many attempts. Try again later")
		return
	}
	u = fresh
	if realVerifyHook != nil {
		realVerifyHook()
	}
	good, _, verr := Verify(u.PasswordHash, cur)
	a.fillCost()
	if verr != nil || !good {
		if justLocked {
			a.audit(store.AuthEvent{Event: EventAccountLocked, Subject: u.Username, Method: "local", Remote: addr.String(), Outcome: "ok"})
		}
		a.audit(store.AuthEvent{Event: EventPasswordFailed, Actor: u.Username, Subject: u.Username, Method: "local", Remote: addr.String(), Outcome: "failed", Detail: "wrong current password"})
		refuse(http.StatusForbidden, "The current password is wrong")
		return
	}
	a.addrs.refund(addr)
	if err := a.clearAccountFailures(u); err != nil {
		a.log.Error("clear failures", "err", err)
	}
	switch {
	case pw != pw2:
		refuse(http.StatusBadRequest, "The two passwords differ")
		return
	case pw == cur:
		refuse(http.StatusBadRequest, "The new password must differ from the current one")
		return
	}
	if err := CheckRules(u.Username, pw); err != nil {
		refuse(http.StatusBadRequest, "Password: "+err.Error())
		return
	}
	hash, err := Hash(pw)
	if err != nil {
		a.log.Error("hash", "err", err)
		refuse(http.StatusInternalServerError, "The password could not be changed")
		return
	}
	no := false
	// Only while the hash is still the one that was checked: a reset made
	// since then wins, and no session is started for the old password.
	if err := a.store.UpdateUserIfHash(u.ID, u.PasswordHash, store.UserPatch{PasswordHash: &hash, PasswordChangedAt: &now, MustChangePassword: &no}); err != nil {
		if errors.Is(err, store.ErrHashChanged) {
			refuse(http.StatusConflict, "The password changed while you were typing. Sign in again")
			return
		}
		a.log.Error("change password", "err", err)
		refuse(http.StatusInternalServerError, "The password could not be changed")
		return
	}
	// Every session of the user ends, this one included; a new id replaces it.
	if _, err := a.store.RevokeSessions(u.Username, "local", ""); err != nil {
		a.log.Error("revoke sessions", "err", err)
	}
	if err := a.StartSession(w, r, u.Username, "local"); err != nil {
		a.log.Error("start session", "err", err)
		http.Redirect(w, r, "/auth/sign-in", http.StatusSeeOther)
		return
	}
	a.audit(store.AuthEvent{Event: EventPasswordChange, Actor: u.Username, Subject: u.Username, Method: "local", Remote: addr.String(), Outcome: "ok"})
	http.Redirect(w, r, next, http.StatusSeeOther)
}
