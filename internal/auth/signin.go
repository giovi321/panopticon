package auth

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/giovi321/panopticon/internal/store"
)

// Audit events written by the sign-in and setup forms. Outcome is ok or
// failed; for failures Detail names the reason (unknown_user, wrong_password,
// disabled, locked, address_blocked, not_a_local_account, mode). A password is
// never recorded, and a subject that does not look like a username is
// replaced by "(invalid)", since people type passwords into that field.
const (
	EventSignIn         = "sign_in"
	EventAccountLocked  = "account_locked"
	EventAddressBlocked = "address_blocked"
	EventSetupTokenUsed = "setup_token_used"
	EventUserAdded      = "user_added"
	EventPasswordChange = "password_changed"
	EventPasswordFailed = "password_change_failed"
)

const failMessage = "Wrong username or password"

//go:embed signin.html
var signinSrc string

var (
	pageTmpl = template.Must(template.New("signin").Parse(signinSrc))
	// pageCSP allows exactly the page's own style block (by hash), no script
	// and no outside origin.
	pageCSP = func() string {
		i := strings.Index(signinSrc, "<style>")
		j := strings.Index(signinSrc, "</style>")
		sum := sha256.Sum256([]byte(signinSrc[i+len("<style>") : j]))
		return "default-src 'none'; style-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) +
			"'; font-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
	}()
	usernameRe = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,64}$`)
)

type pageData struct {
	View, Title, Heading string
	Error, Notice        string
	Username, Next       string
	Form, Local, SSO     bool
	SSOName, SSOHref     string
	Insecure             bool
	// Token is the setup token as typed, shown again when the form is
	// refused so a typo elsewhere does not cost a second look at the log.
	Token string
	// PasswordRule states the password rules the server enforces.
	PasswordRule string
}

// passwordRule is the rule text under the password fields. It names what
// CheckRules refuses.
const passwordRule = "12 to 256 characters, not the username, not a common password."

// fonts holds the console's typefaces, so the sign-in pages use the same
// ones without reaching outside this origin. Latin subsets only.
//
//go:embed fonts/next.woff2 fonts/mono.woff2
var fonts embed.FS

func serveFont(w http.ResponseWriter, r *http.Request) {
	b, err := fonts.ReadFile("fonts/" + r.PathValue("name"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "font/woff2")
	w.Header().Set("Cache-Control", "public, max-age=604800")
	w.Write(b)
}

// effMode is the sign-in mode: the configured one, else oidc when a provider
// is configured, else local.
func (a *Authenticator) effMode() string {
	s := a.snap()
	switch s.mode {
	case "local", "oidc", "both":
		return s.mode
	}
	if s.oidc != nil {
		return "oidc"
	}
	return "local"
}

func (a *Authenticator) formRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /auth/sign-in", a.signInPage)
	mux.HandleFunc("POST /auth/sign-in", a.signIn)
	mux.HandleFunc("GET /auth/setup", a.setupPage)
	mux.HandleFunc("GET /auth/fonts/{name}", serveFont)
	mux.HandleFunc("POST /auth/setup", a.setupSubmit)
	mux.HandleFunc("GET /auth/change-password", a.changePage)
	mux.HandleFunc("POST /auth/change-password", a.changeSubmit)
}

func (a *Authenticator) render(w http.ResponseWriter, r *http.Request, code int, d pageData) {
	d.PasswordRule = passwordRule
	d.Insecure = !isHTTPS(r, a.trustedNets()) && !ClientAddr(r, a.trustedNets()).IsLoopback()
	var b bytes.Buffer
	if err := pageTmpl.Execute(&b, d); err != nil {
		a.log.Error("render page", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", pageCSP)
	w.WriteHeader(code)
	w.Write(b.Bytes())
}

// signInData fills the sign-in view for the mode and the request.
func (a *Authenticator) signInData(r *http.Request, next string, local bool) pageData {
	m := a.effMode()
	d := pageData{View: "signin", Title: "Sign in", Heading: "Sign in", Next: next, Local: local}
	d.Form = m == "local" || m == "both" || local
	if o := a.oidcCfg(); (m == "oidc" || m == "both") && o != nil {
		d.SSO = true
		d.SSOName = o.Name
		if d.SSOName == "" {
			d.SSOName = "single sign-on"
		}
		d.SSOHref = "/auth/login"
		if next != "/" {
			d.SSOHref += "?next=" + url.QueryEscape(next)
		}
	}
	if !d.Form && !d.SSO {
		d.Form = true
	}
	return d
}

func (a *Authenticator) signInPage(w http.ResponseWriter, r *http.Request) {
	if !a.enabled || a.store == nil {
		http.NotFound(w, r)
		return
	}
	next := safeNext(r.URL.Query().Get("next"))
	if a.setupOpen() {
		http.Redirect(w, r, "/auth/setup", http.StatusFound)
		return
	}
	local := r.URL.Query().Get("local") == "1"
	if a.effMode() == "oidc" && !local && a.oidcCfg() != nil {
		http.Redirect(w, r, "/auth/login?next="+url.QueryEscape(next), http.StatusFound)
		return
	}
	a.render(w, r, http.StatusOK, a.signInData(r, next, local))
}

// failure records a failed attempt against the address, answers with the one
// message, and writes the audit row.
func (a *Authenticator) signInFail(w http.ResponseWriter, r *http.Request, addr string, user, reason string, status int, d pageData) {
	d.Error = failMessage
	d.Username = user
	a.auditSignIn(user, "failed", reason, addr)
	a.render(w, r, status, d)
}

func (a *Authenticator) auditSignIn(subject, outcome, detail, remote string) {
	a.audit(store.AuthEvent{Event: EventSignIn, Subject: auditName(subject), Actor: auditName(subject), Method: "local", Remote: remote, Outcome: outcome, Detail: detail})
}

func (a *Authenticator) audit(e store.AuthEvent) {
	if a.store == nil {
		return
	}
	e.At = a.Now()
	if err := a.store.AddAuthEvent(e); err != nil {
		a.log.Warn("audit event", "event", e.Event, "err", err)
	}
}

func auditName(s string) string {
	if usernameRe.MatchString(s) {
		return s
	}
	return "(invalid)"
}

const maxFormBytes = 16 << 10

func (a *Authenticator) parseForm(w http.ResponseWriter, r *http.Request) bool {
	if !a.sameSite(r) {
		http.Error(w, "Cross-site request refused", http.StatusForbidden)
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return false
	}
	return true
}

// realVerifyHook, when set, runs before each check of a stored password.
// Tests use it to count how many guesses reach a real check.
var realVerifyHook func()

// afterSessionHook, when set, runs in a sign-in after the session is stored
// and before the password hash is read again. Tests use it to change the
// password at that point.
var afterSessionHook func()

// fillCost spends the time an environment user's hash check takes, on the
// paths that do not check an environment hash, so all failures cost alike.
func (a *Authenticator) fillCost() {
	a.spendDummy("not the password")
}

func (a *Authenticator) signIn(w http.ResponseWriter, r *http.Request) {
	if !a.enabled || a.store == nil {
		http.NotFound(w, r)
		return
	}
	if !a.parseForm(w, r) {
		return
	}
	name, pw := strings.TrimSpace(r.PostForm.Get("username")), r.PostForm.Get("password")
	next := safeNext(r.PostForm.Get("next"))
	local := r.PostForm.Get("local") == "1"
	d := a.signInData(r, next, local)
	addr := ClientAddr(r, a.trustedNets())
	now := a.Now()
	// The attempt is counted against the address before anything is checked.
	// A blocked address gets the answer at once: no hash work, so a blocked
	// client cannot keep the hashing slots busy.
	ok, started := a.addrs.reserve(addr, now)
	if started {
		a.audit(store.AuthEvent{Event: EventAddressBlocked, Subject: addr.String(), Method: "local", Remote: addr.String(), Outcome: "ok", Detail: "20 failures in 15 minutes"})
	}
	if !ok {
		a.signInFail(w, r, addr.String(), "", "address_blocked", http.StatusTooManyRequests, d)
		return
	}
	fail := func(reason string) {
		a.signInFail(w, r, addr.String(), name, reason, http.StatusUnauthorized, d)
	}
	succeed := func(method string, u *store.User, newHash string) {
		a.addrs.refund(addr)
		a.finishSignIn(w, r, name, method, u, newHash, next, addr.String())
	}

	// Environment users come first: never locked, always admin.
	if hash, ok := a.basic[name]; ok {
		if good, _, err := Verify(string(hash), pw); err == nil && good {
			succeed("env", nil, "")
			return
		}
		DummyVerify() // the other failures run an argon2id check and fillCost; this one ran the environment hash
		fail("wrong_password")
		return
	}
	u, found, err := a.store.UserByName(name)
	if err != nil {
		a.log.Error("user lookup", "err", err)
		DummyVerify()
		a.fillCost()
		fail("lookup_error")
		return
	}
	switch {
	case !found:
		DummyVerify()
		a.fillCost()
		fail("unknown_user")
	case u.Source != "local" || u.PasswordHash == "":
		DummyVerify()
		a.fillCost()
		fail("not_a_local_account")
	case u.Disabled:
		DummyVerify()
		a.fillCost()
		fail("disabled")
	case a.effMode() == "oidc":
		DummyVerify() // in mode oidc the form is for environment users only
		a.fillCost()
		fail("mode")
	default:
		fresh, refused, justLocked, err := a.reserveAccount(u.ID, u.Username, now)
		if err != nil {
			a.log.Error("reserve attempt", "err", err)
		}
		if refused {
			DummyVerify()
			a.fillCost()
			fail("locked")
			return
		}
		if realVerifyHook != nil {
			realVerifyHook()
		}
		good, rehash, verr := Verify(fresh.PasswordHash, pw)
		a.fillCost()
		if verr != nil || !good {
			if justLocked {
				a.audit(store.AuthEvent{Event: EventAccountLocked, Subject: fresh.Username, Method: "local", Remote: addr.String(), Outcome: "ok"})
			}
			fail("wrong_password")
			return
		}
		newHash := ""
		if rehash {
			if h, err := Hash(pw); err == nil {
				newHash = h
			} else {
				a.log.Warn("rehash after sign-in", "user", fresh.Username, "err", err)
			}
		}
		succeed("local", &fresh, newHash)
	}
}

func (a *Authenticator) finishSignIn(w http.ResponseWriter, r *http.Request, name, method string, u *store.User, newHash, next, remote string) {
	now := a.Now()
	dest := next
	if u != nil {
		name = u.Username
		patch := store.UserPatch{LastSignInAt: &now, LastSignInMethod: &method}
		if newHash != "" {
			patch.PasswordHash = &newHash
		}
		// Two sign-ins at once with a rehash due can make the second one lose
		// this write; it is then refused as password_changed and retries.
		// The write applies only while the stored hash is the one that was
		// checked: a password changed since then wins, and the rehash of the
		// old password never replaces it.
		if err := a.store.UpdateUserIfHash(u.ID, u.PasswordHash, patch); err != nil {
			if errors.Is(err, store.ErrHashChanged) {
				a.signInStale(w, r, name, remote)
				return
			}
			a.log.Error("update user after sign-in", "err", err)
		}
		if err := a.clearAccountFailures(*u); err != nil {
			a.log.Error("clear failures", "err", err)
		}
		if u.MustChangePassword {
			dest = "/auth/change-password?next=" + url.QueryEscape(next)
		}
	}
	sessHash, err := a.startSession(w, r, name, method)
	if err != nil {
		a.log.Error("start session", "err", err)
		http.Error(w, "Session could not be started", http.StatusInternalServerError)
		return
	}
	if afterSessionHook != nil {
		afterSessionHook()
	}
	if u != nil {
		// A change or reset writes the new hash first and ends sessions after
		// it, so a hash that still matches here means that end is still to
		// come. One that differs means this session came too late for it.
		want := u.PasswordHash
		if newHash != "" {
			want = newHash
		}
		cur, found, err := a.store.UserByName(u.Username)
		if err != nil || !found || cur.PasswordHash != want {
			if _, err := a.store.RevokeSession(sessHash); err != nil {
				a.log.Error("revoke session", "err", err)
			}
			a.clearSessionCookies(w, r)
			a.signInStale(w, r, name, remote)
			return
		}
	}
	a.audit(store.AuthEvent{Event: EventSignIn, Actor: name, Subject: name, Method: method, Remote: remote, Outcome: "ok"})
	a.log.Info("signed in", "user", name, "method", method)
	http.Redirect(w, r, dest, http.StatusSeeOther)
}

// signInStale refuses a sign-in whose password was checked against a hash
// that has since changed.
func (a *Authenticator) signInStale(w http.ResponseWriter, r *http.Request, name, remote string) {
	a.signInFail(w, r, remote, name, "password_changed", http.StatusUnauthorized, a.signInData(r, "", false))
}
