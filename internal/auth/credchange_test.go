package auth

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/store"
)

func envAuth(t *testing.T, st *store.Store, hash string) *Authenticator {
	t.Helper()
	a, err := New(t.Context(), config.Auth{Basic: config.Basic{Users: []config.BasicUser{{Name: "root", PasswordHash: hash}}}}, st, quiet)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// Rotating the hash of an environment user in the environment ends the
// sessions that the old credential granted.
func TestEnvSessionEndsWhenHashRotates(t *testing.T) {
	st := testStore(t)
	oldHash, newHash := mustBcrypt(t, goodPW), mustBcrypt(t, "another long passphrase")
	a := envAuth(t, st, oldHash)
	c := startAs(t, a, "root", "env")
	if _, ok := a.Principal(withCookie(c)); !ok {
		t.Fatal("fresh env session refused")
	}
	// A restart with the same hash keeps the session.
	a = envAuth(t, st, oldHash)
	if _, ok := a.Principal(withCookie(c)); !ok {
		t.Fatal("env session ended although the hash did not change")
	}
	a = envAuth(t, st, newHash)
	if _, ok := a.Principal(withCookie(c)); ok {
		t.Fatal("env session survived a rotation of the hash")
	}
	if !sessionEnded(t, st, c) {
		t.Fatal("env session not revoked in the store")
	}
	if _, ok := a.Principal(withCookie(startAs(t, a, "root", "env"))); !ok {
		t.Fatal("a session started after the rotation is refused")
	}
}

// A sign-in that checked the old password while the password was being
// changed must not start a session or write the old password back.
func TestSignInRacingPasswordChange(t *testing.T) {
	for _, rehash := range []bool{false, true} {
		_, st, h := formApp(t, nil)
		old := cachedHash(t)
		if rehash {
			b, _ := bcrypt.GenerateFromPassword([]byte(goodPW), bcrypt.MinCost)
			old = string(b)
		}
		u := addUser(t, st, "alex", func(u *store.User) { u.PasswordHash = old })
		newHash, err := Hash("a brand new long one")
		if err != nil {
			t.Fatal(err)
		}
		realVerifyHook = func() {
			now := time.Now()
			if err := st.UpdateUser(u.ID, store.UserPatch{PasswordHash: &newHash, PasswordChangedAt: &now}); err != nil {
				t.Error(err)
			}
			if _, err := st.RevokeSessions("alex", "local", ""); err != nil {
				t.Error(err)
			}
		}
		w := signInForm(h, "", "alex", goodPW)
		realVerifyHook = nil
		if w.Code == http.StatusSeeOther {
			t.Errorf("rehash=%v: sign-in succeeded after the password changed", rehash)
		}
		if c := cookieNamed(w, sessionCookie); c != nil {
			if !sessionEnded(t, st, c) {
				t.Errorf("rehash=%v: live session after the password changed", rehash)
			}
		}
		if live, _ := st.UserSessions("alex", "local"); len(live) > 0 {
			for _, s := range live {
				if !s.Revoked() {
					t.Errorf("rehash=%v: unrevoked session in the store", rehash)
				}
			}
		}
		if got, _, _ := st.UserByName("alex"); got.PasswordHash != newHash {
			t.Errorf("rehash=%v: stored hash is not the new one", rehash)
		}
	}
}

// Wrong current passwords on the change form count against the account like
// wrong passwords on the sign-in form.
func TestChangeFormCountsWrongCurrentPasswords(t *testing.T) {
	_, st, h := formApp(t, nil)
	addUser(t, st, "alex", nil)
	w := signInForm(h, "192.0.2.10", "alex", goodPW)
	c := cookieNamed(w, sessionCookie)
	if c == nil {
		t.Fatal("no session")
	}
	change := func(cur string) int {
		return postFormWith(h, "/auth/change-password", "192.0.2.10", c, url.Values{"current": {cur}, "password": {"a brand new long one"}, "password2": {"a brand new long one"}})
	}
	for i := 0; i < accountMaxFails; i++ {
		if code := change("not the password " + string(rune('a'+i))); code != http.StatusForbidden && code != http.StatusTooManyRequests {
			t.Fatalf("wrong current %d: %d", i, code)
		}
	}
	if u, _, _ := st.UserByName("alex"); u.FailedCount < accountMaxFails || !time.Now().Before(u.LockedUntil) {
		t.Fatalf("account not locked after %d wrong current passwords: %+v", accountMaxFails, u)
	}
	if code := change(goodPW); code == http.StatusSeeOther {
		t.Fatal("the change went through on a locked account")
	}
	if w := signInForm(h, "192.0.2.11", "alex", goodPW); w.Code == http.StatusSeeOther {
		t.Fatal("sign-in works on an account locked through the change form")
	}
}

func postFormWith(h http.Handler, path, addr string, c *http.Cookie, v url.Values) int {
	r := httptest.NewRequest("POST", path, strings.NewReader(v.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.RemoteAddr = addr + ":4000"
	r.AddCookie(c)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code
}

// A provider session is refused once it is older than session_ttl, so the
// provider's groups are read again at least that often.
func TestProviderSessionNeedsSignInAfterTTL(t *testing.T) {
	st := testStore(t)
	o := idpAuth("ops")
	a, err := New(t.Context(), config.Auth{Mode: "both", OIDC: &o, SessionTTL: config.Duration{Duration: 12 * time.Hour},
		Basic: config.Basic{Users: []config.BasicUser{{Name: "root", PasswordHash: mustBcrypt(t, goodPW)}}}}, st, quiet)
	if err != nil {
		t.Fatal(err)
	}
	st.CreateUser(store.User{Username: "viv", Source: "oidc", Role: "admin", CreatedBy: "oidc"})
	st.CreateUser(store.User{Username: "loc", Source: "local", Role: "admin", PasswordHash: cachedHash(t)})
	start := time.Now()
	a.Now = func() time.Time { return start }
	oc, lc := startAs(t, a, "viv", "oidc"), startAs(t, a, "loc", "local")
	// Used every few hours, so the idle limit never ends either.
	for h := 3; h <= 15; h += 3 {
		a.Now = func() time.Time { return start.Add(time.Duration(h) * time.Hour) }
		_, okO := a.Principal(withCookie(oc))
		_, okL := a.Principal(withCookie(lc))
		if !okL {
			t.Fatalf("local session refused at %dh", h)
		}
		if h < 12 && !okO {
			t.Fatalf("provider session refused at %dh", h)
		}
		if h >= 12 && okO {
			t.Fatalf("provider session older than session_ttl accepted at %dh", h)
		}
	}
}

// An admin reset that lands between the check of the current password and the
// write of the new one wins: the change is refused and starts no session.
func TestChangeFormRacingReset(t *testing.T) {
	_, st, h := formApp(t, nil)
	u := addUser(t, st, "alex", nil)
	c := cookieNamed(signInForm(h, "192.0.2.20", "alex", goodPW), sessionCookie)
	if c == nil {
		t.Fatal("no session")
	}
	resetHash, err := Hash("reset by an admin, long")
	if err != nil {
		t.Fatal(err)
	}
	realVerifyHook = func() {
		now := time.Now()
		if err := st.UpdateUser(u.ID, store.UserPatch{PasswordHash: &resetHash, PasswordChangedAt: &now}); err != nil {
			t.Error(err)
		}
		if _, err := st.RevokeSessions("alex", "local", ""); err != nil {
			t.Error(err)
		}
	}
	r := httptest.NewRequest("POST", "/auth/change-password", strings.NewReader(url.Values{"current": {goodPW}, "password": {"a brand new long one"}, "password2": {"a brand new long one"}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.AddCookie(c)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	realVerifyHook = nil
	if w.Code == http.StatusSeeOther {
		t.Fatal("the change went through after a reset")
	}
	if nc := cookieNamed(w, sessionCookie); nc != nil && nc.MaxAge >= 0 {
		t.Fatal("a session was started after the reset")
	}
	if got, _, _ := st.UserByName("alex"); got.PasswordHash != resetHash {
		t.Fatal("the reset hash was overwritten")
	}
}

// A password change between the session insert and the second read of the
// row ends the new session.
func TestSignInChangeAfterSessionInsert(t *testing.T) {
	_, st, h := formApp(t, nil)
	u := addUser(t, st, "alex", nil)
	newHash, err := Hash("a brand new long one")
	if err != nil {
		t.Fatal(err)
	}
	afterSessionHook = func() {
		now := time.Now()
		if err := st.UpdateUser(u.ID, store.UserPatch{PasswordHash: &newHash, PasswordChangedAt: &now}); err != nil {
			t.Error(err)
		}
	}
	w := signInForm(h, "", "alex", goodPW)
	afterSessionHook = nil
	if w.Code == http.StatusSeeOther {
		t.Fatal("sign-in succeeded although the hash changed after the session was stored")
	}
	live, _ := st.UserSessions("alex", "local")
	if len(live) != 1 || !live[0].Revoked() {
		t.Fatalf("sessions: %+v", live)
	}
}

// Sessions and the record of an environment user that left the environment go.
func TestEnvUserRemovedEndsSessionsAndRecord(t *testing.T) {
	st := testStore(t)
	a := envAuth(t, st, mustBcrypt(t, goodPW))
	c := startAs(t, a, "root", "env")
	if _, err := New(t.Context(), config.Auth{Basic: config.Basic{Users: []config.BasicUser{{Name: "other", PasswordHash: mustBcrypt(t, goodPW)}}}}, st, quiet); err != nil {
		t.Fatal(err)
	}
	if !sessionEnded(t, st, c) {
		t.Fatal("session of a removed env user kept")
	}
	if _, found, _ := st.Meta(envCredMeta + "root"); found {
		t.Fatal("record of a removed env user kept")
	}
}
