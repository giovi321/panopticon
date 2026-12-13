package auth

import (
	"context"
	"net/http"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/giovi321/panopticon/internal/config"
)

func TestReloadTakesNewValues(t *testing.T) {
	idp1, idp2 := newIdP(t, nil), newIdP(t, nil)
	oidcAt := func(issuer string) *config.OIDC {
		return &config.OIDC{Issuer: issuer, ClientID: "panopticon", ClientSecret: "s", RedirectURL: "https://panopticon.example.net/auth/callback"}
	}
	a, err := New(context.Background(), config.Auth{Mode: "both", SessionTTL: config.Duration{Duration: time.Hour}, OIDC: oidcAt(idp1.srv.URL)}, testStore(t), quiet)
	if err != nil {
		t.Fatal(err)
	}
	if p, err := a.getProvider(context.Background()); err != nil || p.Endpoint().AuthURL != idp1.srv.URL+"/authorize" {
		t.Fatalf("first provider: %v %v", p, err)
	}
	next := config.Auth{Mode: "oidc", SessionTTL: config.Duration{Duration: 2 * time.Hour}, SessionMax: config.Duration{Duration: 48 * time.Hour},
		TrustedProxies: []string{"192.0.2.1", "198.51.100.0/24"}, OIDC: oidcAt(idp2.srv.URL)}
	next.OIDC.Name = "Example"
	if err := a.Reload(context.Background(), next); err != nil {
		t.Fatal(err)
	}
	if a.effMode() != "oidc" || a.sessionTTL() != 2*time.Hour || a.sessionMax() != 48*time.Hour || len(a.trustedNets()) != 2 || a.oidcCfg().Name != "Example" {
		t.Errorf("not applied: %q %v %v %v", a.effMode(), a.sessionTTL(), a.sessionMax(), a.trustedNets())
	}
	if p, err := a.getProvider(context.Background()); err != nil || p.Endpoint().AuthURL != idp2.srv.URL+"/authorize" {
		t.Errorf("provider not discovered again: %v %v", p, err)
	}
	// The mode none of the file is not something a reload can set or clear.
	keep := next
	keep.Mode = "none"
	if err := a.Reload(context.Background(), keep); err != nil {
		t.Fatal(err)
	}
	if !a.Enabled() || a.effMode() != "oidc" || a.oidcCfg() == nil {
		t.Errorf("reload turned sign-in off: %v %q", a.Enabled(), a.effMode())
	}
	// A reload that fails changes nothing.
	bad := next
	bad.TrustedProxies = []string{"nope"}
	bad.SessionTTL = config.Duration{Duration: 7 * time.Hour}
	if err := a.Reload(context.Background(), bad); err == nil {
		t.Error("a bad proxy list was accepted")
	}
	if a.sessionTTL() != 2*time.Hour || len(a.trustedNets()) != 2 || a.effMode() != "oidc" {
		t.Errorf("a failed reload changed the running values: %v %v %q", a.sessionTTL(), a.trustedNets(), a.effMode())
	}
}

// The OIDC redirect URL never decides the cookie: the break-glass sign-in over
// plain http on a LAN address must get a plain cookie even when the redirect
// URL is https, in every mode.
func TestPlainHTTPSignInGetsPlainCookieWithHTTPSRedirect(t *testing.T) {
	envHash, _ := bcrypt.GenerateFromPassword([]byte(goodPW), bcrypt.MinCost)
	for _, mode := range []string{"oidc", "both", "local"} {
		_, _, h := formApp(t, func(c *config.Auth) {
			c.Mode = mode
			c.OIDC = &config.OIDC{Issuer: "http://127.0.0.1:1", ClientID: "x", RedirectURL: "https://panopticon.example.net/auth/callback"}
			c.Basic.Users = []config.BasicUser{{Name: "admin1", PasswordHash: string(envHash)}}
		})
		w := signInForm(h, "192.0.2.50", "admin1", goodPW)
		if w.Code != http.StatusSeeOther && w.Code != http.StatusFound {
			t.Fatalf("%s: status %d", mode, w.Code)
		}
		ck := cookieNamed(w, sessionCookie)
		if ck == nil || ck.Secure || cookieNamed(w, hostCookie) != nil {
			t.Errorf("%s: cookies %+v", mode, w.Result().Cookies())
		}
	}
}
