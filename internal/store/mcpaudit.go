package store

import (
	"time"
	"unicode/utf8"
)

// MCP audit limits: the stored size of a call's arguments and how many rows
// are kept.
const (
	MCPAuditMaxArgs = 8 << 10
	MCPAuditKeep    = 5000
)

// MCPAuditRow is one call of an MCP write tool.
type MCPAuditRow struct {
	ID        int64     `json:"id"`
	At        time.Time `json:"at"`
	Actor     string    `json:"actor"`
	Tool      string    `json:"tool"`
	Arguments string    `json:"arguments"`
	Outcome   string    `json:"outcome"` // ok or error
	Error     string    `json:"error,omitempty"`
}

// clipUTF8 cuts s to at most max bytes on a character boundary and marks the
// cut.
func clipUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	const mark = "...(cut)"
	s = s[:max-len(mark)]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s + mark
}

// PutMCPAudit stores one audit row, cutting the arguments to MCPAuditMaxArgs,
// and drops the rows beyond the newest MCPAuditKeep.
func (s *Store) PutMCPAudit(r MCPAuditRow) error { return s.putMCPAudit(r, MCPAuditKeep) }

func (s *Store) putMCPAudit(r MCPAuditRow, keep int) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`INSERT INTO mcp_audit (at, actor, tool, arguments, outcome, error) VALUES (?, ?, ?, ?, ?, ?)`,
		ts(r.At), r.Actor, r.Tool, clipUTF8(r.Arguments, MCPAuditMaxArgs), r.Outcome, clipUTF8(r.Error, 2<<10))
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM mcp_audit WHERE id <= ?`, id-int64(keep)); err != nil {
		return err
	}
	return tx.Commit()
}

// MCPAudit lists the newest audit rows first.
func (s *Store) MCPAudit(limit int) ([]MCPAuditRow, error) {
	rows, err := s.db.Query(`SELECT id, at, actor, tool, arguments, outcome, error FROM mcp_audit ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MCPAuditRow{}
	for rows.Next() {
		var r MCPAuditRow
		var at string
		if err := rows.Scan(&r.ID, &at, &r.Actor, &r.Tool, &r.Arguments, &r.Outcome, &r.Error); err != nil {
			return nil, err
		}
		r.At = parseTS(at).UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}
