package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// AuditRow is one change in the settings audit. Old and New are JSON values
// (nil when absent); a secret row carries set, replaced or cleared in New and
// never a value.
type AuditRow struct {
	ID    int64     `json:"id"`
	At    time.Time `json:"at"`
	Actor string    `json:"actor"`
	Via   string    `json:"via"` // ui, api, import or cli
	Key   string    `json:"key"`
	Old   *string   `json:"old,omitempty"`
	New   *string   `json:"new,omitempty"`
	Note  string    `json:"note,omitempty"`
}

// auditTimeFormat is fixed width UTC, so text order equals time order.
const auditTimeFormat = "2006-01-02T15:04:05.000000000Z"

func checkVia(via string) error {
	switch via {
	case "ui", "api", "import", "cli":
		return nil
	}
	return fmt.Errorf("unknown settings change source %q", via)
}

func insertAudit(x interface {
	Exec(query string, args ...any) (sql.Result, error)
}, at time.Time, actor, via, key string, old, next *string) error {
	_, err := x.Exec(`INSERT INTO settings_audit (at, actor, via, key, old, new) VALUES (?, ?, ?, ?, ?, ?)`,
		at.UTC().Format(auditTimeFormat), actor, via, key, old, next)
	return err
}

// SettingsAudit returns up to limit audit rows, newest first. A positive
// before returns only rows with a smaller id, for paging.
func (s *Store) SettingsAudit(limit int, before int64) ([]AuditRow, error) {
	if limit <= 0 {
		limit = 100
	}
	q := `SELECT id, at, actor, via, key, old, new, note FROM settings_audit`
	var args []any
	if before > 0 {
		q += ` WHERE id < ?`
		args = append(args, before)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditRow
	for rows.Next() {
		var r AuditRow
		var at string
		if err := rows.Scan(&r.ID, &at, &r.Actor, &r.Via, &r.Key, &r.Old, &r.New, &r.Note); err != nil {
			return nil, err
		}
		r.At = parseTS(at)
		out = append(out, r)
	}
	return out, rows.Err()
}

// AddSettingsAudit writes one audit row that changes nothing else, for an
// action such as a key export. note is a short word, never a value.
func (s *Store) AddSettingsAudit(key, actor, via, note string) error {
	if err := checkVia(via); err != nil {
		return err
	}
	return insertAudit(s.db, time.Now().UTC(), actor, via, key, nil, &note)
}

// LastSettingsAudit is the newest audit row of key.
func (s *Store) LastSettingsAudit(key string) (AuditRow, bool, error) {
	var r AuditRow
	var at string
	err := s.db.QueryRow(`SELECT id, at, actor, via, key, old, new, note FROM settings_audit WHERE key = ? ORDER BY id DESC LIMIT 1`, key).
		Scan(&r.ID, &at, &r.Actor, &r.Via, &r.Key, &r.Old, &r.New, &r.Note)
	if errors.Is(err, sql.ErrNoRows) {
		return AuditRow{}, false, nil
	}
	if err != nil {
		return AuditRow{}, false, err
	}
	r.At = parseTS(at)
	return r, true, nil
}
