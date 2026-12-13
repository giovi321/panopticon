package auth

import (
	"context"
	"testing"
	"time"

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
	if err := a.Reload(context.Background(), config.Auth{Mode: "none"}); err != nil {
		t.Fatal(err)
	}
	if !a.Enabled() || a.effMode() != "oidc" {
		t.Errorf("reload turned sign-in off: %v %q", a.Enabled(), a.effMode())
	}
	if err := a.Reload(context.Background(), config.Auth{TrustedProxies: []string{"nope"}}); err == nil {
		t.Error("a bad proxy list was accepted")
	}
	if len(a.trustedNets()) != 0 && a.sessionTTL() == 0 {
		t.Error("state lost")
	}
}
