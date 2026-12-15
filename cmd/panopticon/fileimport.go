package main

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/sealing"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/store"
)

// configImportedKey is the meta key set once the config file has been
// imported into the database. From then on the file is not read.
const configImportedKey = "config_file_imported"

// configBlocksKey lists, set with the marker, the old blocks of the imported
// file that a start migration reads (mqtt, history; comma separated). While
// the migration of one of them has not finished, starts read that block of
// the file and nothing else.
const configBlocksKey = "config_file_blocks"

// importVia is the change source the import records in the settings audit.
const importVia = "import"

// importMode is what a start does with the config file.
type importMode int

const (
	// importNone: no config file, or one already imported.
	importNone importMode = iota
	// importRun: the start imports the file into the database.
	importRun
	// importFallback: the import cannot run yet; the file is read as the
	// base under the environment and the database, and nothing is written.
	importFallback
	// importMigrate: the file was imported, but a start migration of its
	// old mqtt or history block has not finished; only those blocks are
	// read, to feed it. Nothing else of the file is read or written.
	importMigrate
)

// configFile is the config file a start was given and what the start does
// with it.
type configFile struct {
	path string
	mode importMode
	// cfg is the file as loaded (the -addr flag applied); src says which
	// keys it sets.
	cfg config.Config
	src config.Sources
	// notice says why the file is still read and what to do (fallback).
	notice string
	// secrets are the plain values the import stores sealed, by name.
	secrets map[string]string
	// freshKeys are the AI targets whose keys the import stores.
	freshKeys []string
	// lists are the list items to store, by list path, their secrets moved.
	lists map[string][]map[string]any
	// taskOrder is the triage task list the old triage block implied.
	taskOrder []string
}

// metaReader reads a meta key.
type metaReader interface {
	MetaDone(key string) (bool, error)
}

// openConfigFile reads the config file at path for the one-time import,
// before the database opens. boot is the config of a start without the file
// (defaults, -addr applied) with the bootstrap variables applied: its
// database is where the import would write. An empty path, a path that does
// not exist and a file already imported (the marker in boot's database) give
// nil; the last is logged once, and the file is not parsed. An imported file
// whose old mqtt or history block still waits for its start migration is
// read for that block only (importMigrate). A file whose database differs
// from boot's is read as the fallback base: importing into another database
// than the next start opens would lose data. A different listen address is
// only logged.
func openConfigFile(path, addr string, boot config.Config, log *slog.Logger) (*configFile, error) {
	if path == "" {
		return nil, nil
	}
	if !fileExists(path) {
		log.Info("no config file at " + path + ": nothing to import")
		return nil, nil
	}
	var mk markers
	if fileExists(boot.Database) {
		var err error
		if mk, err = readMarkers(boot.Database); err != nil {
			return nil, err
		}
	}
	ignored := func() (*configFile, error) {
		log.Info("config file " + path + " is ignored: its settings were imported into the database; it can be deleted")
		return nil, nil
	}
	if mk.imported && !mk.pending() {
		return ignored()
	}
	cfg, src, err := config.LoadFile(path)
	if err != nil {
		return nil, err
	}
	if mk.imported {
		// Imported: only a start migration of the old mqtt or history
		// block that has not finished still reads the file, and only that
		// block. The settings are never written again.
		if addr != "" {
			cfg.Listen = addr
		}
		return &configFile{path: path, mode: importMigrate, cfg: cfg, src: src}, nil
	}
	// The file's own listen and database against the effective ones (the
	// environment, -addr, the defaults). A different listen address only
	// needs the variable: the import goes on.
	if src.InFile("listen") && cfg.Listen != boot.Listen {
		log.Warn("config file listen is not imported: set PANOPTICON_LISTEN=" + cfg.Listen + " to keep it")
	}
	var set []string
	if src.InFile("database") && filepath.Clean(cfg.Database) != filepath.Clean(boot.Database) {
		set = append(set, "PANOPTICON_DATABASE="+cfg.Database)
	}
	if addr != "" {
		// As before, the flag wins over the file while the file is read.
		cfg.Listen = addr
	}
	cf := &configFile{path: path, mode: importRun, cfg: cfg, src: src}
	if len(set) > 0 {
		cf.fallback(log, "its database differs from the environment's (or the default)",
			"Set "+strings.Join(set, " and ")+" and restart to import it")
	}
	return cf, nil
}

