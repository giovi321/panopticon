package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/sealing"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

const (
	spendKey     = "storage.snapshot.keep"
	resolvedKey  = "storage.retention.resolved_days"
	secretKeyVal = "0123456789abcdef0123456789abcdef0123456789"
	secretVal    = "known-secret-123"
)

type cfgRig struct {
	t    *testing.T
	db   *store.Store
	live *settings.Live
	h    http.Handler
	env  map[string]string
	exit chan int
	mu   sync.Mutex
	stop int
}

func newCfgRig(t *testing.T, yaml string, env map[string]string) *cfgRig {
	t.Helper()
	r := &cfgRig{t: t, env: env, exit: make(chan int, 1)}
	if r.env == nil {
		r.env = map[string]string{}
	}
	getenv := func(k string) string { return r.env[k] }
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte("auth: {mode: none}\n"+yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	file, src, err := config.LoadWithSources(p, getenv)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	r.db = db
	rows, err := db.SettingRows("")
	if err != nil {
		t.Fatal(err)
	}
	eff, err := settings.Resolve(file, src, getenv, rows, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.live = settings.NewLive(&eff)
	now := func() time.Time { return time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC) }
	srv := &api.Server{
		State: state.New(now, 5*time.Minute), Now: now,
		Config: r.live, ConfigStore: db, Getenv: getenv,
		Sealer: func() (*sealing.Sealer, error) { return sealing.FromEnv(getenv) },
		Stop:   func() { r.mu.Lock(); r.stop++; r.mu.Unlock() },
		Exit:   func(code int) { r.exit <- code },
	}
	inner := srv.Handler()
	r.h = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		inner.ServeHTTP(w, req.WithContext(auth.WithUser(req.Context(), &auth.User{Name: "alex", Method: "basic"})))
	})
	return r
}

func (r *cfgRig) do(method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	return w
}

type cfgValue struct {
	Value          any    `json:"value"`
	Source         string `json:"source"`
	EnvName        string `json:"envName"`
	FilePath       string `json:"filePath"`
	UpdatedAt      string `json:"updatedAt"`
	UpdatedBy      string `json:"updatedBy"`
	RestartPending bool   `json:"restartPending"`
	Overridden     bool   `json:"overridden"`
}

type cfgSecret struct {
	Set        bool   `json:"set"`
	Source     string `json:"source"`
	UpdatedAt  string `json:"updatedAt"`
	UpdatedBy  string `json:"updatedBy"`
	Unreadable bool   `json:"unreadable"`
}

type cfgDoc struct {
	Values  map[string]cfgValue  `json:"values"`
	Secrets map[string]cfgSecret `json:"secrets"`
}

func (r *cfgRig) get() cfgDoc {
	r.t.Helper()
	w := r.do("GET", "/api/config", "")
	if w.Code != 200 {
		r.t.Fatalf("GET /api/config = %d %s", w.Code, w.Body)
	}
	var d cfgDoc
	if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil {
		r.t.Fatal(err)
	}
	return d
}

