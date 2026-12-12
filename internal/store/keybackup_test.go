package store

import (
	"strings"
	"testing"
	"time"
)

func TestKeyBackupStateIsDurable(t *testing.T) {
	s := openTemp(t)
	if _, ok, err := s.LastKeyBackup(); err != nil || ok {
		t.Fatalf("before a backup: ok %v err %v", ok, err)
	}
	t1 := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	if err := s.RecordKeyBackup("ann", "ui", "abcd1234abcd1234", t1); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordKeyBackup("cy", "ui", "abcd1234abcd1234", t1.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	b, ok, err := s.LastKeyBackup()
	if err != nil || !ok || b.Actor != "cy" || b.KeyID != "abcd1234abcd1234" || !b.At.Equal(t1.Add(time.Minute)) || len(b.Recent) != 2 {
		t.Fatalf("last = %+v ok %v err %v", b, ok, err)
	}
	if err := s.RecordKeyBackup("ann", "nowhere", "k", t1); err == nil {
		t.Error("unknown source accepted")
	}
}

// The backup time must outlive the audit retention.
func TestKeyBackupSurvivesAuditPruning(t *testing.T) {
	s := openTemp(t)
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	if err := s.RecordKeyBackup("ann", "ui", "k1", at); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PruneStore("settings_audit", at.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if audit, _ := s.SettingsAudit(10, 0); len(audit) != 0 {
		t.Fatalf("audit not pruned: %+v", audit)
	}
	b, ok, err := s.LastKeyBackup()
	if err != nil || !ok || b.Actor != "ann" || !b.At.Equal(at) {
		t.Fatalf("after pruning: %+v ok %v err %v", b, ok, err)
	}
}

func TestKeyBackupWritesBothOrNeither(t *testing.T) {
	at := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	t.Run("state write fails", func(t *testing.T) {
		s := openTemp(t)
		mustExec(t, s.db, `CREATE TRIGGER kb_boom BEFORE INSERT ON settings WHEN NEW.key = 'secrets_key_backup'
			BEGIN SELECT RAISE(ABORT, 'boom'); END`)
		if err := s.RecordKeyBackup("ann", "ui", "k", at); err == nil {
			t.Fatal("want the state write to fail")
		}
		if audit, _ := s.SettingsAudit(10, 0); len(audit) != 0 {
			t.Errorf("audit row written: %+v", audit)
		}
		if _, ok, _ := s.LastKeyBackup(); ok {
			t.Error("state written")
		}
	})
	t.Run("audit write fails", func(t *testing.T) {
		s := openTemp(t)
		mustExec(t, s.db, `CREATE TRIGGER ka_boom BEFORE INSERT ON settings_audit WHEN NEW.key = 'secrets-key-export'
			BEGIN SELECT RAISE(ABORT, 'boom'); END`)
		if err := s.RecordKeyBackup("ann", "ui", "k", at); err == nil {
			t.Fatal("want the audit write to fail")
		}
		if _, ok, _ := s.LastKeyBackup(); ok {
			t.Error("state written without its audit row")
		}
	})
}

func TestKeyBackupAuditRowHoldsNoKey(t *testing.T) {
	s := openTemp(t)
	if err := s.RecordKeyBackup("ann", "ui", "abcd", time.Now()); err != nil {
		t.Fatal(err)
	}
	rows, _ := s.SettingsAudit(10, 0)
	if len(rows) != 1 || rows[0].Key != "secrets-key-export" || rows[0].Actor != "ann" || rows[0].Via != "ui" {
		t.Fatalf("audit = %+v", rows)
	}
	raw, _, _ := s.Setting(KeyBackupSetting)
	if strings.Contains(string(raw), "secret") {
		t.Errorf("row = %s", raw)
	}
}
