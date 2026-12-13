package auth

import (
	"net/http"

	"github.com/giovi321/panopticon/internal/store"
)

// Reauth proves the person at the keyboard is the account behind the request,
// for a change too serious to rest on a session cookie alone:
//
//   - a local account gives its current password; a wrong one counts against
//     the account and the address like a failed sign-in, and is audited
//   - an environment user who sent HTTP basic credentials has proved the
//     password with the request; one signed in through the form gives it
//   - a provider user needs a sign-in within the last 15 minutes
//
// The errors are the Err values of this package; their text is shown as is.
func (a *Authenticator) Reauth(r *http.Request, p Principal, password string) error {
	switch {
	case p.SessionHash == "" && (p.Method == "env" || p.Method == "basic"):
		return nil
	case p.Method == "oidc":
		return a.reauthOIDC(p)
	case p.Method == "local" || p.Method == "env":
		return a.reauthPassword(r, p, password)
	}
	return ErrSignInStale
}

func (a *Authenticator) reauthOIDC(p Principal) error {
	if a.store == nil || p.SessionHash == "" {
		return ErrSignInStale
	}
	s, found, err := a.store.SessionByHash(p.SessionHash)
	if err != nil || !found || a.Now().Sub(s.CreatedAt) > reauthWithin {
		return ErrSignInStale
	}
	return nil
}

func (a *Authenticator) reauthPassword(r *http.Request, p Principal, password string) error {
	if password == "" {
		return ErrPasswordNeeded
	}
	addr := ClientAddr(r, a.trustedNets())
	now := a.Now()
	ok, started := a.addrs.reserve(addr, now)
	if started {
		a.audit(store.AuthEvent{Event: EventAddressBlocked, Subject: addr.String(), Method: p.Method, Remote: addr.String(), Outcome: "ok", Detail: "20 failures in 15 minutes"})
	}
	failed := func(reason string, err error) error {
		a.audit(store.AuthEvent{Event: EventReauthFailed, Actor: auditName(p.Name), Subject: auditName(p.Name), Method: p.Method, Remote: addr.String(), Outcome: "failed", Detail: reason})
		return err
	}
	if !ok {
		return failed("address_blocked", ErrReauthBlocked)
	}
	if p.Method == "env" {
		hash, known := a.basic[p.Name]
		if known {
			if good, _, err := Verify(string(hash), password); err == nil && good {
				a.addrs.refund(addr)
				return nil
			}
		}
		DummyVerify()
		return failed("wrong_password", ErrWrongPassword)
	}
	if a.store == nil {
		return failed("lookup_error", ErrWrongPassword)
	}
	u, refused, justLocked, err := a.reserveAccount(0, p.Name, now)
	switch {
	case err != nil:
		a.log.Error("reauth: reserve attempt", "err", err)
		DummyVerify()
		a.fillCost()
		return failed("lookup_error", ErrWrongPassword)
	case refused:
		DummyVerify()
		a.fillCost()
		return failed("locked", ErrReauthBlocked)
	case u.Source != "local" || u.PasswordHash == "" || u.Disabled:
		DummyVerify()
		a.fillCost()
		return failed("not_a_local_account", ErrWrongPassword)
	}
	if realVerifyHook != nil {
		realVerifyHook()
	}
	good, _, verr := Verify(u.PasswordHash, password)
	a.fillCost()
	if verr != nil || !good {
		if justLocked {
			a.audit(store.AuthEvent{Event: EventAccountLocked, Subject: u.Username, Method: "local", Remote: addr.String(), Outcome: "ok"})
		}
		return failed("wrong_password", ErrWrongPassword)
	}
	a.addrs.refund(addr)
	if err := a.clearAccountFailures(u); err != nil {
		a.log.Error("reauth: clear failures", "err", err)
	}
	return nil
}
