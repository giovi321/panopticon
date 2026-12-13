package store

import (
	"path/filepath"
	"testing"
)

func TestMigration0034MovesSpend(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.db")
	s := openAt(t, path, 33)
	t.Cleanup(func() { s.db.Close() })
	mustExec(t, s.db, `INSERT INTO triage_spend (day, target, usd, runs) VALUES ('2026-12-01', 'host1', 1.25, 3), ('2026-12-02', 'host2', 0.5, 1)`)
	if err := s.migrateTo(0); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, s, `SELECT count(*) FROM ai_spend`); n != 2 {
		t.Fatalf("%d ai_spend rows, want 2", n)
	}
	var usd float64
	var runs int
	var task string
	if err := s.db.QueryRow(`SELECT usd, runs, task FROM ai_spend WHERE day = '2026-12-01' AND target_id = 'host1'`).Scan(&usd, &runs, &task); err != nil {
		t.Fatal(err)
	}
	if usd != 1.25 || runs != 3 || task != "triage" {
		t.Errorf("row %v %d %q", usd, runs, task)
	}
	if n := countRows(t, s, `SELECT count(*) FROM sqlite_master WHERE name = 'triage_spend'`); n != 0 {
		t.Errorf("triage_spend still exists")
	}
}

func TestSpendDaySumsTasks(t *testing.T) {
	s := openTemp(t)
	if err := s.AddSpend("2026-12-07", "t1", "triage", 1.5, 100, 20); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSpend("2026-12-07", "t1", "smart-review", 0.5, 10, 5); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSpend("2026-12-07", "t1", "triage", 0.25, 1, 1); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSpend("2026-12-07", "t2", "triage", 9, 0, 0); err != nil {
		t.Fatal(err)
	}
	total, by, err := s.SpendDay("2026-12-07", "t1")
	if err != nil {
		t.Fatal(err)
	}
	if total != 2.25 || by["triage"] != 1.75 || by["smart-review"] != 0.5 || len(by) != 2 {
		t.Errorf("total %v by %v", total, by)
	}
	var runs, in, out int
	if err := s.db.QueryRow(`SELECT runs, tokens_in, tokens_out FROM ai_spend WHERE day = '2026-12-07' AND target_id = 't1' AND task = 'triage'`).Scan(&runs, &in, &out); err != nil {
		t.Fatal(err)
	}
	if runs != 2 || in != 101 || out != 21 {
		t.Errorf("runs %d in %d out %d", runs, in, out)
	}
	total, by, err = s.SpendDay("2026-12-08", "t1")
	if err != nil || total != 0 || len(by) != 0 {
		t.Errorf("empty day: %v %v %v", total, by, err)
	}
}
