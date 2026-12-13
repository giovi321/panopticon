package storage

import (
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/store"
)

var day = 24 * time.Hour

func retentionRig(t *testing.T, policy map[string]time.Duration) (*Keeper, *store.Store, string, time.Time) {
	t.Helper()
	s, dir := openStore(t)
	now := time.Date(2026, 12, 12, 3, 30, 0, 0, time.UTC)
	fc := &fakeClock{now: now}
	k, err := New(s, Options{Dir: filepath.Join(dir, "snaps"), Keep: 2, At: "03:30", Clock: fc.clock(), Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	k.SetPolicy(func() map[string]time.Duration { return policy })
	return k, s, filepath.Join(dir, "snaps"), now
}

func oldNotices(t *testing.T, s *store.Store, n int, at time.Time) {
	t.Helper()
	for i := 0; i < n; i++ {
		ref := at.Format(time.RFC3339) + string(rune('a'+i))
		if err := s.InsertNotices([]channels.NewNotice{{Channel: "c", Kind: "k", Title: "t", Body: "b", Ref: ref}}, at); err != nil {
			t.Fatal(err)
		}
	}
	ns, _ := s.Notices()
	for _, x := range ns {
		if err := s.RecordNoticeAttempt(x.ID, at, "", channels.StatusSent, at); err != nil {
			t.Fatal(err)
		}
	}
}

func TestApplyRetentionReportsRows(t *testing.T) {
	k, s, _, now := retentionRig(t, map[string]time.Duration{"notices": 30 * day})
	oldNotices(t, s, 4, now.Add(-45*day))
	n, err := k.ApplyRetention("notices")
	if err != nil || n != 4 {
		t.Fatalf("deleted %d err %v", n, err)
	}
	infos, _ := s.DataStores()
	for _, i := range infos {
		if i.ID == "notices" && (i.LastRun == "" || i.LastResult != "deleted 4") {
			t.Errorf("last run %+v", i)
		}
	}
}

// seedOld puts a row older than any retention into every store of the page.
func seedOld(t *testing.T, s *store.Store, now time.Time) {
	t.Helper()
	old := now.Add(-900 * day)
	oldNotices(t, s, 4, old)
	if err := s.PutMCPAudit(store.MCPAuditRow{At: old, Actor: "a", Tool: "t", Outcome: "ok"}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSpend(old.Format("2006-01-02"), "t", "triage", 0.5, 0, 0); err != nil {
		t.Fatal(err)
	}
	// The audit row takes the real time, so it is not old, but it is seeded.
	if err := s.PutSettings([]store.SettingRow{{Key: "k", Value: json.RawMessage(`1`)}}, "a", "ui"); err != nil {
		t.Fatal(err)
	}
}

func rowsOf(t *testing.T, s *store.Store) map[string]int64 {
	t.Helper()
	infos, err := s.DataStores()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int64{}
	for _, i := range infos {
		out[i.ID] = i.Rows
	}
	return out
}

// A new key left at 0 keeps everything, in every store.
func TestNewRetentionDefaultKeeps(t *testing.T) {
	k, s, _, now := retentionRig(t, map[string]time.Duration{"notices": 0})
	seedOld(t, s, now)
	before := rowsOf(t, s)
	for _, id := range []string{"notices", "mcp_audit", "spend", "settings_audit", "history"} {
		if n, err := k.ApplyRetention(id); err != nil || n != 0 {
			t.Errorf("%s: deleted %d err %v", id, n, err)
		}
	}
	k.RunOnce()
	after := rowsOf(t, s)
	for _, id := range []string{"notices", "mcp_audit", "spend", "settings_audit"} {
		if before[id] == 0 {
			t.Errorf("%s was not seeded", id)
		}
		if after[id] != before[id] {
			t.Errorf("%s: %d rows before, %d after", id, before[id], after[id])
		}
	}
}

// A store a later feature registers is pruned by the nightly run, from its
// own retention function. It stays registered: it is inert for the other
// tests, whose policy has no entry for it.
func TestRegisteredStoreIsPrunedByRunOnce(t *testing.T) {
	var cutoff time.Time
	t.Cleanup(func() { store.UnregisterStoreForTest("later") })
	store.RegisterStore(store.StoreDef{ID: "later", Label: "Later", RetentionKey: "later.days",
		Retention: func(config.Config) time.Duration { return 10 * day },
		Prune:     func(_ *store.Store, c time.Time) (int64, error) { cutoff = c; return 2, nil }})
	s, dir := openStore(t)
	now := time.Date(2026, 12, 12, 3, 30, 0, 0, time.UTC)
	fc := &fakeClock{now: now}
	k, err := New(s, Options{Dir: filepath.Join(dir, "snaps"), Keep: 2, At: "03:30", Clock: fc.clock(), Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	k.SetPolicy(func() map[string]time.Duration { return PolicyFrom(config.Config{}) })
	k.RunOnce()
	if !cutoff.Equal(now.Add(-10 * day)) {
		t.Errorf("cutoff %v", cutoff)
	}
}

func TestApplyRetentionUnknownStore(t *testing.T) {
	k, _, _, _ := retentionRig(t, nil)
	if _, err := k.ApplyRetention("nope"); !errors.Is(err, ErrUnknownStore) {
		t.Errorf("err %v", err)
	}
}

// The nightly run reads the policy afresh each time.
func TestRunOnceReadsPolicyEachRun(t *testing.T) {
	policy := map[string]time.Duration{}
	k, s, _, now := retentionRig(t, policy)
	oldNotices(t, s, 3, now.Add(-45*day))
	if err := s.PutMCPAudit(store.MCPAuditRow{At: now.Add(-100 * day), Actor: "a", Tool: "t", Outcome: "ok"}); err != nil {
		t.Fatal(err)
	}
	k.RunOnce()
	if ns, _ := s.Notices(); len(ns) != 3 {
		t.Fatalf("pruned with retention 0: %d left", len(ns))
	}
	policy["notices"] = 30 * day // changed in Settings between two runs
	policy["mcp_audit"] = 90 * day
	k.RunOnce()
	if ns, _ := s.Notices(); len(ns) != 0 {
		t.Errorf("%d notices left", len(ns))
	}
	if rows, _ := s.MCPAudit(10); len(rows) != 0 {
		t.Errorf("%d audit rows left", len(rows))
	}
}

func TestApplyRetentionSnapshotsAndIssues(t *testing.T) {
	k, _, dir, _ := retentionRig(t, nil)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"panopticon-2026-12-01.db", "panopticon-2026-12-02.db", "panopticon-2026-12-03.db", "other.txt"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := k.ApplyRetention("snapshots"); err != nil || n != 1 {
		t.Fatalf("snapshots: %d %v", n, err)
	}
	if err := k.SetOptions(Options{Dir: dir, Keep: 0, At: "03:30"}); err != nil {
		t.Fatal(err)
	}
	if n, err := k.ApplyRetention("snapshots"); err != nil || n != 0 || len(names(t, dir)) != 3 {
		t.Fatalf("keep 0: %d %v %v", n, err, names(t, dir))
	}
	if n, err := k.ApplyRetention("issues"); err != nil || n != 0 {
		t.Fatalf("issues with retention 0: %d %v", n, err)
	}
}

func TestSnapshotNowAndInfo(t *testing.T) {
	k, _, dir, now := retentionRig(t, nil)
	name, err := k.SnapshotNow()
	if err != nil || name != "panopticon-2026-12-12.db" {
		t.Fatalf("%q %v", name, err)
	}
	if at, err := k.Last(); err != nil || !at.Equal(now) {
		t.Errorf("last %v %v", at, err)
	}
	if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
		t.Error(err)
	}
	rows, bytes, oldest, err := k.SnapshotInfo()
	if err != nil || rows != 1 || bytes <= 0 || oldest != "2026-12-12" {
		t.Errorf("info %d %d %q %v", rows, bytes, oldest, err)
	}
	if err := k.SetOptions(Options{Dir: dir, Keep: 0, At: "03:30"}); err != nil {
		t.Fatal(err)
	}
	if _, err := k.SnapshotNow(); !errors.Is(err, ErrSnapshotsOff) {
		t.Errorf("keep 0: %v", err)
	}
}

func TestSnapshotInfoNoFolder(t *testing.T) {
	k, _, _, _ := retentionRig(t, nil)
	if rows, bytes, oldest, err := k.SnapshotInfo(); err != nil || rows != 0 || bytes != 0 || oldest != "" {
		t.Errorf("%d %d %q %v", rows, bytes, oldest, err)
	}
}
