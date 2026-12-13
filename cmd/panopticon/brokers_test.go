package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/brokers"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/integrations/mqttbroker"
	"github.com/giovi321/panopticon/internal/sealing"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

const (
	migPassword = "very-secret-broker-pw"
	migKey      = "0123456789abcdef0123456789abcdef-test-key"
)

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type migRig struct {
	eff    settings.Effective
	db     *store.Store
	im     *integrations.Manager
	mgr    *brokers.Manager
	sealed sealedStore
	logs   *lockedBuf
	log    *slog.Logger
}

// newMigRig starts an integrations manager over a fresh database with the
// settings of yaml; env is the environment.
func newMigRig(t *testing.T, yaml string, env map[string]string) *migRig {
	t.Helper()
	getenv := func(k string) string { return env[k] }
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte("auth: {mode: none}\n"+yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	file, src, err := config.LoadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	sealer, _ := sealing.FromEnv(getenv)
	eff, err := settings.Resolve(file, src, getenv, nil, settings.StoreOpener(sealer, db))
	if err != nil {
		t.Fatal(err)
	}
	r := &migRig{eff: eff, db: db, logs: &lockedBuf{}, sealed: sealedStore{sealer: sealer, db: db}}
	r.log = slog.New(slog.NewTextHandler(r.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	var im *integrations.Manager
	var mu sync.Mutex
	r.mgr = brokers.New(brokers.Options{Log: r.log, RetryInterval: time.Hour, Instances: func() []brokers.Instance {
		mu.Lock()
		defer mu.Unlock()
		return brokerInstances(im)
	}})
	m := integrations.New(integrations.Options{Repo: db, State: state.New(time.Now, 5*time.Minute), Log: r.log, Brokers: r.mgr,
		Secrets: &integrations.Secrets{Getenv: getenv, Sealed: r.sealed}})
	ctx, cancel := context.WithCancel(context.Background())
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		m.Wait()
	})
	mu.Lock()
	im = m
	mu.Unlock()
	r.im = m
	return r
}

// mustNotLeak fails when the password shows in the logs or in what the API
// serves for the integrations and the brokers.
func (r *migRig) mustNotLeak(t *testing.T) {
	t.Helper()
	views, _ := json.Marshal(r.im.List())
	ov, _ := json.Marshal(r.mgr.Overview())
	refs, _ := json.Marshal(r.im.SecretRefs())
	exp, _ := r.im.ExportYAML("")
	for what, s := range map[string]string{"logs": r.logs.String(), "integrations": string(views), "brokers": string(ov),
		"secret refs": string(refs), "export": string(exp)} {
		if strings.Contains(s, migPassword) {
			t.Errorf("the broker password appears in the %s", what)
		}
	}
}

const legacyYAML = "mqtt:\n  broker: tcp://127.0.0.1:1883\n  username: panopticon\n  password_env: BROKER_PW\n  client_id: panopticon-live\n" +
	"  server_status:\n    base_topic: agents\n    shutdown_grace: 5m\n"

func TestMigrationWithSecretsKey(t *testing.T) {
	r := newMigRig(t, legacyYAML, map[string]string{"BROKER_PW": migPassword, sealing.KeyEnv: migKey})
	mig := migrateMQTT(r.eff, r.im, r.sealed, &integrations.Guard{}, r.db, r.log)
	if mig.Legacy || mig.Extra.Notice != "" {
		t.Fatalf("migration left the broker on the old keys: %+v", mig)
	}
	v, err := r.im.Get(legacyBrokerID)
	if err != nil {
		t.Fatal(err)
	}
	c := v.Config
	if v.Type != mqttbroker.ID || c.String("broker") != "tcp://127.0.0.1:1883" || c.String("username") != "panopticon" ||
		c.String("client_id") != "panopticon-live" || c.String("base_topic") != "agents" || c.String("shutdown_grace") != "5m0s" ||
		c.String("password") != legacyPasswordRef {
		t.Errorf("migrated config %+v", c)
	}
	if nets := c.Strings(integrations.FieldAllowNetworks); len(nets) != 1 || nets[0] != "127.0.0.1/32" {
		t.Errorf("loopback broker not allowed for the instance: %v", nets)
	}
	if got, found, err := r.sealed.Open("int.mqtt.password"); err != nil || !found || got != migPassword {
		t.Errorf("sealed password: found %v err %v", found, err)
	}
	if r.mgr.DefaultID() != legacyBrokerID {
		t.Errorf("default = %q", r.mgr.DefaultID())
	}
	var keys []string
	for _, k := range mig.Extra.LegacyKeys {
		keys = append(keys, k.Key+"="+k.Source)
	}
	if !strings.Contains(strings.Join(keys, ","), "mqtt.broker=file") {
		t.Errorf("legacy keys %v", keys)
	}
	r.mustNotLeak(t)

	// The next start: the instance exists, so the old keys are ignored and
	// listed once.
	again := migrateMQTT(r.eff, r.im, r.sealed, &integrations.Guard{}, r.db, r.log)
	if again.Legacy || len(again.Extra.LegacyKeys) == 0 || len(r.im.RecordsOf(mqttbroker.ID)) != 1 {
		t.Errorf("second start: %+v", again)
	}
	if !strings.Contains(r.logs.String(), "old mqtt settings ignored") {
		t.Error("ignored keys not logged")
	}
	r.mustNotLeak(t)
}

func TestMigrationWithoutSecretsKey(t *testing.T) {
	r := newMigRig(t, legacyYAML, map[string]string{"BROKER_PW": migPassword})
	mig := migrateMQTT(r.eff, r.im, r.sealed, &integrations.Guard{}, r.db, r.log)
	if !mig.Legacy || !strings.Contains(mig.Extra.Notice, sealing.KeyEnv) {
		t.Fatalf("without the key: %+v", mig)
	}
	if n := len(r.im.RecordsOf(mqttbroker.ID)); n != 0 {
		t.Errorf("%d instances created without the key", n)
	}
	in, bc := legacyBroker(r.eff.Config.MQTT)
	if bc.Password != migPassword || bc.ClientID != "panopticon-live" || bc.BaseTopic != "agents" || bc.ShutdownGrace != 5*time.Minute {
		t.Errorf("legacy connection %+v", bc)
	}
	r.mgr.SetLegacy(in)
	r.mgr.SetExtra(mig.Extra)
	if r.mgr.DefaultID() != legacyBrokerID {
		t.Errorf("default = %q", r.mgr.DefaultID())
	}
	ov := r.mgr.Overview()
	if len(ov.Brokers) != 1 || !ov.Brokers[0].Legacy || ov.Notice == "" {
		t.Errorf("overview %+v", ov)
	}
	r.mustNotLeak(t)
}

// A broker without a password needs no sealed secret, so it moves even
// without the secrets key; no old keys means nothing to do.
func TestMigrationWithoutPasswordOrBroker(t *testing.T) {
	r := newMigRig(t, "mqtt:\n  broker: tcp://192.0.2.10:1883\n", nil)
	if mig := migrateMQTT(r.eff, r.im, r.sealed, &integrations.Guard{}, r.db, r.log); mig.Legacy {
		t.Fatalf("%+v", mig)
	}
	v, err := r.im.Get(legacyBrokerID)
	if err != nil || v.Config.String("password") != "" {
		t.Errorf("instance %+v %v", v.Config, err)
	}
	empty := newMigRig(t, "", nil)
	if mig := migrateMQTT(empty.eff, empty.im, empty.sealed, &integrations.Guard{}, empty.db, empty.log); mig.Legacy || mig.Extra.Notice != "" || len(mig.Extra.LegacyKeys) != 0 {
		t.Errorf("no broker: %+v", mig)
	}
	if len(empty.im.RecordsOf(mqttbroker.ID)) != 0 {
		t.Error("an instance without old keys")
	}
}

// record and replay read the default broker from the database, its sealed
// password included, and fall back to the old keys.
func TestRecordBrokerFromDatabase(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "p.db")
	env := map[string]string{sealing.KeyEnv: migKey}
	getenv := func(k string) string { return env[k] }
	cfg := config.Default()
	cfg.Database = dbPath
	cfg.MQTT.Broker = "tcp://192.0.2.1:1883"
	cfg.MQTT.ClientID = "old"
	if bc, err := recordBroker(cfg, getenv, true); err != nil || bc.Broker != "tcp://192.0.2.1:1883" {
		t.Fatalf("without a database: %+v %v", bc, err)
	}
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	sealer, _ := sealing.FromEnv(getenv)
	ss := sealedStore{sealer: sealer, db: db}
	if err := ss.Put("int.b2.password", migPassword, "t"); err != nil {
		t.Fatal(err)
	}
	t1 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, rec := range []integrations.Record{
		{ID: "b1", Type: mqttbroker.ID, Name: "One", Enabled: true, CreatedAt: t1, UpdatedAt: t1, SchemaVersion: 1, ManagedBy: "ui",
			Config: integrations.Config{"broker": "tcp://192.0.2.2:1883", "agents": true}},
		{ID: "b2", Type: mqttbroker.ID, Name: "Two", Enabled: true, CreatedAt: t1.Add(time.Hour), UpdatedAt: t1, SchemaVersion: 1, ManagedBy: "ui",
			Config: integrations.Config{"broker": "tcp://192.0.2.3:1883", "username": "u", "password": "secret:int.b2.password", "base_topic": "lab", "agents": true}},
	} {
		if err := db.PutIntegration(rec); err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := json.Marshal("b2")
	if err := db.PutSettings([]store.SettingRow{{Key: "mqtt.default_broker", Value: raw}}, "t", "ui"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	bc, err := recordBroker(cfg, getenv, true)
	if err != nil {
		t.Fatal(err)
	}
	if bc.Broker != "tcp://192.0.2.3:1883" || bc.Password != migPassword || bc.BaseTopic != "lab" || bc.ClientID != "panopticon-b2" {
		t.Errorf("default broker %+v", bc)
	}
	// Without the key the password cannot be read: record refuses, replay
	// (topics only) goes on.
	delete(env, sealing.KeyEnv)
	if _, err := recordBroker(cfg, getenv, true); err == nil || strings.Contains(err.Error(), migPassword) {
		t.Errorf("record without the key: %v", err)
	}
	if bc, err := recordBroker(cfg, getenv, false); err != nil || bc.BaseTopic != "lab" {
		t.Errorf("replay without the key: %+v %v", bc, err)
	}
}

// A migrated broker the user deleted does not come back at the next start,
// even with the old keys still set.
func TestMigratedBrokerDeletedStaysDeleted(t *testing.T) {
	r := newMigRig(t, legacyYAML, map[string]string{"BROKER_PW": migPassword, sealing.KeyEnv: migKey})
	if mig := migrateMQTT(r.eff, r.im, r.sealed, &integrations.Guard{}, r.db, r.log); mig.Legacy {
		t.Fatalf("%+v", mig)
	}
	if err := r.im.Delete(legacyBrokerID, false, "ann"); err != nil {
		t.Fatal(err)
	}
	again := migrateMQTT(r.eff, r.im, r.sealed, &integrations.Guard{}, r.db, r.log)
	if again.Legacy || again.Extra.Notice != "" || len(again.Extra.LegacyKeys) == 0 {
		t.Errorf("after the delete: %+v", again)
	}
	if n := len(r.im.RecordsOf(mqttbroker.ID)); n != 0 {
		t.Errorf("the deleted broker came back (%d instances)", n)
	}
	if _, found, _ := r.sealed.Open("int.mqtt.password"); found {
		t.Error("the password was sealed again")
	}
}

// Without the secrets key, the broker of the old keys runs until an mqtt
// instance exists; it then stops without a restart, the old keys are listed
// as ignored, and they stay ignored at the next start.
func TestLegacyBrokerStopsWhenAnInstanceExists(t *testing.T) {
	r := newMigRig(t, legacyYAML, map[string]string{"BROKER_PW": migPassword})
	mig := migrateMQTT(r.eff, r.im, r.sealed, &integrations.Guard{}, r.db, r.log)
	if !mig.Legacy {
		t.Fatalf("%+v", mig)
	}
	r.mgr.SetExtra(mig.Extra)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	legacy := startLegacy(ctx, r.mgr, r.eff.Config.MQTT)
	if legacy.retire(r.eff, r.im, r.mgr, r.db, r.log) {
		t.Fatal("retired without an instance")
	}
	if ov := r.mgr.Overview(); len(ov.Brokers) != 1 || !ov.Brokers[0].Legacy {
		t.Fatalf("overview %+v", ov)
	}
	if _, err := r.im.Create(integrations.Input{ID: "edge", Type: mqttbroker.ID, Config: integrations.Config{"broker": "tcp://192.0.2.10:1883"}}, "ann"); err != nil {
		t.Fatal(err)
	}
	if !legacy.retire(r.eff, r.im, r.mgr, r.db, r.log) {
		t.Fatal("the legacy broker kept running")
	}
	ov := r.mgr.Overview()
	if len(ov.Brokers) != 1 || ov.Brokers[0].ID != "edge" || ov.Brokers[0].Legacy || ov.Default != "edge" || ov.Notice != "" {
		t.Errorf("overview after the instance %+v", ov)
	}
	if len(ov.LegacyKeys) == 0 {
		t.Error("the old keys are not listed as ignored")
	}
	if legacy.retire(r.eff, r.im, r.mgr, r.db, r.log) {
		t.Error("retired twice")
	}
	if done, _ := r.db.MetaDone(migratedKey); !done {
		t.Error("no migration marker")
	}
	r.mustNotLeak(t)
}

// A user name without its password variable: the broker moves without a
// password and the log names the variable, never a value.
func TestMigrationWithMissingPasswordVariable(t *testing.T) {
	// Settings refuse such a file at start; the migration still copes when
	// it gets the keys without a password.
	r := newMigRig(t, "", map[string]string{sealing.KeyEnv: migKey})
	r.eff.Config.MQTT = config.MQTT{Broker: "tcp://192.0.2.10:1883", Username: "panopticon", PasswordEnv: "BROKER_PW"}
	if mig := migrateMQTT(r.eff, r.im, r.sealed, &integrations.Guard{}, r.db, r.log); mig.Legacy {
		t.Fatalf("%+v", mig)
	}
	v, err := r.im.Get(legacyBrokerID)
	if err != nil || v.Config.String("password") != "" || v.Config.String("username") != "panopticon" {
		t.Errorf("instance %+v %v", v.Config, err)
	}
	if logs := r.logs.String(); !strings.Contains(logs, "without a password") || !strings.Contains(logs, "BROKER_PW") {
		t.Errorf("no warning naming the variable: %s", logs)
	}
}

// The broker address of the old keys is shown without its user name and
// password.
func TestLegacyBrokerAddressHidesUserinfo(t *testing.T) {
	in, bc := legacyBroker(config.MQTT{Broker: "tcp://ann:" + migPassword + "@192.0.2.10:1883"})
	if strings.Contains(in.Broker, migPassword) || strings.Contains(in.Broker, "ann") || in.Broker != "tcp://192.0.2.10:1883" {
		t.Errorf("shown address %q", in.Broker)
	}
	if !strings.Contains(bc.Broker, migPassword) {
		t.Error("the connection lost the address it needs")
	}
}

// The sealed store serves only integration secret names; Settings secrets
// in the same table stay out of reach.
func TestSealedStoreServesOnlyIntegrationNames(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	sealer, _ := sealing.FromEnv(func(k string) string { return map[string]string{sealing.KeyEnv: migKey}[k] })
	sealed, err := sealer.Seal("auth.oidc.client_secret_env", []byte("oidc-value-1"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.PutSecret("auth.oidc.client_secret_env", sealed, "t", "api"); err != nil {
		t.Fatal(err)
	}
	ss := sealedStore{sealer: sealer, db: db}
	if v, found, err := ss.Open("auth.oidc.client_secret_env"); err == nil || found || v != "" {
		t.Errorf("open: %q %v %v", v, found, err)
	}
	if err := ss.Put("auth.oidc.client_secret_env", "x", "t"); err == nil {
		t.Error("put accepted")
	}
	if err := ss.Delete("auth.oidc.client_secret_env", "t"); err == nil {
		t.Error("delete accepted")
	}
	if _, found, _ := db.Secret("auth.oidc.client_secret_env"); !found {
		t.Error("the settings secret is gone")
	}
	if err := ss.Put("int.b1.password", "v1", "t"); err != nil {
		t.Fatal(err)
	}
	names, err := ss.SealedNames()
	if err != nil || len(names) != 1 || names[0].Name != "int.b1.password" {
		t.Errorf("names %+v %v", names, err)
	}
}