func TestConfigGetSources(t *testing.T) {
	r := newCfgRig(t, "storage: {retention: {resolved_days: 400}}\nmaintenance: {switch_for: 3h}\n",
		map[string]string{"PANOPTICON_DIGEST_TIMEZONE": "Europe/Zurich"})
	if err := r.db.PutSettings([]store.SettingRow{{Key: spendKey, Value: json.RawMessage(`30`)}}, "ann", "ui"); err != nil {
		t.Fatal(err)
	}
	rows, _ := r.db.SettingRows("")
	file, src := loadCfgFile(t, "storage: {retention: {resolved_days: 400}}\nmaintenance: {switch_for: 3h}\n", r.env)
	eff, err := settings.Resolve(file, src, func(k string) string { return r.env[k] }, rows, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.live.Swap(&eff, nil)

	d := r.get()
	if v := d.Values[resolvedKey]; v.Source != "file" || v.FilePath != resolvedKey || v.Value != float64(400) {
		t.Errorf("file key with the default value: %+v", v)
	}
	if v := d.Values["digest.timezone"]; v.Source != "env" || v.EnvName != "PANOPTICON_DIGEST_TIMEZONE" || v.Value != "Europe/Zurich" {
		t.Errorf("env key: %+v", v)
	}
	if v := d.Values[spendKey]; v.Source != "db" || v.UpdatedBy != "ann" || v.UpdatedAt == "" || v.Value != float64(30) {
		t.Errorf("db key: %+v", v)
	}
	if v := d.Values["storage.snapshot.at"]; v.Source != "default" || v.Value != "03:30" {
		t.Errorf("default key: %+v", v)
	}
	if _, ok := d.Values["mqtt.password_env"]; ok {
		t.Error("a secret key must be listed under secrets, not values")
	}
	if s, ok := d.Secrets["mqtt.password_env"]; !ok || s.Set || s.Source != "default" {
		t.Errorf("unset secret: %+v %v", s, ok)
	}
}

func loadCfgFile(t *testing.T, yaml string, env map[string]string) (config.Config, config.Sources) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte("auth: {mode: none}\n"+yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	c, src, err := config.LoadWithSources(p, func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	return c, src
}

func TestConfigSchema(t *testing.T) {
	r := newCfgRig(t, "", nil)
	w := r.do("GET", "/api/config/schema", "")
	if w.Code != 200 {
		t.Fatalf("schema = %d", w.Code)
	}
	var d struct {
		Sections []string `json:"sections"`
		Keys     []struct {
			Path, Section, Type, Class, EnvName string
			Secret                              bool
		} `json:"keys"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil {
		t.Fatal(err)
	}
	if len(d.Sections) == 0 || len(d.Keys) != len(settings.Registry()) {
		t.Fatalf("sections %d keys %d", len(d.Sections), len(d.Keys))
	}
	for _, k := range d.Keys {
		if k.Path == resolvedKey && (k.Section != "data" || k.Class != "hot" || k.EnvName != "PANOPTICON_STORAGE_RETENTION_RESOLVED_DAYS") {
			t.Errorf("schema entry %+v", k)
		}
	}
}

func TestPutSectionDryRunWritesNothing(t *testing.T) {
	r := newCfgRig(t, "", nil)
	w := r.do("PUT", "/api/config/data?dry_run=1", `{"`+spendKey+`": 30}`)
	if w.Code != 200 {
		t.Fatalf("dry run = %d %s", w.Code, w.Body)
	}
	if rows, _ := r.db.SettingRows(""); len(rows) != 0 {
		t.Errorf("rows written: %v", rows)
	}
	if a, _ := r.db.SettingsAudit(10, 0); len(a) != 0 {
		t.Errorf("audit written: %v", a)
	}
	if v := r.get().Values[spendKey]; v.Source != "default" {
		t.Errorf("live config changed: %+v", v)
	}
}

func TestPutSectionSavesAndSwaps(t *testing.T) {
	r := newCfgRig(t, "", nil)
	sub := r.live.Subscribe("data")
	w := r.do("PUT", "/api/config/data", `{"`+spendKey+`": 30}`)
	if w.Code != 200 {
		t.Fatalf("put = %d %s", w.Code, w.Body)
	}
	v := r.get().Values[spendKey]
	if v.Source != "db" || v.Value != float64(30) || v.UpdatedBy != "alex" {
		t.Errorf("after save: %+v", v)
	}
	select {
	case <-sub:
	default:
		t.Error("section subscribers were not told")
	}
	rows, _ := r.db.SettingRows(spendKey)
	if len(rows) != 1 || rows[0].UpdatedBy != "alex" {
		t.Errorf("stored: %+v", rows)
	}
	if w := r.do("PUT", "/api/config/nosuch", `{}`); w.Code != 404 {
		t.Errorf("unknown section = %d", w.Code)
	}
}

func TestPutFileKey409(t *testing.T) {
	r := newCfgRig(t, "storage: {retention: {resolved_days: 400}}\n", nil)
	w := r.do("PUT", "/api/config/data", `{"`+resolvedKey+`": 10, "`+spendKey+`": 30}`)
	if w.Code != 409 {
		t.Fatalf("put = %d %s", w.Code, w.Body)
	}
	var e struct {
		Error string   `json:"error"`
		Keys  []string `json:"keys"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
		t.Fatal(err)
	}
	if len(e.Keys) != 1 || e.Keys[0] != resolvedKey || e.Error == "" {
		t.Errorf("409 body: %+v", e)
	}
	if rows, _ := r.db.SettingRows(""); len(rows) != 0 {
		t.Errorf("page saved partly: %v", rows)
	}
}

func TestPutInvalid400NamesKey(t *testing.T) {
	r := newCfgRig(t, "", nil)
	w := r.do("PUT", "/api/config/data", `{"`+spendKey+`": -5}`)
	if w.Code != 400 || !strings.Contains(w.Body.String(), spendKey) {
		t.Fatalf("put = %d %s", w.Code, w.Body)
	}
	if w := r.do("PUT", "/api/config/data", `{bad`); w.Code != 400 {
		t.Errorf("bad json = %d", w.Code)
	}
	if rows, _ := r.db.SettingRows(""); len(rows) != 0 {
		t.Errorf("rows written: %v", rows)
	}
}

func TestPutKeyWithoutConfigField(t *testing.T) {
	const key = "storage.retention.notices_days"
	r := newCfgRig(t, "", nil)
	if w := r.do("PUT", "/api/config/data", `{"`+key+`": 30}`); w.Code != 200 {
		t.Fatalf("put = %d %s", w.Code, w.Body)
	}
	if v := r.get().Values[key]; v.Source != "db" || v.Value != float64(30) {
		t.Errorf("after save: %+v", v)
	}
	if w := r.do("DELETE", "/api/config/"+key, ""); w.Code != 204 {
		t.Fatalf("delete = %d %s", w.Code, w.Body)
	}
	if v := r.get().Values[key]; v.Source != "default" {
		t.Errorf("after clear: %+v", v)
	}
}

func TestPutNullAndCrossFieldWriteNothing(t *testing.T) {
	r := newCfgRig(t, "channels:\n  - {id: bus, type: mqtt}\n", nil)
	if w := r.do("PUT", "/api/config/data", `{"`+resolvedKey+`": null}`); w.Code != 400 {
		t.Errorf("null = %d %s", w.Code, w.Body)
	}
	w := r.do("PUT", "/api/config/maintenance", `{"maintenance.paging_channels": ["bus"], "maintenance.switch_for": "3h"}`)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "maintenance.paging_channels") {
		t.Fatalf("cross-field = %d %s", w.Code, w.Body)
	}
	if rows, _ := r.db.SettingRows(""); len(rows) != 0 {
		t.Errorf("rows written: %v", rows)
	}
	if v := r.get().Values["maintenance.switch_for"]; v.Source != "default" {
		t.Errorf("valid key applied next to the bad one: %+v", v)
	}
}

func TestDeleteStoredKey(t *testing.T) {
	r := newCfgRig(t, "", nil)
	r.do("PUT", "/api/config/data", `{"`+spendKey+`": 30}`)
	if w := r.do("DELETE", "/api/config/"+spendKey, ""); w.Code != 204 {
		t.Fatalf("delete = %d %s", w.Code, w.Body)
	}
	if v := r.get().Values[spendKey]; v.Source != "default" {
		t.Errorf("after clear: %+v", v)
	}
	if rows, _ := r.db.SettingRows(spendKey); len(rows) != 0 {
		t.Errorf("row stays: %v", rows)
	}
	if w := r.do("DELETE", "/api/config/no.such.key", ""); w.Code != 404 {
		t.Errorf("unknown key = %d", w.Code)
	}
}

func TestSecretWrite412WithoutKey(t *testing.T) {
	r := newCfgRig(t, "", nil)
	w := r.do("PUT", "/api/config/secrets/triage.claudeapi.api_key_env", `{"value":"`+secretVal+`"}`)
	if w.Code != 412 {
		t.Fatalf("put = %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), secretVal) {
		t.Error("value echoed")
	}
	if _, ok, _ := r.db.Secret("triage.claudeapi.api_key_env"); ok {
		t.Error("secret stored without a key")
	}
}

func TestSecretWriteAndClear(t *testing.T) {
	r := newCfgRig(t, "", map[string]string{sealing.KeyEnv: secretKeyVal})
	const name = "triage.claudeapi.api_key_env"
	if w := r.do("PUT", "/api/config/secrets/"+name, `{"value":""}`); w.Code != 400 {
		t.Errorf("empty value = %d", w.Code)
	}
	if w := r.do("PUT", "/api/config/secrets/"+name, `{"value":"`+secretVal+`"}`); w.Code != 204 {
		t.Fatalf("put = %d %s", w.Code, w.Body)
	}
	s := r.get().Secrets[name]
	if !s.Set || s.Source != "db" || s.UpdatedBy != "alex" || s.Unreadable {
		t.Errorf("after write: %+v", s)
	}
	if w := r.do("DELETE", "/api/config/secrets/"+name, ""); w.Code != 204 {
		t.Fatalf("delete = %d", w.Code)
	}
	if s := r.get().Secrets[name]; s.Set {
		t.Errorf("after clear: %+v", s)
	}
}

func TestSecretFromOtherKeyIsUnreadable(t *testing.T) {
	r := newCfgRig(t, "", map[string]string{sealing.KeyEnv: secretKeyVal})
	const name = "triage.claudeapi.api_key_env"
	r.do("PUT", "/api/config/secrets/"+name, `{"value":"`+secretVal+`"}`)
	r.env[sealing.KeyEnv] = "another-key-another-key-another-key-0000"
	w := r.do("GET", "/api/config", "")
	if w.Code != 200 {
		t.Fatalf("get = %d %s", w.Code, w.Body)
	}
	var d cfgDoc
	json.Unmarshal(w.Body.Bytes(), &d)
	if s := d.Secrets[name]; s.Set || !s.Unreadable {
		t.Errorf("wrong key: %+v", s)
	}
	delete(r.env, sealing.KeyEnv)
	d = r.get()
	if s := d.Secrets[name]; s.Set || !s.Unreadable {
		t.Errorf("no key: %+v", s)
	}
}

func TestSecretNeverInResponses(t *testing.T) {
	r := newCfgRig(t, "", map[string]string{sealing.KeyEnv: secretKeyVal})
	const name = "triage.claudeapi.api_key_env"
	w := r.do("PUT", "/api/config/secrets/"+name, `{"value":"`+secretVal+`"}`)
	if w.Code != 204 || strings.Contains(w.Body.String(), secretVal) {
		t.Fatalf("put = %d %s", w.Code, w.Body)
	}
	r.do("PUT", "/api/config/data", `{"`+spendKey+`": 30}`)
	for _, path := range []string{"/api/config", "/api/config/schema", "/api/config/audit", "/api/config/audit?limit=5&before=99"} {
		w := r.do("GET", path, "")
		if w.Code != 200 {
			t.Errorf("GET %s = %d", path, w.Code)
		}
		if strings.Contains(w.Body.String(), secretVal) {
			t.Errorf("GET %s holds the secret", path)
		}
	}
	// the audit still records that the secret was set
	if !strings.Contains(r.do("GET", "/api/config/audit", "").Body.String(), "secret:"+name) {
		t.Error("audit lacks the secret change")
	}
	// the stored bytes are not the plain value
	sealed, ok, _ := r.db.Secret(name)
	if !ok || strings.Contains(string(sealed.Ciphertext), secretVal) {
		t.Error("secret stored in the clear")
	}
}

func TestAuditListsChange(t *testing.T) {
	r := newCfgRig(t, "", nil)
	r.do("PUT", "/api/config/data", `{"`+spendKey+`": 30}`)
	w := r.do("GET", "/api/config/audit", "")
	if w.Code != 200 {
		t.Fatalf("audit = %d", w.Code)
	}
	var rows []store.AuditRow
	if err := json.Unmarshal(w.Body.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Actor != "alex" || rows[0].Via != "ui" || rows[0].Key != spendKey || rows[0].New == nil || *rows[0].New != "30" {
		t.Errorf("audit: %+v", rows)
	}
}

func TestRestartStopsThenExits75(t *testing.T) {
	r := newCfgRig(t, "", nil)
	w := r.do("POST", "/api/config/restart", "")
	if w.Code != 200 {
		t.Fatalf("restart = %d %s", w.Code, w.Body)
	}
	select {
	case code := <-r.exit:
		if code != 75 {
			t.Errorf("exit code %d, want 75", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no exit")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stop != 1 {
		t.Errorf("stop called %d times", r.stop)
	}
}
