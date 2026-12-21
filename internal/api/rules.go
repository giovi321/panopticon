package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/giovi321/panopticon/internal/dashboard"
	"github.com/giovi321/panopticon/internal/demo"
	"github.com/giovi321/panopticon/internal/docker"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/ruleops"
	"github.com/giovi321/panopticon/internal/topo"
)

func writeErr(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	var off unavailableError
	switch {
	case errors.As(err, &off):
		code = http.StatusServiceUnavailable
	case errors.Is(err, engine.ErrInvalid), errors.Is(err, topo.ErrInvalid), errors.Is(err, dashboard.ErrInvalid):
		code = http.StatusBadRequest
	case errors.Is(err, engine.ErrNotFound), errors.Is(err, topo.ErrNotFound), errors.Is(err, dashboard.ErrNotFound):
		code = http.StatusNotFound
	case errors.Is(err, engine.ErrConflict), errors.Is(err, topo.ErrConflict):
		code = http.StatusConflict
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

func badRequest(w http.ResponseWriter, msg string) {
	writeErr(w, invalid(msg))
}

// invalid is an error that answers 400 with msg.
func invalid(msg string) error { return errors.Join(engine.ErrInvalid, errors.New(msg)) }

// unavailableError is a feature that is switched off: it answers 503.
type unavailableError string

func (e unavailableError) Error() string { return string(e) }

func unavailable(msg string) error { return unavailableError(msg) }

func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		badRequest(w, "body: "+err.Error())
		return false
	}
	return true
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		badRequest(w, "id must be a positive number")
		return 0, false
	}
	return id, true
}

// pathIssue resolves the {ref} of an issue route to the local id.
func (s *Server) pathIssue(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := s.Engine.Resolve(r.PathValue("ref"))
	if err != nil {
		writeErr(w, err)
		return 0, false
	}
	return id, true
}

func (s *Server) noEngine(w http.ResponseWriter) bool {
	if s.Engine == nil {
		http.Error(w, "rule engine is off", http.StatusServiceUnavailable)
		return true
	}
	return false
}

func (s *Server) rules(w http.ResponseWriter, r *http.Request) {
	if s.noEngine(w) {
		return
	}
	rs, err := s.Engine.Rules()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, rs)
}

