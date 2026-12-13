package api_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/sealing"
)

const exportPath = "/api/config/secrets-key/export"

// doOrigin is a request from a page of the same host.
func (r *cfgRig) doExport(body string, hdr map[string]string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", exportPath, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	r.h.ServeHTTP(w, req)
	return w
}

var sameOrigin = map[string]string{"Origin": "http://example.com"}

// signedIn is a config with sign-in on (the export is refused without it).
const signedIn = "auth: {basic: {users: [{name: alex, password_hash_env: TEST_PW}]}}\n"

func signedInEnv(env map[string]string) map[string]string {
	env["TEST_PW"] = "$2a$10$0123456789012345678901234567890123456789012345678901"
	return env
}

func keyedRig(t *testing.T) *cfgRig {
	t.Helper()
	return newCfgRig(t, signedIn, signedInEnv(map[string]string{sealing.KeyEnv: secretKeyVal}))
}

func auditKeys(t *testing.T, r *cfgRig) []string {
	t.Helper()
	rows, err := r.db.SettingsAudit(50, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, a := range rows {
		out = append(out, a.Key)
	}
	return out
}

func TestKeyExportNeedsTheConfirmationFlag(t *testing.T) {
	r := keyedRig(t)
	for _, body := range []string{``, `{}`, `{"confirm": false}`, `{"confirm": "yes"}`, `not json`, `{"confirm": true, "x": 1}`} {
		w := r.doExport(body, sameOrigin)
		if w.Code != 400 || strings.Contains(w.Body.String(), secretKeyVal) {
			t.Errorf("body %q = %d %s", body, w.Code, w.Body)
		}
	}
	if len(auditKeys(t, r)) != 0 {
		t.Errorf("audit written by a refused export: %v", auditKeys(t, r))
	}
}

func TestKeyExportAcceptsPostOnly(t *testing.T) {
	r := keyedRig(t)
	for _, m := range []string{"GET", "PUT", "DELETE", "PATCH"} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(m, exportPath, strings.NewReader(`{"confirm": true}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://example.com")
		r.h.ServeHTTP(w, req)
		if w.Code != 405 || strings.Contains(w.Body.String(), secretKeyVal) {
			t.Errorf("%s = %d %s", m, w.Code, w.Body)
		}
	}
}

func TestKeyExportRefusesAnotherOrigin(t *testing.T) {
	r := keyedRig(t)
	cases := []map[string]string{
		nil,
		{"Origin": "http://evil.example.net"},
		{"Origin": "http://example.com.evil.example.net"},
		{"Origin": "null"},
		{"Referer": "http://evil.example.net/page"},
		{"Origin": "http://evil.example.net", "Referer": "http://example.com/"},
	}
	for _, h := range cases {
		w := r.doExport(`{"confirm": true}`, h)
		if w.Code != 403 || strings.Contains(w.Body.String(), secretKeyVal) {
			t.Errorf("headers %v = %d %s", h, w.Code, w.Body)
		}
	}
	if len(auditKeys(t, r)) != 0 {
		t.Error("audit written by a refused export")
	}
	for _, h := range []map[string]string{sameOrigin, {"Referer": "http://example.com/#/settings/data"}} {
		if w := r.doExport(`{"confirm": true}`, h); w.Code != 200 {
			t.Errorf("headers %v = %d %s", h, w.Code, w.Body)
		}
	}
}

func TestKeyExportAnswersAFileNotCached(t *testing.T) {
	r := keyedRig(t)
	w := r.doExport(`{"confirm": true}`, sameOrigin)
	if w.Code != 200 {
		t.Fatalf("export = %d %s", w.Code, w.Body)
	}
	sealer, _ := sealing.FromEnv(func(string) string { return secretKeyVal })
	id := sealer.KeyID()
	h := w.Header()
	if !strings.Contains(h.Get("Cache-Control"), "no-store") {
		t.Errorf("Cache-Control = %q", h.Get("Cache-Control"))
	}
	if got, want := h.Get("Content-Disposition"), `attachment; filename="panopticon-secrets-key-`+id+`.txt"`; got != want {
		t.Errorf("Content-Disposition = %q, want %q", got, want)
	}
	if ct := h.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("Content-Type = %q", ct)
	}
	body := w.Body.String()
	for _, want := range []string{secretKeyVal, id, "http://example.com", sealing.KeyEnv, "restart"} {
		if !strings.Contains(body, want) {
			t.Errorf("file lacks %q:\n%s", want, body)
		}
	}
}

func TestKeyExportIsAuditedWithoutTheValue(t *testing.T) {
	r := keyedRig(t)
	if w := r.doExport(`{"confirm": true}`, sameOrigin); w.Code != 200 {
		t.Fatalf("export = %d", w.Code)
	}
	rows, err := r.db.SettingsAudit(10, 0)
	if err != nil || len(rows) != 1 {
		t.Fatalf("audit = %+v %v", rows, err)
	}
	a := rows[0]
	if a.Key != "secrets-key-export" || a.Actor != "alex" || a.Via != "ui" {
		t.Errorf("row = %+v", a)
	}
	raw, _ := json.Marshal(a)
	if strings.Contains(string(raw), secretKeyVal) || strings.Contains(string(raw), secretKeyVal[:12]) {
		t.Errorf("audit row carries the key: %s", raw)
	}
}

func TestKeyExport412WithoutKeyAndWithShortKey(t *testing.T) {
	r := newCfgRig(t, signedIn, signedInEnv(map[string]string{}))
	w := r.doExport(`{"confirm": true}`, sameOrigin)
	if w.Code != 412 || !strings.Contains(w.Body.String(), "Secrets cannot be stored: PANOPTICON_SECRETS_KEY is not set. Set it in the environment, or name a variable here") {
		t.Errorf("no key = %d %s", w.Code, w.Body)
	}
	short := newCfgRig(t, signedIn, signedInEnv(map[string]string{sealing.KeyEnv: "too-short-key"}))
	w = short.doExport(`{"confirm": true}`, sameOrigin)
	if w.Code != 412 || strings.Contains(w.Body.String(), "too-short-key") {
		t.Errorf("short key = %d %s", w.Code, w.Body)
	}
	if len(auditKeys(t, r))+len(auditKeys(t, short)) != 0 {
		t.Error("audit written without a key")
	}
}

func TestKeyExportIsRateLimited(t *testing.T) {
	r := keyedRig(t)
	for i := 0; i < 3; i++ {
		if w := r.doExport(`{"confirm": true}`, sameOrigin); w.Code != 200 {
			t.Fatalf("export %d = %d", i, w.Code)
		}
	}
	w := r.doExport(`{"confirm": true}`, sameOrigin)
	if w.Code != 429 || w.Header().Get("Retry-After") == "" || strings.Contains(w.Body.String(), secretKeyVal) {
		t.Errorf("fourth export = %d %v %s", w.Code, w.Header(), w.Body)
	}
	if n := len(auditKeys(t, r)); n != 3 {
		t.Errorf("%d audit rows, want 3 (a refused export writes none)", n)
	}
}

func TestKeyNeverInOtherConfigAnswersOrLogs(t *testing.T) {
	var logged bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	r := keyedRig(t)
	if w := r.doExport(`{"confirm": true}`, sameOrigin); w.Code != 200 {
		t.Fatalf("export = %d", w.Code)
	}
	r.do("PUT", "/api/config/secrets/triage.claudeapi.api_key_env", `{"value":"`+secretVal+`"}`)
	for _, p := range []string{"/api/config", "/api/config/schema", "/api/config/audit", "/api/config/export", "/api/config/export?section=general", "/api/data/stores"} {
		w := r.do("GET", p, "")
		if w.Code != 200 {
			t.Errorf("%s = %d", p, w.Code)
		}
		if strings.Contains(w.Body.String(), secretKeyVal) {
			t.Errorf("%s carries the key", p)
		}
	}
	if strings.Contains(logged.String(), secretKeyVal) {
		t.Errorf("log carries the key: %s", logged.String())
	}
}

func TestConfigGetTellsKeyIDAndLastBackup(t *testing.T) {
	type keyDoc struct {
		SecretsKey struct {
			Set        bool   `json:"set"`
			KeyID      string `json:"keyId"`
			Reason     string `json:"reason"`
			LastBackup *struct {
				At    string `json:"at"`
				Actor string `json:"actor"`
			} `json:"lastBackup"`
		} `json:"secretsKey"`
	}
	read := func(r *cfgRig) (keyDoc, string) {
		w := r.do("GET", "/api/config", "")
		var d keyDoc
		if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil {
			t.Fatal(err)
		}
		return d, w.Body.String()
	}
	r := keyedRig(t)
	sealer, _ := sealing.FromEnv(func(string) string { return secretKeyVal })
	d, raw := read(r)
	if !d.SecretsKey.Set || d.SecretsKey.KeyID != sealer.KeyID() || d.SecretsKey.LastBackup != nil {
		t.Errorf("before a backup: %+v", d.SecretsKey)
	}
	if strings.Contains(raw, secretKeyVal) {
		t.Error("config carries the key")
	}
	r.doExport(`{"confirm": true}`, sameOrigin)
	d, _ = read(r)
	if d.SecretsKey.LastBackup == nil || d.SecretsKey.LastBackup.Actor != "alex" || d.SecretsKey.LastBackup.At == "" {
		t.Errorf("after a backup: %+v", d.SecretsKey)
	}
	d, _ = read(newCfgRig(t, signedIn, signedInEnv(map[string]string{})))
	if d.SecretsKey.Set || d.SecretsKey.KeyID != "" || d.SecretsKey.Reason != "unset" {
		t.Errorf("without a key: %+v", d.SecretsKey)
	}
	_ = http.StatusOK
}

func TestKeyExportRefusedWithoutSignIn(t *testing.T) {
	r := newCfgRig(t, "", map[string]string{sealing.KeyEnv: secretKeyVal})
	w := r.doExport(`{"confirm": true}`, sameOrigin)
	want := "Key export needs sign-in. With auth.mode none, copy PANOPTICON_SECRETS_KEY from the environment instead."
	if w.Code != 403 || !strings.Contains(w.Body.String(), want) || strings.Contains(w.Body.String(), secretKeyVal) {
		t.Errorf("auth none = %d %s", w.Code, w.Body)
	}
	if len(auditKeys(t, r)) != 0 {
		t.Error("audit written by a refused export")
	}
	var d struct {
		SecretsKey struct {
			SignInRequired bool `json:"signInRequired"`
		} `json:"secretsKey"`
	}
	if err := json.Unmarshal(r.do("GET", "/api/config", "").Body.Bytes(), &d); err != nil || !d.SecretsKey.SignInRequired {
		t.Errorf("config does not say sign-in is required: %+v %v", d, err)
	}
	var on struct {
		SecretsKey struct {
			SignInRequired bool `json:"signInRequired"`
		} `json:"secretsKey"`
	}
	if err := json.Unmarshal(keyedRig(t).do("GET", "/api/config", "").Body.Bytes(), &on); err != nil || on.SecretsKey.SignInRequired {
		t.Errorf("signed-in config says sign-in is required: %+v %v", on, err)
	}
}

func TestKeyExportAcceptsThePublicURLHost(t *testing.T) {
	r := newCfgRig(t, signedIn+"public_url: https://monitor.example.net\n", signedInEnv(map[string]string{sealing.KeyEnv: secretKeyVal}))
	// A proxy rewrote Host to the upstream address (httptest uses example.com).
	if w := r.doExport(`{"confirm": true}`, map[string]string{"Origin": "https://monitor.example.net"}); w.Code != 200 {
		t.Errorf("public URL host = %d %s", w.Code, w.Body)
	}
	if w := r.doExport(`{"confirm": true}`, map[string]string{"Origin": "https://evil.example.net"}); w.Code != 403 {
		t.Errorf("other host = %d", w.Code)
	}
}

func TestKeyBackupStateSurvivesAuditPruning(t *testing.T) {
	r := keyedRig(t)
	if w := r.doExport(`{"confirm": true}`, sameOrigin); w.Code != 200 {
		t.Fatalf("export = %d", w.Code)
	}
	if _, err := r.db.PruneStore("settings_audit", time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if n := len(auditKeys(t, r)); n != 0 {
		t.Fatalf("audit not pruned: %d rows", n)
	}
	var d struct {
		SecretsKey struct {
			LastBackup *struct {
				Actor string `json:"actor"`
			} `json:"lastBackup"`
		} `json:"secretsKey"`
	}
	if err := json.Unmarshal(r.do("GET", "/api/config", "").Body.Bytes(), &d); err != nil || d.SecretsKey.LastBackup == nil || d.SecretsKey.LastBackup.Actor != "alex" {
		t.Errorf("after pruning: %+v %v", d, err)
	}
}

func TestKeyExportLimitSurvivesARestart(t *testing.T) {
	env := signedInEnv(map[string]string{sealing.KeyEnv: secretKeyVal})
	r := newCfgRig(t, signedIn, env)
	for i := 0; i < 3; i++ {
		if w := r.doExport(`{"confirm": true}`, sameOrigin); w.Code != 200 {
			t.Fatalf("export %d = %d", i, w.Code)
		}
	}
	again := newCfgRigWithDB(t, signedIn, env, r.db)
	if w := again.doExport(`{"confirm": true}`, sameOrigin); w.Code != 429 {
		t.Errorf("fourth export after a restart = %d, want 429", w.Code)
	}
}

func TestKeyExportFailedAuditKeepsTheSlot(t *testing.T) {
	r := keyedRig(t)
	r.failBackup.Store(true)
	for i := 0; i < 5; i++ {
		if w := r.doExport(`{"confirm": true}`, sameOrigin); w.Code != 500 || strings.Contains(w.Body.String(), secretKeyVal) {
			t.Fatalf("failing export %d = %d %s", i, w.Code, w.Body)
		}
	}
	r.failBackup.Store(false)
	for i := 0; i < 3; i++ {
		if w := r.doExport(`{"confirm": true}`, sameOrigin); w.Code != 200 {
			t.Errorf("export %d after the failures = %d (a failed audit used a slot)", i, w.Code)
		}
	}
}

// A failed read of the earlier backups must not leave the limiter empty for
// the rest of the run: the export is refused until the read works.
func TestKeyExportRefusedWhileTheLimiterCannotBeSeeded(t *testing.T) {
	env := signedInEnv(map[string]string{sealing.KeyEnv: secretKeyVal})
	r := newCfgRig(t, signedIn, env)
	for i := 0; i < 3; i++ {
		if w := r.doExport(`{"confirm": true}`, sameOrigin); w.Code != 200 {
			t.Fatalf("export %d = %d", i, w.Code)
		}
	}
	again := newCfgRigWithDB(t, signedIn, env, r.db)
	again.failRead.Store(true)
	if w := again.doExport(`{"confirm": true}`, sameOrigin); w.Code != 503 || strings.Contains(w.Body.String(), secretKeyVal) {
		t.Fatalf("export with an unreadable store = %d %s", w.Code, w.Body)
	}
	again.failRead.Store(false)
	if w := again.doExport(`{"confirm": true}`, sameOrigin); w.Code != 429 {
		t.Errorf("after the store came back = %d, want 429 (the three earlier backups count)", w.Code)
	}
}
