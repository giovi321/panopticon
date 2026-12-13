package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/store"
)

// Audit events of the sign-in settings.
const (
	EventModeChanged  = "auth_mode_changed"
	EventReauthFailed = "reauth_failed"
	EventOIDCTest     = "oidc_test"
)

const (
	// testValidFor is how long a finished provider test counts for a save.
	testValidFor = 10 * time.Minute
	// reauthWithin is how recent an OIDC administrator's sign-in must be.
	reauthWithin = 15 * time.Minute
)

// Effective is the part of the sign-in settings a switch is judged on: the
// mode, the provider values and the public URL the redirect URL must match.
type Effective struct {
	Mode      string
	OIDC      *config.OIDC
	PublicURL string
}

// EffectiveOf reads the mode and provider values out of c. A mode that is not
// set follows the same rule as the running sign-in: oidc when a provider is
// configured, else local.
func EffectiveOf(c config.Auth, publicURL string) Effective {
	e := Effective{Mode: c.Mode, PublicURL: publicURL}
	if c.OIDC != nil {
		o := *c.OIDC
		o.Scopes = append([]string(nil), o.Scopes...)
		o.AllowedGroups = append([]string(nil), o.AllowedGroups...)
		o.AdminGroups = append([]string(nil), o.AdminGroups...)
		e.OIDC = &o
	}
	switch e.Mode {
	case "local", "oidc", "both", "none":
	default:
		e.Mode = "local"
		if e.OIDC != nil {
			e.Mode = "oidc"
		}
	}
	return e
}

// UsesOIDC reports whether the mode signs people in through the provider.
func (e Effective) UsesOIDC() bool { return e.Mode == "oidc" || e.Mode == "both" }

// Fingerprint identifies the provider values a test is bound to: issuer,
// client id, client secret, redirect URL, scopes and both group lists. The
// label shown on the sign-in page is not part of it.
func (e Effective) Fingerprint() string {
	return fingerprint(e.OIDC)
}

func fingerprint(o *config.OIDC) string {
	if o == nil {
		o = &config.OIDC{}
	}
	h := sha256.New()
	field := func(s string) {
		fmt.Fprintf(h, "%d:%s|", len(s), s)
	}
	list := func(l []string) {
		fmt.Fprintf(h, "[%d]", len(l))
		for _, s := range l {
			field(s)
		}
	}
	field(o.Issuer)
	field(o.ClientID)
	field(o.ClientSecret)
	field(o.RedirectURL)
	list(o.Scopes)
	list(o.AllowedGroups)
	list(o.AdminGroups)
	return hex.EncodeToString(h.Sum(nil))
}

// TestResult is what one provider test saw: the user who signed in at the
// provider, their groups, whether allowed_groups let them in and the role
// they would get. Draft is the fingerprint of the values that were tested.
type TestResult struct {
	Draft    string
	Username string
	Groups   []string
	Allowed  bool
	Role     string
	At       time.Time
	// By is the administrator who started the test.
	By string
}

// TestResults finds finished provider tests.
type TestResults interface {
	// Recent returns the finished tests of the draft with this fingerprint
	// that are still valid (10 minutes), newest first.
	Recent(fingerprint string) []TestResult
}

// AdminCounts says who could sign in as an administrator. Env counts the
// environment users, Admins the enabled administrators in the database that
// the mode lets in (see CountAdmins), WithPassword the enabled local admins
// that have a password.
type AdminCounts struct {
	Env, Admins, WithPassword int
	// Mode is the sign-in mode Admins was counted for; empty counts every
	// enabled admin.
	Mode string
}

// SwitchError is a rule of a safe switch that the draft does not meet. Rule
// names it (draft, test, way_back); the text says in plain words what to do.
type SwitchError struct {
	Rule string
	Msg  string
}

func (e *SwitchError) Error() string { return e.Msg }

func refuse(rule, format string, args ...any) error {
	return &SwitchError{Rule: rule, Msg: fmt.Sprintf(format, args...)}
}

