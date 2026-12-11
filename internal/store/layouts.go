package store

import (
	"encoding/json"
	"log/slog"
	"time"

	"github.com/giovi321/panopticon/internal/disklayout"
)

var _ disklayout.Repo = (*Store)(nil)

// Layouts lists every stored node layout, ordered by node.
func (s *Store) Layouts() ([]disklayout.Record, error) {
	rows, err := s.db.Query(`SELECT node, payload, received_at, complete, last_complete, last_complete_at, members_left FROM storage_layouts ORDER BY node`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []disklayout.Record{}
	for rows.Next() {
		var r disklayout.Record
		var perr error
		bad := func(err error) {
			slog.Warn("storage layout row skipped: unreadable", "node", r.Node, "err", err)
		}
		var payload, recv, last, lastAt, left string
		var complete int
		if err := rows.Scan(&r.Node, &payload, &recv, &complete, &last, &lastAt, &left); err != nil {
			return nil, err
		}
		r.Payload = []byte(payload)
		r.Complete = complete != 0
		if r.ReceivedAt, perr = time.Parse(time.RFC3339, recv); perr != nil {
			bad(perr)
			continue
		}
		r.ReceivedAt = r.ReceivedAt.UTC()
		if last != "" {
			r.LastComplete = []byte(last)
		}
		if lastAt != "" {
			if r.LastCompleteAt, perr = time.Parse(time.RFC3339, lastAt); perr != nil {
				bad(perr)
				continue
			}
			r.LastCompleteAt = r.LastCompleteAt.UTC()
		}
		if perr = json.Unmarshal([]byte(left), &r.Left); perr != nil {
			bad(perr)
			continue
		}
		for i := range r.Left {
			r.Left[i].Since = r.Left[i].Since.UTC()
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// PutLayout inserts or replaces the layout of a node.
func (s *Store) PutLayout(r disklayout.Record) error {
	lastAt := ""
	if !r.LastCompleteAt.IsZero() {
		lastAt = r.LastCompleteAt.UTC().Format(time.RFC3339)
	}
	left := make([]disklayout.Left, len(r.Left))
	for i, l := range r.Left {
		l.Since = l.Since.UTC()
		left[i] = l
	}
	lb, err := json.Marshal(left)
	if err != nil {
		return err
	}
	complete := 0
	if r.Complete {
		complete = 1
	}
	_, err = s.db.Exec(`INSERT INTO storage_layouts (node, payload, received_at, complete, last_complete, last_complete_at, members_left) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (node) DO UPDATE SET payload=excluded.payload, received_at=excluded.received_at, complete=excluded.complete, last_complete=excluded.last_complete, last_complete_at=excluded.last_complete_at, members_left=excluded.members_left`,
		r.Node, string(r.Payload), r.ReceivedAt.UTC().Format(time.RFC3339), complete, string(r.LastComplete), lastAt, string(lb))
	return err
}

// DeleteLayout removes the layout of a node; a missing row is not an error.
func (s *Store) DeleteLayout(node string) error {
	_, err := s.db.Exec(`DELETE FROM storage_layouts WHERE node = ?`, node)
	return err
}
