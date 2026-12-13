package auth

import (
	"net/http"
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/store"
)

func basicApp(t *testing.T, mut func(*config.Auth)) (*Authenticator, *store.Store, http.Handler) {
	t.Helper()
	return formApp(t, func(c *config.Auth) {
		c.Basic.Users = []config.BasicUser{{Name: "admin1", PasswordHash: mustBcrypt(t, goodPW)}}
		if mut != nil {
			mut(c)
		}
	})
}

func basicFrom(h http.Handler, addr, user, pw string) *http.Response {
	w := do(h, "GET", "/api/hosts", func(r *http.Request) {
		r.RemoteAddr = addr + ":4000"
		r.SetBasicAuth(user, pw)
	})
	return w.Result()
}

func TestBasicFailuresBlockAddressAndAreAudited(t *testing.T) {
	_, st, h := basicApp(t, nil)
	for i := 0; i < addrMaxFails; i++ {
		if got := basicFrom(h, "192.0.2.60", "admin1", "wrong").StatusCode; got != 401 {
			t.Fatalf("attempt %d: %d", i, got)
		}
	}
	// The address is blocked now: even the right password gets a 401, and the
	// env user's account is not locked, so another address still works.
	if got := basicFrom(h, "192.0.2.60", "admin1", goodPW).StatusCode; got != 401 {
		t.Fatalf("blocked address with the right password: %d", got)
	}
	if got := basicFrom(h, "192.0.2.61", "admin1", goodPW).StatusCode; got != 200 {
		t.Fatalf("another address: %d", got)
	}
	evs, err := st.AuthEvents(store.AuthEventFilter{})
	if err != nil {
		t.Fatal(err)
	}
	var failed, blocked int
	for _, e := range evs {
		switch {
		case e.Event == EventSignIn && e.Outcome == "failed" && e.Subject == "admin1" && strings.HasPrefix(e.Detail, "http basic"):
			failed++
		case e.Event == EventAddressBlocked && e.Subject == "192.0.2.60":
			blocked++
		}
	}
	if failed < addrMaxFails || blocked != 1 {
		t.Errorf("audit: %d failures, %d blocks of %d events", failed, blocked, len(evs))
	}
}

func TestBasicSuccessIsNotCounted(t *testing.T) {
	_, _, h := basicApp(t, nil)
	for i := 0; i < addrMaxFails*2; i++ {
		if got := basicFrom(h, "192.0.2.62", "admin1", goodPW).StatusCode; got != 200 {
			t.Fatalf("attempt %d: %d", i, got)
		}
	}
}

func TestBasicBlockedAddressSkipsHashCheck(t *testing.T) {
	a, _, h := basicApp(t, nil)
	for i := 0; i < addrMaxFails; i++ {
		basicFrom(h, "192.0.2.63", "admin1", "wrong")
	}
	a.dummy = []byte("not a hash") // any hash work on this path would now fail loudly
	a.basic["admin1"] = []byte("not a hash")
	if got := basicFrom(h, "192.0.2.63", "admin1", goodPW).StatusCode; got != 401 {
		t.Fatalf("%d", got)
	}
}

func TestNoBasicChallengeForBrowsers(t *testing.T) {
	_, _, h := basicApp(t, func(c *config.Auth) { c.Mode = "local" })
	script := do(h, "GET", "/api/hosts", nil)
	if script.Code != 401 || script.Header().Get("WWW-Authenticate") == "" {
		t.Fatalf("script: %d %q", script.Code, script.Header().Get("WWW-Authenticate"))
	}
	for _, hdr := range []string{"Sec-Fetch-Site", "Sec-Fetch-Mode"} {
		w := do(h, "GET", "/api/hosts", func(r *http.Request) { r.Header.Set(hdr, "same-origin") })
		if w.Code != 401 || w.Header().Get("WWW-Authenticate") != "" {
			t.Errorf("%s: %d challenge %q", hdr, w.Code, w.Header().Get("WWW-Authenticate"))
		}
	}
}
