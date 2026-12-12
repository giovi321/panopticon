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
	// keyExportAudit is the audit key of a key backup. The row says who and
	// when, never the key.
	keyExportAudit = "secrets-key-export"
	// exportsPerHour is how many key exports one instance answers in an hour.
	exportsPerHour = 3
	exportWindow   = time.Hour
)

// exportLimiter allows exportsPerHour exports in any window of an hour.
type exportLimiter struct {
	mu   sync.Mutex
	done []time.Time
}

// allow records an export at now and answers true, or answers false with the
// time to wait until the oldest export leaves the window.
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

type keyBackup struct {
	At    string `json:"at"`
	Actor string `json:"actor"`
}

type secretsKeyState struct {
	Set        bool       `json:"set"`
	KeyID      string     `json:"keyId,omitempty"`
	Reason     string     `json:"reason,omitempty"`
	LastBackup *keyBackup `json:"lastBackup,omitempty"`
}

// secretsKeyState says whether a key is set, its id and the last backup from
// the audit. The key itself is never part of it.
func (s *Server) secretsKeyState(sealer *sealing.Sealer, keyErr error) secretsKeyState {
	out := secretsKeyState{Set: keyErr == nil && sealer != nil, Reason: secretsReason(keyErr)}
	if out.Set {
		out.KeyID = sealer.KeyID()
	}
	if row, ok, err := s.ConfigStore.LastSettingsAudit(keyExportAudit); err == nil && ok {
		out.LastBackup = &keyBackup{At: row.At.UTC().Format(time.RFC3339), Actor: row.Actor}
	}
	return out
}

// sameOrigin says whether the request comes from a page of this host: its
// Origin, or when it has none its Referer, must name the request's host.
func sameOrigin(r *http.Request) bool {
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
	return strings.EqualFold(u.Host, r.Host)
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
// host, writes an audit row without the key, is limited to three an hour and
// is never cached or logged.
func (s *Server) secretsKeyExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		configError(w, http.StatusMethodNotAllowed, "use POST", nil)
		return
	}
	if !s.configReady(w) {
		return
	}
	if !sameOrigin(r) {
		configError(w, http.StatusForbidden, "the request must come from this Panopticon's own page", nil)
		return
	}
	var in struct {
		Confirm bool `json:"confirm"`
	}
	if !decodeConfigBody(w, r, &in) {
		return
	}
	if !in.Confirm {
		configError(w, http.StatusBadRequest, `confirm must be true`, nil)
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
	if wait, ok := s.keyExports.allow(now); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		configError(w, http.StatusTooManyRequests, "the key was exported too often; try again later", nil)
		return
	}
	if err := s.ConfigStore.AddSettingsAudit(keyExportAudit, actor.From(r.Context()), configVia, "exported"); err != nil {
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
