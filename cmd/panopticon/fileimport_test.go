package main

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/sealing"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/store"
)

const (
	impTelegram = "tg-token-value-4711"
	impSender   = "sender-token-value-0815"
	impAPIKey   = "sk-api-key-value-9999"
	impOIDC     = "oidc-client-secret-value-31"
	impWebhook  = "webhook-signing-value-77"
	impIntVal   = "int-variable-value-55"
)

// importRig is a config file, a database and an environment for the
// one-time import.
type importRig struct {
	t      *testing.T
	dir    string
	path   string
	dbPath string
	env    map[string]string
	logs   *lockedBuf
	log    *slog.Logger
	// secrets lists every secret value of the rig, to check they never
	// show.
	secrets []string
	sshKey  string
	// stopBeforeMarker makes the start stop after the settings are
	// written and before the integration instances are, so the marker is
	// not set.
	stopBeforeMarker bool
}

func newImportRig(t *testing.T, withKey bool) *importRig {
	t.Helper()
	dir := t.TempDir()
	r := &importRig{t: t, dir: dir, path: filepath.Join(dir, "panopticon.yaml"), dbPath: filepath.Join(dir, "p.db"), logs: &lockedBuf{}}
	r.log = slog.New(slog.NewTextHandler(r.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	r.env = map[string]string{
		"PANOPTICON_DATABASE":       r.dbPath,
		"PANOPTICON_TELEGRAM_TOKEN": impTelegram,
		"SENDER_TOKEN":              impSender,
		"MY_ANTHROPIC_KEY":          impAPIKey,
		"MY_OIDC_SECRET":            impOIDC,
		"WEBHOOK_SECRET":            impWebhook,
		"PANOPTICON_INT_HOOK":       impIntVal,
		"OLD_HASH":                  "$2a$10$abcdefghijklmnopqrstuvabcdefghijklmnopqrstuvabcdefghi",
	}
	if withKey {
		r.env[sealing.KeyEnv] = migKey
	}
	r.secrets = []string{impTelegram, impSender, impAPIKey, impOIDC, impWebhook, "$2a$10$abcdefghijklmnopqrstuv"}

	priv, _, err := ai.GenerateKey("")
	if err != nil {
		t.Fatal(err)
	}
	r.sshKey = priv
	keyFile := filepath.Join(dir, "id_triage")
	if err := os.WriteFile(keyFile, []byte(priv), 0o600); err != nil {
		t.Fatal(err)
	}
	_, hostPub, _ := ai.GenerateKey("")
	hostKey, _, _, _, err := ssh.ParseAuthorizedKey([]byte(hostPub))
	if err != nil {
		t.Fatal(err)
	}
	khFile := filepath.Join(dir, "known_hosts")
	if err := os.WriteFile(khFile, []byte(knownhosts.Line([]string{"host1.example.net"}, hostKey)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	yaml := fmt.Sprintf(`listen: "127.0.0.1:8080"
database: %q
stale_after: 7m
storage:
  retention:
    resolved_days: 200
auth:
  trusted_proxies: [192.0.2.1]
  basic:
    users:
      - {name: ops, password_hash_env: OLD_HASH}
  oidc:
    issuer: https://id.example.net
    client_id: panopticon
    client_secret_env: MY_OIDC_SECRET
    redirect_url: https://panopticon.example.net/auth/callback
network:
  allow: [192.0.2.0/24]
channels:
  - id: tg
    type: telegram
    settings: {chat_id: "1", token_env: PANOPTICON_TELEGRAM_TOKEN}
  - id: hook
    type: webhook
    settings: {url: "https://hooks.example.net/x", secret_env: PANOPTICON_INT_HOOK}
probes:
  checks:
    - {id: ssh, node: host1, type: tcp, target: "192.0.2.10:22"}
  groups:
    - {node: host1, min_down: 1, members: [ssh]}
ingest:
  senders:
    - {name: array, token_env: SENDER_TOKEN}
integrations:
  instances:
    - {id: lab, type: demo, config: {url: "http://lab.example.net"}}
ai:
  targets:
    - id: cloud1
      type: anthropic
      enabled: true
      daily_cap_usd: 2
      api: {model: m1, tokens_per_run: 1000, in_usd_per_mtok: 3, out_usd_per_mtok: 15, key_env: MY_ANTHROPIC_KEY}
    - id: cheap
      type: anthropic
      enabled: true
      daily_cap_usd: 2
      api: {model: m1, key_env: MY_ANTHROPIC_KEY}
    - id: agent1
      type: ssh-agent
      enabled: true
      ssh:
        host: host1.example.net
        user: triage
        command: /home/triage/bin/run.sh
        key_env: %q
        known_hosts_env: %q
triage:
  order: [webhook]
  webhook:
    enabled: true
    url: https://hooks.example.net/triage
    secret_env: WEBHOOK_SECRET
`, filepath.ToSlash(r.dbPath), "file:"+filepath.ToSlash(keyFile), "file:"+filepath.ToSlash(khFile))
	if err := os.WriteFile(r.path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *importRig) getenv(k string) string { return r.env[k] }

// boot is what a start without the file opens.
func (r *importRig) boot() (config.Config, config.Config) {
	r.t.Helper()
	def := config.Default()
	boot, err := settings.ApplyBootstrapEnv(def, r.getenv)
	if err != nil {
		r.t.Fatal(err)
	}
	return def, boot
}

// start runs the import part of a start, as run does, and returns the
// config file, the open database and the settings the start resolves.
func (r *importRig) start() (*configFile, *store.Store, settings.Effective) {
	r.t.Helper()
	def, boot := r.boot()
	cf, err := openConfigFile(r.path, "", boot, r.log)
	if err != nil {
		r.t.Fatal(err)
	}
	db, err := store.Open(boot.Database)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { db.Close() })
	sealer, sealErr := sealing.FromEnv(r.getenv)
	var usable *sealing.Sealer
	if sealErr == nil {
		usable = sealer
	}
	if err := cf.run(def, r.getenv, db, settings.StoreOpener(sealer, db), usable, r.log); err != nil {
		r.t.Fatal(err)
	}
	rows, err := db.SettingRows("")
	if err != nil {
		r.t.Fatal(err)
	}
	lists, err := settings.StoredLists(db)
	if err != nil {
		r.t.Fatal(err)
	}
	eff, err := settings.Resolve(cf.base(def), r.getenv, rows, settings.StoreOpener(sealer, db), settings.WithLists(lists))
	if err != nil {
		r.t.Fatal(err)
	}
	if !r.stopBeforeMarker {
		cf.markImported(db, r.log)
	}
	return cf, db, eff
}

// noSecrets fails when a secret value shows in the logs or in text.
func (r *importRig) noSecrets(where, text string) {
	r.t.Helper()
	for _, s := range r.secrets {
		if strings.Contains(text, s) {
			r.t.Errorf("%s holds the secret %q", where, s)
		}
	}
	if strings.Contains(text, "PRIVATE KEY") {
		r.t.Errorf("%s holds the private key", where)
	}
}

func secretOf(t *testing.T, db *store.Store, env func(string) string, name string) (string, bool) {
	t.Helper()
	sealer, err := sealing.FromEnv(env)
	if err != nil {
		return "", false
	}
	v, found, err := settings.StoreOpener(sealer, db)(name)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return v, found
}

// Every kind the file holds is imported: scalar settings, list items with
// their secrets sealed (a channel whose variable is not PANOPTICON_INT_ among
// them), the AI targets with their keys and pinned host key, the triage task
// list; the next start runs on them without the file.
func TestImportEveryKind(t *testing.T) {
	r := newImportRig(t, true)
	cf, db, eff := r.start()
	if cf == nil || cf.mode != importRun {
		t.Fatalf("not imported: %s", cf.importNotice())
	}
	// Scalars, read from the database now.
	for key, want := range map[string]any{"stale_after": "7m0s", "storage.retention.resolved_days": 200, "auth.mode": "oidc"} {
		if v := eff.Values[key]; v.Source != "db" || v.Value != want {
			t.Errorf("%s = %+v, want %v from db", key, v, want)
		}
	}
	if v := eff.Values["auth.trusted_proxies"]; v.Source != "db" {
		t.Errorf("trusted proxies: %+v", v)
	}
	if v := eff.Values["network.allow"]; v.Source != "db" {
		t.Errorf("network.allow: %+v", v)
	}
	for _, key := range []string{"listen", "database"} {
		if _, ok, _ := db.Setting(key); ok {
			t.Errorf("%s stored: environment only", key)
		}
	}
	// Channels: the token of a variable a saved row may not name is sealed.
	if got, ok := secretOf(t, db, r.getenv, "list:channels/tg/settings.token_env"); !ok || got != impTelegram {
		t.Errorf("telegram token stored: %v", ok)
	}
	var tg, hook config.Channel
	for _, c := range eff.Config.Channels {
		switch c.ID {
		case "tg":
			tg = c
		case "hook":
			hook = c
		}
	}
	if tg.Secrets["token"] != impTelegram || hook.Secrets["secret"] != impIntVal {
		t.Errorf("channel secrets in use: tg %v hook %v", tg.Secrets["token"] != "", hook.Secrets["secret"] != "")
	}
	rows, _ := db.ListRows("channels")
	raw := ""
	for _, row := range rows {
		raw += string(row.Config)
	}
	if !strings.Contains(raw, `"token_env":"secret:list:channels/tg/settings.token_env"`) || !strings.Contains(raw, `"secret_env":"env:PANOPTICON_INT_HOOK"`) {
		t.Errorf("channel rows: %s", raw)
	}
	// Probes and senders.
	if len(eff.Config.Probes.Checks) != 1 || len(eff.Config.Probes.Groups) != 1 {
		t.Errorf("probes: %+v", eff.Config.Probes)
	}
	if len(eff.Config.Ingest.Senders) != 1 || eff.Config.Ingest.Senders[0].Token != impSender {
		t.Errorf("senders: %d", len(eff.Config.Ingest.Senders))
	}
	// The OIDC client secret named by another variable is sealed.
	if got, ok := secretOf(t, db, r.getenv, "auth.oidc.client_secret_env"); !ok || got != impOIDC {
		t.Errorf("client secret stored: %v", ok)
	}
	if eff.Config.Auth.OIDC == nil || eff.Config.Auth.OIDC.ClientSecret != impOIDC {
		t.Error("client secret not in use")
	}
	// AI targets: the file's, and the old block's webhook.
	ids := map[string]config.AITarget{}
	for _, tg := range eff.Config.AI.Targets {
		ids[tg.ID] = tg
	}
	// A target the saved rules refuse is imported switched off.
	if c, ok := ids["cheap"]; !ok || c.Enabled || !strings.Contains(r.logs.String(), "target=cheap") {
		t.Errorf("cheap target: %+v", c)
	}
	delete(ids, "cheap")
	if len(ids) != 3 || ids["cloud1"].ManagedBy != "ui" || ids["agent1"].ManagedBy != "ui" || ids["webhook"].ManagedBy != "ui" {
		t.Fatalf("targets: %+v", eff.Config.AI.Targets)
	}
	if got, ok := secretOf(t, db, r.getenv, ai.SecretName("cloud1", ai.APIKeySecret)); !ok || got != impAPIKey {
		t.Errorf("API key stored: %v", ok)
	}
	if got, ok := secretOf(t, db, r.getenv, ai.SecretName("agent1", ai.SSHKeySecret)); !ok || got != strings.TrimRight(r.sshKey, "\r\n") {
		t.Errorf("SSH key stored: %v", ok)
	}
	if a := ids["agent1"]; !a.Enabled || a.SSH == nil || !strings.HasPrefix(a.SSH.PinnedHost, "ssh-") || a.SSH.KnownHostsEnv != "" {
		t.Errorf("agent1 host key not pinned: %+v", a.SSH)
	}
	if got, ok := secretOf(t, db, r.getenv, "list:ai.targets/webhook/webhook.secret_env"); !ok || got != impWebhook {
		t.Errorf("webhook secret stored: %v", ok)
	}
	if lists, _ := db.TaskTargets(); strings.Join(lists[ai.TaskTriage], ",") != "webhook,cloud1,agent1" {
		t.Errorf("triage task list: %v", lists)
	}
	for _, key := range []string{"triage.webhook.enabled", "triage.order"} {
		if _, ok, _ := db.Setting(key); ok {
			t.Errorf("%s stored: the old block moved into ai.targets", key)
		}
	}
	// The integration instances go to the manager at start.
	if in := cf.instances(); len(in) != 1 || in[0].ID != "lab" {
		t.Errorf("instances: %+v", in)
	}
	// The marker is set; the logs say what only the environment sets now.
	if done, _ := db.MetaDone(configImportedKey); !done {
		t.Error("marker not set")
	}
	logs := r.logs.String()
	for _, want := range []string{"auth.basic.users ops: set PANOPTICON_BASIC_USER_OPS to its hash (the variable OLD_HASH holds it)",
		"PANOPTICON_LISTEN", "config file imported"} {
		if !strings.Contains(logs, want) {
			t.Errorf("log lacks %q:\n%s", want, logs)
		}
	}
	r.noSecrets("the log", logs)
	for _, list := range settings.ListPaths() {
		rows, _ := db.ListRows(list)
		for _, row := range rows {
			r.noSecrets("list "+list, string(row.Config))
		}
	}
	srows, _ := db.SettingRows("")
	for _, row := range srows {
		r.noSecrets("setting "+row.Key, string(row.Value))
	}
	audit, _ := db.SettingsAudit(200, 0)
	b, _ := json.Marshal(audit)
	r.noSecrets("the settings audit", string(b))
	for _, it := range eff.Lists["channels"] {
		r.noSecrets("the channel list", string(it.Config))
	}
}

// With the marker set, the next start does not read the file: it may even
// be broken, and nothing is written again.
func TestImportRunsOnce(t *testing.T) {
	r := newImportRig(t, true)
	_, db, _ := r.start()
	before, _ := db.SettingsAudit(500, 0)
	db.Close()
	if err := os.WriteFile(r.path, []byte("this: [is not yaml\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.logs = &lockedBuf{}
	r.log = slog.New(slog.NewTextHandler(r.logs, nil))
	cf, db2, eff := r.start()
	if cf != nil {
		t.Fatal("the file was read again")
	}
	if !strings.Contains(r.logs.String(), "is ignored: its settings were imported into the database; it can be deleted") {
		t.Errorf("log: %s", r.logs.String())
	}
	after, _ := db2.SettingsAudit(500, 0)
	if len(after) != len(before) {
		t.Errorf("audit grew from %d to %d", len(before), len(after))
	}
	if eff.Values["stale_after"].Source != "db" {
		t.Errorf("stale_after: %+v", eff.Values["stale_after"])
	}
}

// An import that stopped before the marker (the instances not written) runs
// again at the next start and stores the same rows and secrets: nothing is
// duplicated.
func TestImportRepeatsWithoutMarker(t *testing.T) {
	r := newImportRig(t, true)
	r.stopBeforeMarker = true
	_, db, _ := r.start()
	if done, _ := db.MetaDone(configImportedKey); done {
		t.Fatal("marker set although the start stopped before it")
	}
	count := func(db *store.Store) (n int) {
		for _, list := range settings.ListPaths() {
			rows, _ := db.ListRows(list)
			n += len(rows)
		}
		rows, _ := db.SettingRows("")
		metas, _ := db.SecretsMeta()
		return n + len(rows) + len(metas)
	}
	first := count(db)
	db.Close()
	r.stopBeforeMarker = false
	cf, db, eff := r.start()
	if cf == nil || cf.mode != importRun {
		t.Fatalf("second start not imported: %s", cf.importNotice())
	}
	if got := count(db); got != first {
		t.Errorf("%d rows and secrets after the second import, %d after the first", got, first)
	}
	if done, _ := db.MetaDone(configImportedKey); !done {
		t.Error("marker not set")
	}
	if len(eff.Config.Channels) != 2 || len(eff.BadLists()) != 0 {
		t.Errorf("channels %d, bad %v", len(eff.Config.Channels), eff.BadLists())
	}
}

// Without PANOPTICON_SECRETS_KEY a file that holds secrets is not imported:
// nothing is written, the file is the base, the notice says what to do.
func TestImportWithoutSecretsKeyFallsBack(t *testing.T) {
	r := newImportRig(t, false)
	cf, db, eff := r.start()
	if cf == nil || cf.mode != importFallback {
		t.Fatal("not a fallback")
	}
	if n := cf.importNotice(); !strings.Contains(n, sealing.KeyEnv) || !strings.Contains(n, r.path) {
		t.Errorf("notice %q", n)
	}
	if rows, _ := db.SettingRows(""); len(rows) != 0 {
		t.Errorf("settings written: %+v", rows)
	}
	for _, list := range settings.ListPaths() {
		if rows, _ := db.ListRows(list); len(rows) != 0 {
			t.Errorf("%s written: %+v", list, rows)
		}
	}
	if metas, _ := db.SecretsMeta(); len(metas) != 0 {
		t.Errorf("secrets written: %+v", metas)
	}
	if done, _ := db.MetaDone(configImportedKey); done {
		t.Error("marker set")
	}
	// The file is still what runs, its values read as default.
	if v := eff.Values["stale_after"]; v.Source != "default" || v.Value != "7m0s" {
		t.Errorf("stale_after: %+v", v)
	}
	if len(eff.Config.Channels) != 2 || len(eff.Lists["channels"]) != 0 {
		t.Errorf("channels: %d in use, %d listed", len(eff.Config.Channels), len(eff.Lists["channels"]))
	}
	// The file's instances run, but never over a stored one of the same id.
	if in := cf.instances(); len(in) != 1 || !cf.keepStored() {
		t.Errorf("instances: %+v, keep stored %v", in, cf.keepStored())
	}
	r.noSecrets("the log", r.logs.String())
	// With the key set at the next start, the import runs.
	r.env[sealing.KeyEnv] = migKey
	db.Close()
	cf, db, _ = r.start()
	if cf.mode != importRun {
		t.Fatalf("second start mode %v: %s", cf.mode, cf.importNotice())
	}
	if done, _ := db.MetaDone(configImportedKey); !done {
		t.Error("marker not set after the import")
	}
}

// A file without secrets is imported without the key.
func TestImportWithoutSecretsNeedsNoKey(t *testing.T) {
	r := newImportRig(t, false)
	if err := os.WriteFile(r.path, []byte("stale_after: 9m\nprobes:\n  checks:\n    - {id: ssh, node: host1, type: tcp, target: \"192.0.2.10:22\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cf, db, eff := r.start()
	if cf.mode != importRun {
		t.Fatalf("mode %v: %s", cf.mode, cf.importNotice())
	}
	if v := eff.Values["stale_after"]; v.Source != "db" || v.Value != "9m0s" {
		t.Errorf("stale_after: %+v", v)
	}
	if v := eff.Values["auth.mode"]; v.Source != "db" || v.Value != "local" {
		t.Errorf("auth.mode: %+v (a file without a mode started in local)", v)
	}
	if rows, _ := db.ListRows("probes.checks"); len(rows) != 1 {
		t.Errorf("checks: %+v", rows)
	}
}

// A channel whose variable is empty is imported without its secret, with a
// warning that names the variable only; auth.mode none is not imported.
func TestImportEmptyVariableAndModeNone(t *testing.T) {
	r := newImportRig(t, true)
	if err := os.WriteFile(r.path, []byte("auth: {mode: none}\nchannels:\n  - id: tg\n    type: telegram\n    enabled: false\n    settings: {chat_id: \"1\", token_env: UNSET_TG}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cf, db, eff := r.start()
	if cf.mode != importRun {
		t.Fatalf("mode %v: %s", cf.mode, cf.importNotice())
	}
	logs := r.logs.String()
	if !strings.Contains(logs, "UNSET_TG") || !strings.Contains(logs, "PANOPTICON_AUTH_MODE=none") {
		t.Errorf("log:\n%s", logs)
	}
	if _, ok, _ := db.Setting("auth.mode"); ok {
		t.Error("auth.mode none stored")
	}
	if rows, _ := db.ListRows("channels"); len(rows) != 1 || strings.Contains(string(rows[0].Config), "token_env") {
		t.Errorf("rows: %+v", rows)
	}
	if v := eff.Values["auth.mode"]; v.Source != "default" {
		t.Errorf("auth.mode: %+v", v)
	}
}

// A file whose database differs from the one the environment opens is not
// imported: importing into another database would lose data at the next
// start. The notice names the variable to set.
func TestImportDatabaseMismatchFallsBack(t *testing.T) {
	r := newImportRig(t, true)
	other := filepath.Join(r.dir, "elsewhere.db")
	r.env["PANOPTICON_DATABASE"] = other
	def, boot := r.boot()
	cf, err := openConfigFile(r.path, "", boot, r.log)
	if err != nil {
		t.Fatal(err)
	}
	if cf.mode != importFallback || !strings.Contains(cf.importNotice(), "PANOPTICON_DATABASE="+filepath.ToSlash(r.dbPath)) {
		t.Fatalf("mode %v notice %q", cf.mode, cf.importNotice())
	}
	if b := cf.base(def); b.Database != filepath.ToSlash(r.dbPath) {
		t.Errorf("base database %q", b.Database)
	}
	// The environment wins over the file's database, as before: the start
	// opens the environment's database but writes nothing to it.
	if _, err := os.Stat(other); err == nil {
		t.Error("a database was created at the environment's path before the start")
	}
}

// A listen address that differs from the effective one (the environment,
// -addr, the default) does not hold the import back: the log names the
// variable to set.
func TestImportListenMismatchOnlyLogs(t *testing.T) {
	r := newImportRig(t, true)
	_, boot := r.boot()
	boot.Listen = "127.0.0.1:9999"
	cf, err := openConfigFile(r.path, "", boot, r.log)
	if err != nil {
		t.Fatal(err)
	}
	if cf.mode != importRun || cf.importNotice() != "" {
		t.Fatalf("mode %v notice %q", cf.mode, cf.importNotice())
	}
	if !strings.Contains(r.logs.String(), "set PANOPTICON_LISTEN=127.0.0.1:8080") {
		t.Errorf("log: %s", r.logs.String())
	}
}

// A file user whose name cannot form a break-glass variable is told to
// rename it; the hash variable is named, never its value.
func TestImportLogsUnusableBasicUserName(t *testing.T) {
	r := newImportRig(t, true)
	if err := os.WriteFile(r.path, []byte("auth:\n  basic:\n    users:\n      - {name: ops-admin, password_hash_env: OLD_HASH}\n      - {name: ops, password_hash_env: OLD_HASH}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.start()
	logs := r.logs.String()
	if !strings.Contains(logs, "auth.basic.users ops-admin: rename the user to letters, digits and underscores") ||
		strings.Contains(logs, "PANOPTICON_BASIC_USER_OPS-ADMIN") {
		t.Errorf("log:\n%s", logs)
	}
	if !strings.Contains(logs, "auth.basic.users ops: set PANOPTICON_BASIC_USER_OPS to its hash") {
		t.Errorf("log:\n%s", logs)
	}
	r.noSecrets("the log", logs)
}

// The old mqtt and history blocks the start migrations move.
const oldBlocksYAML = `mqtt:
  broker: tcp://127.0.0.1:1883
  username: panopticon
history:
  home_assistant:
    url: http://127.0.0.1:1/
    token_env: HA_TOK
`

// The marker is set once the settings, lists, secrets and instances are
// written, whether or not the start migrations of the old mqtt and history
// blocks finished. While one of them has not, later starts read only those
// blocks: a setting changed, a list item deleted and a secret replaced in
// Settings stay as they are.
func TestImportMarkerNotHeldByMigrations(t *testing.T) {
	r := newImportRig(t, true)
	body, _ := os.ReadFile(r.path)
	if err := os.WriteFile(r.path, append(body, []byte(oldBlocksYAML)...), 0o600); err != nil {
		t.Fatal(err)
	}
	r.env["PANOPTICON_MQTT_PASSWORD"] = migPassword
	r.env["HA_TOK"] = histToken
	r.secrets = append(r.secrets, migPassword, histToken)
	cf, db, _ := r.start()
	if cf.mode != importRun {
		t.Fatalf("mode %v: %s", cf.mode, cf.importNotice())
	}
	if done, _ := db.MetaDone(configImportedKey); !done {
		t.Fatal("marker not set")
	}
	if v, _, _ := db.Meta(configBlocksKey); v != "mqtt,history" {
		t.Errorf("blocks %q", v)
	}
	// Edits in Settings after the import.
	if err := db.PutSettings([]store.SettingRow{{Key: "stale_after", Value: []byte(`"47m"`)}}, "alex", "ui"); err != nil {
		t.Fatal(err)
	}
	rows, _ := db.ListRows("channels")
	var keep []store.ListRow
	for _, row := range rows {
		if row.ID != "tg" {
			keep = append(keep, row)
		}
	}
	if err := db.PutConfig(nil, []store.ListPut{{List: "channels", Rows: keep, Redact: settings.RedactListRow("channels")}}, "alex", "ui"); err != nil {
		t.Fatal(err)
	}
	sealer, err := sealing.FromEnv(r.getenv)
	if err != nil {
		t.Fatal(err)
	}
	secretName := settings.RowSecretName("channels", "tg", "settings.token_env")
	sealed, err := sealer.Seal(secretName, []byte("rotated-in-settings"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.PutSecret(secretName, sealed, "alex", "ui"); err != nil {
		t.Fatal(err)
	}
	before, _ := db.SettingsAudit(500, 0)
	db.Close()

	// The rig runs no migration, so both stay pending.
	cf, db, eff := r.start()
	if cf == nil || cf.mode != importMigrate {
		t.Fatalf("second start: %+v", cf)
	}
	if b := cf.migrationBase(config.Default()); b.MQTT.Broker != "tcp://127.0.0.1:1883" || b.History.HomeAssistant.URL == "" {
		t.Errorf("migration base: %+v %+v", b.MQTT, b.History.HomeAssistant)
	}
	if cf.importNotice() != "" || len(cf.instances()) != 0 || cf.base(config.Default()).StaleAfter.Duration == 7*60e9 {
		t.Error("the file's settings are still read")
	}
	if v := eff.Values["stale_after"]; v.Source != "db" || v.Value != "47m0s" {
		t.Errorf("stale_after: %+v", v)
	}
	if rows, _ := db.ListRows("channels"); len(rows) != 1 || rows[0].ID == "tg" {
		t.Errorf("channels: %+v", rows)
	}
	if v, _ := secretOf(t, db, r.getenv, secretName); v != "rotated-in-settings" {
		t.Error("the secret was replaced")
	}
	if after, _ := db.SettingsAudit(500, 0); len(after) != len(before) {
		t.Errorf("audit grew from %d to %d", len(before), len(after))
	}
	if done, _ := db.MetaDone(configImportedKey); !done {
		t.Error("marker gone")
	}
	// Once both migrations have finished, the file is ignored.
	db.SetMeta(migratedKey, "1")
	db.SetMeta(historyMigratedKey, "1")
	db.Close()
	if cf, _, _ := r.start(); cf != nil {
		t.Errorf("third start read the file: mode %v", cf.mode)
	}
	r.noSecrets("the log", r.logs.String())
}

// Whether the start migrations need the secrets key follows from the
// secrets they will read, a fixed variable included: an mqtt block without
// password_env whose password is in PANOPTICON_MQTT_PASSWORD, or a history
// token in PANOPTICON_HA_TOKEN, holds the import back without the key.
func TestImportMigrationKeyFromResolvedSecrets(t *testing.T) {
	for name, c := range map[string]struct{ yaml, env string }{
		"mqtt":    {"mqtt: {broker: 'tcp://127.0.0.1:1883', username: panopticon}\n", "PANOPTICON_MQTT_PASSWORD"},
		"history": {"history:\n  home_assistant: {url: 'http://127.0.0.1:1/'}\n", "PANOPTICON_HA_TOKEN"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newImportRig(t, false)
			if err := os.WriteFile(r.path, []byte(c.yaml), 0o600); err != nil {
				t.Fatal(err)
			}
			r.env[c.env] = migPassword
			r.secrets = append(r.secrets, migPassword)
			cf, db, _ := r.start()
			if cf.mode != importFallback || !strings.Contains(cf.importNotice(), sealing.KeyEnv) {
				t.Fatalf("mode %v: %s", cf.mode, cf.importNotice())
			}
			if done, _ := db.MetaDone(configImportedKey); done {
				t.Error("marker set")
			}
			r.noSecrets("the log", r.logs.String())
		})
	}
}

// A config path that does not exist is not an error: nothing to import.
func TestImportMissingConfigPath(t *testing.T) {
	r := newImportRig(t, true)
	_, boot := r.boot()
	cf, err := openConfigFile(filepath.Join(r.dir, "none.yaml"), "", boot, r.log)
	if err != nil || cf != nil {
		t.Fatalf("cf %+v err %v", cf, err)
	}
	if !strings.Contains(r.logs.String(), "nothing to import") {
		t.Errorf("log: %s", r.logs.String())
	}
	if cf, err := openConfigFile("", "", boot, r.log); err != nil || cf != nil {
		t.Errorf("no path: %+v %v", cf, err)
	}
}

// In fallback the file's break-glass users stay usable until the import
// runs; otherwise only the environment's count.
func TestFallbackKeepsFileUsers(t *testing.T) {
	env := []config.BasicUser{{Name: "rescue"}}
	file := []config.BasicUser{{Name: "ops"}, {Name: "Rescue"}}
	if got := withFileUsers(env, &configFile{mode: importFallback}, file); len(got) != 2 || got[1].Name != "ops" {
		t.Errorf("fallback: %+v", got)
	}
	if got := withFileUsers(env, &configFile{mode: importRun}, file); len(got) != 1 {
		t.Errorf("import: %+v", got)
	}
	if got := withFileUsers(env, nil, file); len(got) != 1 {
		t.Errorf("no file: %+v", got)
	}
}

// The old mqtt broker of the file needs the secrets key to move: without it
// the start falls back; with it the start migration reads the file's block.
func TestImportMQTTBrokerNeedsKey(t *testing.T) {
	const yaml = "mqtt: {broker: 'tcp://127.0.0.1:1883', username: panopticon, password_env: BROKER_PW}\n"
	r := newImportRig(t, false)
	r.env["BROKER_PW"] = migPassword
	r.secrets = append(r.secrets, migPassword)
	if err := os.WriteFile(r.path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	cf, db, _ := r.start()
	if cf.mode != importFallback || !strings.Contains(cf.importNotice(), sealing.KeyEnv) {
		t.Fatalf("mode %v: %s", cf.mode, cf.importNotice())
	}
	db.Close()
	r.env[sealing.KeyEnv] = migKey
	cf, db, _ = r.start()
	if cf.mode != importRun {
		t.Fatalf("mode %v: %s", cf.mode, cf.importNotice())
	}
	if b := cf.migrationBase(config.Default()); b.MQTT.Broker != "tcp://127.0.0.1:1883" || b.MQTT.PasswordEnv != "BROKER_PW" {
		t.Errorf("migration base: %+v", b.MQTT)
	}
	for _, key := range []string{"mqtt.broker", "mqtt.username", "mqtt.password_env"} {
		if _, ok, _ := db.Setting(key); ok {
			t.Errorf("%s stored: the start migration moves it", key)
		}
	}
	r.noSecrets("the log", r.logs.String())
}

// A break-glass user whose variable is already set needs no warning.
func TestLogAuthWarnsOnlyForUnsetUserVariables(t *testing.T) {
	cf := &configFile{cfg: config.Config{}}
	cf.cfg.Auth.Basic.Users = []config.BasicUser{
		{Name: "ops", PasswordHashEnv: "OLD_OPS_HASH"},
		{Name: "dev", PasswordHashEnv: "OLD_DEV_HASH"},
	}
	env := map[string]string{"PANOPTICON_BASIC_USER_OPS": "$argon2id$placeholder"}
	var buf strings.Builder
	log := slog.New(slog.NewTextHandler(&buf, nil))
	cf.logAuth(func(k string) string { return env[k] }, log)
	out := buf.String()
	if strings.Contains(out, "auth.basic.users ops") {
		t.Errorf("warned about ops although its variable is set:\n%s", out)
	}
	if !strings.Contains(out, "auth.basic.users dev: set PANOPTICON_BASIC_USER_DEV") {
		t.Errorf("no warning for dev, whose variable is unset:\n%s", out)
	}
	if strings.Contains(out, "placeholder") {
		t.Error("a value was logged")
	}
}
