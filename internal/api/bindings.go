package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/giovi321/panopticon/internal/bindings"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/state"
)

// bindingRoutes adds the map node bindings. Without a service every route
// answers 404.
func (s *Server) bindingRoutes(mux *http.ServeMux) {
	if s.Bindings == nil {
		return
	}
	mux.HandleFunc("GET /api/map/nodes/{id}/bindings", s.nodeBindings)
	mux.HandleFunc("PUT /api/map/nodes/{id}/bindings", s.putNodeBindings)
	mux.HandleFunc("POST /api/map/nodes/{id}/bindings/accept", s.acceptBinding)
	mux.HandleFunc("POST /api/map/nodes/{id}/bindings/dismiss", s.dismissBinding)
	mux.HandleFunc("GET /api/map/bindings/export", s.exportBindings)
	mux.HandleFunc("GET /api/bindings/entities", s.bindingEntities)
	mux.HandleFunc("GET /api/bindings/suggestions", s.bindingSuggestions)
}

func bindErr(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	switch {
	case errors.Is(err, bindings.ErrInvalid), errors.Is(err, integrations.ErrInvalid):
		code = http.StatusBadRequest
	case errors.Is(err, bindings.ErrNotFound), errors.Is(err, integrations.ErrNotFound):
		code = http.StatusNotFound
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

// nodeBindingsAnswer is the answer of the node binding endpoints.
type nodeBindingsAnswer struct {
	Node        string                `json:"node"`
	Bindings    []bindings.Binding    `json:"bindings"`
	Suggestions []bindings.Suggestion `json:"suggestions"`
}

func (s *Server) writeNodeBindings(w http.ResponseWriter, node string, list []bindings.Binding) {
	if list == nil {
		var err error
		if list, err = s.Bindings.Bindings(node); err != nil {
			bindErr(w, err)
			return
		}
	}
	writeJSON(w, nodeBindingsAnswer{Node: node, Bindings: list, Suggestions: s.Bindings.Suggestions(node)})
}

func (s *Server) nodeBindings(w http.ResponseWriter, r *http.Request) {
	s.writeNodeBindings(w, r.PathValue("id"), nil)
}

type refsBody struct {
	Refs []string `json:"refs"`
}

func (s *Server) putNodeBindings(w http.ResponseWriter, r *http.Request) {
	var in refsBody
	if !decodeBody(w, r, &in) {
		return
	}
	if in.Refs == nil {
		badRequest(w, "refs: a list is required; send [] to unbind everything")
		return
	}
	list, err := s.Bindings.Set(r.PathValue("id"), in.Refs, changedBy(r))
	if err != nil {
		bindErr(w, err)
		return
	}
	s.writeNodeBindings(w, r.PathValue("id"), list)
}

type refBody struct {
	Ref string `json:"ref"`
}

func (s *Server) acceptBinding(w http.ResponseWriter, r *http.Request) {
	var in refBody
	if !decodeBody(w, r, &in) {
		return
	}
	list, err := s.Bindings.Accept(r.PathValue("id"), in.Ref, changedBy(r))
	if err != nil {
		bindErr(w, err)
		return
	}
	s.writeNodeBindings(w, r.PathValue("id"), list)
}

func (s *Server) dismissBinding(w http.ResponseWriter, r *http.Request) {
	var in refBody
	if !decodeBody(w, r, &in) {
		return
	}
	if err := s.Bindings.Dismiss(r.PathValue("id"), in.Ref, changedBy(r)); err != nil {
		bindErr(w, err)
		return
	}
	s.writeNodeBindings(w, r.PathValue("id"), nil)
}

type entitiesAnswer struct {
	Groups []bindings.Group `json:"groups"`
}

func (s *Server) bindingEntities(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if len(q) > 200 {
		badRequest(w, "q: at most 200 characters")
		return
	}
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 500 {
			badRequest(w, "limit: 1 to 500")
			return
		}
		limit = n
	}
	writeJSON(w, entitiesAnswer{Groups: s.Bindings.Entities(q, limit)})
}

func (s *Server) bindingSuggestions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.Bindings.Suggestions(""))
}

func (s *Server) exportBindings(w http.ResponseWriter, r *http.Request) {
	b, err := s.Bindings.ExportYAML()
	if err != nil {
		bindErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="map-bindings.yaml"`)
	w.Write(b)
}

// bindingSummary counts the bindings of every node; empty without a
// service.
func (s *Server) bindingSummary() map[string]bindings.Summary {
	if s.Bindings == nil {
		return map[string]bindings.Summary{}
	}
	return s.Bindings.Summary()
}

// withBindings fills a map node's binding fields. A node is unbound when
// nothing binds it and no source has ever reported on it: it can only read
// unknown.
func withBindings(v *mapNode, n state.Node, sm map[string]bindings.Summary) {
	b := sm[v.ID]
	v.Bindings, v.BindingsMissing = b.Bound, b.Missing
	v.Unbound = b.Bound == 0 && n.Origin == state.OriginManual && n.Availability == "" && n.LastSeen.IsZero()
}

// forgetBindings drops the service's memory of a deleted node.
func (s *Server) forgetBindings(id string) {
	if s.Bindings != nil {
		s.Bindings.Forget(id)
	}
}
