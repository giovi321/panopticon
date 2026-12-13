package api

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/store"
)

const (
	sourceEnvironment = "environment"
	envIDPrefix       = "env:"
	envReadOnly       = "Environment users are changed in the environment, not here"
	generatedLen      = 20
)

// userOut is an account as the API shows it. It has no hash field: a password
// hash never leaves the server. Password is set only in the answer to the
// request that created or reset it, and is never stored in readable form.
type userOut struct {
	ID                 string `json:"id"`
	Username           string `json:"username"`
	Source             string `json:"source"` // local, oidc or environment
	Role               string `json:"role"`
	Disabled           bool   `json:"disabled"`
	MustChangePassword bool   `json:"mustChangePassword"`
	Locked             bool   `json:"locked"`
	LockedUntil        string `json:"lockedUntil,omitempty"`
	ReadOnly           bool   `json:"readOnly"`
	HasPassword        bool   `json:"hasPassword"`
	CreatedAt          string `json:"createdAt,omitempty"`
	CreatedBy          string `json:"createdBy,omitempty"`
	PasswordChangedAt  string `json:"passwordChangedAt,omitempty"`
	LastSignInAt       string `json:"lastSignInAt,omitempty"`
	LastSignInMethod   string `json:"lastSignInMethod,omitempty"`
	Password           string `json:"password,omitempty"`
}

func userView(u store.User, now time.Time) userOut {
	o := userOut{
		ID: strconv.FormatInt(u.ID, 10), Username: u.Username, Source: u.Source, Role: u.Role, Disabled: u.Disabled,
		MustChangePassword: u.MustChangePassword, HasPassword: u.Source == "local" && u.PasswordHash != "",
		CreatedAt: fmtTime(u.CreatedAt), CreatedBy: u.CreatedBy, PasswordChangedAt: fmtTime(u.PasswordChangedAt),
		LastSignInAt: fmtTime(u.LastSignInAt), LastSignInMethod: u.LastSignInMethod,
	}
	if u.LockedUntil.After(now) {
		o.Locked, o.LockedUntil = true, fmtTime(u.LockedUntil)
	}
	return o
}

func envUserView(name string) userOut {
	return userOut{ID: envIDPrefix + name, Username: name, Source: sourceEnvironment, Role: "admin", ReadOnly: true}
}

// accountsOff answers 503 when there is no user store or no authenticator.
func (s *Server) accountsOff(w http.ResponseWriter) bool {
	if s.Accounts == nil || s.Auth == nil {
		writeStatus(w, http.StatusServiceUnavailable, "accounts are off")
		return true
	}
	return false
}

func (s *Server) accountRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/me", s.me)
	mux.HandleFunc("POST /api/me/password", s.mePassword)
	mux.HandleFunc("GET /api/me/sessions", s.meSessions)
	mux.HandleFunc("DELETE /api/me/sessions/{id}", s.meSessionEnd)
	mux.HandleFunc("POST /api/me/sessions/revoke-all", s.meSessionsRevokeAll)
	mux.HandleFunc("GET /api/users", s.usersList)
	mux.HandleFunc("POST /api/users", s.usersCreate)
	mux.HandleFunc("PATCH /api/users/{id}", s.usersPatch)
	mux.HandleFunc("DELETE /api/users/{id}", s.usersDelete)
	mux.HandleFunc("POST /api/users/{id}/reset-password", s.usersResetPassword)
	mux.HandleFunc("POST /api/users/{id}/revoke-sessions", s.usersRevokeSessions)
	mux.HandleFunc("GET /api/auth/events", s.authEvents)
}

// auditAccount writes an account event with the administrator as actor.
func (s *Server) auditAccount(r *http.Request, actor auth.Principal, event, subject, detail string) {
	s.Auth.Audit(store.AuthEvent{Event: event, Actor: actor.Name, Subject: subject, Method: actor.Method,
		Remote: s.Auth.Remote(r), Outcome: "ok", Detail: detail})
}

