package api

import (
	"net/http"
	"strconv"

	"github.com/giovi321/panopticon/internal/dashboard"
	"github.com/giovi321/panopticon/internal/ruleops"
	"github.com/giovi321/panopticon/internal/store"
)

// MCPAuditStore lists the audit rows of the MCP write tools; the SQLite
// store implements it.
type MCPAuditStore interface {
	MCPAudit(limit int) ([]store.MCPAuditRow, error)
}

// RuleOps is the one place rules are changed and tested; the MCP write
// tools use it too.
func (s *Server) RuleOps() *ruleops.Ops { return s.ruleOps() }

// DashboardService is the dashboard service over the server's store.
func (s *Server) DashboardService() *dashboard.Service { return s.dashSvc() }

// AckOnDecision acknowledges an issue after a decision on it, as the
// decisions endpoint does (the stack light's setting).
func (s *Server) AckOnDecision(id int64) { s.ackOnDecision(id) }

// mcpAudit lists the newest calls of the MCP write tools, newest first.
// ?limit= 1 to 500, default 100.
func (s *Server) mcpAudit(w http.ResponseWriter, r *http.Request) {
	if s.MCPAudit == nil {
		writeStatus(w, http.StatusServiceUnavailable, "the MCP audit is off")
		return
	}
	limit := 100
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 500 {
			badRequest(w, "limit: 1 to 500")
			return
		}
		limit = n
	}
	rows, err := s.MCPAudit.MCPAudit(limit)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"keep": store.MCPAuditKeep, "maxArguments": store.MCPAuditMaxArgs, "entries": rows})
}
