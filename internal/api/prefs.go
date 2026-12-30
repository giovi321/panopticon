package api

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/giovi321/panopticon/internal/auth"
)

// PrefsStore keeps per-user preferences as JSON values.
type PrefsStore interface {
	Pref(user, key string) (json.RawMessage, bool, error)
	PutPref(user, key string, value json.RawMessage) error
}

// prefKeys is the allowlist of preference keys; a screen adds its own here.
var prefKeys = map[string]bool{
	"storage.physical.columns": true,
	"checks.views":             true,
	"rules.views":              true,
	"checks.open":              true,
	"rules.open":               true,
}

const prefMax = 8 << 10

func prefUser(r *http.Request) string {
	if u := auth.UserFrom(r.Context()); u != nil && u.Name != "" {
		return u.Name
	}
	return "_"
}

func (s *Server) prefsReady(w http.ResponseWriter, r *http.Request) (key string, ok bool) {
	if s.Prefs == nil {
		http.Error(w, "preferences are off", http.StatusServiceUnavailable)
		return "", false
	}
	key = r.PathValue("key")
	if !prefKeys[key] {
		http.Error(w, "unknown preference key", http.StatusNotFound)
		return "", false
	}
	return key, true
}

// GET /api/prefs/{key} answers the signed-in user's saved JSON, or 404 when
// nothing is saved yet (the page then uses its default).
func (s *Server) prefGet(w http.ResponseWriter, r *http.Request) {
	key, ok := s.prefsReady(w, r)
	if !ok {
		return
	}
	v, found, err := s.Prefs.Pref(prefUser(r), key)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if !found {
		http.Error(w, "no saved value", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(v)
}

// PUT /api/prefs/{key} saves the request body, which must be JSON of at
// most 8 KiB, for the signed-in user.
func (s *Server) prefPut(w http.ResponseWriter, r *http.Request) {
	key, ok := s.prefsReady(w, r)
	if !ok {
		return
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, prefMax))
	if err != nil {
		http.Error(w, "body larger than 8 KiB or unreadable", http.StatusRequestEntityTooLarge)
		return
	}
	if !json.Valid(b) {
		badRequest(w, "body is not valid JSON")
		return
	}
	if err := s.Prefs.PutPref(prefUser(r), key, b); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
