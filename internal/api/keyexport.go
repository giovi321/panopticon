package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/sealing"
)

const (
	// exportsPerHour is how many key exports one instance answers in an hour.
	exportsPerHour = 3
	exportWindow   = time.Hour
	// noExportWithoutSignIn is the answer, and the card text, when sign-in is
	// off.
	noExportWithoutSignIn = "Key export needs sign-in. With auth.mode none, copy PANOPTICON_SECRETS_KEY from the environment instead."
)

// exportLimiter allows exportsPerHour exports in any window of an hour. It is
// seeded once from the durable backup times, so a restart does not reset it.
type exportLimiter struct {
	mu    sync.Mutex
	done  []time.Time
	ready bool
}

// seeded loads the recent backup times from load, once. A failed load is
// not remembered: the next request tries again, and the caller refuses the
// export meanwhile.
func (l *exportLimiter) seeded(load func() ([]time.Time, error)) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ready {
		return nil
	}
	times, err := load()
	if err != nil {
		return err
	}
	l.done = append(l.done, times...)
	l.ready = true
	return nil
}

// allow takes a slot at now and answers true, or answers false with the time
// to wait until the oldest export leaves the window. A slot that was not used
// goes back with release.
func (l *exportLimiter) allow(now time.Time) (time.Duration, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	kept := l.done[:0]
	for _, t := range l.done {
		if now.Sub(t) < exportWindow {
			kept = append(kept, t)
		}
	}
	l.done = kept
	if len(l.done) >= exportsPerHour {
		return l.done[0].Add(exportWindow).Sub(now), false
	}
	l.done = append(l.done, now)
	return 0, true
}

// release gives back the slot taken at now.
func (l *exportLimiter) release(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := len(l.done) - 1; i >= 0; i-- {
		if l.done[i].Equal(now) {
			l.done = append(l.done[:i], l.done[i+1:]...)
			return
		}
	}
}

type keyBackup struct {
	At    string `json:"at"`
	Actor string `json:"actor"`
	KeyID string `json:"keyId,omitempty"`
}

type secretsKeyState struct {
	Set        bool       `json:"set"`
	KeyID      string     `json:"keyId,omitempty"`
	Reason     string     `json:"reason,omitempty"`
	LastBackup *keyBackup `json:"lastBackup,omitempty"`
	// SignInRequired is true when the export is refused because auth.mode is
	// none.
	SignInRequired bool `json:"signInRequired,omitempty"`
}

// secretsKeyState says whether a key is set, its id and the last backup from
// the durable backup state, which the settings audit retention does not
// touch. The key itself is never part of it.
func (s *Server) secretsKeyState(sealer *sealing.Sealer, keyErr error) secretsKeyState {
	out := secretsKeyState{Set: keyErr == nil && sealer != nil, Reason: secretsReason(keyErr)}
	if out.Set {
		out.KeyID = sealer.KeyID()
	}
	out.SignInRequired = s.authOff()
	if b, ok, err := s.ConfigStore.LastKeyBackup(); err == nil && ok {
		out.LastBackup = &keyBackup{At: b.At.UTC().Format(time.RFC3339), Actor: b.Actor, KeyID: b.KeyID}
	}
	return out
}

// authOff says whether sign-in is switched off in the running process. It
// reads the authenticator, not the settings: the settings can hold a mode that
// only a restart turns on.
func (s *Server) authOff() bool {
	return s.Auth == nil || !s.Auth.Enabled()
}

// modeWhileOff is the answer to a saved auth.mode while sign-in is off:
// sign-in goes on or off at a restart, from the file or the environment.
const modeWhileOff = "Sign-in is off: set auth.mode in the config file or environment and restart"