func (s *Server) usersList(w http.ResponseWriter, r *http.Request) {
	if s.accountsOff(w) {
		return
	}
	us, err := s.Accounts.Users()
	if err != nil {
		writeErr(w, err)
		return
	}
	now := time.Now()
	out := make([]userOut, 0, len(us)+len(s.Auth.EnvUsers()))
	for _, u := range us {
		out = append(out, userView(u, now))
	}
	for _, n := range s.Auth.EnvUsers() {
		out = append(out, envUserView(n))
	}
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Username) < strings.ToLower(out[j].Username) })
	writeJSON(w, out)
}

// target reads {id} and loads the database user. An environment user, which
// has no row, is refused with its own message.
func (s *Server) target(w http.ResponseWriter, r *http.Request) (store.User, bool) {
	raw := r.PathValue("id")
	if strings.HasPrefix(raw, envIDPrefix) {
		writeStatus(w, http.StatusConflict, envReadOnly)
		return store.User{}, false
	}
	id, ok := pathID(w, r)
	if !ok {
		return store.User{}, false
	}
	us, err := s.Accounts.Users()
	if err != nil {
		writeErr(w, err)
		return store.User{}, false
	}
	for _, u := range us {
		if u.ID == id {
			return u, true
		}
	}
	writeStatus(w, http.StatusNotFound, "no such user")
	return store.User{}, false
}