// getRule is GET /api/rules/{id}: one rule as the list shows it.
func (s *Server) getRule(w http.ResponseWriter, r *http.Request) {
	if s.noEngine(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	rs, err := s.Engine.Rules()
	if err != nil {
		writeErr(w, err)
		return
	}
	for _, ru := range rs {
		if ru.ID == id {
			writeJSON(w, ru)
			return
		}
	}
	writeErr(w, fmt.Errorf("%w: rule %d", engine.ErrNotFound, id))
}

// ruleOps is the one place rules are validated and stored; the MCP write
// tools call it too.
func (s *Server) ruleOps() *ruleops.Ops {
	o := &ruleops.Ops{Engine: s.Engine, Tester: s.RuleTest, Now: s.Now}
	if s.Outbox != nil {
		o.KnownChannel = s.Outbox.Known
	}
	return o
}

func (s *Server) createRule(w http.ResponseWriter, r *http.Request) {
	if s.noEngine(w) {
		return
	}
	rule := ruleops.NewRule()
	if !decodeBody(w, r, &rule) {
		return
	}
	saved, err := s.ruleOps().Create(rule)
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(saved)
}

func (s *Server) patchRule(w http.ResponseWriter, r *http.Request) {
	if s.noEngine(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var patch json.RawMessage
	if !decodeBody(w, r, &patch) {
		return
	}
	saved, err := s.ruleOps().Patch(id, patch, who(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, saved)
}

func (s *Server) putOverride(w http.ResponseWriter, r *http.Request) {
	if s.noEngine(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body json.RawMessage
	if !decodeBody(w, r, &body) {
		return
	}
	saved, err := s.ruleOps().SetOverride(id, r.PathValue("node"), body, who(r), "web")
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, saved)
}

func (s *Server) deleteOverride(w http.ResponseWriter, r *http.Request) {
	if s.noEngine(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	saved, err := s.ruleOps().RemoveOverride(id, r.PathValue("node"), r.URL.Query().Get("key"), who(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, saved)
}

// checkRule answers what a draft (rule fields, an override, overrides left
// out) means for the matched items now. It stores nothing.
func (s *Server) checkRule(w http.ResponseWriter, r *http.Request) {
	if s.noEngine(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req ruleops.CheckRequest
	if !decodeBody(w, r, &req) {
		return
	}
	res, err := s.ruleOps().Check(id, req)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, res)
}

func (s *Server) deleteRule(w http.ResponseWriter, r *http.Request) {
	if s.noEngine(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.ruleOps().Delete(id, who(r)); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) issues(w http.ResponseWriter, r *http.Request) {
	if s.Engine == nil {
		if s.Demo {
			writeJSON(w, demo.Issues())
			return
		}
		writeJSON(w, []struct{}{})
		return
	}
	if q := r.URL.Query().Get("number"); q != "" {
		ref, err := engine.ParseRef(q)
		if err != nil || ref.Number == 0 {
			badRequest(w, "number must be a vault number, for example 256")
			return
		}
		ps, err := s.Engine.IssuesByNumber(ref.Number)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, s.withLights(ps))
		return
	}
	all := r.URL.Query().Get("all")
	var list demo.IssueLister = s.Engine
	if s.Demo {
		list = demo.Samples{Of: s.Engine, Keep: func(p engine.Issue) bool {
			n, ok := s.State.Node(p.Node)
			return ok && n.Source == docker.Source
		}}
	}
	ps, err := list.Issues(all == "1" || all == "true")
	if err != nil {
		writeErr(w, err)
		return
	}
	ps = filterInformational(ps, r.URL.Query().Get("informational"))
	writeJSON(w, s.withLights(ps))
}

func (s *Server) issue(w http.ResponseWriter, r *http.Request) {
	if s.noEngine(w) {
		return
	}
	id, ok := s.pathIssue(w, r)
	if !ok {
		return
	}
	p, err := s.Engine.Issue(id)
	if err != nil {
		writeErr(w, err)
		return
	}
	out := s.withLight(p)
	if s.NoteFields != nil && p.Number > 0 {
		if f, ok, err := s.NoteFields(p.ID); err == nil && ok {
			out.NoteFields = &f
		}
	}
	out.Rule = s.issueRule(p)
	out.NodeFacts = s.nodeFacts(p)
	out.Gate = s.IssueGate(p.ID)
	writeJSON(w, out)
}

func (s *Server) decide(w http.ResponseWriter, r *http.Request) {
	if s.noEngine(w) {
		return
	}
	id, ok := s.pathIssue(w, r)
	if !ok {
		return
	}
	var body struct {
		Kind  string `json:"kind"`
		Until string `json:"until"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	var until time.Time
	if body.Until != "" {
		t, err := time.Parse(time.RFC3339, body.Until)
		if err != nil {
			badRequest(w, "until must be an RFC3339 time, for example 2026-12-08T09:00:00Z")
			return
		}
		until = t
	}
	p, err := s.Engine.Decide(id, body.Kind, until, "me")
	if err != nil {
		writeErr(w, err)
		return
	}
	if acked, ok := s.ackOnDecision(id); ok {
		p = acked
	}
	writeJSON(w, s.withLight(p))
}

func (s *Server) forgetNode(w http.ResponseWriter, r *http.Request) {
	if s.noEngine(w) {
		return
	}
	id := r.PathValue("id")
	if err := s.Engine.ForgetNode(id, s.DeleteNode); err != nil {
		writeErr(w, err)
		return
	}
	if s.Map != nil {
		s.Map.NodeForgotten(id)
	}
	s.forgetBindings(id)
	if s.Storage != nil {
		s.Storage.Forget(id)
	}
	w.WriteHeader(http.StatusNoContent)
}

// filterInformational applies ?informational=: "exclude" drops the issues
// of informational rules, "only" keeps just those; anything else keeps all.
func filterInformational(ps []engine.Issue, mode string) []engine.Issue {
	if mode != "exclude" && mode != "only" {
		return ps
	}
	out := make([]engine.Issue, 0, len(ps))
	for _, p := range ps {
		if p.Informational == (mode == "only") {
			out = append(out, p)
		}
	}
	return out
}
