package store

import (
	"strings"
	"time"
)

// AuthEvent is one row of the sign-in audit log. Detail never holds a secret
// or a password.
type AuthEvent struct {
	ID      int64
	At      time.Time
	Event   string
	Actor   string
	Subject string
	Method  string
	Remote  string
	Outcome string
	Detail  string
}

// AuthEventFilter narrows AuthEvents. User matches the subject or the actor;
// Event matches exactly; Limit 0 means 200; a positive Before returns only
// rows with a smaller id, for paging.
type AuthEventFilter struct {
	User   string
	Event  string
	Limit  int
	Before int64
}

// AddAuthEvent appends one event; a zero At is now.
func (s *Store) AddAuthEvent(e AuthEvent) error {
	if e.At.IsZero() {
		e.At = time.Now()
	}
	_, err := s.db.Exec(`INSERT INTO auth_events (at, event, actor, subject, method, remote, outcome, detail)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		acctTime(e.At), e.Event, e.Actor, e.Subject, e.Method, e.Remote, e.Outcome, e.Detail)
	return err
}

// AuthEvents returns events newest first.
func (s *Store) AuthEvents(f AuthEventFilter) ([]AuthEvent, error) {
	if f.Limit <= 0 {
		f.Limit = 200
	}
	var where []string
	var args []any
	if f.User != "" {
		where = append(where, `(subject = ? COLLATE NOCASE OR actor = ? COLLATE NOCASE)`)
		args = append(args, f.User, f.User)
	}
	if f.Event != "" {
		where = append(where, `event = ?`)
		args = append(args, f.Event)
	}
	if f.Before > 0 {
		where = append(where, `id < ?`)
		args = append(args, f.Before)
	}
	q := `SELECT id, at, event, actor, subject, method, remote, outcome, detail FROM auth_events`
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, ` AND `)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, f.Limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuthEvent
	for rows.Next() {
		var e AuthEvent
		var at string
		if err := rows.Scan(&e.ID, &at, &e.Event, &e.Actor, &e.Subject, &e.Method, &e.Remote, &e.Outcome, &e.Detail); err != nil {
			return nil, err
		}
		e.At = parseAcctTime(at)
		out = append(out, e)
	}
	return out, rows.Err()
}

// pruneAuthEvents deletes the events older than cutoff.
func (s *Store) pruneAuthEvents(cutoff time.Time) (int64, error) {
	return pruneBatched(s.deleteLimited(`DELETE FROM auth_events WHERE id IN
		(SELECT id FROM auth_events WHERE at < ? LIMIT ?)`, acctTime(cutoff)))
}