// markers are the meta keys of the import and of the start migrations of
// the old mqtt and history keys.
type markers struct {
	imported, mqtt, history bool
	// blocks are the old blocks the imported file holds (configBlocksKey).
	blocks []string
}

// pending reports whether a block of the imported file still waits for its
// start migration.
func (mk markers) pending() bool {
	for _, b := range mk.blocks {
		if b == "mqtt" && !mk.mqtt || b == "history" && !mk.history {
			return true
		}
	}
	return false
}

// oldBlocks are the old blocks of c that a start migration reads.
func oldBlocks(c config.Config) []string {
	var out []string
	if c.MQTT.Broker != "" {
		out = append(out, "mqtt")
	}
	if h := c.History; h.HomeAssistant.URL != "" || h.OpenObserve.URL != "" {
		out = append(out, "history")
	}
	return out
}

// readMarkers reads the markers of the database at path.
func readMarkers(path string) (markers, error) {
	var mk markers
	db, err := store.Open(path)
	if err != nil {
		return mk, err
	}
	defer db.Close()
	for key, set := range map[string]*bool{configImportedKey: &mk.imported, migratedKey: &mk.mqtt, historyMigratedKey: &mk.history} {
		if *set, err = db.MetaDone(key); err != nil {
			return mk, err
		}
	}
	v, _, err := db.Meta(configBlocksKey)
	if err != nil {
		return mk, err
	}
	if v != "" {
		mk.blocks = strings.Split(v, ",")
	}
	return mk, nil
}

// fallback makes the start read the file as the base and write nothing,
// logging why and what to do.
func (cf *configFile) fallback(log *slog.Logger, why, todo string) {
	cf.mode = importFallback
	cf.notice = "The config file " + cf.path + " is still read and was not imported into the database: " + why + ". " + todo + "."
	log.Warn("config file not imported, still read: "+why, "file", cf.path, "todo", todo)
}

// base is the config the settings resolve on: the file in fallback, else
// def.
func (cf *configFile) base(def config.Config) config.Config {
	if cf != nil && cf.mode == importFallback {
		return cf.cfg
	}
	return def
}

// instances are the file's integration instances, stored by the
// integrations manager at start: on the import start every one is written;
// in fallback (keepStored) only those whose id is not stored yet, so an
// instance edited in Settings is never overwritten.
func (cf *configFile) instances() []config.IntegrationInstance {
	if cf == nil || cf.mode != importRun && cf.mode != importFallback {
		return nil
	}
	return cf.cfg.Integrations.Instances
}

// keepStored reports whether the file's instances leave stored instances of
// the same id alone (fallback).
func (cf *configFile) keepStored() bool {
	return cf != nil && cf.mode == importFallback
}

// logAuth logs what the file sets that only the environment can set now.
// No value of a secret is logged.
func (cf *configFile) logAuth(getenv func(string) string, log *slog.Logger) {
	for _, u := range cf.cfg.Auth.Basic.Users {
		v, ok := auth.BasicUserVar(u.Name)
		if !ok {
			log.Warn("auth.basic.users " + u.Name + ": rename the user to letters, digits and underscores (at most 64), then set " +
				auth.BasicUserPrefix + "<NAME> to its hash (the variable " + u.PasswordHashEnv + " holds it)")
			continue
		}
		if getenv(v) != "" {
			continue
		}
		log.Warn("auth.basic.users " + u.Name + ": set " + v + " to its hash (the variable " + u.PasswordHashEnv + " holds it)")
	}
	if cf.src.InFile("auth.mode") && cf.cfg.Auth.Mode == "none" && getenv("PANOPTICON_AUTH_MODE") != "none" {
		log.Warn("auth.mode none in the config file is not imported: set PANOPTICON_AUTH_MODE=none to keep sign-in off")
	}
	if cf.src.InFile("listen") || cf.src.InFile("database") {
		log.Info("listen and database are read from the environment only: set PANOPTICON_LISTEN and PANOPTICON_DATABASE")
	}
}

