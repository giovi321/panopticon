package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/dashboard"
	"github.com/giovi321/panopticon/internal/store"
)

// DashboardStore keeps the dashboards, their versions and the dashboard
// settings; the SQLite store implements it.
type DashboardStore = dashboard.Store

func (s *Server) noDashboards(w http.ResponseWriter) bool {
	if s.Dashboards == nil {
		writeStatus(w, http.StatusServiceUnavailable, "dashboards are off")
		return true
	}
	return false
}

// dashSvc is the dashboard service over the server's store; the web save
// and the MCP tools both write through it, so both store a version.
func (s *Server) dashSvc() *dashboard.Service {
	return &dashboard.Service{Store: s.Dashboards, Now: s.Now}
}

// webMeta says a change came from the web UI (or any HTTP client) and who
// made it.
func webMeta(r *http.Request) dashboard.Meta {
	return dashboard.Meta{Actor: actor.From(r.Context()), Source: store.SourceWeb}
}

// dashboardsList lists the pages in tab order.
func (s *Server) dashboardsList(w http.ResponseWriter, r *http.Request) {
	if s.noDashboards(w) {
		return
	}
	ps, err := s.dashSvc().Pages()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, ps)
}

func (s *Server) dashboardGet(w http.ResponseWriter, r *http.Request) {
	if s.noDashboards(w) {
		return
	}
	d, err := s.dashSvc().Load(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, d)
}

// dashboardCreate adds an empty page; the body is {"name": "..."}.
func (s *Server) dashboardCreate(w http.ResponseWriter, r *http.Request) {
	if s.noDashboards(w) {
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if !decodeBody(w, r, &in) {
		return
	}
	out, err := s.dashSvc().Create(in.Name)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSONCode(w, http.StatusCreated, out)
}

// dashboardPatch renames a page, moves it, or both and answers the new
// page list.
func (s *Server) dashboardPatch(w http.ResponseWriter, r *http.Request) {
	if s.noDashboards(w) {
		return
	}
	var in struct {
		Name     *string `json:"name"`
		Position *int    `json:"position"`
	}
	if !decodeBody(w, r, &in) {
		return
	}
	if in.Name == nil && in.Position == nil {
		badRequest(w, "nothing to change")
		return
	}
	ps, err := s.dashSvc().UpdatePage(r.PathValue("id"), in.Name, in.Position)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, ps)
}

// dashboardDelete removes a page and answers the new page list.
func (s *Server) dashboardDelete(w http.ResponseWriter, r *http.Request) {
	if s.noDashboards(w) {
		return
	}
	ps, err := s.dashSvc().DeletePage(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, ps)
}

// dashboardPut replaces a dashboard's layout (and name). The body is
// {"name": "Home", "layout": {...}}; name may be left out.
func (s *Server) dashboardPut(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.noDashboards(w) {
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 256<<10))
	if err != nil {
		badRequest(w, "body: "+err.Error())
		return
	}
	var in struct {
		Name   *string         `json:"name"`
		Layout json.RawMessage `json:"layout"`
	}
	if err := json.Unmarshal(body, &in); err != nil {
		badRequest(w, "body: "+err.Error())
		return
	}
	if len(in.Layout) == 0 {
		badRequest(w, "layout is missing")
		return
	}
	l, err := dashboard.Parse(in.Layout)
	if err != nil {
		writeErr(w, err)
		return
	}
	out, err := s.dashSvc().Apply(id, in.Name, l, webMeta(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	out.Version = 0 // the answer stays what GET gives
	writeJSON(w, out)
}

// dashboardReset deletes the stored layout, so the default shows again.
func (s *Server) dashboardReset(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.noDashboards(w) {
		return
	}
	out, err := s.dashSvc().Reset(id, webMeta(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	out.Version = 0
	writeJSON(w, out)
}

// dashboardVersions lists the stored versions of a dashboard, newest
// first, without their layouts.
func (s *Server) dashboardVersions(w http.ResponseWriter, r *http.Request) {
	if s.noDashboards(w) {
		return
	}
	vs, err := s.dashSvc().Versions(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"keep": store.DashboardVersionKeep, "versions": vs})
}

func versionNumber(w http.ResponseWriter, r *http.Request) (int, bool) {
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n <= 0 {
		badRequest(w, "n must be a positive version number")
		return 0, false
	}
	return n, true
}

// dashboardVersion returns one version with its layout.
func (s *Server) dashboardVersion(w http.ResponseWriter, r *http.Request) {
	n, ok := versionNumber(w, r)
	if s.noDashboards(w) || !ok {
		return
	}
	v, err := s.dashSvc().Version(r.PathValue("id"), n)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, v)
}

// dashboardRollback applies an older version again, as a new version.
func (s *Server) dashboardRollback(w http.ResponseWriter, r *http.Request) {
	n, ok := versionNumber(w, r)
	if s.noDashboards(w) || !ok {
		return
	}
	out, err := s.dashSvc().Rollback(r.PathValue("id"), n, webMeta(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, out)
}

func (s *Server) getDashboardSettings(w http.ResponseWriter, r *http.Request) {
	if s.noDashboards(w) {
		return
	}
	set, err := s.dashSvc().Settings()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, set)
}

func (s *Server) putDashboardSettings(w http.ResponseWriter, r *http.Request) {
	if s.noDashboards(w) {
		return
	}
	var set dashboard.Settings
	if !decodeBody(w, r, &set) {
		return
	}
	if err := s.dashSvc().PutSettings(set); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, set)
}
