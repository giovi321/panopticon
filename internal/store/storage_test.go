package store

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

func count(t *testing.T, db *sql.DB, q string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(q).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func addIssue(t *testing.T, s *Store, fp, st string, resolved time.Time) int64 {
	t.Helper()
	res, err := s.db.Exec(`INSERT INTO issues (fingerprint, rule_id, node, title, state, severity, opened, resolved)
		VALUES (?, 1, 'n', 't', ?, 'warning', ?, ?)`, fp, st, ts(resolved.Add(-time.Hour)), ts(resolved))
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	ev, err := s.db.Exec(`INSERT INTO events (issue_id, at, kind, actor, body) VALUES (?, ?, 'raised', 'engine', '')`, id, ts(resolved))
	if err != nil {
		t.Fatal(err)
	}
	eid, _ := ev.LastInsertId()
	if _, err := s.db.Exec(`INSERT INTO deliveries (issue_id, event_id, channel, kind, created_ms, next_ms) VALUES (?, ?, 'mqtt', 'raised', 0, 0)`, id, eid); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO delivery_attempts (delivery_id, at_ms, ok) SELECT id, 0, 1 FROM deliveries WHERE issue_id = ?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO digest_events (rule_id, channel, event_id, due_ms) VALUES (1, 'tg', ?, 0)`, eid); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO vault_notes (issue_id, number, file) VALUES (?, ?, ?)`, id, id, fp+".md"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO vault_lines (file, key, own, seq, text) VALUES (?, 'k', 1, 1, 'x')`, fp+".md"); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestPurgeResolvedKeepsOpenAndRecent(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 7, 3, 30, 0, 0, time.UTC)
	cutoff := now.AddDate(0, 0, -400)
	addIssue(t, s, "old1", "resolved", cutoff.Add(-24*time.Hour))
	addIssue(t, s, "old2", "resolved", cutoff.Add(-48*time.Hour).Add(123456789))
	recent := addIssue(t, s, "recent", "resolved", cutoff.Add(24*time.Hour))
	open := addIssue(t, s, "open", "open", cutoff.Add(-24*time.Hour)) // opened long ago, never resolved
	if _, err := s.db.Exec(`UPDATE issues SET resolved = '' WHERE id = ?`, open); err != nil {
		t.Fatal(err)
	}
	// A recurrence shares a note file with an old resolved issue: the link stays.
	old3 := addIssue(t, s, "shared", "resolved", cutoff.Add(-72*time.Hour))
	if _, err := s.db.Exec(`UPDATE vault_notes SET file = 'shared.md' WHERE issue_id = ?`, recent); err != nil {
		t.Fatal(err)
	}
	_ = old3

	p, err := s.PurgeResolved(cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if p.Issues != 3 || p.Events != 3 {
		t.Fatalf("purged %+v", p)
	}
	for q, want := range map[string]int{
		`SELECT count(*) FROM issues`:            2,
		`SELECT count(*) FROM events`:            2,
		`SELECT count(*) FROM deliveries`:        2,
		`SELECT count(*) FROM delivery_attempts`: 2,
		`SELECT count(*) FROM digest_events`:     2,
		`SELECT count(*) FROM vault_notes`:       2, // recent (now in shared.md) and open
		`SELECT count(*) FROM vault_lines`:       3, // recent.md, open.md, and shared.md, which recent still uses
	} {
		if got := count(t, s.db, q); got != want {
			t.Errorf("%s = %d, want %d", q, got, want)
		}
	}
	var st string
	if err := s.db.QueryRow(`SELECT state FROM issues WHERE id = ?`, open).Scan(&st); err != nil || st != "open" {
		t.Fatalf("open issue: %q %v", st, err)
	}
	if again, _ := s.PurgeResolved(cutoff); again.Issues != 0 {
		t.Fatalf("second run purged %+v", again)
	}
}

func TestSnapshotIsValidCopy(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Save([]state.Node{{ID: "a", Name: "A"}}, nil); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "copy.db")
	if err := s.Snapshot(dest); err != nil {
		t.Fatal(err)
	}
	c, err := Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	n, _, err := c.Load()
	if err != nil || len(n) != 1 || n[0].ID != "a" {
		t.Fatalf("copy nodes %+v %v", n, err)
	}
}
