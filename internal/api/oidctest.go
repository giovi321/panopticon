package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/settings"
)

// testSecretKey is the draft key that carries a client secret typed on the
// page and not saved yet. The registry's own secret key is never part of a
// draft.
const testSecretKey = "auth.oidc.client_secret"

func (s *Server) authRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/auth/oidc/test", s.oidcTestStart)
	mux.HandleFunc("GET /api/auth/oidc/test/{id}", s.oidcTestStatus)
}

// POST /api/auth/oidc/test starts a provider test with draft values: the keys
// of the sign-in page (auth.oidc.issuer and so on) laid over the running
// settings, and optionally auth.oidc.client_secret for a secret not saved yet.
// It answers {id, url}: the page opens url in a new tab, and the provider
// sends that tab back to /auth/callback, which records the result and creates
// no session. The result is bound to these values: saving other values needs
// another test.
func (s *Server) oidcTestStart(w http.ResponseWriter, r *http.Request) {
	if !s.configReady(w) {
		return
	}
	if s.authOff() {
		configError(w, http.StatusConflict, modeWhileOff, nil)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	var draft map[string]json.RawMessage
	if err != nil || json.Unmarshal(body, &draft) != nil || draft == nil {
		configError(w, http.StatusBadRequest, "body must be a JSON object of sign-in values", nil)
		return
	}
	secret := ""
	if raw, ok := draft[testSecretKey]; ok {
		if json.Unmarshal(raw, &secret) != nil {
			configError(w, http.StatusBadRequest, testSecretKey+" must be a string", nil)
			return
		}
		delete(draft, testSecretKey)
	}
	// The mode is not part of a test: only the provider values are.
	delete(draft, "auth.mode")
	cur := s.Config.Get()
	next, err := settings.Candidate(*cur, "sign-in", draft)
	var blocked settings.ErrNotEditable
	switch {
	case errors.As(err, &blocked):
		configError(w, http.StatusConflict, err.Error(), blocked.Keys)
		return
	case err != nil:
		configError(w, http.StatusBadRequest, err.Error(), nil)
		return
	}
	e := auth.EffectiveOf(next.Config.Auth, next.Config.PublicURL)
	if e.OIDC == nil {
		configError(w, http.StatusBadRequest, "the provider values are not set", nil)
		return
	}
	if secret != "" {
		e.OIDC.ClientSecret = secret
	}
	e.Mode = "oidc"
	if err := e.Validate(); err != nil {
		configError(w, http.StatusBadRequest, err.Error(), nil)
		return
	}
	who, _ := principalOf(r)
	id, url, err := s.Auth.StartOIDCTest(w, r, *e.OIDC, who.Name)
	if err != nil {
		configError(w, http.StatusBadRequest, err.Error(), nil)
		return
	}
	writeJSON(w, map[string]string{"id": id, "url": url})
}

// GET /api/auth/oidc/test/{id} reports a test: whether the provider has
// answered, who signed in, their groups, whether allowed_groups lets them in
// and the role they would get. An unknown id, or one older than 10 minutes, is
// a 404.
func (s *Server) oidcTestStatus(w http.ResponseWriter, r *http.Request) {
	if s.Auth == nil {
		configError(w, http.StatusServiceUnavailable, "sign-in is off", nil)
		return
	}
	st, ok := s.Auth.TestStatus(r.PathValue("id"))
	if who, _ := principalOf(r); ok && st.By != who.Name {
		ok = false // another administrator's test
	}
	if !ok {
		configError(w, http.StatusNotFound, "unknown or expired test", nil)
		return
	}
	groups := st.Groups
	if groups == nil {
		groups = []string{}
	}
	out := map[string]any{"done": st.Done, "username": st.Username, "groups": groups, "allowed": st.Allowed, "role": st.Role}
	if st.Error != "" {
		out["error"] = st.Error
	}
	writeJSON(w, out)
}