// Validate is the part of the draft check that needs no network: the
// provider values are complete and the redirect URL is on the public URL.
// That the issuer is reachable and publishes a discovery document is shown by
// the test of the draft, which reads it.
func (e Effective) Validate() error {
	if e.OIDC == nil {
		return refuse("draft", "Provider sign-in needs an issuer, a client id, a client secret and a redirect URL; none are set")
	}
	var missing []string
	for _, f := range []struct{ name, v string }{
		{"an issuer", e.OIDC.Issuer}, {"a client id", e.OIDC.ClientID},
		{"a client secret", e.OIDC.ClientSecret}, {"a redirect URL", e.OIDC.RedirectURL},
	} {
		if f.v == "" {
			missing = append(missing, f.name)
		}
	}
	if len(missing) > 0 {
		return refuse("draft", "Provider sign-in needs %s", strings.Join(missing, ", "))
	}
	for _, f := range []struct{ name, v string }{{"issuer", e.OIDC.Issuer}, {"redirect URL", e.OIDC.RedirectURL}} {
		if u, err := url.Parse(f.v); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return refuse("draft", "The %s is not a web address", f.name)
		}
	}
	if e.PublicURL != "" {
		pu, perr := url.Parse(e.PublicURL)
		ru, _ := url.Parse(e.OIDC.RedirectURL)
		if perr == nil && pu.Host != "" && !strings.EqualFold(pu.Host, ru.Host) {
			return refuse("draft", "The redirect URL must be on the same address as the public URL (%s)", e.PublicURL)
		}
	}
	return nil
}

// CheckSwitch applies the rules of a safe switch to a change of the sign-in
// mode or of the provider values. cur is what runs now, draft what would be
// saved, actor the person saving. tests finds provider tests, admins says who
// could sign in as an administrator, and reauth proves the person at the
// keyboard is the account (see Authenticator.Reauth); nil skips it, for a dry
// run that saves nothing. A change that leaves the mode and, where the
// provider is used, its values as they are needs none of this.
func CheckSwitch(cur, draft Effective, actor Principal, tests TestResults, admins AdminCounts, reauth func() error) error {
	if !NeedsCheck(cur, draft) {
		return nil
	}
	newOIDC := turnsOIDCOn(cur, draft)
	// 1. The draft is complete.
	if draft.UsesOIDC() {
		if err := draft.Validate(); err != nil {
			return err
		}
	}
	// 2. A change that turns the provider on, or changes its values, was
	// tested with these values, and the tested user would be an admin.
	if newOIDC {
		if err := checkTested(draft, actor, tests); err != nil {
			return err
		}
	}
	// 3 and 4. A way back or in without the provider: an environment user, or
	// an enabled administrator with a password.
	if cur.Mode != draft.Mode && (draft.Mode == "oidc" || draft.Mode == "local") && admins.Env == 0 && admins.WithPassword == 0 {
		if draft.Mode == "oidc" {
			return refuse("way_back", "Switching to provider-only sign-in needs a way back if the provider is down: add an environment user, or an administrator with a password")
		}
		return refuse("way_back", "Switching to local accounts needs an administrator who can use the password form: add an environment user, or give an administrator a password")
	}
	// 5. The person switching proves it is them.
	if reauth != nil {
		return reauth()
	}
	return nil
}

// NeedsCheck reports whether a change from cur to draft is one CheckSwitch
// judges: the mode changes, or the provider is used and its values change.
func NeedsCheck(cur, draft Effective) bool {
	return cur.Mode != draft.Mode || turnsOIDCOn(cur, draft)
}

// turnsOIDCOn is true when the draft uses the provider and either the current
// settings did not or the values differ.
func turnsOIDCOn(cur, draft Effective) bool {
	return draft.UsesOIDC() && (!cur.UsesOIDC() || cur.Fingerprint() != draft.Fingerprint())
}

func checkTested(draft Effective, actor Principal, tests TestResults) error {
	var got []TestResult
	if tests != nil {
		got = tests.Recent(draft.Fingerprint())
	}
	if len(got) == 0 {
		return refuse("test", "Press Test sign-in and sign in at the provider with these values first; a test counts for 10 minutes")
	}
	mine := actor.Method == "oidc"
	var last error
	for _, r := range got {
		switch {
		case !r.Allowed:
			last = refuse("test", "%s is not in an allowed group, so the provider would let nobody in with these values", r.Username)
			continue
		case r.Role != "admin":
			last = refuse("test", "%s would be a viewer with these values, not an admin: add one of their groups to the admin groups, or test with an administrator", r.Username)
			continue
		case mine && !strings.EqualFold(r.Username, actor.Name):
			last = refuse("test", "You are signed in through the provider as %s: test with your own account, so you are shown to stay an admin", actor.Name)
			continue
		}
		return nil
	}
	return last
}

