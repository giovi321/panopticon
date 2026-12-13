package store

import (
	"database/sql"
	"errors"
	"time"
)

// AgentConfigRow is the configuration a node last reported. Payload is the
// JSON as received.
type AgentConfigRow struct {
	Node       string
	Version    string
	ReceivedAt time.Time
	Payload    []byte
}

// PutAgentConfig stores a node's configuration, replacing the previous one.
func (s *Store) PutAgentConfig(node, version string, payload []byte, at time.Time) error {
	_, err := s.db.Exec(`INSERT INTO agent_configs (node, version, received_at, payload) VALUES (?, ?, ?, ?)
		ON CONFLICT (node) DO UPDATE SET version = excluded.version, received_at = excluded.received_at, payload = excluded.payload`,
		node, version, at.UTC().Format(time.RFC3339Nano), string(payload))
	return err
}

// AgentConfig returns a node's stored configuration; ok is false if none.
func (s *Store) AgentConfig(node string) (AgentConfigRow, bool, error) {
	var r AgentConfigRow
	var at, payload string
	err := s.db.QueryRow(`SELECT node, version, received_at, payload FROM agent_configs WHERE node = ?`, node).
		Scan(&r.Node, &r.Version, &at, &payload)
	if errors.Is(err, sql.ErrNoRows) {
		return AgentConfigRow{}, false, nil
	}
	if err != nil {
		return AgentConfigRow{}, false, err
	}
	r.ReceivedAt = parseTS(at)
	r.Payload = []byte(payload)
	return r, true, nil
}

// AgentConfigs lists every stored configuration, by node.
func (s *Store) AgentConfigs() ([]AgentConfigRow, error) {
	rows, err := s.db.Query(`SELECT node, version, received_at, payload FROM agent_configs ORDER BY node`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AgentConfigRow
	for rows.Next() {
		var r AgentConfigRow
		var at, payload string
		if err := rows.Scan(&r.Node, &r.Version, &at, &payload); err != nil {
			return nil, err
		}
		r.ReceivedAt = parseTS(at)
		r.Payload = []byte(payload)
		out = append(out, r)
	}
	return out, rows.Err()
}
