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

func TestPutSettingsRollsBackInTransaction(t *testing.T) {
	s := openTemp(t)
	mustExec(t, s.db, `CREATE TRIGGER settings_boom BEFORE INSERT ON settings WHEN NEW.key = 'b'
		BEGIN SELECT RAISE(ABORT, 'boom'); END`)
	err := s.PutSettings([]SettingRow{
		{Key: "a", Value: json.RawMessage(`1`)},
		{Key: "b", Value: json.RawMessage(`2`)},
	}, "ann", "ui")
	if err == nil {
		t.Fatal("want the second write to fail")
	}
	if rows, _ := s.SettingRows(""); len(rows) != 0 {
		t.Errorf("rows stored: %+v", rows)
	}
	if audit, _ := s.SettingsAudit(10, 0); len(audit) != 0 {
		t.Errorf("audit rows: %+v", audit)
	}
}

func TestSettingsRejectUnknownVia(t *testing.T) {
	s := openTemp(t)
	if err := s.PutSettings([]SettingRow{{Key: "a", Value: json.RawMessage(`1`)}}, "ann", "bogus"); err == nil {
		t.Error("PutSettings accepted unknown via")
	}
	if err := s.PutSecret("n", SealedSecret{Ciphertext: []byte("c"), Nonce: []byte("n"), KeyID: []byte("k")}, "ann", "bogus"); err == nil {
		t.Error("PutSecret accepted unknown via")
	}
	if err := s.DeleteSecret("n", "ann", "bogus"); err == nil {
		t.Error("DeleteSecret accepted unknown via")
	}
	if rows, _ := s.SettingRows(""); len(rows) != 0 {
		t.Errorf("rows stored: %+v", rows)
	}
}

func TestPutSettingsSkipsNoChange(t *testing.T) {
	s := openTemp(t)
	row := []SettingRow{{Key: "a", Value: json.RawMessage(`1`)}}
	if err := s.PutSettings(row, "ann", "ui"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutSettings(append(row, SettingRow{Key: "missing", Delete: true}), "bob", "api"); err != nil {
		t.Fatal(err)
	}
	audit, _ := s.SettingsAudit(10, 0)
	if len(audit) != 1 {
		t.Fatalf("audit = %+v", audit)
	}
	rows, _ := s.SettingRows("a")
	if len(rows) != 1 || rows[0].UpdatedBy != "ann" {
		t.Errorf("rows = %+v", rows)
	}
}

func TestSettingRowsPrefixIsStrict(t *testing.T) {
	s := openTemp(t)
	for _, k := range []string{"a.x", "ab", "A.y", "\u00e4.z", "\u00e4b"} {
		if err := s.PutSetting(k, json.RawMessage(`1`)); err != nil {
			t.Fatal(err)
		}
	}
	rows, _ := s.SettingRows("a.")
	if len(rows) != 1 || rows[0].Key != "a.x" {
		t.Errorf("a. rows = %+v", rows)
	}
	rows, _ = s.SettingRows("\u00e4.")
	if len(rows) != 1 || rows[0].Key != "\u00e4.z" {
		t.Errorf("umlaut rows = %+v", rows)
	}
}

func TestPutSettingClearsActor(t *testing.T) {
	s := openTemp(t)
	if err := s.PutSettings([]SettingRow{{Key: "a", Value: json.RawMessage(`1`)}}, "ann", "ui"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutSetting("a", json.RawMessage(`2`)); err != nil {
		t.Fatal(err)
	}
	if rows, _ := s.SettingRows("a"); len(rows) != 1 || rows[0].UpdatedBy != "" {
		t.Errorf("rows = %+v", rows)
	}
}

func TestPutSettingsAuditTimeFixedWidth(t *testing.T) {
	s := openTemp(t)
	if err := s.PutSettings([]SettingRow{{Key: "a", Value: json.RawMessage(`1`)}}, "ann", "ui"); err != nil {
		t.Fatal(err)
	}
	var at string
	if err := s.db.QueryRow(`SELECT at FROM settings_audit`).Scan(&at); err != nil {
		t.Fatal(err)
	}
	if len(at) != len("2006-01-02T15:04:05.000000000Z") {
		t.Errorf("at = %q", at)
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

func TestSecretsMetaHasNoContents(t *testing.T) {
	s := openTemp(t)
	if m, err := s.SecretsMeta(); err != nil || len(m) != 0 {
		t.Fatalf("empty: %v %v", m, err)
	}
	if err := s.PutSecret("api.key", SealedSecret{Ciphertext: []byte("c"), Nonce: []byte("n"), KeyID: []byte("k")}, "ann", "ui"); err != nil {
		t.Fatal(err)
	}
	m, err := s.SecretsMeta()
	if err != nil || len(m) != 1 || m[0].Name != "api.key" || m[0].UpdatedBy != "ann" || m[0].UpdatedAt.IsZero() {
		t.Fatalf("meta: %+v %v", m, err)
	}
}

func TestAddAndLastSettingsAudit(t *testing.T) {
	s := openTemp(t)
	if _, ok, err := s.LastSettingsAudit("secrets-key-export"); err != nil || ok {
		t.Fatalf("last on an empty audit: %v %v", ok, err)
	}
	if err := s.AddSettingsAudit("secrets-key-export", "ann", "ui", "exported"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSettingsAudit("other", "bob", "ui", "x"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSettingsAudit("secrets-key-export", "cy", "ui", "exported"); err != nil {
		t.Fatal(err)
	}
	r, ok, err := s.LastSettingsAudit("secrets-key-export")
	if err != nil || !ok || r.Actor != "cy" || r.Via != "ui" || r.At.IsZero() {
		t.Fatalf("last = %+v %v %v", r, ok, err)
	}
	if r.New == nil || *r.New != "exported" {
		t.Errorf("new = %v", r.New)
	}
	if err := s.AddSettingsAudit("k", "ann", "nowhere", "x"); err == nil {
		t.Error("unknown source accepted")
	}
}
