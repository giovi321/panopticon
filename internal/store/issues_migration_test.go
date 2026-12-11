package store

import (
	"path/filepath"
	"strings"
	"testing"
)

const issuesLayout = `{"version":1,"cards":[
 {"id":"p","type":"problems","x":0,"y":0,"w":3,"h":3,"settings":{}},
 {"id":"m","type":"minimap","x":3,"y":0,"w":3,"h":3,"settings":{"hl":"problems,down"}},
 {"id":"s","type":"stat","x":6,"y":0,"w":3,"h":3,"settings":{"metric":"problems.critical"}},
 {"id":"f","type":"figures","x":9,"y":0,"w":3,"h":3,"settings":{"metrics":["problems.open","hosts.down"]}}]}`

const plainLayout = `{"version":1,"cards":[ {"id":"g","type":"gauge","x":0,"y":0,"w":3,"h":3,"settings":{"node":"ups"}} ]}`

// openAt27 builds a database at version 27 with two issues and every row
// that points at them.
func openAt27(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "p.db")
	s := openAt(t, path, 27)
	db := s.db
	mustExec(t, db, `INSERT INTO rules (name, type, sel_key) VALUES ('Down', 'availability', '')`)
	mustExec(t, db, `INSERT INTO problems (id, fingerprint, rule_id, node, item_key, title, state, severity, opened) VALUES
		(4, 'fp4', 1, 'ups', 'k', 't', 'resolved', 'warning', 'x'),
		(7, 'fp7', 1, 'ups', 'k', 't', 'open', 'warning', 'x')`)
	mustExec(t, db, `INSERT INTO events (problem_id, at, kind, actor, body) VALUES (4, 'x', 'raised', 'engine', ''), (7, 'x', 'raised', 'engine', '')`)
	mustExec(t, db, `INSERT INTO folds (problem_id, fingerprint, rule_id, node, item_key, name, title, at) VALUES (7, 'fp7', 1, 'ups', 'k', 'n', 't', 'x')`)
	mustExec(t, db, `INSERT INTO deliveries (problem_id, event_id, channel, kind, created_ms, next_ms) VALUES (7, 2, 'mqtt', 'raised', 0, 0)`)
	mustExec(t, db, `INSERT INTO tracked (problem_id, fingerprint, at, reason) VALUES (7, 'fp7', 'x', 'r')`)
	mustExec(t, db, `INSERT INTO vault_notes (problem_id, number, file) VALUES (7, 246, 'n.md')`)
	mustExec(t, db, `INSERT INTO notices (channel, kind, title, body, problem_id, created_ms, next_ms) VALUES ('c', 'k', 't', 'b', 7, 0, 0)`)
	mustExec(t, db, `INSERT OR REPLACE INTO dashboards (id, name, layout, created_at, updated_at) VALUES ('home', 'Home', ?, 'x', 'x')`, issuesLayout)
	mustExec(t, db, `INSERT INTO dashboards (id, name, layout, created_at, updated_at) VALUES ('plain', 'Plain', ?, 'x', 'x')`, plainLayout)
	for n := 1; n <= 2; n++ {
		mustExec(t, db, `INSERT INTO dashboard_versions (dashboard, n, at, actor, source, name, layout) VALUES ('home', ?, 'x', 'a', 'web', 'Home', ?)`, n, issuesLayout)
	}
	if err := s.migrateTo(0); err != nil {
		t.Fatal(err)
	}
	return s, path
}

func countRows(t *testing.T, s *Store, q string, args ...any) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}

func TestMigration28KeepsRowsAndKeys(t *testing.T) {
	s, _ := openAt27(t)
	defer s.Close()
	if n := countRows(t, s, `SELECT count(*) FROM issues`); n != 2 {
		t.Fatalf("issues = %d", n)
	}
	for _, tb := range []string{"events", "folds", "deliveries", "tracked", "vault_notes", "notices"} {
		if n := countRows(t, s, `SELECT count(*) FROM `+tb+` WHERE issue_id = 7`); n != 1 {
			t.Fatalf("%s rows for issue 7 = %d", tb, n)
		}
	}
	rows, err := s.db.Query(`PRAGMA foreign_key_check`)
	if err != nil {
		t.Fatal(err)
	}
	if rows.Next() {
		t.Fatal("foreign_key_check returned a row")
	}
	rows.Close()
	mustExec(t, s.db, `DELETE FROM issues WHERE id = 7`)
	for _, tb := range []string{"events", "folds", "deliveries"} {
		if n := countRows(t, s, `SELECT count(*) FROM `+tb+` WHERE issue_id = 7`); n != 0 {
			t.Fatalf("%s kept %d rows after the issue was deleted", tb, n)
		}
	}
}