// AdminChange is what a user change does to an administrator.
type AdminChange int

const (
	ChangeDisable AdminChange = iota
	ChangeDelete
	ChangeDemote
)

// usableIn reports whether an enabled administrator can sign in under mode: a
// local account needs a password and the form (local, both), a provider
// account needs the provider (oidc, both). An empty mode counts everyone.
func usableIn(mode string, u store.User) bool {
	if u.Role != "admin" || u.Disabled {
		return false
	}
	switch mode {
	case "local":
		return u.Source == "local" && u.PasswordHash != ""
	case "oidc":
		return u.Source == "oidc"
	}
	return true
}

// CountAdmins counts, from the environment users and the database users, the
// administrators who can sign in under mode: Admins holds the enabled ones the
// mode lets in (local: local accounts with a password; oidc: provider
// accounts; both: all), WithPassword the enabled local admins with a password
// whatever the mode. It needs no Authenticator.
func CountAdmins(mode string, env int, users []store.User) AdminCounts {
	c := AdminCounts{Env: env, Mode: mode}
	for _, u := range users {
		if u.Role == "admin" && !u.Disabled && u.Source == "local" && u.PasswordHash != "" {
			c.WithPassword++
		}
		if usableIn(mode, u) {
			c.Admins++
		}
	}
	return c
}

// CheckLastAdmin refuses a change that would leave nobody able to sign in as
// an administrator: disabling, deleting or demoting the last one. Environment
// users count as administrators in every mode. A target who is not an enabled
// admin the mode lets in is not the last one.
func CheckLastAdmin(c AdminCounts, target store.User, change AdminChange) error {
	if !usableIn(c.Mode, target) || c.Env > 0 || c.Admins > 1 {
		return nil
	}
	what := map[AdminChange]string{ChangeDisable: "disabled", ChangeDelete: "deleted", ChangeDemote: "made a viewer"}[change]
	return fmt.Errorf("%s is the last enabled administrator who can sign in and cannot be %s: make another user an admin first", target.Username, what)
}

// AdminCounts counts the administrators who could sign in now, under the
// running mode.
func (a *Authenticator) AdminCounts() (AdminCounts, error) {
	if a.store == nil {
		return AdminCounts{Env: len(a.basic), Mode: a.effMode()}, nil
	}
	users, err := a.store.Users()
	if err != nil {
		return AdminCounts{Env: len(a.basic), Mode: a.effMode()}, err
	}
	return CountAdmins(a.effMode(), len(a.basic), users), nil
}

// RefusedMethods lists the session methods a mode no longer accepts. The
// environment users sign in through the form in every mode but none, so their
// sessions are never refused.
func RefusedMethods(mode string) []string {
	switch mode {
	case "local":
		return []string{"oidc"}
	case "oidc":
		return []string{"local"}
	}
	return nil
}

// ApplySwitch finishes a saved change: when the mode changed it ends the
// sessions of the methods the new mode refuses, writes the change to the
// audit log, and reports how many sessions ended and whether the actor's own
// is one of them.
func (a *Authenticator) ApplySwitch(cur, draft Effective, actor Principal) (revoked int, signedOut bool, err error) {
	if cur.Mode == draft.Mode || a.store == nil {
		return 0, false, nil
	}
	refused := RefusedMethods(draft.Mode)
	for _, m := range refused {
		if m == actor.Method && actor.SessionHash != "" {
			signedOut = true
		}
	}
	revoked, err = a.store.RevokeSessionsByMethod(refused)
	a.audit(store.AuthEvent{Event: EventModeChanged, Actor: actor.Name, Subject: draft.Mode, Method: actor.Method, Outcome: outcome(err),
		Detail: fmt.Sprintf("%s to %s, %d sessions ended", cur.Mode, draft.Mode, revoked)})
	return revoked, signedOut, err
}

func outcome(err error) string {
	if err != nil {
		return "failed"
	}
	return "ok"
}

// Reauthentication errors. The text of each is shown to the person.
var (
	ErrPasswordNeeded = errors.New("Enter your current password to confirm this change")
	ErrWrongPassword  = errors.New("The current password is wrong")
	ErrReauthBlocked  = errors.New("Too many wrong passwords from this address or for this account; try again later")
	ErrSignInStale    = errors.New("Sign in again first: this change needs a sign-in within the last 15 minutes")
)
