package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/giovi321/panopticon/internal/tracker"
)

// issueNumberReserve is POST /api/issue-numbers: it reserves the next vault
// issue number for the signed-in user.
func (s *Server) issueNumberReserve(w http.ResponseWriter, r *http.Request) {
	if s.Reserve == nil {
		writeJSONCode(w, http.StatusServiceUnavailable, map[string]string{"error": "the vault channel is off"})
		return
	}
	actor := who(r)
	if actor == "" {
		writeJSONCode(w, http.StatusUnauthorized, map[string]string{"error": "sign in to reserve a number"})
		return
	}
	var in struct {
		Seen *int `json:"seen"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil {
		badRequest(w, "body: "+err.Error())
		return
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			badRequest(w, "body: "+err.Error())
			return
		}
	}
	seen := 0
	if in.Seen != nil {
		seen = *in.Seen
	}
	if seen < 0 || seen > tracker.MaxSeen {
		badRequest(w, fmt.Sprintf("seen must be between 0 and %d", tracker.MaxSeen))
		return
	}
	res, err := s.Reserve(actor, seen)
	if err != nil {
		writeJSONCode(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, res)
}
