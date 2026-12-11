package store

import (
	"time"

	"github.com/giovi321/panopticon/internal/engine"
)

var _ engine.HoldRepo = (*Store)(nil)

// Holds lists every stored node hold, ordered by node.
func (s *Store) Holds() ([]engine.Hold, error) {
	rows, err := s.db.Query(`SELECT node, until, note, set_by, set_at, source FROM node_holds ORDER BY node`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []engine.Hold{}
	for rows.Next() {
		var h engine.Hold
		var until, at string
		if err := rows.Scan(&h.Node, &until, &h.Note, &h.SetBy, &at, &h.Source); err != nil {
			return nil, err
		}
		if h.Until, err = time.Parse(time.RFC3339, until); err != nil {
			return nil, err
		}
		if h.SetAt, err = time.Parse(time.RFC3339, at); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// PutHold inserts or replaces the hold of a node.
func (s *Store) PutHold(h engine.Hold) error {
	_, err := s.db.Exec(`INSERT INTO node_holds (node, until, note, set_by, set_at, source) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (node) DO UPDATE SET until=excluded.until, note=excluded.note, set_by=excluded.set_by, set_at=excluded.set_at, source=excluded.source`,
		h.Node, h.Until.UTC().Format(time.RFC3339), h.Note, h.SetBy, h.SetAt.UTC().Format(time.RFC3339), h.Source)
	return err
}

// DeleteHold removes the hold of a node; engine.ErrNotFound when it has none.
func (s *Store) DeleteHold(node string) error {
	res, err := s.db.Exec(`DELETE FROM node_holds WHERE node = ?`, node)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return engine.ErrNotFound
	}
	return nil
}
