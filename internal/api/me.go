package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/store"
)

// meOut is the signed-in identity. ProxyWarning is set for administrators
// only: forwarded headers arrive from one address and auth.trusted_proxies is
// empty, so every client looks like the proxy.
type meOut struct {
	Name               string   `json:"name"`
	Method             string   `json:"method"`
	Groups             []string `json:"groups,omitempty"`
	Role               string   `json:"role"`
	MustChangePassword bool     `json:"mustChangePassword"`
	CanChangePassword  bool     `json:"canChangePassword"`
	Mode               string   `json:"mode"`
	ProxyWarning       *bool    `json:"proxyWarning,omitempty"`
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFrom(r.Context())
	if u == nil {
		writeJSON(w, nil)
		return
	}
	out := meOut{Name: u.Name, Method: u.Method, Groups: u.Groups, Mode: "none"}
	if p, ok := principalOf(r); ok {
		out.Role, out.MustChangePassword = p.Role, p.MustChangePassword
		out.CanChangePassword = s.Accounts != nil && p.Method == "local" && p.SessionHash != ""
	}
	if s.Auth != nil {
		out.Mode = s.Auth.Mode()
		if out.Role == "admin" {
			warn := s.Auth.ProxyWarning()
			out.ProxyWarning = &warn
		}
	}
	writeJSON(w, out)
}

// sessionIDLen is how much of a session's stored hash serves as its id in the
// API: enough to tell one of a person's sessions from another, and not the
// session cookie.
const sessionIDLen = 16

func sessionID(hash string) string {
	if len(hash) > sessionIDLen {
		return hash[:sessionIDLen]
	}
	return hash
}

// mePassword changes the signed-in local user's own password. It needs the
// current one, like the change form, and ends every other session of the user.
func (s *Server) mePassword(w http.ResponseWriter, r *http.Request) {
	if s.accountsOff(w) {
		return
	}
	p, ok := principalOf(r)
	if !ok || p.Method != "local" || p.SessionHash == "" {
		writeStatus(w, http.StatusForbidden, "This account has no password here: it is set in the environment or at the identity provider")
		return
	}
	var in struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if !decodeBody(w, r, &in) {
		return
	}
	// Read before the password is checked, so the write below applies only
	// while the hash is still the one that was checked.
	u, found, err := s.Accounts.UserByName(p.Name)
	if err != nil || !found {
		writeStatus(w, http.StatusNotFound, "no such user")
		return
	}
	if err := s.Auth.Reauth(r, p, in.Current); err != nil {
		// Reauth has audited the failure.
		writeStatus(w, switchStatus(err), err.Error())
		return
	}
	if in.New == in.Current {
		badRequest(w, "The new password must differ from the current one")
		return
	}
	if err := auth.CheckRules(p.Name, in.New); err != nil {
		badRequest(w, "Password: "+err.Error())
		return
	}
	hash, err := auth.Hash(in.New)
	if err != nil {
		writeErr(w, err)
		return
	}
	now, no := time.Now(), false
	if err := s.Accounts.UpdateUserIfHash(u.ID, u.PasswordHash, store.UserPatch{PasswordHash: &hash, PasswordChangedAt: &now, MustChangePassword: &no}); err != nil {
		if errors.Is(err, store.ErrHashChanged) {
			writeStatus(w, http.StatusConflict, "The password changed meanwhile. Try again")
			return
		}
		writeErr(w, err)
		return
	}
	// This session stays: the change does not raise anyone's access. Every
	// other session of the user ends.
	n, err := s.Accounts.RevokeSessions(u.Username, "local", p.SessionHash)
	if err != nil {
		writeErr(w, err)
		return
	}
	s.Auth.Audit(store.AuthEvent{Event: auth.EventPasswordChange, Actor: u.Username, Subject: u.Username, Method: "local",
		Remote: s.Auth.Remote(r), Outcome: "ok", Detail: "via api"})
	writeJSON(w, map[string]int{"sessionsEnded": n})
}

type sessionOut struct {
	ID         string `json:"id"`
	Method     string `json:"method"`
	Current    bool   `json:"current"`
	CreatedAt  string `json:"createdAt"`
	LastSeenAt string `json:"lastSeenAt"`
	ExpiresAt  string `json:"expiresAt"`
	Remote     string `json:"remote,omitempty"`
	UserAgent  string `json:"userAgent,omitempty"`
}

// ownSessions lists the live sessions of the signed-in user.
func (s *Server) ownSessions(p auth.Principal) ([]store.Session, error) {
	all, err := s.Accounts.UserSessions(p.Name, p.Method)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	var live []store.Session
	for _, x := range all {
		if !x.Revoked() && now.Before(x.ExpiresAt) {
			live = append(live, x)
		}
	}
	return live, nil
}

func (s *Server) meSessions(w http.ResponseWriter, r *http.Request) {
	if s.accountsOff(w) {
		return
	}
	p, ok := principalOf(r)
	if !ok {
		writeStatus(w, http.StatusForbidden, "no signed-in user")
		return
	}
	live, err := s.ownSessions(p)
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]sessionOut, 0, len(live))
	for _, x := range live {
		out = append(out, sessionOut{ID: sessionID(x.IDHash), Method: x.Method, Current: x.IDHash == p.SessionHash,
			CreatedAt: fmtTime(x.CreatedAt), LastSeenAt: fmtTime(x.LastSeenAt), ExpiresAt: fmtTime(x.ExpiresAt),
			Remote: x.Remote, UserAgent: x.UserAgent})
	}
	writeJSON(w, out)
}

// meSessionEnd ends one of the signed-in user's own sessions; the id of
// anybody else's is not found.
func (s *Server) meSessionEnd(w http.ResponseWriter, r *http.Request) {
	if s.accountsOff(w) {
		return
	}
	p, ok := principalOf(r)
	if !ok {
		writeStatus(w, http.StatusForbidden, "no signed-in user")
		return
	}
	live, err := s.ownSessions(p)
	if err != nil {
		writeErr(w, err)
		return
	}
	id := r.PathValue("id")
	for _, x := range live {
		if len(id) == sessionIDLen && sessionID(x.IDHash) == id {
			if _, err := s.Accounts.RevokeSession(x.IDHash); err != nil {
				writeErr(w, err)
				return
			}
			s.Auth.Audit(store.AuthEvent{Event: auth.EventSessionsRevoked, Actor: p.Name, Subject: p.Name, Method: p.Method,
				Remote: s.Auth.Remote(r), Outcome: "ok", Detail: "1 session ended"})
			writeJSON(w, map[string]bool{"revoked": true})
			return
		}
	}
	writeStatus(w, http.StatusNotFound, "no such session")
}

// meSessionsRevokeAll is "sign out everywhere": it ends every session of the
// signed-in user, the one making the request included, and clears the cookie.
func (s *Server) meSessionsRevokeAll(w http.ResponseWriter, r *http.Request) {
	if s.accountsOff(w) {
		return
	}
	p, ok := principalOf(r)
	if !ok {
		writeStatus(w, http.StatusForbidden, "no signed-in user")
		return
	}
	n, err := s.Accounts.RevokeSessions(p.Name, p.Method, "")
	if err != nil {
		writeErr(w, err)
		return
	}
	s.Auth.Audit(store.AuthEvent{Event: auth.EventSessionsRevoked, Actor: p.Name, Subject: p.Name, Method: p.Method,
		Remote: s.Auth.Remote(r), Outcome: "ok", Detail: "all ended"})
	s.Auth.ClearSessionCookies(w, r)
	writeJSON(w, map[string]any{"revoked": n, "signedOut": p.SessionHash != ""})
}
