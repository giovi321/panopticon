package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/giovi321/panopticon/internal/tracker"
)

func (s *Store) NoteOf(issueID int64) (tracker.Note, bool, error) {
	var n tracker.Note
	err := s.db.QueryRow(`SELECT v.issue_id, v.number, v.file,
		(SELECT min(issue_id) FROM vault_notes w WHERE w.file = v.file),
		(SELECT max(issue_id) FROM vault_notes w WHERE w.file = v.file)
		FROM vault_notes v WHERE v.issue_id = ?`, issueID).Scan(&n.IssueID, &n.Number, &n.File, &n.First, &n.Latest)
	if errors.Is(err, sql.ErrNoRows) {
		return n, false, nil
	}
	return n, err == nil, err
}

func (s *Store) SetNote(issueID int64, number int, file string) error {
	_, err := s.db.Exec(`INSERT INTO vault_notes (issue_id, number, file) VALUES (?, ?, ?)
		ON CONFLICT(issue_id) DO UPDATE SET number = excluded.number, file = excluded.file`, issueID, number, file)
	return err
}

func (s *Store) RenameNote(oldFile, newFile string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE vault_notes SET file = ? WHERE file = ?`, newFile, oldFile); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE OR IGNORE vault_lines SET file = ? WHERE file = ?`, newFile, oldFile); err != nil {
		return err
	}
	return tx.Commit()
}

// Notes lists each note file once, with its newest issue.
func (s *Store) Notes() ([]tracker.NoteRef, error) {
	rows, err := s.db.Query(`SELECT v.file, v.issue_id, p.state, p.resolved FROM vault_notes v
		JOIN issues p ON p.id = v.issue_id
		WHERE v.issue_id = (SELECT max(issue_id) FROM vault_notes w WHERE w.file = v.file)
		ORDER BY v.issue_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []tracker.NoteRef
	for rows.Next() {
		var r tracker.NoteRef
		var res string
		if err := rows.Scan(&r.File, &r.IssueID, &r.State, &res); err != nil {
			return nil, err
		}
		r.Resolved = parseTS(res)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) Lines(file string) ([]tracker.Line, error) {
	rows, err := s.db.Query(`SELECT key, own, seq, text FROM vault_lines WHERE file = ? ORDER BY seq`, file)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []tracker.Line
	for rows.Next() {
		var l tracker.Line
		var own int
		if err := rows.Scan(&l.Key, &own, &l.Seq, &l.Text); err != nil {
			return nil, err
		}
		l.Own = own != 0
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *Store) AddLines(file string, ls []tracker.Line) error {
	if len(ls) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, l := range ls {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO vault_lines (file, key, own, seq, text) VALUES (?, ?, ?, ?, ?)`,
			file, l.Key, b2i(l.Own), l.Seq, l.Text); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Reserve records a reserved number; a number already reserved fails.
func (s *Store) Reserve(r tracker.Reservation) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var e string
	switch err := tx.QueryRow(`SELECT expires_at FROM issue_number_reservations WHERE number = ?`, r.Number).Scan(&e); {
	case err == nil:
		if parseTS(e).After(r.ReservedAt) {
			return fmt.Errorf("number %d is reserved", r.Number)
		}
		if _, err := tx.Exec(`DELETE FROM issue_number_reservations WHERE number = ?`, r.Number); err != nil {
			return err
		}
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	if _, err := tx.Exec(`INSERT INTO issue_number_reservations (number, actor, reserved_at, expires_at) VALUES (?, ?, ?, ?)`,
		r.Number, r.Actor, ts(r.ReservedAt), ts(r.ExpiresAt)); err != nil {
		return err
	}
	return tx.Commit()
}

// Reservations lists the reservations not expired at now, by number.
func (s *Store) Reservations(now time.Time) ([]tracker.Reservation, error) {
	rows, err := s.db.Query(`SELECT number, actor, reserved_at, expires_at FROM issue_number_reservations ORDER BY number`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []tracker.Reservation
	for rows.Next() {
		var r tracker.Reservation
		var a, b string
		if err := rows.Scan(&r.Number, &r.Actor, &a, &b); err != nil {
			return nil, err
		}
		r.ReservedAt, r.ExpiresAt = parseTS(a), parseTS(b)
		if r.ExpiresAt.After(now) {
			out = append(out, r)
		}
	}
	return out, rows.Err()
}

// EndReservations deletes the given numbers and every reservation expired
// at now, and returns how many rows went.
func (s *Store) EndReservations(numbers []int, now time.Time) (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT number, expires_at FROM issue_number_reservations`)
	if err != nil {
		return 0, err
	}
	want := map[int]bool{}
	for _, n := range numbers {
		want[n] = true
	}
	var del []int
	for rows.Next() {
		var n int
		var e string
		if err := rows.Scan(&n, &e); err != nil {
			rows.Close()
			return 0, err
		}
		if want[n] || !parseTS(e).After(now) {
			del = append(del, n)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, n := range del {
		if _, err := tx.Exec(`DELETE FROM issue_number_reservations WHERE number = ?`, n); err != nil {
			return 0, err
		}
	}
	return len(del), tx.Commit()
}

// OwnNotes lists each note file once, whatever the age of its issues.
func (s *Store) OwnNotes() ([]tracker.Note, error) {
	rows, err := s.db.Query(`SELECT max(issue_id), number, file, min(issue_id) FROM vault_notes GROUP BY file ORDER BY min(issue_id)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []tracker.Note
	for rows.Next() {
		var n tracker.Note
		if err := rows.Scan(&n.Latest, &n.Number, &n.File, &n.First); err != nil {
			return nil, err
		}
		n.IssueID = n.Latest
		out = append(out, n)
	}
	return out, rows.Err()
}

// Renumber gives a note file its new name and number, with its thread lines.
func (s *Store) Renumber(oldFile, newFile string, number int) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE vault_notes SET file = ?, number = ? WHERE file = ?`, newFile, number, oldFile); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE OR IGNORE vault_lines SET file = ? WHERE file = ?`, newFile, oldFile); err != nil {
		return err
	}
	return tx.Commit()
}

// StatusWritten is the frontmatter status Panopticon last wrote to the file.
func (s *Store) StatusWritten(file string) (string, error) {
	var v string
	err := s.db.QueryRow(`SELECT status_written FROM vault_notes WHERE file = ? ORDER BY status_written = '', issue_id DESC LIMIT 1`, file).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// SetStatusWritten records the status written, on every row of the file.
func (s *Store) SetStatusWritten(file, status string) error {
	_, err := s.db.Exec(`UPDATE vault_notes SET status_written = ? WHERE file = ?`, status, file)
	return err
}

// IssueIDsByNumber lists the issues whose note has the number, newest first.
func (s *Store) IssueIDsByNumber(n int) ([]int64, error) {
	rows, err := s.db.Query(`SELECT issue_id FROM vault_notes WHERE number = ? ORDER BY issue_id DESC`, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

var _ tracker.Store = (*Store)(nil)
