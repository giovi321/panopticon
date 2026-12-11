package store

import (
	"database/sql"
	"errors"
	"time"
)

// MCPToken is one row of mcp_tokens. Hash is the SHA-256 of the token in
// hex; the token itself is never stored.
type MCPToken struct {
	ID         int64
	Name       string
	Hash       string
	Prefix     string
	CreatedAt  time.Time
	CreatedBy  string
	LastUsedAt time.Time
}

// ErrMCPTokenName is returned when a token with that name exists, whatever
// the case.
var ErrMCPTokenName = errors.New("an MCP token with that name exists")

// ErrMCPTokenNotFound is returned for an unknown token id.
var ErrMCPTokenNotFound = errors.New("MCP token not found")

const mcpTokenCols = `id, name, hash, prefix, created_at, created_by, last_used_at`

func scanMCPToken(sc interface{ Scan(...any) error }) (MCPToken, error) {
	var t MCPToken
	var created, used string
	if err := sc.Scan(&t.ID, &t.Name, &t.Hash, &t.Prefix, &created, &t.CreatedBy, &used); err != nil {
		return t, err
	}
	t.CreatedAt, t.LastUsedAt = parseTS(created).UTC(), parseTS(used).UTC()
	return t, nil
}

// CreateMCPToken stores a token row and returns it.
func (s *Store) CreateMCPToken(name, hash, prefix, by string, at time.Time) (MCPToken, error) {
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM mcp_tokens WHERE name = ? COLLATE NOCASE`, name).Scan(&n); err != nil {
		return MCPToken{}, err
	}
	if n > 0 {
		return MCPToken{}, ErrMCPTokenName
	}
	res, err := s.db.Exec(`INSERT INTO mcp_tokens (name, hash, prefix, created_at, created_by) VALUES (?, ?, ?, ?, ?)`,
		name, hash, prefix, ts(at), by)
	if err != nil {
		return MCPToken{}, err
	}
	id, _ := res.LastInsertId()
	return scanMCPToken(s.db.QueryRow(`SELECT `+mcpTokenCols+` FROM mcp_tokens WHERE id = ?`, id))
}

// MCPTokens lists every token, oldest first.
func (s *Store) MCPTokens() ([]MCPToken, error) {
	rows, err := s.db.Query(`SELECT ` + mcpTokenCols + ` FROM mcp_tokens ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MCPToken{}
	for rows.Next() {
		t, err := scanMCPToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// MCPTokenByHash finds the token with that hash.
func (s *Store) MCPTokenByHash(hash string) (MCPToken, bool, error) {
	t, err := scanMCPToken(s.db.QueryRow(`SELECT `+mcpTokenCols+` FROM mcp_tokens WHERE hash = ?`, hash))
	if errors.Is(err, sql.ErrNoRows) {
		return MCPToken{}, false, nil
	}
	return t, err == nil, err
}

// TouchMCPToken records the last use.
func (s *Store) TouchMCPToken(id int64, at time.Time) error {
	_, err := s.db.Exec(`UPDATE mcp_tokens SET last_used_at = ? WHERE id = ?`, ts(at), id)
	return err
}

// DeleteMCPToken removes a token row. The name is free again. The MCP audit
// stores the actor name as text, so it is not affected.
func (s *Store) DeleteMCPToken(id int64) error {
	res, err := s.db.Exec(`DELETE FROM mcp_tokens WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrMCPTokenNotFound
	}
	return nil
}