// prepare collects what the import stores: list items with their secrets
// moved, the AI targets with their keys and host keys, the secrets of the
// registry keys. It writes nothing. When a secret must be stored and there
// is no usable secrets key, or the start migrations of the old MQTT and
// history keys would need one (migNeedsKey), the start falls back.
func (cf *configFile) prepare(getenv func(string) string, sealer *sealing.Sealer, migNeedsKey bool, log *slog.Logger) error {
	if cf == nil || cf.mode != importRun {
		return nil
	}
	cf.secrets = map[string]string{}
	mv := mover{getenv: getenv, secretsDir: cf.cfg.Integrations.SecretsDir, secrets: cf.secrets, log: log}
	items, err := settings.FileListItems(cf.cfg)
	if err != nil {
		return fmt.Errorf("config file %s: %w", cf.path, err)
	}
	for list, its := range items {
		for _, m := range its {
			mv.moveRefs(list, itemID(list, m), m, "")
		}
	}
	targets, enabled, err := mv.targets(cf.cfg)
	if err != nil {
		return fmt.Errorf("config file %s: %w", cf.path, err)
	}
	if len(targets) > 0 {
		items["ai.targets"] = targets
	}
	cf.lists = items
	cf.freshKeys = mv.fresh
	if len(cf.cfg.Triage.Present) > 0 {
		cf.taskOrder = triageOrder(cf.cfg.Triage, enabled)
	}
	for _, k := range settings.Registry() {
		if !k.Secret || k.Deprecated || k.Class == settings.Bootstrap || strings.HasPrefix(k.Path, "triage.") || !cf.src.InFile(k.Path) {
			continue
		}
		fixed := settings.EnvName(k)
		name := fileSecretVar(cf.cfg, k.Path)
		if name == "" || name == fixed || getenv(fixed) != "" {
			continue
		}
		if v := getenv(name); v != "" {
			cf.secrets[k.Path] = v
		} else {
			log.Warn("config file secret not imported: its variable is empty", "key", k.Path, "variable", name)
		}
	}
	need := len(cf.secrets) > 0 || migNeedsKey
	if need && sealer == nil {
		cf.fallback(log, "it holds secrets that the database stores sealed, and "+sealing.KeyEnv+" is not set or not usable",
			"Set "+sealing.KeyEnv+" and restart to import it")
	}
	return nil
}

// fileSecretVar is the variable a registry secret key of the file names.
func fileSecretVar(c config.Config, path string) string {
	switch path {
	case "auth.oidc.client_secret_env":
		if c.Auth.OIDC != nil {
			return c.Auth.OIDC.ClientSecretEnv
		}
	}
	return ""
}

// migrationNeedsKey reports whether the start migrations of the old MQTT and
// history keys would store a secret, judged on the settings they read (eff:
// the file's blocks under the environment and the database, with the secrets
// resolved, fixed variables such as PANOPTICON_MQTT_PASSWORD included). They
// then need the secrets key; without it they leave the old keys in charge.
func migrationNeedsKey(eff settings.Effective, meta metaReader) bool {
	done := func(key string) bool {
		if meta == nil {
			return false
		}
		ok, _ := meta.MetaDone(key)
		return ok
	}
	m := eff.Config.MQTT
	if !done(migratedKey) && m.Broker != "" && m.Username != "" && m.Password != "" {
		return true
	}
	if done(historyMigratedKey) {
		return false
	}
	h := eff.Config.History
	if h.HomeAssistant.URL != "" && h.HomeAssistant.Token != "" {
		return true
	}
	if o := h.OpenObserve; o.URL != "" {
		// As o2Move: the token when the block names one, else the password.
		if o.TokenEnv != "" {
			return o.Token != ""
		}
		return o.Password != ""
	}
	return false
}

// importStore is what the import writes to.
type importStore interface {
	PutSecret(name string, sealed store.SealedSecret, actor, via string) error
	PutConfig(rows []store.SettingRow, lists []store.ListPut, actor, via string) error
	TaskTargets() (map[string][]string, error)
	PutTaskTargets(task string, ids []string, actor, via string) error
}

