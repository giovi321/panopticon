package api

import (
	"net/http"

	"github.com/giovi321/panopticon/internal/disklayout"
)

// GET /api/storage lists every host with a storage layout or an agent, as
// summaries; ?detail=1 gives the full hosts in the same order, so the
// screen can filter them without a request per host. Without a layout
// tracker the list is empty.
func (s *Server) storageList(w http.ResponseWriter, r *http.Request) {
	if s.Storage == nil {
		writeJSON(w, []disklayout.Summary{})
		return
	}
	if r.URL.Query().Get("detail") == "1" {
		hosts := s.Storage.Hosts()
		if hosts == nil {
			hosts = []disklayout.Host{}
		}
		writeJSON(w, hosts)
		return
	}
	sums := s.Storage.Summaries()
	if sums == nil {
		sums = []disklayout.Summary{}
	}
	writeJSON(w, sums)
}

// GET /api/storage/{node} is the layout of one node; 404 when neither the
// state nor the tracker knows it.
func (s *Server) storageHost(w http.ResponseWriter, r *http.Request) {
	if s.Storage != nil {
		if h, ok := s.Storage.Host(r.PathValue("node")); ok {
			writeJSON(w, h)
			return
		}
	}
	writeJSONCode(w, http.StatusNotFound, map[string]string{"error": "unknown node"})
}
