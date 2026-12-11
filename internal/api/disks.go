package api

import (
	"net/http"

	"github.com/giovi321/panopticon/internal/disklayout"
	"github.com/giovi321/panopticon/internal/disks"
)

// GET /api/disks lists the physical disks of every host, worst score first;
// ?host=<node id> lists one host's. The rows are read from the host's disk
// items (component disk-<serial slug>) and scored on the spot with the same
// function that writes the derived item <component>/disk_health_score, so
// the two cannot differ.
func (s *Server) disks(w http.ResponseWriter, r *http.Request) {
	rows := disks.Collect(s.State, r.URL.Query().Get("host"))
	if s.Storage != nil {
		chains := s.Storage.ChainsAll()
		for i := range rows {
			rows[i].Chains = chains(rows[i].Host, rows[i].ID)
			rows[i].Holds = disklayout.HoldsText(rows[i].Chains)
		}
	}
	if rows == nil {
		rows = []disks.Row{}
	}
	writeJSON(w, rows)
}