// write plans the import on top of cur (the settings without the file, the
// secrets the import stores readable through its opener) and stores it:
// the secrets sealed, then the settings and list items, then the triage task
// list. A plan the checks refuse makes the start fall back, writing nothing.
func (cf *configFile) write(cur settings.Effective, db importStore, sealer *sealing.Sealer, log *slog.Logger) error {
	if cf == nil || cf.mode != importRun {
		return nil
	}
	scalars := settings.FileScalars(cf.cfg, cf.src)
	if mode, ok := settings.FileAuthMode(cf.cfg, cf.src); ok {
		scalars["auth.mode"] = mode
	}
	plan, err := settings.PlanFileImport(cur, scalars, cf.lists, cf.freshKeys)
	if err != nil {
		cf.fallback(log, "the database refuses it: "+redactSecrets(err.Error(), cf.secrets),
			"Correct the file, or enter its settings in Settings and delete it")
		return nil
	}
	names := make([]string, 0, len(cf.secrets))
	for n := range cf.secrets {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		sealed, err := sealer.Seal(n, []byte(cf.secrets[n]))
		if err != nil {
			return fmt.Errorf("config file import: secret %s could not be sealed", n)
		}
		if err := db.PutSecret(n, sealed, importVia, importVia); err != nil {
			return fmt.Errorf("config file import: secret %s could not be stored", n)
		}
	}
	if len(plan.Rows) > 0 || len(plan.Lists) > 0 {
		if err := db.PutConfig(plan.Rows, plan.Lists, importVia, importVia); err != nil {
			return fmt.Errorf("config file import: %s", redactSecrets(err.Error(), cf.secrets))
		}
	}
	if len(cf.taskOrder) > 0 {
		saved, err := db.TaskTargets()
		if err != nil {
			return fmt.Errorf("config file import: read the task lists: %w", err)
		}
		if _, ok := saved[ai.TaskTriage]; !ok {
			if err := db.PutTaskTargets(ai.TaskTriage, cf.taskOrder, importVia, importVia); err != nil {
				return fmt.Errorf("config file import: the triage task list could not be stored: %w", err)
			}
		}
	}
	log.Info("config file imported into the database", "file", cf.path, "settings", len(plan.Rows),
		"lists", len(plan.Lists), "secrets", len(names), "skipped", plan.Skipped)
	return nil
}

// opener reads the secrets the import is about to store before open.
func (cf *configFile) opener(open settings.Opener) settings.Opener {
	if cf == nil || len(cf.secrets) == 0 {
		return open
	}
	return func(name string) (string, bool, error) {
		if v, ok := cf.secrets[name]; ok {
			return v, true, nil
		}
		if open == nil {
			return "", false, nil
		}
		return open(name)
	}
}

// migrationBase is the config the start migrations of the old MQTT and
// history keys read during the import: the defaults with the file's mqtt and
// history blocks.
func (cf *configFile) migrationBase(def config.Config) config.Config {
	c := def
	c.MQTT = cf.cfg.MQTT
	c.History = cf.cfg.History
	return c
}

// redactSecrets hides every secret value in s.
func redactSecrets(s string, secrets map[string]string) string {
	for _, v := range secrets {
		s = redactValue(s, v)
	}
	return s
}

// itemID is the id of a list item object, as its list names it.
func itemID(list string, m map[string]any) string {
	str := func(k string) string { s, _ := m[k].(string); return s }
	switch list {
	case "probes.checks":
		return str("node") + "/" + str("id")
	case "probes.groups":
		return str("node")
	case "ingest.senders":
		return str("name")
	}
	return str("id")
}

// mover moves the secrets of the file's items into the secrets the import
// stores.
type mover struct {
	getenv     func(string) string
	secretsDir string
	secrets    map[string]string
	fresh      []string
	log        *slog.Logger
}

// moveRefs rewrites the *_env fields of one list item: a reference a saved
// row may hold stays (a variable name of the integrations' prefix becomes
// env:NAME); any other variable, or a path outside the integrations folder,
// is read once and its value stored sealed under the item's secret name,
// the field naming it (secret:NAME). An empty variable or unreadable file
// drops the field, with a warning that names the variable or path only.
func (mv *mover) moveRefs(list, id string, m map[string]any, field string) {
	for _, name := range sortedKeys(m) {
		f := name
		if field != "" {
			f = field + "." + name
		}
		switch v := m[name].(type) {
		case map[string]any:
			mv.moveRefs(list, id, v, f)
		case string:
			if !strings.HasSuffix(name, "_env") || v == "" {
				continue
			}
			ref, ok := mv.move(list+"["+id+"]."+f, v, settings.RowSecretName(list, id, f))
			if ok {
				m[name] = ref
			} else {
				delete(m, name)
			}
		}
	}
}

