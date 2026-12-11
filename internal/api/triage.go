package api

import (
	"errors"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/triage"
)

// askTriage is the issue page's "Ask the agent": it records a triage
// request with an optional question and answers 202 with the issue.
func (s *Server) askTriage(w http.ResponseWriter, r *http.Request) {
	if s.noEngine(w) {
		return
	}
	id, ok := s.pathIssue(w, r)
	if !ok {
		return
	}
	var body struct {
		Question string `json:"question"`
	}
	if r.ContentLength != 0 && !decodeBody(w, r, &body) {
		return
	}
	if len(body.Question) > 2000 {
		badRequest(w, "question: at most 2000 characters")
		return
	}
	if s.Triage == nil {
		writeStatus(w, http.StatusServiceUnavailable, triage.ErrNoTargets.Error())
		return
	}
	err := s.Triage.Ask(id, body.Question, "me")
	var soon triage.TooSoonError
	switch {
	case err == nil:
	case errors.As(err, &soon):
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(soon.RetryAfter.Seconds()))))
		writeStatus(w, http.StatusTooManyRequests, err.Error())
		return
	case errors.Is(err, triage.ErrNoTargets):
		writeStatus(w, http.StatusServiceUnavailable, err.Error())
		return
	case errors.Is(err, triage.ErrBusy), errors.Is(err, triage.ErrOff):
		writeStatus(w, http.StatusConflict, err.Error())
		return
	default:
		writeErr(w, err)
		return
	}
	s.ackOnDecision(id)
	p, err := s.Engine.Issue(id)
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusAccepted)
	writeJSONBody(w, s.withLight(p))
}

var agentName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// addAgentNote records an agent's answer that arrives after the request,
// from a webhook or MQTT receiver: an agent_note event by who.
func (s *Server) addAgentNote(w http.ResponseWriter, r *http.Request) {
	if s.noEngine(w) {
		return
	}
	id, ok := s.pathIssue(w, r)
	if !ok {
		return
	}
	var body struct {
		Who  string `json:"who"`
		Text string `json:"text"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	body.Text = strings.TrimSpace(body.Text)
	if body.Who == "" {
		body.Who = "agent"
	}
	if !agentName.MatchString(body.Who) || body.Who == "core" || body.Who == "me" || body.Who == "vault" {
		badRequest(w, "who: the agent's name, lowercase letters, digits, - and _, not core, me or vault")
		return
	}
	if body.Text == "" || len(body.Text) > 8000 {
		badRequest(w, "text: 1 to 8000 characters")
		return
	}
	if err := s.Engine.AddNote(id, engine.EvAgentNote, body.Who, triage.StripSecrets(body.Text)); err != nil {
		writeErr(w, err)
		return
	}
	p, err := s.Engine.Issue(id)
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
	writeJSONBody(w, p)
}

func (s *Server) triageState(w http.ResponseWriter, r *http.Request) {
	if s.Demo && (s.Triage == nil || len(s.Triage.State().Targets) == 0) {
		writeJSON(w, triage.State{Targets: []string{"claudecode", "claudeapi"}, MinInterval: "5m0s", Running: []int64{42}})
		return
	}
	if s.Triage == nil {
		writeJSON(w, triage.State{Targets: []string{}, Running: []int64{}})
		return
	}
	writeJSON(w, s.Triage.State())
}

func writeStatus(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	writeJSONBody(w, map[string]string{"error": msg})
}
