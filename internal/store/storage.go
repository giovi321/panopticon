package store

import (
	"database/sql"
	"fmt"
	"os"
	"strings"
	"time"
)

// Snapshot writes a compacted, consistent copy of the database to dest with
// VACUUM INTO. It runs on its own connection: the main handle is limited to
// one connection, and a snapshot on it would stop every write until it ended.
// Under WAL the second connection reads a consistent view while writers go on.
// dest must not exist; an existing file is removed first.
func (s *Store) Snapshot(dest string) error {
	if err := os.Remove(dest); err != nil && !os.IsNotExist(err) {
		return err
	}
	// No temp_store_directory here: it sets a process-wide value that Open
	// already set to the same folder, and changing it while another
	// connection is in use is unsafe.
	db, err := sql.Open("sqlite", s.path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`VACUUM INTO ?`, dest); err != nil {
		os.Remove(dest)
		return fmt.Errorf("vacuum into: %w", err)
	}
	return nil
}

// Purged counts the rows PurgeResolved deleted.
type Purged struct {
	Issues int
	Events int
}

// PurgeResolved deletes resolved issues whose resolved time is before
// cutoff, with everything that hangs on them: events, folds, deliveries and
// their attempts, tracked rows (all by cascade), digest events, and the vault
// note links and remembered note lines that no remaining issue uses. Open,
// snoozed, acknowledged and recently resolved issues are never touched.
// Times are RFC 3339 text of varying precision, so they are compared after
// parsing, not as strings.
//
// Items are not touched: an item row holds only its last value and is
// overwritten in place (see Save), so it does not grow with time.
func (s *Store) PurgeResolved(cutoff time.Time) (Purged, error) {
	var out Purged
	rows, err := s.db.Query(`SELECT id, resolved FROM issues WHERE state = 'resolved' AND resolved <> ''`)
	if err != nil {
		return out, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		var res string
		if err := rows.Scan(&id, &res); err != nil {
			rows.Close()
			return out, err
		}
		if t := parseTS(res); !t.IsZero() && t.Before(cutoff) {
			ids = append(ids, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	if len(ids) == 0 {
		return out, nil
	}

	tx, err := s.db.Begin()
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`CREATE TEMP TABLE IF NOT EXISTS purge_ids (id INTEGER PRIMARY KEY)`); err != nil {
		return out, err
	}
	if _, err := tx.Exec(`DELETE FROM purge_ids`); err != nil {
		return out, err
	}
	for _, id := range ids {
		if _, err := tx.Exec(`INSERT INTO purge_ids (id) VALUES (?)`, id); err != nil {
			return out, err
		}
	}
	if err := tx.QueryRow(`SELECT count(*) FROM events WHERE issue_id IN (SELECT id FROM purge_ids)`).Scan(&out.Events); err != nil {
		return out, err
	}
	steps := []string{
		`DELETE FROM digest_events WHERE event_id IN (SELECT id FROM events WHERE issue_id IN (SELECT id FROM purge_ids))`,
		`CREATE TEMP TABLE purge_files AS SELECT DISTINCT file FROM vault_notes WHERE issue_id IN (SELECT id FROM purge_ids)
			AND file NOT IN (SELECT file FROM vault_notes WHERE issue_id NOT IN (SELECT id FROM purge_ids))`,
		`DELETE FROM vault_notes WHERE file IN (SELECT file FROM purge_files)`,
		`DELETE FROM vault_lines WHERE file IN (SELECT file FROM purge_files)`,
		`DELETE FROM vault_notes WHERE issue_id IN (SELECT id FROM purge_ids)`,
		`DROP TABLE purge_files`,
		`DELETE FROM issues WHERE id IN (SELECT id FROM purge_ids)`,
		`DROP TABLE purge_ids`,
	}
	for i, q := range steps {
		res, err := tx.Exec(q)
		if err != nil {
			return out, fmt.Errorf("purge step %d: %w", i+1, err)
		}
		if strings.HasPrefix(q, "DELETE FROM issues") {
			n, _ := res.RowsAffected()
			out.Issues = int(n)
		}
	}
	return out, tx.Commit()
}
