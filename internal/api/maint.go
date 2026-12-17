package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/maint"
)

func (s *Server) noMaint(w http.ResponseWriter) bool {
	if s.Maint == nil {
		http.Error(w, "maintenance windows are off", http.StatusServiceUnavailable)
		return true
	}
	return false
}

func who(r *http.Request) string {
	if u := auth.UserFrom(r.Context()); u != nil && u.Name != "" {
		return u.Name
	}
	return ""
}

func (s *Server) maintList(w http.ResponseWriter, r *http.Request) {
	if s.noMaint(w) {
		return
	}
	a := r.URL.Query().Get("active")
	writeJSON(w, s.Maint.List(a == "1" || a == "true"))
}

// MaintenanceWindows lists the maintenance windows (only the active ones
// when active is set), or returns the one with that id when id is above 0;
// the MCP tool list_maintenance_windows calls it.
func (s *Server) MaintenanceWindows(id int64, active bool) (any, error) {
	if s.Maint == nil {
		return nil, unavailable("maintenance windows are off")
	}
	if id > 0 {
		return s.Maint.Get(id)
	}
	return s.Maint.List(active), nil
}

func (s *Server) maintGet(w http.ResponseWriter, r *http.Request) {
	if s.noMaint(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	win, err := s.Maint.Get(id)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, win)
}

func (s *Server) maintCreate(w http.ResponseWriter, r *http.Request) {
	if s.noMaint(w) {
		return
	}
	var in maint.Input
	if !decodeBody(w, r, &in) {
		return
	}
	win, err := s.Maint.Create(in, who(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(win)
}

func (s *Server) maintPatch(w http.ResponseWriter, r *http.Request) {
	if s.noMaint(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in maint.Input
	if !decodeBody(w, r, &in) {
		return
	}
	win, err := s.Maint.Patch(id, in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, win)
}

func (s *Server) maintEnd(w http.ResponseWriter, r *http.Request) {
	if s.noMaint(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	win, err := s.Maint.End(id)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, win)
}

type switchBody struct {
	On     *bool  `json:"on"`
	Reason string `json:"reason"`
}

func (s *Server) maintSwitch(w http.ResponseWriter, r *http.Request) {
	if s.noMaint(w) {
		return
	}
	var body switchBody
	if !decodeBody(w, r, &body) {
		return
	}
	if body.On == nil {
		badRequest(w, "on is required: true opens the maintenance window, false ends it")
		return
	}
	by := who(r)
	if by == "" {
		by = "switch"
	}
	ws, created, err := s.Maint.Switch(*body.On, body.Reason, by)
	if err != nil {
		writeErr(w, err)
		return
	}
	out := struct {
		On      bool           `json:"on"`
		Created bool           `json:"created"`
		Windows []maint.Window `json:"windows"`
	}{On: *body.On, Created: created, Windows: ws}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if created {
		w.WriteHeader(http.StatusCreated)
	}
	json.NewEncoder(w).Encode(out)
}

// isPushPath reports POST /api/integrations/{id}/push.
func isPushPath(r *http.Request) bool {
	if r.Method != http.MethodPost {
		return false
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/api/integrations/")
	if !ok {
		return false
	}
	id, ok := strings.CutSuffix(rest, "/push")
	return ok && id != "" && !strings.Contains(id, "/")
}

// switchWithToken lets an ingest sender's bearer token reach the switch
// endpoint, so Home Assistant's rest_command needs no user password, and
// GET /metrics, so a Prometheus scraper can use `authorization`. A
// request without a bearer token goes through the normal sign-in. The same
// token reaches POST /api/integrations/{id}/push, the push contract.
func (s *Server) switchWithToken(mux, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !(r.URL.Path == "/api/maintenance/switch" || (r.URL.Path == "/metrics" && r.Method == http.MethodGet) || isPushPath(r)) || s.SwitchSender == nil ||
			!strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			next.ServeHTTP(w, r)
			return
		}
		name, ok := s.SwitchSender(r)
		if !ok {
			w.Header().Set("WWW-Authenticate", `Bearer realm="panopticon"`)
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprintln(w, `{"error":"missing or unknown bearer token"}`)
			return
		}
		mux.ServeHTTP(w, r.WithContext(auth.WithUser(r.Context(), &auth.User{Name: "sender:" + name, Method: "token"})))
	})
}
