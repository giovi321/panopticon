package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/checks"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/store"
)

// ChecksService answers for the probe checks; *checks.Service implements it.
type ChecksService interface {
	List(now time.Time) []checks.Row
	Detail(ref, rng string, now time.Time) (checks.Detail, error)
	Changes(ref string, before time.Time, limit int) ([]store.CheckChange, error)
	Beats(ref string, from, to time.Time) ([]checks.Beat, error)
	Test(ctx context.Context, who string, draft config.ProbeCheck) (checks.TestResult, error)
	Pause(ref string, until time.Time, note, who, source string) (store.CheckPause, error)
	Resume(ref, who, source string) error
}

const (
	checksOff    = "checks are off"
	changesLimit = 50
)

func (s *Server) checkRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/checks", s.checksList)
	mux.HandleFunc("GET /api/checks/{node}/{id}", s.checkDetail)
	mux.HandleFunc("GET /api/checks/{node}/{id}/changes", s.checkChanges)
	mux.HandleFunc("GET /api/checks/{node}/{id}/beats", s.checkBeats)
	mux.HandleFunc("POST /api/checks/test", s.checkTest)
	mux.HandleFunc("POST /api/checks/{node}/{id}/pause", s.checkPause)
	mux.HandleFunc("DELETE /api/checks/{node}/{id}/pause", s.checkResume)
}

// CheckList is the answer of GET /api/checks, for every node and state when
// they are empty. The MCP tool list_checks calls it.
func (s *Server) CheckList(node, state string) any { return s.checkRows(node, state) }

// CheckDetail is the answer of GET /api/checks/{node}/{id} over 24 h; ref is
// node/id. The MCP tool get_check calls it.
func (s *Server) CheckDetail(ref string) (any, error) {
	d, err := s.checkOver(ref, "24h")
	if err != nil {
		return nil, err
	}
	return d, nil
}

func (s *Server) checkRows(node, state string) []checks.Row {
	out := []checks.Row{}
	if s.Checks == nil {
		return out
	}
	for _, r := range s.Checks.List(s.Now()) {
		if (node != "" && r.Node != node) || (state != "" && r.State != state) {
			continue
		}
		maskRow(&r)
		out = append(out, r)
	}
	return out
}

func (s *Server) checkOver(ref, rng string) (checks.Detail, error) {
	if s.Checks == nil {
		return checks.Detail{}, unavailable(checksOff)
	}
	d, err := s.Checks.Detail(ref, rng, s.Now())
	if err != nil {
		return checks.Detail{}, err
	}
	maskRow(&d.Row)
	maskChanges(d.Changes)
	return d, nil
}

// A target can hold a password or a token, and viewers who cannot read the
// config read the checks; the error of a check can quote that URL. Both are
// masked in every answer.
func maskRow(r *checks.Row) {
	r.Target = maskURL(r.Target)
	if r.Last != nil {
		last := *r.Last
		last.Err = maskText(last.Err)
		r.Last = &last
	}
	maskBeats(r.Beats)
}

func maskBeats(bs []checks.Beat) {
	for i := range bs {
		bs[i].Err = maskText(bs[i].Err)
	}
}

func maskChanges(cs []store.CheckChange) {
	for i := range cs {
		cs[i].Err = maskText(cs[i].Err)
	}
}

// checkErr answers the error of a checks call.
func checkErr(w http.ResponseWriter, err error) {
	var off unavailableError
	code := http.StatusInternalServerError
	switch {
	case errors.As(err, &off):
		code = http.StatusServiceUnavailable
	case errors.Is(err, checks.ErrNotFound):
		code = http.StatusNotFound
	case errors.Is(err, checks.ErrInvalid):
		code = http.StatusBadRequest
	case errors.Is(err, checks.ErrBusy), errors.Is(err, checks.ErrRateLimited):
		code = http.StatusTooManyRequests
	default:
		slog.Error("checks", "err", maskText(err.Error()))
	}
	writeJSONCode(w, code, map[string]string{"error": maskText(err.Error())})
}

