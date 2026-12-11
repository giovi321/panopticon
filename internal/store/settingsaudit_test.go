package store

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func openTemp(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestPutSettingsAtomic(t *testing.T) {
	s := openTemp(t)
	err := s.PutSettings([]SettingRow{
		{Key: "storage.retention.resolved_days", Value: json.RawMessage(`30`)},
		{Key: "storage.snapshot.keep", Value: json.RawMessage(`{bad`)},
	}, "ann", "ui")
	if err == nil {
		t.Fatal("want an error for invalid JSON")
	}
	rows, err := s.SettingRows("storage.")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Errorf("rows stored: %+v", rows)
	}
	audit, err := s.SettingsAudit(10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(audit) != 0 {
		t.Errorf("audit rows: %+v", audit)
	}
}

func TestPutSettingsWritesAudit(t *testing.T) {
	s := openTemp(t)
	if err := s.PutSettings([]SettingRow{{Key: "storage.snapshot.keep", Value: json.RawMessage(`7`)}, {Key: "history.retention", Value: json.RawMessage(`"168h"`)}}, "ann", "ui"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutSettings([]SettingRow{{Key: "storage.snapshot.keep", Value: json.RawMessage(`9`)}, {Key: "history.retention", Delete: true}}, "bob", "api"); err != nil {
		t.Fatal(err)
	}
	rows, err := s.SettingRows("storage.")
	if err != nil || len(rows) != 1 || string(rows[0].Value) != "9" || rows[0].UpdatedBy != "bob" {
		t.Fatalf("rows = %+v err %v", rows, err)
	}
	if rows, _ := s.SettingRows("history."); len(rows) != 0 {
		t.Errorf("deleted row remains: %+v", rows)
	}
	audit, err := s.SettingsAudit(10, 0)
	if err != nil || len(audit) != 4 {
		t.Fatalf("audit = %+v err %v", audit, err)
	}
	// Newest first: the delete, then the change.
	if a := audit[0]; a.Key != "history.retention" || a.Actor != "bob" || a.Via != "api" || a.Old == nil || *a.Old != `"168h"` || a.New != nil {
		t.Errorf("delete audit = %+v", a)
	}
	if a := audit[1]; a.Key != "storage.snapshot.keep" || *a.Old != "7" || *a.New != "9" {
		t.Errorf("change audit = %+v", a)
	}
	older, err := s.SettingsAudit(10, audit[1].ID)
	if err != nil || len(older) != 2 {
		t.Errorf("before = %+v err %v", older, err)
	}
	if err := s.PutSettings([]SettingRow{{Key: "x", Value: json.RawMessage(`1`)}}, "ann", "bogus"); err == nil {
		t.Error("unknown via accepted")
	}
}

func TestSecretAuditHasNoValue(t *testing.T) {
	s := openTemp(t)
	first := SealedSecret{Ciphertext: []byte("CIPHER-ONE-xyz"), Nonce: []byte("nonce-one-12"), KeyID: []byte("kid")}
	second := SealedSecret{Ciphertext: []byte("CIPHER-TWO-xyz"), Nonce: []byte("nonce-two-12"), KeyID: []byte("kid")}
	if err := s.PutSecret("triage.api_key", first, "ann", "ui"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutSecret("triage.api_key", second, "ann", "ui"); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.Secret("triage.api_key")
	if err != nil || !ok || string(got.Ciphertext) != "CIPHER-TWO-xyz" || string(got.Nonce) != "nonce-two-12" || string(got.KeyID) != "kid" {
		t.Fatalf("secret = %+v ok %v err %v", got, ok, err)
	}
	if err := s.DeleteSecret("triage.api_key", "ann", "ui"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Secret("triage.api_key"); ok {
		t.Error("secret remains after delete")
	}
	if err := s.DeleteSecret("triage.api_key", "ann", "ui"); err != nil {
		t.Errorf("deleting a missing secret: %v", err)
	}
	audit, err := s.SettingsAudit(10, 0)
	if err != nil || len(audit) != 3 {
		t.Fatalf("audit = %+v err %v", audit, err)
	}
	want := []string{"cleared", "replaced", "set"}
	for i, a := range audit {
		if a.New == nil || *a.New != want[i] {
			t.Errorf("audit[%d].New = %v, want %s", i, a.New, want[i])
		}
		all := a.Key + a.Actor + a.Note
		if a.Old != nil {
			all += *a.Old
		}
		for _, bad := range []string{"CIPHER", "nonce-"} {
			if strings.Contains(all, bad) {
				t.Errorf("audit[%d] leaks %q: %+v", i, bad, a)
			}
		}
	}
}

func TestMigration0032KeepsStacklight(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.db")
	s := openAt(t, path, 31)
	mustExec(t, s.db, `INSERT INTO settings (key, value, updated_at) VALUES ('stacklight', '{"on":true}', '2026-12-10T00:00:00Z')`)
	if err := s.migrateTo(0); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	v, ok, err := s.Setting("stacklight")
	if err != nil || !ok || string(v) != `{"on":true}` {
		t.Fatalf("stacklight = %s ok %v err %v", v, ok, err)
	}
	rows, err := s.SettingRows("stack")
	if err != nil || len(rows) != 1 || rows[0].UpdatedBy != "" {
		t.Errorf("rows = %+v err %v", rows, err)
	}
}
