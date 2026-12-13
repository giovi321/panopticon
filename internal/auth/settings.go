package auth

import (
	"context"
	"net/netip"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/config"
)

// signIn is the part of the settings the authenticator reads on each request:
// the mode, the provider, the session limits and the trusted proxies. It is
// replaced as a whole by Reload, so a request sees one consistent set.
type signIn struct {
	mode    string // auth.mode as configured: local, oidc, both, none or empty
	oidc    *config.OIDC
	ttl     time.Duration
	max     time.Duration
	trusted []netip.Prefix
	// https is set when the OIDC redirect URL is https, in any mode: a
	// service behind a TLS proxy keeps Secure cookies after a switch to local.
	https bool
}

// newSignIn reads the sign-in part of c. An auth.oidc block is used only where
// the mode uses a provider (oidc, both, or no mode with a block, as before),
// and only with an issuer and a client id: a block saved in local mode is a
// draft, and the modes that would use it were refused when the settings were
// resolved unless it is complete.
func newSignIn(c config.Auth) (*signIn, error) {
	trusted, err := config.ParseProxies(c.TrustedProxies)
	if err != nil {
		return nil, err
	}
	s := &signIn{mode: c.Mode, ttl: c.SessionTTL.Duration, max: c.SessionMax.Duration, trusted: trusted}
	s.https = c.OIDC != nil && strings.HasPrefix(c.OIDC.RedirectURL, "https://")
	if o := c.OIDC; o != nil && o.Issuer != "" && o.ClientID != "" && c.Mode != "local" && c.Mode != "none" {
		s.oidc = o
	}
	if s.ttl <= 0 {
		s.ttl = 12 * time.Hour
	}
	if s.max <= 0 {
		s.max = 30 * 24 * time.Hour
	}
	return s, nil
}

func (a *Authenticator) snap() *signIn               { return a.cur.Load() }
func (a *Authenticator) oidcCfg() *config.OIDC       { return a.snap().oidc }
func (a *Authenticator) trustedNets() []netip.Prefix { return a.snap().trusted }
func (a *Authenticator) sessionTTL() time.Duration   { return a.snap().ttl }
func (a *Authenticator) sessionMax() time.Duration   { return a.snap().max }

// Reload takes new sign-in settings without a restart. Sessions already
// issued keep the expiry they were given. When the issuer changed the provider
// is discovered again, in the background: a provider that cannot be reached is
// logged and sign-in retries on first use. Turning sign-in off or on needs a
// restart: auth.mode none is read from the file or the environment only, so
// the mode none of a running process does not change, and a value of c that
// says none while sign-in is on is ignored.
func (a *Authenticator) Reload(ctx context.Context, c config.Auth) error {
	if c.Mode == "none" || !a.enabled {
		// The running mode stays, and the block is judged against it.
		c.Mode = a.snap().mode
	}
	next, err := newSignIn(c)
	if err != nil {
		return err
	}
	prev := a.cur.Swap(next)
	if next.oidc != nil && (prev.oidc == nil || prev.oidc.Issuer != next.oidc.Issuer) {
		a.mu.Lock()
		a.provider, a.provFor, a.endURL = nil, "", ""
		a.mu.Unlock()
		go func(issuer string) {
			if _, err := a.getProvider(ctx); err != nil {
				a.log.Warn("oidc provider not reachable yet; sign-in retries on first use", "issuer", issuer, "err", err)
			}
		}(next.oidc.Issuer)
	}
	return nil
}