func (s *Server) noChecks(w http.ResponseWriter) bool {
	if s.Checks == nil {
		checkErr(w, unavailable(checksOff))
		return true
	}
	return false
}

func checkRef(r *http.Request) string { return r.PathValue("node") + "/" + r.PathValue("id") }

// queryTime reads an optional RFC 3339 query parameter; zero when absent.
func queryTime(w http.ResponseWriter, r *http.Request, name string) (time.Time, bool) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return time.Time{}, true
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		badRequest(w, name+": an RFC 3339 time")
		return time.Time{}, false
	}
	return t, true
}

func (s *Server) checksList(w http.ResponseWriter, r *http.Request) {
	if s.noChecks(w) {
		return
	}
	q := r.URL.Query()
	writeJSON(w, s.checkRows(q.Get("node"), q.Get("state")))
}

func (s *Server) checkDetail(w http.ResponseWriter, r *http.Request) {
	rng := r.URL.Query().Get("range")
	if rng == "" {
		rng = "24h"
	}
	d, err := s.checkOver(checkRef(r), rng)
	if err != nil {
		checkErr(w, err)
		return
	}
	writeJSON(w, d)
}

func (s *Server) checkChanges(w http.ResponseWriter, r *http.Request) {
	if s.noChecks(w) {
		return
	}
	before, ok := queryTime(w, r, "before")
	if !ok {
		return
	}
	limit := changesLimit
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			badRequest(w, "limit: a whole number, 0 or more")
			return
		}
		limit = n // the service caps it
	}
	out, err := s.Checks.Changes(checkRef(r), before, limit)
	if err != nil {
		checkErr(w, err)
		return
	}
	maskChanges(out)
	writeJSON(w, out)
}

func (s *Server) checkBeats(w http.ResponseWriter, r *http.Request) {
	if s.noChecks(w) {
		return
	}
	from, ok := queryTime(w, r, "from")
	if !ok {
		return
	}
	to, ok := queryTime(w, r, "to")
	if !ok {
		return
	}
	out, err := s.Checks.Beats(checkRef(r), from, to)
	if err != nil {
		checkErr(w, err)
		return
	}
	maskBeats(out)
	writeJSON(w, out)
}

// checkTest runs a draft check once. A check that ran and failed is a 200
// with ok false: the outcome is the data asked for.
func (s *Server) checkTest(w http.ResponseWriter, r *http.Request) {
	if s.noChecks(w) {
		return
	}
	var raw json.RawMessage
	if !decodeBody(w, r, &raw) {
		return
	}
	draft, err := settings.DecodeProbeCheck(raw)
	if err != nil {
		badRequest(w, "body: "+maskText(err.Error()))
		return
	}
	out, err := s.Checks.Test(r.Context(), actor.From(r.Context()), draft)
	if err != nil {
		checkErr(w, err)
		return
	}
	out.Err = maskText(out.Err)
	writeJSON(w, out)
}

// checkPause pauses a check. The service can return the stored pause together
// with an error when a later step (the scheduler, the issues, the audit row)
// failed. The pause is then in effect and the next GET shows it, but the
// answer is the error, so that the failure is not taken for success.
func (s *Server) checkPause(w http.ResponseWriter, r *http.Request) {
	if s.noChecks(w) {
		return
	}
	var in struct {
		Until string `json:"until"`
		Note  string `json:"note"`
	}
	if !decodeBody(w, r, &in) {
		return
	}
	var until time.Time
	if in.Until != "" {
		var err error
		if until, err = time.Parse(time.RFC3339, in.Until); err != nil {
			badRequest(w, `until: an RFC 3339 time, or "" for until resumed`)
			return
		}
	}
	p, err := s.Checks.Pause(checkRef(r), until, in.Note, actor.From(r.Context()), store.SourceWeb)
	if err != nil {
		checkErr(w, err)
		return
	}
	writeJSON(w, p)
}

func (s *Server) checkResume(w http.ResponseWriter, r *http.Request) {
	if s.noChecks(w) {
		return
	}
	if err := s.Checks.Resume(checkRef(r), actor.From(r.Context()), store.SourceWeb); err != nil {
		checkErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
