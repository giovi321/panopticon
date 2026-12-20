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

// oidcAccessMeta is the meta key that remembers which provider values the
// stored provider sessions were issued under.
const oidcAccessMeta = "auth.oidc_access"

// oidcAccess identifies what decides who may use a provider session: the
// issuer, the client id and both group lists. It is empty when no provider is
// in use. Changing any of these ends the provider sessions; the secret, the
// redirect URL, the scopes and the label do not.
func oidcAccess(s *signIn) string {
	if s == nil || s.oidc == nil {
		return ""
	}
	return fingerprint(&config.OIDC{Issuer: s.oidc.Issuer, ClientID: s.oidc.ClientID,
		AllowedGroups: s.oidc.AllowedGroups, AdminGroups: s.oidc.AdminGroups})
}

// endStaleOIDCSessions ends the provider sessions when the values they were
// issued under are not the ones now in use. The comparison is against the
// value kept in the database, so it also covers a change made in the file or
// the environment while the process was stopped.
func (a *Authenticator) endStaleOIDCSessions() {
	if a.store == nil {
		return
	}
	now := oidcAccess(a.snap())
	was, _, err := a.store.Meta(oidcAccessMeta)
	if err != nil {
		a.log.Error("provider sessions check", "err", err)
		return
	}
	if was == now {
		return
	}
	n, err := a.store.RevokeSessionsByMethod([]string{"oidc"})
	if err != nil {
		a.log.Error("provider sessions not ended", "err", err)
		return
	}
	if err := a.store.SetMeta(oidcAccessMeta, now); err != nil {
		a.log.Error("provider sessions check not recorded", "err", err)
	}
	if n > 0 {
		a.log.Info("provider sessions ended: issuer, client id or groups changed", "sessions", n)
	}
}

// envCredMeta is the meta key prefix that remembers, per environment user, a
// fingerprint of the password hash the stored sessions were issued under.
const envCredMeta = "auth.env_cred."

// endStaleEnvSessions ends the sessions of an environment user when the hash
// in the environment is not the one recorded in the database, or none was
// recorded yet. The environment is read at start only, so this is where a
// rotated break-glass password takes effect for sessions it already granted.
func (a *Authenticator) endStaleEnvSessions() {
	if a.store == nil {
		return
	}
	// A user no longer in the environment loses the sessions and the record.
	if keys, err := a.store.MetaKeys(envCredMeta); err != nil {
		a.log.Error("environment sessions check", "err", err)
	} else {
		for _, k := range keys {
			name := strings.TrimPrefix(k, envCredMeta)
			if _, ok := a.basic[name]; ok {
				continue
			}
			if _, err := a.store.RevokeSessions(name, "env", ""); err != nil {
				a.log.Error("environment sessions not ended", "user", name, "err", err)
				continue
			}
			if err := a.store.DeleteMeta(k); err != nil {
				a.log.Error("environment sessions check not cleared", "user", name, "err", err)
			}
		}
	}
	for name, hash := range a.basic {
		key, now := envCredMeta+name, hashID(string(hash))
		was, found, err := a.store.Meta(key)
		if err != nil {
			// Not knowing counts as a change.
			a.log.Error("environment sessions check", "user", name, "err", err)
			found = false
		}
		if found && was == now {
			continue
		}
		n, err := a.store.RevokeSessions(name, "env", "")
		if err != nil {
			a.log.Error("environment sessions not ended", "user", name, "err", err)
			continue
		}
		if err := a.store.SetMeta(key, now); err != nil {
			a.log.Error("environment sessions check not recorded", "user", name, "err", err)
		}
		if n > 0 {
			a.log.Info("environment user sessions ended: password hash changed", "user", name, "sessions", n)
		}
	}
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
	if oidcAccess(prev) != oidcAccess(next) {
		a.endStaleOIDCSessions()
	}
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
