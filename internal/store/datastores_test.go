package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
)

func storeIDs(t *testing.T, s *Store) []string {
	t.Helper()
	infos, err := s.DataStores()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, i := range infos {
		out = append(out, i.ID)
	}
	return out
}

func TestDataStoresListed(t *testing.T) {
	s := openTemp(t)
	got := storeIDs(t, s)
	want := []string{"issues", "history", "notices", "mcp_audit", "spend", "settings_audit", "snapshots"}
	if len(got) != len(want) {
		t.Fatalf("stores %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("store %d: %s, want %s", i, got[i], want[i])
		}
	}
	infos, _ := s.DataStores()
	if infos[0].RetentionKey != "storage.retention.resolved_days" || infos[1].RetentionKey != "history.retention" ||
		infos[2].RetentionKey != "storage.retention.notices_days" {
		t.Errorf("retention keys: %+v", infos[:3])
	}
}

func addNotices(t *testing.T, s *Store, n int, at time.Time, status string) {
	t.Helper()
	for i := 0; i < n; i++ {
		if err := s.InsertNotices([]channels.NewNotice{{Channel: "c", Kind: "k", Title: "t", Body: "b", Ref: at.Format(time.RFC3339Nano) + status + string(rune('a'+i%26)) + string(rune('a'+i/26))}}, at); err != nil {
			t.Fatal(err)
		}
	}
	if status != "pending" {
		if _, err := s.db.Exec(`UPDATE notices SET status = ? WHERE created_ms = ?`, status, ms(at)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPruneNoticesKeepsNewerAndPending(t *testing.T) {
	s := openTemp(t)
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	addNotices(t, s, 3, now.AddDate(0, 0, -40), "sent")
	addNotices(t, s, 2, now.AddDate(0, 0, -40).Add(time.Second), "pending") // undelivered: kept
	addNotices(t, s, 4, now.AddDate(0, 0, -29), "sent")
	n, err := s.PruneStore("notices", now.AddDate(0, 0, -30))
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Errorf("deleted %d, want 3", n)
	}
	left, _ := s.Notices()
	if len(left) != 6 {
		t.Errorf("%d notices left, want 6", len(left))
	}
}

func TestPruneBatches(t *testing.T) {
	s := openTemp(t)
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	addNotices(t, s, pruneBatch+50, now.AddDate(0, 0, -40), "sent")
	n, err := s.PruneStore("notices", now.AddDate(0, 0, -30))
	if err != nil {
		t.Fatal(err)
	}
	if n != pruneBatch+50 {
		t.Errorf("deleted %d, want %d", n, pruneBatch+50)
	}
}

func TestPruneZeroCutoffDeletesNothing(t *testing.T) {
	s := openTemp(t)
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	addNotices(t, s, 3, now.AddDate(0, 0, -400), "sent")
	n, err := s.PruneStore("notices", time.Time{})
	if err != nil || n != 0 {
		t.Fatalf("n %d err %v", n, err)
	}
	if left, _ := s.Notices(); len(left) != 3 {
		t.Errorf("%d notices left", len(left))
	}
}

func TestPruneMCPAuditWindowEdge(t *testing.T) {
	s := openTemp(t)
	cut := time.Date(2026, 11, 12, 10, 0, 0, 0, time.UTC)
	for _, at := range []time.Time{cut.Add(-time.Hour), cut.Add(500 * time.Millisecond), cut.Add(time.Hour)} {
		if err := s.PutMCPAudit(MCPAuditRow{At: at, Actor: "a", Tool: "t", Outcome: "ok"}); err != nil {
			t.Fatal(err)
		}
	}
	n, err := s.PruneStore("mcp_audit", cut)
	if err != nil || n != 1 {
		t.Fatalf("n %d err %v", n, err)
	}
	rows, _ := s.MCPAudit(10)
	if len(rows) != 2 {
		t.Errorf("%d rows left, want 2 (nothing inside the window goes)", len(rows))
	}
}

func TestPruneSpendAndSettingsAudit(t *testing.T) {
	s := openTemp(t)
	for _, d := range []string{"2026-01-01", "2026-12-11"} {
		if _, err := s.db.Exec(`INSERT INTO triage_spend (day, target, usd, runs) VALUES (?, 't', 1, 1)`, d); err != nil {
			t.Fatal(err)
		}
	}
	cut := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	if n, err := s.PruneStore("spend", cut); err != nil || n != 1 {
		t.Fatalf("spend n %d err %v", n, err)
	}
	old := cut.AddDate(0, -1, 0)
	if err := insertAudit(s.db, old, "a", "ui", "k", nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := insertAudit(s.db, cut.Add(time.Nanosecond), "a", "ui", "k", nil, nil); err != nil {
		t.Fatal(err)
	}
	if n, err := s.PruneStore("settings_audit", cut); err != nil || n != 1 {
		t.Fatalf("audit n %d err %v", n, err)
	}
	if rows, _ := s.SettingsAudit(10, 0); len(rows) != 1 {
		t.Errorf("%d audit rows left, want 1", len(rows))
	}
}

func TestPruneHistoryStore(t *testing.T) {
	s := openTemp(t)
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	v := 1.0
	if err := s.AppendHistory([]HistoryRow{{Item: "i", At: now.Add(-48 * time.Hour), Num: &v}, {Item: "i", At: now, Num: &v}}); err != nil {
		t.Fatal(err)
	}
	if n, err := s.PruneStore("history", now.Add(-24*time.Hour)); err != nil || n != 1 {
		t.Fatalf("n %d err %v", n, err)
	}
}

func TestPruneUnknownStore(t *testing.T) {
	s := openTemp(t)
	if _, err := s.PruneStore("nope", time.Now()); !errors.Is(err, ErrNoStore) {
		t.Errorf("err %v", err)
	}
}

func TestInfoRowsOldestAndRun(t *testing.T) {
	s := openTemp(t)
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	addNotices(t, s, 5, now.AddDate(0, 0, -3), "sent")
	s.RecordRetentionRun("notices", now, "deleted 2")
	t.Logf("dbstat available: %v", s.data.dbstat)
	infos, err := s.DataStores()
	if err != nil {
		t.Fatal(err)
	}
	var n StoreInfo
	for _, i := range infos {
		if i.ID == "notices" {
			n = i
		}
	}
	if n.Rows != 5 || n.Oldest == "" || n.LastResult != "deleted 2" || n.LastRun == "" {
		t.Errorf("notices row: %+v", n)
	}
	if n.Bytes <= 0 {
		t.Errorf("bytes %d", n.Bytes)
	}
}

// The page counts stand in when dbstat is missing.
func TestSizeFallback(t *testing.T) {
	s := openTemp(t)
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	addNotices(t, s, 20, now, "sent")
	s.data.dbstat = false
	infos, err := s.DataStores()
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range infos {
		if i.ID == "notices" && i.Bytes <= 0 {
			t.Errorf("fallback size %d", i.Bytes)
		}
		if i.ID == "mcp_audit" && i.Rows == 0 && i.Bytes < 0 {
			t.Errorf("empty store size %d", i.Bytes)
		}
	}
}

func TestRegisterStore(t *testing.T) {
	s := openTemp(t)
	if _, err := s.db.Exec(`CREATE TABLE extra_events (at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	called := false
	RegisterStore(StoreDef{ID: "extra", Label: "Extra", Tables: []string{"extra_events"}, RetentionKey: "x.days",
		Oldest: func(*Store) (string, error) { return "", nil },
		Prune:  func(*Store, time.Time) (int64, error) { called = true; return 7, nil }})
	t.Cleanup(func() { unregisterStore("extra") })
	got := storeIDs(t, s)
	if got[len(got)-1] != "extra" {
		t.Errorf("stores %v", got)
	}
	if n, err := s.PruneStore("extra", time.Now()); err != nil || n != 7 || !called {
		t.Errorf("n %d err %v called %v", n, err, called)
	}
}

func TestCompactRefusesOnLowDisk(t *testing.T) {
	s := openTemp(t)
	addNotices(t, s, 10, time.Now(), "sent")
	var probed string
	s.SetFreeDisk(func(dir string) (uint64, error) { probed = dir; return 1, nil })
	_, err := s.Compact()
	var low *LowDiskError
	if !errors.As(err, &low) {
		t.Fatalf("err %v", err)
	}
	if probed != filepath.Dir(s.path) {
		t.Errorf("probed %q", probed)
	}
	if low.Have != 1 || low.Need == 0 {
		t.Errorf("%+v", low)
	}
}

func TestCompactRuns(t *testing.T) {
	s := openTemp(t)
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	addNotices(t, s, 300, now.AddDate(0, 0, -40), "sent")
	if _, err := s.PruneStore("notices", now); err != nil {
		t.Fatal(err)
	}
	s.SetFreeDisk(func(string) (uint64, error) { return 1 << 40, nil })
	r, err := s.Compact()
	if err != nil {
		t.Fatal(err)
	}
	if r.After >= r.Before {
		t.Errorf("before %d after %d", r.Before, r.After)
	}
}

func TestCompactRefusesWhenProbeFails(t *testing.T) {
	s := openTemp(t)
	s.SetFreeDisk(func(string) (uint64, error) { return 0, errors.New("no statfs") })
	if _, err := s.Compact(); err == nil {
		t.Error("compact ran without knowing the free space")
	}
}

func TestFreeDiskProbeWorks(t *testing.T) {
	n, err := freeDisk(t.TempDir())
	if err != nil || n == 0 {
		t.Errorf("free %d err %v", n, err)
	}
}

func TestSnapshotInfoHook(t *testing.T) {
	s := openTemp(t)
	s.SetSnapshotInfo(func() (int64, int64, string, error) { return 3, 4096, "2026-12-01", nil })
	infos, _ := s.DataStores()
	var sn *StoreInfo
	for i := range infos {
		if infos[i].ID == "snapshots" {
			sn = &infos[i]
		}
	}
	if sn == nil || sn.Rows != 3 || sn.Bytes != 4096 || sn.Oldest != "2026-12-01" || sn.RetentionKey != "storage.snapshot.keep" {
		t.Errorf("snapshots row %+v", sn)
	}
}
