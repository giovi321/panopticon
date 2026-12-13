package api

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/settings"
)

const (
	// oidcSecretKey is the stored secret of the provider's client.
	oidcSecretKey = "auth.oidc.client_secret_env"
	// passwordHeader carries the current password of the person who saves a
	// sign-in change (a body field would not fit a DELETE).
	passwordHeader = "X-Current-Password"
)

// switchPlan is a sign-in change that passed the checks and is about to be
// written; finish ends the sessions it refuses once it is.
type switchPlan struct {
	cur, draft auth.Effective
	actor      auth.Principal
	active     bool
}

// switchStatus is the HTTP status of a refused switch: 409 for a rule of a
// safe switch, 429 for a blocked address or account, 403 for a password or a
// sign-in that does not prove who is saving.
func switchStatus(err error) int {
	var rule *auth.SwitchError
	switch {
	case errors.As(err, &rule):
		return http.StatusConflict
	case errors.Is(err, auth.ErrReauthBlocked):
		return http.StatusTooManyRequests
	}
	return http.StatusForbidden
}

// gateSwitch judges a change of the effective sign-in settings, from cur to
// next, whichever endpoint it arrives through: a page save, clearing a stored
// value, deleting or replacing the stored client secret, or an import. It
// answers false after writing the refusal. A dry run runs the rules and does
// not ask for the password. The caller holds the settings lock and calls
// finish after the change is written.
func (s *Server) gateSwitch(w http.ResponseWriter, r *http.Request, cur, next config.Auth, dry bool) (switchPlan, bool) {
	if s.authOff() {
		return switchPlan{}, true
	}
	actor, ok := principalOf(r)
	if !ok {
		return switchPlan{}, true
	}
	pub := s.Config.Get().Config.PublicURL
	plan := switchPlan{cur: auth.EffectiveOf(cur, pub), draft: auth.EffectiveOf(next, pub), actor: actor, active: true}
	if !auth.NeedsCheck(plan.cur, plan.draft) {
		return plan, true
	}
	counts, err := s.Auth.AdminCounts()
	if err != nil {
		slog.Error("sign-in change: administrators could not be counted", "err", err)
		configError(w, http.StatusInternalServerError, "the administrators could not be counted", nil)
		return plan, false
	}
	var reauth func() error
	if !dry {
		pw := r.Header.Get(passwordHeader)
		reauth = func() error { return s.Auth.Reauth(r, actor, pw) }
	}
	if err := auth.CheckSwitch(plan.cur, plan.draft, actor, ownTests{s.Auth, actor.Name}, counts, reauth); err != nil {
		body := map[string]any{"error": err.Error()}
		var rule *auth.SwitchError
		if errors.As(err, &rule) {
			body["rule"] = rule.Rule
		}
		writeJSONCode(w, switchStatus(err), body)
		return plan, false
	}
	return plan, true
}

// finish ends the sessions the new mode refuses and audits the switch. The
// settings are written by then, so a failure is logged, not refused.
func (s *Server) finishSwitch(plan switchPlan) (revoked int, signedOut bool) {
	if !plan.active {
		return 0, false
	}
	revoked, signedOut, err := s.Auth.ApplySwitch(plan.cur, plan.draft, plan.actor)
	if err != nil {
		slog.Warn("sessions of a refused method could not all be ended", "err", err)
	}
	return revoked, signedOut
}

// secretDraft is the sign-in config as it would be with the stored client
// secret set to value ("" when deleted). ok is false when name is not the
// client secret or the stored value is not the one in use: the variable the
// file names, or the registry's fixed variable, is set and wins.
func (s *Server) secretDraft(cur *settings.Effective, name, value string) (config.Auth, bool) {
	if name != oidcSecretKey {
		return config.Auth{}, false
	}
	v := cur.Values[name]
	if v.Source == "env" {
		return config.Auth{}, false
	}
	if v.Source == "file" {
		// The source reads "file" even when that variable is empty and the
		// stored secret is what runs.
		if fv, _ := v.Value.(string); fv != "" && s.getenv(fv) != "" {
			return config.Auth{}, false
		}
	}
	if v.EnvName != "" && s.getenv(v.EnvName) != "" {
		return config.Auth{}, false
	}
	next := cur.Config.Auth
	if next.OIDC != nil {
		o := *next.OIDC
		o.ClientSecret = value
		next.OIDC = &o
	}
	return next, true
}

// ownTests offers the provider tests that the acting administrator started:
// another administrator's test, or one from another browser session of
// somebody else, cannot be saved on.
type ownTests struct {
	a  *auth.Authenticator
	by string
}

func (o ownTests) Recent(fp string) []auth.TestResult {
	var out []auth.TestResult
	for _, r := range o.a.Recent(fp) {
		if r.By == o.by {
			out = append(out, r)
		}
	}
	return out
}