// sameOrigin says whether the request comes from a page of this host: its
// Origin, or when it has none its Referer, must name the request's host or
// the host of the configured public URL (a proxy may rewrite Host).
func (s *Server) sameOrigin(r *http.Request) bool {
	from := r.Header.Get("Origin")
	if from == "" {
		from = r.Header.Get("Referer")
	}
	if from == "" {
		return false
	}
	u, err := url.Parse(from)
	if err != nil || u.Host == "" {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	if s.Config != nil {
		if p, err := url.Parse(s.Config.Get().Config.PublicURL); err == nil && p.Host != "" {
			return strings.EqualFold(u.Host, p.Host)
		}
	}
	return false
}

// instanceURL is the address of this instance for the backup file.
func (s *Server) instanceURL(r *http.Request) string {
	if s.Config != nil {
		if u := s.Config.Get().Config.PublicURL; u != "" {
			return strings.TrimRight(u, "/")
		}
	}
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// POST /api/config/secrets-key/export answers the secrets key as a text file
// to download. It needs {"confirm": true} and a request from a page of this
// host, the re-authentication of the person asking (a local account's current
// password in currentPassword, a provider administrator's sign-in within 15
// minutes), writes an audit row and the durable backup state (neither holds the
// key), is limited to three an hour and is never cached or logged.
func (s *Server) secretsKeyExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		configError(w, http.StatusMethodNotAllowed, "use POST", nil)
		return
	}
	if !s.configReady(w) {
		return
	}
	if s.authOff() {
		configError(w, http.StatusForbidden, noExportWithoutSignIn, nil)
		return
	}
	if !s.sameOrigin(r) {
		configError(w, http.StatusForbidden, "the request must come from this Panopticon's own page", nil)
		return
	}
	var in struct {
		Confirm bool `json:"confirm"`
		// CurrentPassword is the password of a local or environment account
		// signed in with a session; an HTTP basic request and a provider
		// administrator need none (see Authenticator.Reauth).
		CurrentPassword string `json:"currentPassword"`
	}
	if !decodeConfigBody(w, r, &in) {
		return
	}
	if !in.Confirm {
		configError(w, http.StatusBadRequest, `confirm must be true`, nil)
		return
	}
	// The key unlocks every stored secret: the person asking proves who they
	// are again, whatever the session says.
	who, ok := principalOf(r)
	if !ok {
		configError(w, http.StatusForbidden, noExportWithoutSignIn, nil)
		return
	}
	if err := s.Auth.Reauth(r, who, in.CurrentPassword); err != nil {
		configError(w, switchStatus(err), err.Error(), nil)
		return
	}
	sealer, err := s.sealer()
	switch {
	case errors.Is(err, sealing.ErrNoKey):
		configError(w, http.StatusPreconditionFailed, noSecretsKey, nil)
		return
	case err != nil:
		configError(w, http.StatusPreconditionFailed, badSecretsKey, nil)
		return
	}
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	if err := s.keyExports.seeded(func() ([]time.Time, error) {
		b, ok, err := s.ConfigStore.LastKeyBackup()
		if err != nil || !ok {
			return nil, err
		}
		return b.Recent, nil
	}); err != nil {
		configError(w, http.StatusServiceUnavailable, "the earlier key backups could not be read, so the key was not released; try again", nil)
		return
	}
	if wait, ok := s.keyExports.allow(now); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		configError(w, http.StatusTooManyRequests, "the key was exported too often; try again later", nil)
		return
	}
	if err := s.ConfigStore.RecordKeyBackup(actor.From(r.Context()), configVia, sealer.KeyID(), now); err != nil {
		s.keyExports.release(now)
		configError(w, http.StatusInternalServerError, "the export could not be audited, so the key was not released", nil)
		return
	}
	id := sealer.KeyID()
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="panopticon-secrets-key-%s.txt"`, id))
	fmt.Fprintf(w, "Panopticon secrets key backup\n\nKey id: %s\nInstance: %s\nCreated: %s\n\nKey:\n%s\n\nRestore: set %s in the environment of Panopticon to the key above and restart.\nStored secrets open again when the key id matches.\n\nAnyone with this file can read every stored secret. Keep it in a password manager.\n",
		id, s.instanceURL(r), now.UTC().Format(time.RFC3339), s.getenv(sealing.KeyEnv), sealing.KeyEnv)
}
