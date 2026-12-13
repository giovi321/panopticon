package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/brokers"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/sealing"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

const (
	keepKey      = "storage.snapshot.keep"
	resolvedKey  = "storage.retention.resolved_days"
	secretKeyVal = "0123456789abcdef0123456789abcdef0123456789"
	secretVal    = "known-secret-123"
)

// authPrefix is the auth block a rig adds: none, unless yaml sets its own.
func authPrefix(yaml string) string {
	if strings.HasPrefix(yaml, "auth:") {
		return ""
	}
	return "auth: {mode: none}\n"
}

// flakyStore fails the backup write on demand.
type flakyStore struct {
	*store.Store
	fail     *atomic.Bool
	failRead *atomic.Bool
	// failSettings makes PutSettings fail after it is set.
	failSettings *atomic.Bool
}

func (f *flakyStore) PutSettings(rows []store.SettingRow, actor, via string) error {
	if f.failSettings != nil && f.failSettings.Load() {
		return errors.New("database is locked")
	}
	return f.Store.PutSettings(rows, actor, via)
}

func (f *flakyStore) LastKeyBackup() (store.KeyBackup, bool, error) {
	if f.failRead.Load() {
		return store.KeyBackup{}, false, errors.New("database is locked")
	}
	return f.Store.LastKeyBackup()
}

func (f *flakyStore) RecordKeyBackup(actor, via, keyID string, at time.Time) error {
	if f.fail.Load() {
		return errors.New("disk full")
	}
	return f.Store.RecordKeyBackup(actor, via, keyID, at)
}

type cfgRig struct {
	failBackup atomic.Bool
	failRead   atomic.Bool
	// failSettings makes the rig's PutSettings fail.
	failSettings atomic.Bool
	t            *testing.T
	db           *store.Store
	live         *settings.Live
	h            http.Handler
	env          map[string]string
	exit         chan int
	mu           sync.Mutex
	stop         int
	exits        int
	user         string
	// principal, when set, is the signed-in identity the requests carry, as
	// the authenticator's middleware would set it; authn is the running
	// authenticator.
	principal *auth.Principal
	authn     *auth.Authenticator
}

func newCfgRig(t *testing.T, yaml string, env map[string]string) *cfgRig {
	t.Helper()
	return newCfgRigWithDB(t, yaml, env, nil)
}

// newCfgRigWithDB is newCfgRig on an existing database (a restart), or a new
// one when db is nil.
func newCfgRigWithDB(t *testing.T, yaml string, env map[string]string, db *store.Store) *cfgRig {
	t.Helper()
	return newCfgRigFull(t, yaml, env, db, nil)
}

