package store

import (
	"github.com/giovi321/panopticon/internal/channels"
	"time"
)

func (s *Store) InsertNotices(ns []channels.NewNotice, now time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, n := range ns {
		if err := insertNotice(tx, n, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func insertNotice(x execer, n channels.NewNotice, now time.Time) error {
	_, err := x.Exec(`INSERT OR IGNORE INTO notices (channel, kind, title, body, ref, issue_id, data, created_ms, next_ms) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		n.Channel, n.Kind, n.Title, n.Body, n.Ref, n.IssueID, n.Data, ms(now), ms(now))
	return err
}

func (s *Store) DueNotices(channel string, now time.Time, limit int) ([]channels.PendingNotice, error) {
	rows, err := s.db.Query(`SELECT id, channel, kind, title, body, issue_id, data, created_ms, attempts FROM notices
		WHERE channel = ? AND status = 'pending' AND next_ms <= ? ORDER BY id LIMIT ?`, channel, ms(now), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []channels.PendingNotice
	for rows.Next() {
		var p channels.PendingNotice
		var created int64
		if err := rows.Scan(&p.ID, &p.Channel, &p.Kind, &p.Title, &p.Body, &p.IssueID, &p.Data, &created, &p.Attempts); err != nil {
			return nil, err
		}
		p.Created = fromMS(created)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) RecordNoticeAttempt(id int64, at time.Time, sendErr string, status string, next time.Time) error {
	done := int64(0)
	if status != channels.StatusPending {
		done = ms(at)
	}
	_, err := s.db.Exec(`UPDATE notices SET attempts = attempts + 1, status = ?, next_ms = ?, done_ms = ?, last_error = ? WHERE id = ?`,
		status, ms(next), done, sendErr, id)
	return err
}

// Notice is a stored notice, for tests and the API.
type Notice struct {
	ID       int64
	Channel  string
	Kind     string
	Title    string
	Body     string
	Status   string
	Attempts int
}

// Notices lists every notice, oldest first.
func (s *Store) Notices() ([]Notice, error) {
	rows, err := s.db.Query(`SELECT id, channel, kind, title, body, status, attempts FROM notices ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Notice
	for rows.Next() {
		var n Notice
		if err := rows.Scan(&n.ID, &n.Channel, &n.Kind, &n.Title, &n.Body, &n.Status, &n.Attempts); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (s *Store) DueDigests(now time.Time) ([]channels.DueDigest, error) {
	rows, err := s.db.Query(`SELECT d.id, d.rule_id, coalesce(r.name, ''), d.channel, d.due_ms, e.issue_id, coalesce(p.title, ''),
			e.id, e.at, e.kind, e.actor, e.body
		FROM digest_events d
		JOIN events e ON e.id = d.event_id
		LEFT JOIN issues p ON p.id = e.issue_id
		LEFT JOIN rules r ON r.id = d.rule_id
		WHERE d.notice_id = 0 AND d.due_ms <= ?
		ORDER BY d.id`, ms(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []channels.DueDigest
	for rows.Next() {
		var d channels.DueDigest
		var due int64
		var at string
		if err := rows.Scan(&d.ID, &d.RuleID, &d.Rule, &d.Channel, &due, &d.IssueID, &d.Title,
			&d.EventID, &at, &d.Event.Kind, &d.Event.Who, &d.Event.Text); err != nil {
			return nil, err
		}
		d.Due, d.Event.At = fromMS(due), parseTS(at)
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) FlushDigest(ids []int64, n channels.NewNotice, now time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`INSERT INTO notices (channel, kind, title, body, ref, created_ms, next_ms) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT DO NOTHING`, n.Channel, n.Kind, n.Title, n.Body, n.Ref, ms(now), ms(now))
	if err != nil {
		return err
	}
	nid, _ := res.LastInsertId()
	if a, _ := res.RowsAffected(); a == 0 {
		// Flushed already under the same ref: mark the events as sent there.
		if err := tx.QueryRow(`SELECT id FROM notices WHERE channel = ? AND kind = ? AND ref = ?`, n.Channel, n.Kind, n.Ref).Scan(&nid); err != nil {
			return err
		}
	}
	for _, id := range ids {
		if _, err := tx.Exec(`UPDATE digest_events SET notice_id = ? WHERE id = ?`, nid, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
