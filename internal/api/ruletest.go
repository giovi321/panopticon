package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/giovi321/panopticon/internal/ruleops"
	"github.com/giovi321/panopticon/internal/ruletest"
)

// ruleTestBody is the optional body of a rule test: ruleops.TestRequest.
type ruleTestBody = ruleops.TestRequest

// testRuleByID tests a stored rule, or the edited version sent in the body.
func (s *Server) testRuleByID(w http.ResponseWriter, r *http.Request) {
	if s.noEngine(w) || s.noRuleTest(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	body, ok := s.ruleTestBody(w, r)
	if !ok {
		return
	}
	res, err := s.ruleOps().TestStored(r.Context(), id, body)
	s.writeRuleTest(w, res, err)
}

// testRule tests a rule that is not saved yet; the body must carry it.
func (s *Server) testRule(w http.ResponseWriter, r *http.Request) {
	if s.noEngine(w) || s.noRuleTest(w) {
		return
	}
	body, ok := s.ruleTestBody(w, r)
	if !ok {
		return
	}
	res, err := s.ruleOps().TestDraft(r.Context(), body)
	s.writeRuleTest(w, res, err)
}

func (s *Server) noRuleTest(w http.ResponseWriter) bool {
	if !s.RuleTest.Available() {
		http.Error(w, ruleops.ErrNoTests.Error(), http.StatusServiceUnavailable)
		return true
	}
	return false
}

func (s *Server) ruleTestBody(w http.ResponseWriter, r *http.Request) (ruleTestBody, bool) {
	var b ruleTestBody
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil {
		badRequest(w, "body: "+err.Error())
		return b, false
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := ruleops.DecodeRule(raw, &b); err != nil {
			badRequest(w, "body: "+err.Error())
			return b, false
		}
	}
	return b, true
}

func (s *Server) writeRuleTest(w http.ResponseWriter, res ruletest.Result, err error) {
	switch {
	case errors.Is(err, ruleops.ErrNoTests):
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
	case errors.Is(err, ruleops.ErrBusy):
		http.Error(w, err.Error(), http.StatusTooManyRequests)
	case errors.Is(err, context.DeadlineExceeded):
		http.Error(w, "the test took longer than 2 minutes; narrow the selector", http.StatusGatewayTimeout)
	case err != nil:
		writeErr(w, err)
	default:
		writeJSON(w, res)
	}
}

// historySources lists the configured history sources in the order they
// are asked, for the source picker.
func (s *Server) historySources(w http.ResponseWriter, r *http.Request) {
	out := struct {
		Enabled bool     `json:"enabled"`
		Order   []string `json:"order"`
	}{Order: []string{}}
	if s.RuleTest != nil && s.RuleTest.Fetch != nil {
		out.Order = s.RuleTest.Fetch.Configured()
		out.Enabled = len(out.Order) > 0
	}
	writeJSON(w, out)
}
