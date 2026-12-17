package api

import (
	"fmt"
	"net/http"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/triage"
)

// Discovered lists the external objects an integration instance knows, as
// GET /api/integrations/{id}/discovered does; the MCP tool
// get_integration_inbox calls it.
func (s *Server) Discovered(id string) (any, error) {
	if s.Integrations == nil {
		return nil, unavailable("integrations are off")
	}
	return s.Integrations.Bindings(id)
}

// getNodeDetail is GET /api/nodes/{id}: the node with its state, the links
// from and to it and its items, the same value the MCP tool get_node
// answers (triage.Sources.NodeView).
func (s *Server) getNodeDetail(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	src := triage.Sources{State: s.State}
	if s.Map != nil {
		src.Links = s.Map.Links
	}
	v, ok := src.NodeView(id)
	if !ok {
		writeErr(w, fmt.Errorf("%w: node %q", engine.ErrNotFound, id))
		return
	}
	writeJSON(w, v)
}