// move turns one reference of the file into one a saved row may hold,
// storing the secret under secretName when it must. ok is false when the
// secret cannot be read.
func (mv *mover) move(label, ref, secretName string) (string, bool) {
	kind, name, has := strings.Cut(ref, ":")
	if !has {
		kind, name = "env", ref
	}
	switch kind {
	case "secret":
		return ref, true
	case "env":
		if _, err := integrations.ParseSecretRef("env:" + name); err == nil {
			return "env:" + name, true
		}
		v := mv.getenv(name)
		if v == "" {
			mv.log.Warn("config file secret not imported: its variable is empty; enter it in Settings", "item", label, "variable", name)
			return "", false
		}
		mv.secrets[secretName] = v
		return "secret:" + secretName, true
	case "file":
		if _, err := integrations.ParseSecretRef("file:" + name); err == nil {
			return ref, true
		}
		p := name
		if !filepath.IsAbs(p) && mv.secretsDir != "" {
			p = filepath.Join(mv.secretsDir, p)
		}
		b, err := os.ReadFile(p)
		v := strings.TrimRight(string(b), "\r\n")
		if err != nil || strings.TrimSpace(v) == "" {
			mv.log.Warn("config file secret not imported: the file cannot be read or is empty; enter it in Settings", "item", label, "path", name)
			return "", false
		}
		mv.secrets[secretName] = v
		return "secret:" + secretName, true
	}
	mv.log.Warn("config file secret not imported: not a variable name or a reference", "item", label)
	return "", false
}

// targets are the file's AI targets, ai.targets and the old triage block,
// as saved rows: an API key or SSH key stored sealed under the target's key
// name, a known_hosts file or path turned into the pinned host key. A target
// whose key or host key cannot be read is imported switched off, with a
// warning. enabled are the ids of the enabled targets, in order.
func (mv *mover) targets(c config.Config) ([]map[string]any, []string, error) {
	list := append([]config.AITarget{}, c.AI.Targets...)
	declared := map[string]bool{}
	for _, t := range list {
		declared[t.ID] = true
	}
	legacy, _ := ai.FromLegacy(c.Triage)
	for _, l := range legacy {
		if !declared[l.ID] {
			list = append(list, l.ToFile())
		}
	}
	keys := ai.KeyResolver{Trusted: true, Getenv: mv.getenv, SecretsDir: mv.secretsDir,
		ReadFile: func(p string) ([]byte, error) {
			if !filepath.IsAbs(p) && mv.secretsDir != "" {
				p = filepath.Join(mv.secretsDir, p)
			}
			return os.ReadFile(p)
		}}
	var out []map[string]any
	var enabled []string
	for _, t := range list {
		m, err := settings.ItemObject(t)
		if err != nil {
			return nil, nil, fmt.Errorf("ai.targets[%s]: %w", t.ID, err)
		}
		ok := true
		switch {
		case t.SSH != nil:
			ok = mv.sshTarget(t, sub(m, "ssh"), keys)
		case t.API != nil:
			ok = mv.apiKey(t, sub(m, "api"), keys)
		}
		mv.moveRefs("ai.targets", t.ID, m, "")
		switch {
		case !t.Enabled:
		case !ok:
			delete(m, "enabled")
			mv.log.Warn("AI target imported switched off: its key or host key could not be read; complete it in Settings", "target", t.ID)
		default:
			// A target a saved row could not hold switched on (the start
			// left it out) is imported switched off, with the reason.
			if err := ai.Validate(ai.FromFile(t, "ui")); err != nil {
				delete(m, "enabled")
				mv.log.Warn("AI target imported switched off: complete it in Settings", "target", t.ID, "reason", err.Error())
			} else {
				enabled = append(enabled, t.ID)
			}
		}
		out = append(out, m)
	}
	return out, enabled, nil
}