// newCfgRigFull is newCfgRigWithDB with a broker manager, when mk is set;
// mk gets the rig's live settings to read the default broker from.
func newCfgRigFull(t *testing.T, yaml string, env map[string]string, db *store.Store, mk func(*settings.Live) *brokers.Manager) *cfgRig {
	t.Helper()
	r := &cfgRig{t: t, env: env, exit: make(chan int, 4), user: "alex"}
	if r.env == nil {
		r.env = map[string]string{}
	}
	getenv := func(k string) string { return r.env[k] }
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte(authPrefix(yaml)+yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	// As the server starts: the file is read without resolving secrets, which
	// settings.Resolve then takes from the environment or the database.
	file, src, err := config.LoadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if db == nil {
		var err error
		db, err = store.Open(filepath.Join(t.TempDir(), "p.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
	}
	r.db = db
	rows, err := db.SettingRows("")
	if err != nil {
		t.Fatal(err)
	}
	lists, err := settings.StoredLists(db)
	if err != nil {
		t.Fatal(err)
	}
	sealer, _ := sealing.FromEnv(getenv)
	eff, err := settings.Resolve(file, src, getenv, rows, settings.StoreOpener(sealer, db), settings.WithLists(lists))
	if err != nil {
		t.Fatal(err)
	}
	r.live = settings.NewLive(&eff)
	now := func() time.Time { return time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC) }
	srv := &api.Server{
		State: state.New(now, 5*time.Minute), Now: now,
		Config: r.live, ConfigStore: &flakyStore{Store: db, fail: &r.failBackup, failRead: &r.failRead, failSettings: &r.failSettings}, Data: db, Getenv: getenv,
		Sealer: func() (*sealing.Sealer, error) { return sealing.FromEnv(getenv) },
		Stop:   func() { r.mu.Lock(); r.stop++; r.mu.Unlock() },
		Exit:   func(code int) { r.mu.Lock(); r.exits++; r.mu.Unlock(); r.exit <- code },
	}
	if mk != nil {
		srv.Brokers = mk(r.live)
	}
	inner := srv.Handler()
	// The requests below carry their user directly, so the handler is built
	// without the authenticator's middleware; the running authenticator is
	// then given to the server, which reads it for whether sign-in is on.
	authn, err := auth.New(context.Background(), eff.Config.Auth, db, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv.Auth = authn
	r.authn = authn
	r.h = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		name, pr := r.user, r.principal
		r.mu.Unlock()
		if pr != nil {
			req = req.WithContext(auth.WithPrincipal(auth.WithUser(req.Context(), &auth.User{Name: pr.Name, Method: pr.Method}), *pr))
		} else if name != "" {
			req = req.WithContext(auth.WithUser(req.Context(), &auth.User{Name: name, Method: "basic"}))
		}
		inner.ServeHTTP(w, req)
	})
	return r
}

func (r *cfgRig) do(method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	r.h.ServeHTTP(w, req)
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
	RestartPending bool   `json:"restartPending"`
	Set            bool   `json:"set"`
	Source         string `json:"source"`
	UpdatedAt      string `json:"updatedAt"`
	UpdatedBy      string `json:"updatedBy"`
	Unreadable     bool   `json:"unreadable"`
	EnvName        string `json:"envName"`
}

type cfgDoc struct {
	Values           map[string]cfgValue  `json:"values"`
	Secrets          map[string]cfgSecret `json:"secrets"`
	SecretsAvailable bool                 `json:"secretsAvailable"`
	SecretsReason    string               `json:"secretsReason"`
}

// signInAs makes the requests carry p, a signed-in session user.
func (r *cfgRig) signInAs(p auth.Principal) {
	r.mu.Lock()
	r.principal = &p
	r.mu.Unlock()
}

func (r *cfgRig) setUser(name string) {
	r.mu.Lock()
	r.user = name
	r.mu.Unlock()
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
		map[string]string{"PANOPTICON_DIGEST_TIMEZONE": "Europe/Berlin"})
	if err := r.db.PutSettings([]store.SettingRow{{Key: keepKey, Value: json.RawMessage(`30`)}}, "ann", "ui"); err != nil {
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
	if v := d.Values["digest.timezone"]; v.Source != "env" || v.EnvName != "PANOPTICON_DIGEST_TIMEZONE" || v.Value != "Europe/Berlin" {
		t.Errorf("env key: %+v", v)
	}
	if v := d.Values[keepKey]; v.Source != "db" || v.UpdatedBy != "ann" || v.UpdatedAt == "" || v.Value != float64(30) {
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
	shown := 0
	for _, k := range settings.Registry() {
		if settings.Shown(k) {
			shown++
		}
	}
	if len(d.Sections) == 0 || len(d.Keys) != shown {
		t.Fatalf("sections %d keys %d, want %d", len(d.Sections), len(d.Keys), shown)
	}
	for _, k := range d.Keys {
		if k.Path == resolvedKey && (k.Section != "data" || k.Class != "hot" || k.EnvName != "PANOPTICON_STORAGE_RETENTION_RESOLVED_DAYS") {
			t.Errorf("schema entry %+v", k)
		}
	}
}

func TestPutSectionDryRunWritesNothing(t *testing.T) {
	r := newCfgRig(t, "", nil)
	w := r.do("PUT", "/api/config/data?dry_run=1", `{"`+keepKey+`": 30}`)
	if w.Code != 200 {
		t.Fatalf("dry run = %d %s", w.Code, w.Body)
	}
	if rows, _ := r.db.SettingRows(""); len(rows) != 0 {
		t.Errorf("rows written: %v", rows)
	}
	if a, _ := r.db.SettingsAudit(10, 0); len(a) != 0 {
		t.Errorf("audit written: %v", a)
	}
	if v := r.get().Values[keepKey]; v.Source != "default" {
		t.Errorf("live config changed: %+v", v)
	}
}

func TestPutSectionSavesAndSwaps(t *testing.T) {
	r := newCfgRig(t, "", nil)
	sub := r.live.Subscribe("data")
	w := r.do("PUT", "/api/config/data", `{"`+keepKey+`": 30}`)
	if w.Code != 200 {
		t.Fatalf("put = %d %s", w.Code, w.Body)
	}
	v := r.get().Values[keepKey]
	if v.Source != "db" || v.Value != float64(30) || v.UpdatedBy != "alex" {
		t.Errorf("after save: %+v", v)
	}
	select {
	case <-sub:
	default:
		t.Error("section subscribers were not told")
	}
	rows, _ := r.db.SettingRows(keepKey)
	if len(rows) != 1 || rows[0].UpdatedBy != "alex" {
		t.Errorf("stored: %+v", rows)
	}
	if w := r.do("PUT", "/api/config/nosuch", `{}`); w.Code != 404 {
		t.Errorf("unknown section = %d", w.Code)
	}
}

func TestPutFileKey409(t *testing.T) {
	r := newCfgRig(t, "storage: {retention: {resolved_days: 400}}\n", nil)
	w := r.do("PUT", "/api/config/data", `{"`+resolvedKey+`": 10, "`+keepKey+`": 30}`)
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
	w := r.do("PUT", "/api/config/data", `{"`+keepKey+`": -5}`)
	if w.Code != 400 || !strings.Contains(w.Body.String(), keepKey) {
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
	r.do("PUT", "/api/config/data", `{"`+keepKey+`": 30}`)
	if w := r.do("DELETE", "/api/config/"+keepKey, ""); w.Code != 204 {
		t.Fatalf("delete = %d %s", w.Code, w.Body)
	}
	if v := r.get().Values[keepKey]; v.Source != "default" {
		t.Errorf("after clear: %+v", v)
	}
	if rows, _ := r.db.SettingRows(keepKey); len(rows) != 0 {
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

// The sign-in values are settings like the others: the client secret is
// stored sealed and never read back, the issuer is saved on the sign-in page.
func TestSignInSettingsAreEditable(t *testing.T) {
	r := newCfgRig(t, signedIn, signedInEnv(map[string]string{sealing.KeyEnv: secretKeyVal}))
	const name = "auth.oidc.client_secret_env"
	w := r.do("PUT", "/api/config/secrets/"+name, `{"value":"`+secretVal+`"}`)
	if w.Code != 204 || strings.Contains(w.Body.String(), secretVal) {
		t.Fatalf("secret put = %d %s", w.Code, w.Body)
	}
	if _, ok, _ := r.db.Secret(name); !ok {
		t.Error("secret not stored")
	}
	if w := r.do("PUT", "/api/config/sign-in", `{"auth.oidc.issuer": "https://id.example.net"}`); w.Code != 200 {
		t.Errorf("issuer save = %d %s", w.Code, w.Body)
	}
	g := r.do("GET", "/api/config", "")
	if strings.Contains(g.Body.String(), secretVal) || !strings.Contains(g.Body.String(), "https://id.example.net") {
		t.Errorf("config read: %s", g.Body)
	}
	if w := r.do("PUT", "/api/config/sign-in", `{"auth.mode": "none"}`); w.Code < 400 {
		t.Errorf("mode none saved = %d %s", w.Code, w.Body)
	}
	// While sign-in is on, the mode moves between local, oidc and both.
	if w := r.do("PUT", "/api/config/sign-in", `{"auth.mode": "local"}`); w.Code != 200 {
		t.Errorf("mode save while on = %d %s", w.Code, w.Body)
	}
}

// With sign-in off in the running process the mode is not saved, so the
// settings cannot claim a mode the process does not run, and the key export
// stays refused.
func TestModeSaveRefusedWhileOff(t *testing.T) {
	r := newCfgRig(t, "", map[string]string{sealing.KeyEnv: secretKeyVal})
	w := r.do("PUT", "/api/config/sign-in", `{"auth.mode": "local"}`)
	if w.Code != 409 || !strings.Contains(w.Body.String(), "Sign-in is off: set auth.mode in the config file or environment and restart") {
		t.Fatalf("save while off = %d %s", w.Code, w.Body)
	}
	if rows, _ := r.db.SettingRows("auth.mode"); len(rows) != 0 {
		t.Errorf("mode stored: %v", rows)
	}
	if w := r.doExport(`{"confirm": true}`, sameOrigin); w.Code != 403 || strings.Contains(w.Body.String(), secretKeyVal) {
		t.Errorf("export after a save attempt = %d %s", w.Code, w.Body)
	}
	var d struct {
		SecretsKey struct {
			SignInRequired bool `json:"signInRequired"`
		} `json:"secretsKey"`
	}
	if err := json.Unmarshal(r.do("GET", "/api/config", "").Body.Bytes(), &d); err != nil || !d.SecretsKey.SignInRequired {
		t.Errorf("sign-in required not reported: %+v %v", d, err)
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

// The settings secret routes leave the integration secrets (int.*) alone.
func TestSecretRoutesRefuseIntegrationNames(t *testing.T) {
	r := newCfgRig(t, "", map[string]string{sealing.KeyEnv: secretKeyVal})
	for _, name := range []string{"int.mqtt.password", "int.new-0a1b2c.password"} {
		if w := r.do("PUT", "/api/config/secrets/"+name, `{"value":"`+secretVal+`"}`); w.Code != 400 {
			t.Errorf("put %s = %d %s", name, w.Code, w.Body)
		}
		if w := r.do("DELETE", "/api/config/secrets/"+name, ""); w.Code != 400 {
			t.Errorf("delete %s = %d %s", name, w.Code, w.Body)
		}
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
	r.do("PUT", "/api/config/data", `{"`+keepKey+`": 30}`)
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
	r.do("PUT", "/api/config/data", `{"`+keepKey+`": 30}`)
	w := r.do("GET", "/api/config/audit", "")
	if w.Code != 200 {
		t.Fatalf("audit = %d", w.Code)
	}
	var rows []store.AuditRow
	if err := json.Unmarshal(w.Body.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Actor != "alex" || rows[0].Via != "ui" || rows[0].Key != keepKey || rows[0].New == nil || *rows[0].New != "30" {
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

func TestUpdatedByKeptAcrossLaterSaves(t *testing.T) {
	r := newCfgRig(t, "", nil)
	r.do("PUT", "/api/config/data", `{"`+keepKey+`": 30}`)
	r.setUser("ann")
	if w := r.do("PUT", "/api/config/data", `{"storage.snapshot.at": "04:00"}`); w.Code != 200 {
		t.Fatalf("second save = %d %s", w.Code, w.Body)
	}
	d := r.get()
	if v := d.Values[keepKey]; v.UpdatedBy != "alex" {
		t.Errorf("first key after another user's save: %+v", v)
	}
	if v := d.Values["storage.snapshot.at"]; v.UpdatedBy != "ann" {
		t.Errorf("second key: %+v", v)
	}
	if w := r.do("DELETE", "/api/config/storage.snapshot.at", ""); w.Code != 204 {
		t.Fatalf("delete = %d", w.Code)
	}
	if v := r.get().Values[keepKey]; v.UpdatedBy != "alex" {
		t.Errorf("first key after a delete of another key: %+v", v)
	}
}

func TestAuditActorWithoutUser(t *testing.T) {
	r := newCfgRig(t, "", nil)
	r.setUser("")
	r.do("PUT", "/api/config/data", `{"`+keepKey+`": 30}`)
	rows, _ := r.db.SettingsAudit(10, 0)
	if len(rows) != 1 || rows[0].Actor != "unknown" {
		t.Errorf("audit: %+v", rows)
	}
}

const webhookYAML = "triage: {webhook: {enabled: true, url: 'https://host1.example.net/hook', secret_env: WH}}\n"

// reopen resolves the config again from yaml, with the stored secrets table
// behind the opener, and publishes it.
func (r *cfgRig) reopen(yaml string, fileEnv map[string]string) {
	r.t.Helper()
	file, src := loadCfgFile(r.t, yaml, fileEnv)
	getenv := func(k string) string { return r.env[k] }
	sealer, _ := sealing.FromEnv(getenv)
	rows, _ := r.db.SettingRows("")
	eff, err := settings.Resolve(file, src, getenv, rows, settings.StoreOpener(sealer, r.db))
	if err != nil {
		r.t.Fatal(err)
	}
	r.live.Swap(&eff, nil)
}

func TestSecretWriteChangesHotValueWithoutRestart(t *testing.T) {
	r := newCfgRig(t, "", map[string]string{sealing.KeyEnv: secretKeyVal})
	const name = "triage.webhook.secret_env"
	sealer, _ := sealing.FromEnv(func(string) string { return secretKeyVal })
	sealed, err := sealer.Seal(name, []byte("first-value"))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.db.PutSecret(name, sealed, "ann", "ui"); err != nil {
		t.Fatal(err)
	}
	r.reopen(webhookYAML, map[string]string{"WH": "x"})
	if got := r.live.Get().Config.Triage.Webhook.Secret; got != "first-value" {
		t.Fatalf("start value %q", got)
	}
	sub := r.live.Subscribe("ai-targets")
	if w := r.do("PUT", "/api/config/secrets/"+name, `{"value":"second-value"}`); w.Code != 204 {
		t.Fatalf("put = %d %s", w.Code, w.Body)
	}
	if got := r.live.Get().Config.Triage.Webhook.Secret; got != "second-value" {
		t.Errorf("hot secret after the write = %q", got)
	}
	select {
	case <-sub:
	default:
		t.Error("section subscribers were not told")
	}
	if s := r.get().Secrets[name]; s.RestartPending || !s.Set {
		t.Errorf("hot secret: %+v", s)
	}
}

func TestSecretWriteMarksRestartKeyPending(t *testing.T) {
	r := newCfgRig(t, "", map[string]string{sealing.KeyEnv: secretKeyVal})
	const name = "mqtt.password_env"
	sealer, _ := sealing.FromEnv(func(string) string { return secretKeyVal })
	sealed, _ := sealer.Seal(name, []byte("first-value"))
	if err := r.db.PutSecret(name, sealed, "ann", "ui"); err != nil {
		t.Fatal(err)
	}
	r.reopen("mqtt: {broker: 'tcp://host1:1883', username: u, password_env: PW}\n", map[string]string{"PW": "x"})
	if s := r.get().Secrets[name]; s.RestartPending {
		t.Fatalf("pending at start: %+v", s)
	}
	if w := r.do("PUT", "/api/config/secrets/"+name, `{"value":"second-value"}`); w.Code != 204 {
		t.Fatalf("put = %d %s", w.Code, w.Body)
	}
	if s := r.get().Secrets[name]; !s.RestartPending {
		t.Errorf("restart-class secret not marked: %+v", s)
	}
}

func TestSecretWriteDoesNotUndoConcurrentSave(t *testing.T) {
	r := newCfgRig(t, "", map[string]string{sealing.KeyEnv: secretKeyVal})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); r.do("PUT", "/api/config/data", `{"`+keepKey+`": 30}`) }()
	go func() {
		defer wg.Done()
		r.do("PUT", "/api/config/secrets/triage.claudeapi.api_key_env", `{"value":"`+secretVal+`"}`)
	}()
	wg.Wait()
	if v := r.get().Values[keepKey]; v.Source != "db" || v.Value != float64(30) {
		t.Errorf("save lost: %+v", v)
	}
}

func TestRestartRunsOnce(t *testing.T) {
	r := newCfgRig(t, "", nil)
	for i := 0; i < 2; i++ {
		if w := r.do("POST", "/api/config/restart", ""); w.Code != 200 {
			t.Fatalf("restart %d = %d", i, w.Code)
		}
	}
	<-r.exit
	time.Sleep(600 * time.Millisecond)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stop != 1 || r.exits != 1 {
		t.Errorf("stop %d, exit %d", r.stop, r.exits)
	}
}

func TestShortSecretsKeyIsNotEchoed(t *testing.T) {
	const short = "tooshort-but-set"
	r := newCfgRig(t, "", map[string]string{sealing.KeyEnv: short})
	w := r.do("PUT", "/api/config/secrets/triage.claudeapi.api_key_env", `{"value":"`+secretVal+`"}`)
	if w.Code != 412 {
		t.Fatalf("put = %d %s", w.Code, w.Body)
	}
	for _, bad := range []string{"must be at least", short, "sealing:"} {
		if strings.Contains(w.Body.String(), bad) {
			t.Errorf("body holds %q: %s", bad, w.Body)
		}
	}
	if !strings.Contains(w.Body.String(), "too short") {
		t.Errorf("body does not say the key is too short: %s", w.Body)
	}
	d := r.get()
	if d.SecretsAvailable || d.SecretsReason != "invalid" {
		t.Errorf("short key: available %v reason %q", d.SecretsAvailable, d.SecretsReason)
	}
	r2 := newCfgRig(t, "", nil)
	if d := r2.get(); d.SecretsAvailable || d.SecretsReason != "unset" {
		t.Errorf("unset key: available %v reason %q", d.SecretsAvailable, d.SecretsReason)
	}
	r3 := newCfgRig(t, "", map[string]string{sealing.KeyEnv: secretKeyVal})
	if d := r3.get(); !d.SecretsAvailable || d.SecretsReason != "" {
		t.Errorf("valid key: available %v reason %q", d.SecretsAvailable, d.SecretsReason)
	}
}

func TestDryRunValues(t *testing.T) {
	r := newCfgRig(t, "", nil)
	if w := r.do("PUT", "/api/config/data?dry_run=false", `{"`+keepKey+`": 30}`); w.Code != 200 {
		t.Fatalf("dry_run=false = %d %s", w.Code, w.Body)
	}
	if v := r.get().Values[keepKey]; v.Source != "db" {
		t.Errorf("dry_run=false did not save: %+v", v)
	}
	if w := r.do("PUT", "/api/config/data?dry_run=maybe", `{"`+keepKey+`": 31}`); w.Code != 400 {
		t.Errorf("dry_run=maybe = %d", w.Code)
	}
	if w := r.do("PUT", "/api/config/data?dry_run=true", `{"`+keepKey+`": 32}`); w.Code != 200 {
		t.Errorf("dry_run=true = %d", w.Code)
	}
	if v := r.get().Values[keepKey]; v.Value != float64(30) {
		t.Errorf("dry runs changed the value: %+v", v)
	}
}

func TestBodyCaps413(t *testing.T) {
	r := newCfgRig(t, "", map[string]string{sealing.KeyEnv: secretKeyVal})
	big := strings.Repeat("a", 300<<10)
	if w := r.do("PUT", "/api/config/data", `{"`+keepKey+`": "`+big+`"}`); w.Code != 413 {
		t.Errorf("page body = %d", w.Code)
	}
	if w := r.do("PUT", "/api/config/secrets/triage.claudeapi.api_key_env", `{"value":"`+big+`"}`); w.Code != 413 {
		t.Errorf("secret body = %d", w.Code)
	}
}

func TestSecretBodyRejectsTrailingData(t *testing.T) {
	r := newCfgRig(t, "", map[string]string{sealing.KeyEnv: secretKeyVal})
	const name = "triage.claudeapi.api_key_env"
	if w := r.do("PUT", "/api/config/secrets/"+name, `{"value":"`+secretVal+`"} {"value":"other"}`); w.Code != 400 {
		t.Errorf("trailing object = %d", w.Code)
	}
	if w := r.do("PUT", "/api/config/secrets/"+name, `{"value":"`+secretVal+`"} junk`); w.Code != 400 {
		t.Errorf("trailing text = %d", w.Code)
	}
	if _, ok, _ := r.db.Secret(name); ok {
		t.Error("a secret was stored from a body with trailing data")
	}
}

func TestEnvAndFileSecretsNeverInResponsesOrLogs(t *testing.T) {
	const envVal, fileVal = "env-secret-777", "file-named-secret-888"
	var logged bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	r := newCfgRig(t, webhookYAML, map[string]string{
		sealing.KeyEnv: secretKeyVal, "PANOPTICON_MQTT_PASSWORD": envVal, "WH": fileVal,
	})
	var all strings.Builder
	for _, path := range []string{"/api/config", "/api/config/schema", "/api/config/audit"} {
		all.WriteString(r.do("GET", path, "").Body.String())
	}
	all.WriteString(r.do("PUT", "/api/config/data", `{"`+keepKey+`": 30}`).Body.String())
	all.WriteString(r.do("PUT", "/api/config/secrets/triage.claudeapi.api_key_env", `{"value":"`+secretVal+`"}`).Body.String())
	all.WriteString(r.do("POST", "/api/config/restart", "").Body.String())
	all.WriteString(logged.String())
	for _, v := range []string{envVal, fileVal, secretVal} {
		if strings.Contains(all.String(), v) {
			t.Errorf("%q appears in a response or a log line", v)
		}
	}
	if s := r.get().Secrets["mqtt.password_env"]; !s.Set || s.Source != "env" {
		t.Errorf("env secret: %+v", s)
	}
	if s := r.get().Secrets["triage.webhook.secret_env"]; !s.Set || s.Source != "env" || s.EnvName != "WH" {
		t.Errorf("file-named secret: %+v (want the variable the file names)", s)
	}
}

const importYAML = "storage:\n  retention:\n    resolved_days: 200\n  snapshot:\n    keep: 30\nstale_after: 10m\n"

func TestExportOnlyStoredValues(t *testing.T) {
	r := newCfgRig(t, "storage: {snapshot: {at: \"04:00\"}}\n", map[string]string{sealing.KeyEnv: secretKeyVal})
	r.do("PUT", "/api/config/data", `{"`+keepKey+`": 30}`)
	r.do("PUT", "/api/config/secrets/triage.claudeapi.api_key_env", `{"value":"`+secretVal+`"}`)
	w := r.do("GET", "/api/config/export", "")
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/yaml") {
		t.Fatalf("export = %d %q", w.Code, w.Header().Get("Content-Type"))
	}
	body := w.Body.String()
	if !strings.Contains(body, "keep: 30") || strings.Contains(body, "04:00") || strings.Contains(body, secretVal) ||
		!strings.Contains(body, "# triage.claudeapi.api_key_env: set ANTHROPIC_API_KEY") {
		t.Errorf("export:\n%s", body)
	}
	if w := r.do("GET", "/api/config/export?section=general", ""); w.Code != 200 || strings.Contains(w.Body.String(), "keep:") {
		t.Errorf("section export = %d\n%s", w.Code, w.Body)
	}
	if w := r.do("GET", "/api/config/export?section=nosuch", ""); w.Code != 404 {
		t.Errorf("unknown section = %d", w.Code)
	}
}

func TestImportDryRunWritesNothing(t *testing.T) {
	r := newCfgRig(t, "", nil)
	r.do("PUT", "/api/config/data", `{"`+resolvedKey+`": 100}`)
	w := r.do("POST", "/api/config/import?dry_run=1", importYAML)
	if w.Code != 200 {
		t.Fatalf("dry run = %d %s", w.Code, w.Body)
	}
	var out struct {
		DryRun                             bool
		Added, Changed, Unchanged, Skipped []string
		SkippedWhy                         map[string]string
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.SkippedWhy == nil {
		t.Errorf("no skippedWhy in %s", w.Body)
	}
	if !out.DryRun || len(out.Changed) != 1 || out.Changed[0] != resolvedKey || len(out.Added) != 2 {
		t.Errorf("plan: %s", w.Body)
	}
	if rows, _ := r.db.SettingRows(""); len(rows) != 1 {
		t.Errorf("rows after dry run: %v", rows)
	}
	if v := r.get().Values[keepKey]; v.Source != "default" {
		t.Errorf("live config changed: %+v", v)
	}
	if w := r.do("POST", "/api/config/import?dry_run=maybe", importYAML); w.Code != 400 {
		t.Errorf("bad dry_run = %d", w.Code)
	}
	if w := r.do("POST", "/api/config/import?dry_run=true", importYAML); w.Code != 200 {
		t.Errorf("dry_run=true = %d", w.Code)
	}
}

func TestImportAuditedOnce(t *testing.T) {
	r := newCfgRig(t, "", nil)
	r.setUser("sam")
	sub := r.live.Subscribe("data")
	w := r.do("POST", "/api/config/import", importYAML)
	if w.Code != 200 {
		t.Fatalf("import = %d %s", w.Code, w.Body)
	}
	audit, _ := r.db.SettingsAudit(20, 0)
	keys := map[string]bool{}
	for _, a := range audit {
		if a.Via != "import" || a.Actor != "sam" {
			t.Errorf("audit row %+v", a)
		}
		keys[a.Key] = true
	}
	if len(audit) != 3 || !keys[resolvedKey] || !keys[keepKey] || !keys["stale_after"] {
		t.Errorf("audit: %+v", audit)
	}
	doc := r.get()
	if v := doc.Values[keepKey]; v.Source != "db" || v.Value != float64(30) || v.UpdatedBy != "sam" {
		t.Errorf("after import: %+v", v)
	}
	if v := doc.Values["stale_after"]; !v.RestartPending {
		t.Errorf("restart key not pending: %+v", v)
	}
	select {
	case <-sub:
	default:
		t.Error("section subscribers were not told")
	}
	// A second import of the same document changes nothing and audits nothing.
	if w := r.do("POST", "/api/config/import", importYAML); w.Code != 200 {
		t.Fatalf("again = %d %s", w.Code, w.Body)
	}
	if again, _ := r.db.SettingsAudit(20, 0); len(again) != 3 {
		t.Errorf("audit after repeat: %d rows", len(again))
	}
}

func TestImportRefusesSecretWritesNothing(t *testing.T) {
	var logged bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	r := newCfgRig(t, "", map[string]string{sealing.KeyEnv: secretKeyVal})
	for _, in := range []string{
		"storage: {snapshot: {keep: 30}}\ntriage:\n  claudeapi:\n    api_key: " + secretVal + "\n",
		"storage: {snapshot: {keep: 30}}\ntriage:\n  claudeapi:\n    api_key_env: " + secretVal + "\n",
	} {
		for _, q := range []string{"", "?dry_run=1"} {
			w := r.do("POST", "/api/config/import"+q, in)
			if w.Code != 400 || !strings.Contains(w.Body.String(), "api_key") || strings.Contains(w.Body.String(), secretVal) {
				t.Errorf("import with a secret%s = %d %s", q, w.Code, w.Body)
			}
		}
	}
	if rows, _ := r.db.SettingRows(""); len(rows) != 0 {
		t.Errorf("rows stored: %v", rows)
	}
	if a, _ := r.db.SettingsAudit(10, 0); len(a) != 0 {
		t.Errorf("audit written: %v", a)
	}
	if strings.Contains(logged.String(), secretVal) {
		t.Error("secret value in a log line")
	}
}

func TestImportInvalidRefusedWhole(t *testing.T) {
	r := newCfgRig(t, "", nil)
	w := r.do("POST", "/api/config/import", "storage:\n  snapshot:\n    keep: 30\n    at: \"9pm\"\n")
	if w.Code != 400 || !strings.Contains(w.Body.String(), "storage.snapshot.at") {
		t.Errorf("invalid import = %d %s", w.Code, w.Body)
	}
	if rows, _ := r.db.SettingRows(""); len(rows) != 0 {
		t.Errorf("rows stored: %v", rows)
	}
	if w := r.do("POST", "/api/config/import", "a: [1, 2\n"); w.Code != 400 {
		t.Errorf("not yaml = %d", w.Code)
	}
}

func TestImportSkipsFileKeys(t *testing.T) {
	r := newCfgRig(t, "storage: {snapshot: {at: \"04:00\"}}\n", nil)
	w := r.do("POST", "/api/config/import", "storage:\n  snapshot:\n    at: \"05:00\"\n    keep: 30\n")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"skipped":["storage.snapshot.at"]`) {
		t.Fatalf("import = %d %s", w.Code, w.Body)
	}
	if v := r.get().Values["storage.snapshot.at"]; v.Source != "file" {
		t.Errorf("file key: %+v", v)
	}
}

func TestImportBodyCap413(t *testing.T) {
	r := newCfgRig(t, "", nil)
	big := "network:\n  allow: [\"" + strings.Repeat("a", 300<<10) + "\"]\n"
	if w := r.do("POST", "/api/config/import", big); w.Code != 413 {
		t.Errorf("import body = %d", w.Code)
	}
}

func TestImportRefusesMalformedDocuments(t *testing.T) {
	var logged bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	r := newCfgRig(t, "", map[string]string{sealing.KeyEnv: secretKeyVal})
	for name, in := range map[string]string{
		"secret in document 2":  "storage: {snapshot: {keep: 30}}\n---\ntriage:\n  claudeapi:\n    api_key: " + secretVal + "\n",
		"setting in document 2": "storage: {snapshot: {keep: 30}}\n---\nstale_after: 10m\n",
		"duplicate key":         "storage:\n  snapshot:\n    keep: 30\n    keep: 31\n",
		"alias":                 "x: &a 30\nstorage:\n  snapshot:\n    keep: *a\n",
		"secret alias":          "x: &a " + secretVal + "\ntriage:\n  claudeapi:\n    api_key: *a\n",
		"list root":             "- storage\n- stale_after\n",
		"scalar root":           "just text\n",
	} {
		for _, q := range []string{"", "?dry_run=1"} {
			w := r.do("POST", "/api/config/import"+q, in)
			if w.Code != 400 || strings.Contains(w.Body.String(), secretVal) {
				t.Errorf("%s%s = %d %s", name, q, w.Code, w.Body)
			}
		}
	}
	if w := r.do("POST", "/api/config/import", "storage: {snapshot: {keep: 30}}\n---\nstale_after: 10m\n"); !strings.Contains(w.Body.String(), "one YAML document") {
		t.Errorf("multi-document message: %s", w.Body)
	}
	if rows, _ := r.db.SettingRows(""); len(rows) != 0 {
		t.Errorf("rows stored: %v", rows)
	}
	if a, _ := r.db.SettingsAudit(10, 0); len(a) != 0 {
		t.Errorf("audit written: %v", a)
	}
	if strings.Contains(logged.String(), secretVal) {
		t.Error("secret value in a log line")
	}
}

func TestImportAcceptsVariableNameForSecretKey(t *testing.T) {
	r := newCfgRig(t, "", nil)
	w := r.do("POST", "/api/config/import", "triage:\n  claudeapi:\n    api_key_env: ANTHROPIC_API_KEY\nstorage: {snapshot: {keep: 30}}\n")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"skipped":["triage.claudeapi.api_key_env"]`) {
		t.Errorf("import = %d %s", w.Code, w.Body)
	}
}

func TestAdoptCopiesFileValuesHidden(t *testing.T) {
	r := newCfgRig(t, "vault:\n  grace: 15m\nstale_after: 7m\n", nil)
	w := r.do("POST", "/api/config/adopt?dry_run=1", "")
	if w.Code != 200 {
		t.Fatalf("dry run = %d %s", w.Code, w.Body)
	}
	if rows, _ := r.db.SettingRows(""); len(rows) != 0 {
		t.Errorf("rows after dry run: %v", rows)
	}
	var out struct{ Added []string }
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(out.Added, "vault.grace") || !slices.Contains(out.Added, "stale_after") {
		t.Errorf("plan: %s", w.Body)
	}
	if w := r.do("POST", "/api/config/adopt", ""); w.Code != 200 {
		t.Fatalf("adopt = %d %s", w.Code, w.Body)
	}
	rows, _ := r.db.SettingRows("")
	got := map[string]string{}
	for _, row := range rows {
		got[row.Key] = string(row.Value)
	}
	if got["vault.grace"] == "" || got["stale_after"] == "" {
		t.Errorf("stored rows: %v", got)
	}
	// The file still wins until its lines are deleted.
	if v := r.get().Values["vault.grace"]; v.Source != "file" || !v.Overridden {
		t.Errorf("vault.grace after adopt: %+v", v)
	}
}
