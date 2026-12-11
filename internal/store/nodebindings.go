package store

import "github.com/giovi321/panopticon/internal/bindings"

// NodeBindings lists every stored map node binding and dismissed
// suggestion.
func (s *Store) NodeBindings() ([]bindings.Row, error) {
	rows, err := s.db.Query(`SELECT node_id, ref, state, created_at, created_by FROM node_bindings ORDER BY node_id, ref`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []bindings.Row{}
	for rows.Next() {
		var r bindings.Row
		var at string
		if err := rows.Scan(&r.Node, &r.Ref, &r.State, &at, &r.By); err != nil {
			return nil, err
		}
		r.At = parseTS(at)
		out = append(out, r)
	}
	return out, rows.Err()
}

// PutNodeBinding inserts or replaces a row.
func (s *Store) PutNodeBinding(r bindings.Row) error {
	_, err := s.db.Exec(`INSERT INTO node_bindings (node_id, ref, state, created_at, created_by) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (node_id, ref) DO UPDATE SET state=excluded.state, created_at=excluded.created_at, created_by=excluded.created_by`,
		r.Node, r.Ref, r.State, ts(r.At), r.By)
	return err
}

// DeleteNodeBinding removes one row.
func (s *Store) DeleteNodeBinding(node, ref string) error {
	_, err := s.db.Exec(`DELETE FROM node_bindings WHERE node_id = ? AND ref = ?`, node, ref)
	return err
}

// NodeHasBindings reports whether a node holds a binding: a bound
// node_bindings row (a dismissed suggestion is not one) or an active
// integration object bound to it. Bindings of the instance exceptInstance
// do not count, so an instance can ask about nodes other sources hold.
func (s *Store) NodeHasBindings(node, exceptInstance string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT
		(SELECT COUNT(*) FROM node_bindings WHERE node_id = ? AND state = 'bound') +
		(SELECT COUNT(*) FROM integration_bindings WHERE node_id = ? AND state = 'active' AND instance <> ?)`,
		node, node, exceptInstance).Scan(&n)
	return n > 0, err
}