func sub(m map[string]any, name string) map[string]any {
	s, _ := m[name].(map[string]any)
	if s == nil {
		s = map[string]any{}
		m[name] = s
	}
	return s
}

// apiKey stores the key of an API target sealed as ai.<id>.api_key. A
// variable of the integrations' prefix stays a reference.
func (mv *mover) apiKey(t config.AITarget, api map[string]any, keys ai.KeyResolver) bool {
	ref := t.API.KeyEnv
	if ref == "" {
		return true
	}
	kind, name, has := strings.Cut(ref, ":")
	if !has {
		kind, name = "env", ref
	}
	if kind == "env" {
		if _, err := integrations.ParseSecretRef("env:" + name); err == nil {
			api["key_env"] = "env:" + name
			return true
		}
	}
	if kind == "secret" {
		return true
	}
	key, err := keys.Resolve(ref)
	delete(api, "key_env")
	if err != nil || key == nil {
		mv.log.Warn("AI target key not imported: it cannot be read on this host", "target", t.ID)
		return false
	}
	n := ai.SecretName(t.ID, ai.APIKeySecret)
	mv.secrets[n] = key.Reveal()
	api["key_env"] = "secret:" + n
	mv.fresh = append(mv.fresh, t.ID)
	return true
}

// sshTarget stores the private key of an ssh-agent target sealed as
// ai.<id>.ssh_key and pins its host key: the pinned key as it is, or the
// host's key read from the known_hosts file the target names.
func (mv *mover) sshTarget(t config.AITarget, sshm map[string]any, keys ai.KeyResolver) bool {
	s := t.SSH
	ok := true
	delete(sshm, "key_env")
	if s.KeyEnv != "" {
		key, err := keys.Resolve(s.KeyEnv)
		if err == nil && key != nil {
			if _, perr := ssh.ParsePrivateKey([]byte(key.Reveal())); perr != nil {
				err = errors.New("not an unencrypted private key")
			}
		}
		if err != nil || key == nil {
			mv.log.Warn("AI target SSH key not imported: it cannot be read on this host or is not an unencrypted private key", "target", t.ID)
			ok = false
		} else {
			n := ai.SecretName(t.ID, ai.SSHKeySecret)
			mv.secrets[n] = key.Reveal()
			sshm["key_env"] = "secret:" + n
			mv.fresh = append(mv.fresh, t.ID)
		}
	} else {
		ok = false
	}
	pin := strings.TrimSpace(s.PinnedHost)
	ref := s.KnownHostsEnv
	if ai.PinnedIsPath(pin) {
		ref = pin
		if !strings.HasPrefix(ref, "file:") {
			ref = "file:" + ref
		}
		pin = ""
	}
	delete(sshm, "known_hosts_env")
	if pin == "" && ref != "" {
		content, err := keys.Resolve(ref)
		if err == nil && content != nil {
			port := s.Port
			if port <= 0 {
				port = 22
			}
			text := content.Reveal()
			if ai.IsKnownHostsText(text) {
				pin, err = ai.HostKeyFromKnownHosts(text, s.Host, port)
			} else if ai.CheckPinned(text) == nil {
				pin = strings.TrimSpace(text)
			} else {
				err = errors.New("neither known_hosts lines nor a public key")
			}
		}
		if err != nil || pin == "" {
			mv.log.Warn("AI target host key not imported: the known_hosts file cannot be read or has no key for the host", "target", t.ID)
		}
	}
	if pin == "" {
		delete(sshm, "pinned_host")
		return false
	}
	sshm["pinned_host"] = pin
	return ok
}

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// importNotice is the notice GET /api/config carries while the file is
// still read; "" otherwise.
func (cf *configFile) importNotice() string {
	if cf == nil || cf.mode != importFallback {
		return ""
	}
	return cf.notice
}

// metaWriter sets a meta key.
type metaWriter interface {
	SetMeta(key, value string) error
}

// importDB is the database the import part of a start reads and writes.
type importDB interface {
	importStore
	metaReader
	SettingRows(prefix string) ([]store.StoredSetting, error)
	settings.ListSource
}