func (s *Server) usersCreate(w http.ResponseWriter, r *http.Request) {
	if s.accountsOff(w) {
		return
	}
	actor, _ := principalOf(r)
	var in struct {
		Username           string `json:"username"`
		Role               string `json:"role"`
		Password           string `json:"password"`
		Generate           bool   `json:"generate"`
		MustChangePassword *bool  `json:"mustChangePassword"`
	}
	if !decodeBody(w, r, &in) {
		return
	}
	if err := auth.CheckUsername(in.Username); err != nil {
		badRequest(w, err.Error())
		return
	}
	switch in.Role {
	case "":
		in.Role = "viewer"
	case "admin", "viewer":
	default:
		badRequest(w, "role must be admin or viewer")
		return
	}
	pw := in.Password
	switch {
	case in.Generate && pw != "":
		badRequest(w, "give a password or ask for one to be generated, not both")
		return
	case in.Generate:
		pw = auth.Generate()
	case pw == "":
		badRequest(w, "give a password or ask for one to be generated")
		return
	}
	if err := auth.CheckRules(in.Username, pw); err != nil {
		badRequest(w, "Password: "+err.Error())
		return
	}
	if s.Auth.IsEnvUser(in.Username) {
		writeStatus(w, http.StatusConflict, "That name belongs to an environment user")
		return
	}
	hash, err := auth.Hash(pw)
	if err != nil {
		writeErr(w, err)
		return
	}
	must := in.Generate
	if in.MustChangePassword != nil {
		must = *in.MustChangePassword
	}
	now := time.Now()
	id, err := s.Accounts.CreateUser(store.User{Username: in.Username, Source: "local", PasswordHash: hash, Role: in.Role,
		MustChangePassword: must, CreatedAt: now, CreatedBy: actor.Name, PasswordChangedAt: now})
	if errors.Is(err, store.ErrUserExists) {
		writeStatus(w, http.StatusConflict, "That username is taken")
		return
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	s.auditAccount(r, actor, auth.EventUserAdded, in.Username, "role "+in.Role)
	u := store.User{ID: id, Username: in.Username, Source: "local", PasswordHash: hash, Role: in.Role, MustChangePassword: must,
		CreatedAt: now, CreatedBy: actor.Name, PasswordChangedAt: now}
	out := userView(u, now)
	if in.Generate {
		out.Password = pw
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSONCode(w, http.StatusCreated, out)
}

func (s *Server) usersPatch(w http.ResponseWriter, r *http.Request) {
	if s.accountsOff(w) {
		return
	}
	actor, _ := principalOf(r)
	t, ok := s.target(w, r)
	if !ok {
		return
	}
	var in struct {
		Role     *string `json:"role"`
		Disabled *bool   `json:"disabled"`
		Unlock   bool    `json:"unlock"`
	}
	if !decodeBody(w, r, &in) {
		return
	}
	if in.Role != nil && *in.Role != "admin" && *in.Role != "viewer" {
		badRequest(w, "role must be admin or viewer")
		return
	}
	demote := in.Role != nil && *in.Role == "viewer" && t.Role == "admin"
	roleChange := in.Role != nil && *in.Role != t.Role
	disable := in.Disabled != nil && *in.Disabled && !t.Disabled
	enable := in.Disabled != nil && !*in.Disabled && t.Disabled
	if demote || disable {
		counts, err := s.Auth.AdminCounts()
		if err != nil {
			writeErr(w, err)
			return
		}
		for _, c := range []struct {
			on     bool
			change auth.AdminChange
		}{{demote, auth.ChangeDemote}, {disable, auth.ChangeDisable}} {
			if !c.on {
				continue
			}
			if err := auth.CheckLastAdmin(counts, t, c.change); err != nil {
				writeStatus(w, http.StatusConflict, err.Error())
				return
			}
		}
	}
	patch := store.UserPatch{Role: nil, Disabled: nil}
	if roleChange {
		patch.Role = in.Role
	}
	if disable || enable {
		patch.Disabled = in.Disabled
	}
	if in.Unlock {
		zero, none := 0, time.Time{}
		patch.FailedCount, patch.LockedUntil = &zero, &none
	}
	if err := s.Accounts.UpdateUser(t.ID, patch); err != nil {
		if errors.Is(err, store.ErrNoUser) {
			writeStatus(w, http.StatusNotFound, "no such user")
			return
		}
		writeErr(w, err)
		return
	}
	if roleChange || disable {
		if _, err := s.Accounts.RevokeSessions(t.Username, t.Source, ""); err != nil {
			writeErr(w, err)
			return
		}
	}
	if roleChange {
		s.auditAccount(r, actor, auth.EventUserRole, t.Username, t.Role+" to "+*in.Role)
	}
	switch {
	case disable:
		s.auditAccount(r, actor, auth.EventUserDisabled, t.Username, "")
	case enable:
		s.auditAccount(r, actor, auth.EventUserEnabled, t.Username, "")
	}
	if in.Unlock {
		s.auditAccount(r, actor, auth.EventUserUnlocked, t.Username, "")
	}
	us, err := s.Accounts.Users()
	if err != nil {
		writeErr(w, err)
		return
	}
	for _, u := range us {
		if u.ID == t.ID {
			writeJSON(w, userView(u, time.Now()))
			return
		}
	}
	writeStatus(w, http.StatusNotFound, "no such user")
}

func (s *Server) usersDelete(w http.ResponseWriter, r *http.Request) {
	if s.accountsOff(w) {
		return
	}
	actor, _ := principalOf(r)
	t, ok := s.target(w, r)
	if !ok {
		return
	}
	counts, err := s.Auth.AdminCounts()
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := auth.CheckLastAdmin(counts, t, auth.ChangeDelete); err != nil {
		writeStatus(w, http.StatusConflict, err.Error())
		return
	}
	// The store ends the user's sessions in the same transaction.
	if err := s.Accounts.DeleteUser(t.ID); err != nil {
		if errors.Is(err, store.ErrNoUser) {
			writeStatus(w, http.StatusNotFound, "no such user")
			return
		}
		writeErr(w, err)
		return
	}
	s.auditAccount(r, actor, auth.EventUserDeleted, t.Username, "role "+t.Role)
	writeJSON(w, map[string]bool{"deleted": true})
}

func (s *Server) usersResetPassword(w http.ResponseWriter, r *http.Request) {
	if s.accountsOff(w) {
		return
	}
	actor, _ := principalOf(r)
	t, ok := s.target(w, r)
	if !ok {
		return
	}
	if t.Source != "local" {
		badRequest(w, "this account signs in at the identity provider and has no password here")
		return
	}
	pw := auth.Generate()
	if len(pw) != generatedLen {
		writeStatus(w, http.StatusInternalServerError, fmt.Sprintf("generated a password of %d characters", len(pw)))
		return
	}
	hash, err := auth.Hash(pw)
	if err != nil {
		writeErr(w, err)
		return
	}
	now, must := time.Now(), true
	zero, none := 0, time.Time{}
	if err := s.Accounts.UpdateUser(t.ID, store.UserPatch{PasswordHash: &hash, PasswordChangedAt: &now, MustChangePassword: &must,
		FailedCount: &zero, LockedUntil: &none}); err != nil {
		if errors.Is(err, store.ErrNoUser) {
			writeStatus(w, http.StatusNotFound, "no such user")
			return
		}
		writeErr(w, err)
		return
	}
	if _, err := s.Accounts.RevokeSessions(t.Username, t.Source, ""); err != nil {
		writeErr(w, err)
		return
	}
	s.auditAccount(r, actor, auth.EventPasswordReset, t.Username, "")
	t.PasswordHash, t.MustChangePassword, t.PasswordChangedAt, t.FailedCount, t.LockedUntil = hash, true, now, 0, time.Time{}
	out := userView(t, now)
	out.Password = pw
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, out)
}

func (s *Server) usersRevokeSessions(w http.ResponseWriter, r *http.Request) {
	if s.accountsOff(w) {
		return
	}
	actor, _ := principalOf(r)
	t, ok := s.target(w, r)
	if !ok {
		return
	}
	n, err := s.Accounts.RevokeSessions(t.Username, t.Source, "")
	if err != nil {
		writeErr(w, err)
		return
	}
	s.auditAccount(r, actor, auth.EventSessionsRevoked, t.Username, fmt.Sprintf("%d sessions ended", n))
	writeJSON(w, map[string]int{"revoked": n})
}

// authEventOut is a row of the sign-in audit log.
type authEventOut struct {
	ID      int64  `json:"id"`
	At      string `json:"at"`
	Event   string `json:"event"`
	Actor   string `json:"actor,omitempty"`
	Subject string `json:"subject,omitempty"`
	Method  string `json:"method,omitempty"`
	Remote  string `json:"remote,omitempty"`
	Outcome string `json:"outcome"`
	Detail  string `json:"detail,omitempty"`
}

const (
	eventsDefault = 100
	eventsMax     = 500
)

// authEvents lists the sign-in audit log, newest first. next is the id to
// pass as before for the following page, 0 on the last one.
func (s *Server) authEvents(w http.ResponseWriter, r *http.Request) {
	if s.accountsOff(w) {
		return
	}
	q := r.URL.Query()
	f := store.AuthEventFilter{User: q.Get("user"), Event: q.Get("event"), Limit: eventsDefault}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			badRequest(w, "limit must be a positive number")
			return
		}
		f.Limit = min(n, eventsMax)
	}
	if v := q.Get("before"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			badRequest(w, "before must be an event id")
			return
		}
		f.Before = n
	}
	want := f.Limit
	f.Limit = want + 1
	evs, err := s.Accounts.AuthEvents(f)
	if err != nil {
		writeErr(w, err)
		return
	}
	var next int64
	if len(evs) > want {
		evs = evs[:want]
		next = evs[len(evs)-1].ID
	}
	out := make([]authEventOut, 0, len(evs))
	for _, e := range evs {
		out = append(out, authEventOut{ID: e.ID, At: fmtTime(e.At), Event: e.Event, Actor: e.Actor, Subject: e.Subject,
			Method: e.Method, Remote: e.Remote, Outcome: e.Outcome, Detail: e.Detail})
	}
	writeJSON(w, map[string]any{"events": out, "next": next})
}
