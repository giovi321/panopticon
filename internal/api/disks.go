package api

import (
	"net/http"
	"time"

	"github.com/giovi321/panopticon/internal/disklayout"
	"github.com/giovi321/panopticon/internal/disks"
	"github.com/giovi321/panopticon/internal/store"
)

// diskLastTest is the newest self-test of a disk, whatever its result.
type diskLastTest struct {
	Type   string    `json:"type"`
	Result string    `json:"result"`
	At     time.Time `json:"at"`
}

// diskView is a disk with its SMART verdict: the verdict of the newest
// finished review, when it was made, and the newest test.
type diskView struct {
	disks.Row
	Verdict   string        `json:"verdict,omitempty"`
	VerdictAt *time.Time    `json:"verdict_at,omitempty"`
	LastTest  *diskLastTest `json:"last_test,omitempty"`
	// SmartTests is set when the host's agent can run self-tests.
	SmartTests bool `json:"smartTests"`
}

// GET /api/disks lists the physical disks of every host, worst score first;
// ?host=<node id> lists one host's. The rows are read from the host's disk
// items (component disk-<serial slug>) and scored on the spot with the same
// function that writes the derived item <component>/disk_health_score, so
// the two cannot differ.
func (s *Server) disks(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.diskViews(r.URL.Query().Get("host")))
}

// Disks is the answer of GET /api/disks, limited to one host when host is
// set; the MCP tool list_disks calls it.
func (s *Server) Disks(host string) any { return s.diskViews(host) }

func (s *Server) diskViews(host string) []diskView {
	rows := disks.Collect(s.State, host)
	if s.Storage != nil {
		chains := s.Storage.ChainsAll()
		for i := range rows {
			rows[i].Chains = chains(rows[i].Host, rows[i].ID)
			rows[i].Holds = disklayout.HoldsText(rows[i].Chains)
		}
	}
	out := make([]diskView, len(rows))
	for i, d := range rows {
		out[i] = diskView{Row: d}
		if ag, ok := s.State.Agent(d.Host); ok {
			out[i].SmartTests = ag.HasSmartTests()
		}
		if s.Smart != nil {
			s.addVerdict(&out[i])
		}
	}
	return out
}

// addVerdict fills the SMART fields of a disk; a store error leaves them
// out rather than failing the list.
func (s *Server) addVerdict(d *diskView) {
	if revs, err := s.Smart.SmartReviews(d.ID, 50); err == nil {
		for _, rv := range revs {
			if rv.State == "done" && rv.Verdict != "" {
				d.Verdict, d.VerdictAt = rv.Verdict, optTime(rv.FinishedAt)
				break
			}
		}
	}
	if tests, err := s.Smart.SmartTests(store.SmartTestFilter{Node: d.Host, Component: d.ID, Limit: 1}); err == nil && len(tests) > 0 {
		t := tests[0]
		d.LastTest = &diskLastTest{Type: t.Type, Result: t.Result, At: t.EndedAt}
	}
}