// run is the import part of a start, before the settings resolve for the
// running config: on the import start it logs what only the environment
// sets now, collects what to store and writes it, or falls back. In
// fallback it only logs. sealer is the usable secrets key, or nil.
func (cf *configFile) run(def config.Config, getenv func(string) string, db importDB, open settings.Opener, sealer *sealing.Sealer, log *slog.Logger) error {
	if cf == nil || cf.mode == importNone || cf.mode == importMigrate {
		return nil
	}
	cf.logAuth(getenv, log)
	if cf.mode != importRun {
		return nil
	}
	read := func() ([]store.StoredSetting, map[string][]store.ListRow, error) {
		rows, err := db.SettingRows("")
		if err != nil {
			return nil, nil, fmt.Errorf("read stored settings: %w", err)
		}
		lists, err := settings.StoredLists(db)
		if err != nil {
			return nil, nil, fmt.Errorf("settings: %w", err)
		}
		return rows, lists, nil
	}
	rows, lists, err := read()
	if err != nil {
		return err
	}
	// The start migrations read the file's mqtt and history blocks with
	// their secrets resolved: whether they need the key follows from that.
	mig, err := settings.Resolve(cf.migrationBase(def), getenv, rows, open, settings.WithLists(lists))
	if err != nil {
		return fmt.Errorf("config file %s: %w", cf.path, err)
	}
	if err := cf.prepare(getenv, sealer, migrationNeedsKey(mig, db), log); err != nil {
		return err
	}
	if cf.mode != importRun {
		return nil
	}
	cur, err := settings.Resolve(def, getenv, rows, cf.opener(open), settings.WithLists(lists))
	if err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	return cf.write(cur, db, sealer, log)
}

// markImported sets the import marker on the import start, once the
// settings, lists, secrets and integration instances are written. It does
// not wait for the start migrations of the old mqtt and history keys: they
// keep their own markers, and until they finish later starts read only
// those blocks of the file (importMigrate).
func (cf *configFile) markImported(db metaWriter, log *slog.Logger) {
	if cf == nil || cf.mode != importRun {
		return
	}
	if blocks := oldBlocks(cf.cfg); len(blocks) > 0 {
		if err := db.SetMeta(configBlocksKey, strings.Join(blocks, ",")); err != nil {
			log.Warn("config file import marker not stored; the next start imports the file again", "err", err)
			return
		}
	}
	if err := db.SetMeta(configImportedKey, "1"); err != nil {
		log.Warn("config file import marker not stored; the next start imports the file again", "err", err)
		return
	}
	log.Info("config file imported into the database: its settings are no longer read from it", "file", cf.path)
}

// logMigrations logs, after the start migrations ran, whether the file can
// be deleted or which of its blocks are still read.
func (cf *configFile) logMigrations(mqttLegacy, historyLegacy, keyUsable bool, log *slog.Logger) {
	if cf == nil || cf.mode != importRun && cf.mode != importMigrate {
		return
	}
	var blocks []string
	if mqttLegacy {
		blocks = append(blocks, "mqtt")
	}
	if historyLegacy {
		blocks = append(blocks, "history")
	}
	if len(blocks) == 0 {
		if cf.mode == importRun {
			log.Info("config file imported: it is no longer read and can be deleted", "file", cf.path)
		}
		return
	}
	what := "config file " + cf.path + ": its " + strings.Join(blocks, " and ") + " block is still read"
	if !keyUsable {
		log.Warn(what + " until " + sealing.KeyEnv + " is set; keep the file until then")
		return
	}
	log.Warn(what + " until it moves into Settings > Integrations (see the notice there); keep the file until then")
}

// withFileUsers are the break-glass users of the environment, and while a
// config file is still read (fallback), its auth.basic.users whose names the
// environment does not define, so the way in stays open until the file is
// imported.
func withFileUsers(env []config.BasicUser, cf *configFile, file []config.BasicUser) []config.BasicUser {
	if cf == nil || cf.mode != importFallback {
		return env
	}
	out := append([]config.BasicUser{}, env...)
	have := map[string]bool{}
	for _, u := range env {
		have[u.Name] = true
	}
	for _, u := range file {
		if !have[strings.ToLower(u.Name)] {
			out = append(out, u)
		}
	}
	return out
}
