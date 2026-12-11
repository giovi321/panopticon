package store

import (
	"database/sql"
	"encoding/json"
	"time"

	"github.com/giovi321/panopticon/internal/integrations"
)

const integrationCols = `id, type, name, enabled, config, secret_hosts, schema_ver, managed_by, created_at, updated_at, last_ok_at, last_error, last_error_at, scoped_keys`

// Integrations lists the stored integration instances by id.
func (s *Store) Integrations() ([]integrations.Record, error) {
	rows, err := s.db.Query(`SELECT ` + integrationCols + ` FROM integrations ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []integrations.Record{}
	for rows.Next() {
		var r integrations.Record
		var en, scoped int
		var cfg, hosts, created, updated, okAt, errAt string
		if err := rows.Scan(&r.ID, &r.Type, &r.Name, &en, &cfg, &hosts, &r.SchemaVersion, &r.ManagedBy,
			&created, &updated, &okAt, &r.LastError, &errAt, &scoped); err != nil {
			return nil, err
		}
		r.Enabled, r.ScopedKeys = en != 0, scoped != 0
		if err := json.Unmarshal([]byte(cfg), &r.Config); err != nil {
			return nil, err
		}
		if r.Config == nil {
			r.Config = integrations.Config{}
		}
		if err := json.Unmarshal([]byte(hosts), &r.SecretHosts); err != nil || r.SecretHosts == nil {
			r.SecretHosts = map[string]string{}
		}
		r.CreatedAt, r.UpdatedAt = parseTS(created), parseTS(updated)
		r.LastOKAt, r.LastErrorAt = parseTS(okAt), parseTS(errAt)
		out = append(out, r)
	}
	return out, rows.Err()
}

// PutIntegration inserts or replaces an instance and keeps its health.
// scoped_keys is written on insert only: an instance's item keys never move.
func (s *Store) PutIntegration(r integrations.Record) error {
	cfg, err := json.Marshal(r.Config)
	if err != nil {
		return err
	}
	if r.SecretHosts == nil {
		r.SecretHosts = map[string]string{}
	}
	hosts, err := json.Marshal(r.SecretHosts)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO integrations (id, type, name, enabled, config, secret_hosts, schema_ver, managed_by, created_at, updated_at, scoped_keys)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET type=excluded.type, name=excluded.name, enabled=excluded.enabled, config=excluded.config,
		  secret_hosts=excluded.secret_hosts, schema_ver=excluded.schema_ver, managed_by=excluded.managed_by, updated_at=excluded.updated_at`,
		r.ID, r.Type, r.Name, b2i(r.Enabled), string(cfg), string(hosts), r.SchemaVersion, r.ManagedBy, ts(r.CreatedAt), ts(r.UpdatedAt), b2i(r.ScopedKeys))
	return err
}

// DeleteIntegration removes an instance; its bindings go with it.
func (s *Store) DeleteIntegration(id string) error {
	_, err := s.db.Exec(`DELETE FROM integrations WHERE id = ?`, id)
	return err
}

// SetIntegrationHealth stores the last success and the last error, so the
// Settings screen survives a restart.
func (s *Store) SetIntegrationHealth(id string, lastOK time.Time, lastErr string, lastErrAt time.Time) error {
	_, err := s.db.Exec(`UPDATE integrations SET last_ok_at=?, last_error=?, last_error_at=? WHERE id=?`,
		ts(lastOK), lastErr, ts(lastErrAt), id)
	return err
}

const bindingCols = `instance, ext_id, node_id, state, ext_name, ext_kind, scope, proposed_node, proposal, first_seen, last_seen, gone_since`

// Bindings lists an instance's bindings by external id.
func (s *Store) Bindings(instance string) ([]integrations.Binding, error) {
	rows, err := s.db.Query(`SELECT `+bindingCols+` FROM integration_bindings WHERE instance = ? ORDER BY ext_id`, instance)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanBindings(rows)
}

func scanBindings(rows *sql.Rows) ([]integrations.Binding, error) {
	out := []integrations.Binding{}
	for rows.Next() {
		var b integrations.Binding
		var first, last, gone string
		if err := rows.Scan(&b.Instance, &b.Ext, &b.NodeID, &b.State, &b.ExtName, &b.ExtKind, &b.Scope,
			&b.ProposedNode, &b.Proposal, &first, &last, &gone); err != nil {
			return nil, err
		}
		b.FirstSeen, b.LastSeen, b.GoneSince = parseTS(first), parseTS(last), parseTS(gone)
		out = append(out, b)
	}
	return out, rows.Err()
}

// PutBinding inserts or replaces a binding.
func (s *Store) PutBinding(b integrations.Binding) error {
	_, err := s.db.Exec(`INSERT INTO integration_bindings (`+bindingCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (instance, ext_id) DO UPDATE SET node_id=excluded.node_id, state=excluded.state, ext_name=excluded.ext_name,
		  ext_kind=excluded.ext_kind, scope=excluded.scope, proposed_node=excluded.proposed_node, proposal=excluded.proposal,
		  last_seen=excluded.last_seen, gone_since=excluded.gone_since`,
		b.Instance, b.Ext, b.NodeID, b.State, b.ExtName, b.ExtKind, b.Scope, b.ProposedNode, b.Proposal,
		ts(b.FirstSeen), ts(b.LastSeen), ts(b.GoneSince))
	return err
}

// DeleteBinding removes one binding.
func (s *Store) DeleteBinding(instance, ext string) error {
	_, err := s.db.Exec(`DELETE FROM integration_bindings WHERE instance = ? AND ext_id = ?`, instance, ext)
	return err
}
