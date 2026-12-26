package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/config"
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
	want := []string{"issues", "history", "notices", "mcp_audit", "spend", "settings_audit", "auth_events", "sessions", "smart", "gate", "check_results", "check_history", "telegram_actions", "snapshots"}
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

func TestCheckStoresRegistered(t *testing.T) {
	ids := StoreIDs()
	s := openTemp(t)
	infos, err := s.DataStores()
	if err != nil {
		t.Fatal(err)
	}
	for id, key := range map[string]string{
		"check_results": "storage.retention.check_results_days",
		"check_history": "storage.retention.check_rollups_days",
	} {
		if !slices.Contains(ids, id) {
			t.Errorf("%s not registered: %v", id, ids)
		}
		for _, i := range infos {
			if i.ID == id && i.RetentionKey != key {
				t.Errorf("%s: retention key %q, want %q", id, i.RetentionKey, key)
			}
		}
	}
	d, z := 7, 0
	var cfg config.Config
	cfg.Storage.Retention.CheckResultsDays, cfg.Storage.Retention.CheckRollupsDays = &d, &z
	p := RetentionPolicy(cfg)
	if p["check_results"] != 7*24*time.Hour || p["check_history"] != 0 {
		t.Errorf("policy %v %v", p["check_results"], p["check_history"])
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
		if _, err := s.db.Exec(`INSERT INTO ai_spend (day, target_id, task, usd, runs) VALUES (?, 't', 'triage', 1, 1)`, d); err != nil {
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

// The page counts stand in when dbstat is missing: with enough rows the
// estimate is the share of the file, well above the one-page minimum.
func TestSizeFallback(t *testing.T) {
	s := openTemp(t)
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	addNotices(t, s, 2000, now, "sent")
	var page int64
	if err := s.db.QueryRow(`PRAGMA page_size`).Scan(&page); err != nil {
		t.Fatal(err)
	}
	s.data.dbstat = false
	infos, err := s.DataStores()
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range infos {
		if i.ID == "notices" && i.Bytes <= 4*page {
			t.Errorf("fallback size %d, page %d: the share was not used", i.Bytes, page)
		}
		if i.ID == "mcp_audit" && i.Rows == 0 && i.Bytes != page {
			t.Errorf("empty store size %d, want one page", i.Bytes)
		}
	}
}

// The fallback counts the tables once per call, not once per store.
func TestSizeFallbackCountsTablesOnce(t *testing.T) {
	s := openTemp(t)
	s.data.dbstat = false
	if _, err := s.DataStores(); err != nil {
		t.Fatal(err)
	}
	first := s.data.scans
	if first == 0 {
		t.Fatal("fallback counted nothing")
	}
	if _, err := s.DataStores(); err != nil {
		t.Fatal(err)
	}
	if got := s.data.scans - first; got != first {
		t.Errorf("second call counted %d tables, first %d", got, first)
	}
	var tables int
	if err := s.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`).Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if first != tables {
		t.Errorf("counted %d tables in one call, the database has %d", first, tables)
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

// A store that registers a retention function is pruned from the policy,
// with no entry added anywhere else.
func TestRegisteredStoreCarriesRetention(t *testing.T) {
	RegisterStore(StoreDef{ID: "extra2", Label: "Extra", RetentionKey: "x.days",
		Retention: func(c config.Config) time.Duration { return days(c.Storage.Retention.SpendDays) },
		Prune:     func(*Store, time.Time) (int64, error) { return 0, nil }})
	t.Cleanup(func() { unregisterStore("extra2") })
	d := 30
	var cfg config.Config
	cfg.Storage.Retention.SpendDays = &d
	p := RetentionPolicy(cfg)
	if p["extra2"] != 30*24*time.Hour {
		t.Errorf("extra2 retention %v", p["extra2"])
	}
	if _, ok := p["snapshots"]; ok {
		t.Error("snapshots has a retention function")
	}
}

// The temp files of VACUUM go to a folder under the database folder, so a
// read-only /tmp does not stop Compact.
func TestCompactTempFilesUnderDatabaseFolder(t *testing.T) {
	s := openTemp(t)
	tmp := filepath.Join(filepath.Dir(s.path), "tmp")
	if fi, err := os.Stat(tmp); err != nil || !fi.IsDir() {
		t.Fatalf("temp folder: %v", err)
	}
	pad := strings.Repeat("x", 900)
	for i := 0; i < 12000; i++ {
		if _, err := s.db.Exec(`INSERT INTO mcp_audit (at, actor, tool, outcome, arguments) VALUES (?, 'a', 't', 'ok', ?)`,
			fmt.Sprintf("2026-01-01T00:00:%02d.%06dZ", i%60, i), pad); err != nil {
			t.Fatal(err)
		}
	}
	s.SetFreeDisk(func(string) (uint64, error) { return 1 << 40, nil })
	// SQLite reads the folder from this process-wide pragma; the fallbacks
	// (TMPDIR and kin) must not be needed.
	var got string
	if err := s.db.QueryRow(`PRAGMA temp_store_directory`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != tmp {
		t.Fatalf("temp_store_directory %q, want %q", got, tmp)
	}
	t.Setenv("TMPDIR", filepath.Join(filepath.Dir(tmp), "missing"))
	t.Setenv("SQLITE_TMPDIR", filepath.Join(filepath.Dir(tmp), "missing"))
	if _, err := s.Compact(); err != nil {
		t.Fatalf("compact with TMPDIR missing: %v", err)
	}
	// Negative half, Windows only: there SQLite uses the set folder unchecked,
	// so a file in its place makes VACUUM fail. On Unix SQLite skips an
	// unusable temp folder and falls back to /tmp, so the call succeeds.
	if runtime.GOOS != "windows" {
		return
	}
	if err := os.Remove(tmp); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tmp, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Compact(); err == nil {
		t.Fatal("compact did not use the temp folder")
	}
	if err := os.Remove(tmp); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Compact(); err != nil {
		t.Fatalf("compact with the folder back: %v", err)
	}
}

// The free-space check counts the log, and the temp copy that lands in the
// database folder: 2 x database + log.
func TestCompactNeedCountsWALAndTempCopy(t *testing.T) {
	s := openTemp(t)
	addNotices(t, s, 200, time.Now(), "sent")
	db, err := os.Stat(s.path)
	if err != nil {
		t.Fatal(err)
	}
	wal, err := os.Stat(s.path + "-wal")
	if err != nil || wal.Size() == 0 {
		t.Fatalf("no wal to count: %v", err)
	}
	want := uint64(2*db.Size() + wal.Size())
	s.SetFreeDisk(func(string) (uint64, error) { return want - 1, nil })
	_, err = s.Compact()
	var low *LowDiskError
	if !errors.As(err, &low) {
		t.Fatalf("err %v", err)
	}
	if low.Need != want {
		t.Errorf("need %d, want %d", low.Need, want)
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