func TestMigration28Indexes(t *testing.T) {
	s, _ := openAt27(t)
	defer s.Close()
	for _, ix := range []string{"issues_one_active", "issues_node", "events_issue", "folds_issue", "deliveries_issue"} {
		if n := countRows(t, s, `SELECT count(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, ix); n != 1 {
			t.Fatalf("index %s missing", ix)
		}
	}
	for _, ix := range []string{"problems_one_active", "problems_node", "events_problem", "folds_problem", "deliveries_problem"} {
		if n := countRows(t, s, `SELECT count(*) FROM sqlite_master WHERE name = ?`, ix); n != 0 {
			t.Fatalf("old index %s still there", ix)
		}
	}
	if _, err := s.db.Exec(`INSERT INTO issues (fingerprint, rule_id, node, item_key, title, state, severity, opened) VALUES ('fp7', 1, 'ups', 'k', 't', 'open', 'warning', 'x')`); err == nil {
		t.Fatal("second active issue with the same fingerprint was accepted")
	}
}

func TestMigration28Layouts(t *testing.T) {
	s, _ := openAt27(t)
	defer s.Close()
	check := func(what, got string) {
		t.Helper()
		for _, w := range []string{`"type":"issues"`, `"hl":"issues,down"`, `"metric":"issues.critical"`, `"metrics":["issues.open","hosts.down"]`} {
			if !strings.Contains(got, w) {
				t.Errorf("%s lacks %s: %s", what, w, got)
			}
		}
		if strings.Contains(got, "problems") {
			t.Errorf("%s still names problems: %s", what, got)
		}
	}
	var l string
	if err := s.db.QueryRow(`SELECT layout FROM dashboards WHERE id = 'home'`).Scan(&l); err != nil {
		t.Fatal(err)
	}
	check("dashboard", l)
	rows, err := s.db.Query(`SELECT layout FROM dashboard_versions`)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for rows.Next() {
		rows.Scan(&l)
		check("version", l)
		n++
	}
	rows.Close()
	if n != 2 {
		t.Fatalf("versions = %d", n)
	}
	if err := s.db.QueryRow(`SELECT layout FROM dashboards WHERE id = 'plain'`).Scan(&l); err != nil || l != plainLayout {
		t.Fatalf("plain dashboard changed: %q %v", l, err)
	}
}

func TestRewriteIssueLayout(t *testing.T) {
	cases := []struct {
		name, in, want string
		changed        bool
	}{
		{"hl term", `{"cards":[{"type":"minimap","settings":{"hl":"down,problems"}}]}`, `"hl":"down,issues"`, true},
		{"hl term with space keeps original spacing", `{"cards":[{"type":"minimap","settings":{"hl":"down, problems"}}]}`, `"hl":"down, issues"`, true},
		{"hl prefix kept", `{"cards":[{"type":"minimap","settings":{"hl":"q:problems"}}]}`, `"hl":"q:problems"`, false},
		{"card type", `{"cards":[{"type":"problems","settings":{}}]}`, `"type":"issues"`, true},
		{"stat metric", `{"cards":[{"type":"stat","settings":{"metric":"problems.open"}}]}`, `"metric":"issues.open"`, true},
		{"figures", `{"cards":[{"type":"figures","settings":{"metrics":["hosts.down","problems.critical"]}}]}`, `"metrics":["hosts.down","issues.critical"]`, true},
		{"none", `{"cards":[{"type":"gauge","settings":{"node":"a"}}]}`, `"type":"gauge"`, false},
	}
	for _, c := range cases {
		got, changed, err := rewriteIssueLayout(c.in)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if changed != c.changed {
			t.Errorf("%s: changed = %v", c.name, changed)
		}
		if !strings.Contains(got, c.want) {
			t.Errorf("%s: %s lacks %s", c.name, got, c.want)
		}
		if !changed && got != c.in {
			t.Errorf("%s: unchanged layout was altered", c.name)
		}
	}
}
