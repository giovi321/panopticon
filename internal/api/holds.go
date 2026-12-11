package api

import (
	"net/http"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
)

// noHolds answers 503 when there is no engine to hold nodes in.
func (s *Server) noHolds(w http.ResponseWriter) bool {
	if s.Engine == nil {
		writeJSONCode(w, http.StatusServiceUnavailable, map[string]string{"error": "holds are off"})
		return true
	}
	return false
}

func (s *Server) holdsList(w http.ResponseWriter, r *http.Request) {
	if s.noHolds(w) {
		return
	}
	writeJSON(w, s.Engine.Holds())
}

type holdBody struct {
	Until *string `json:"until"`
	Note  string  `json:"note"`
}

func (s *Server) holdPut(w http.ResponseWriter, r *http.Request) {
	if s.noHolds(w) {
		return
	}
	var in holdBody
	if !decodeBody(w, r, &in) {
		return
	}
	if in.Until == nil || *in.Until == "" {
		badRequest(w, "until is required")
		return
	}
	until, err := time.Parse(time.RFC3339, *in.Until)
	if err != nil {
		badRequest(w, "until must be an RFC 3339 time")
		return
	}
	h, err := s.Engine.SetHold(r.PathValue("node"), until, in.Note, who(r), engine.HoldSourceWeb)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, h)
}

func (s *Server) holdDelete(w http.ResponseWriter, r *http.Request) {
	if s.noHolds(w) {
		return
	}
	if err := s.Engine.EndHold(r.PathValue("node"), who(r)); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
