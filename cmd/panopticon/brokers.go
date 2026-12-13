package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/brokers"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/integrations/mqttbroker"
	"github.com/giovi321/panopticon/internal/sealing"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/store"
)

// sealedStore keeps integration secrets sealed in the secrets table, under
// PANOPTICON_SECRETS_KEY. It serves only names in the integration namespace
// (integrations.SealedNamespace): the same table holds the Settings secrets and
// the AI target keys, which an integration must neither read nor replace.
type sealedStore struct {
	sealer *sealing.Sealer
	db     interface {
		PutSecret(name string, sealed store.SealedSecret, actor, via string) error
		Secret(name string) (store.SealedSecret, bool, error)
		DeleteSecret(name, actor, via string) error
		SecretsMeta() ([]store.SecretMeta, error)
	}
}

// SealedNames lists the integration secrets stored, names and times only.
func (s sealedStore) SealedNames() ([]integrations.SealedName, error) {
	list, err := s.db.SecretsMeta()
	if err != nil {
		return nil, err
	}
	var out []integrations.SealedName
	for _, m := range list {
		if integrations.ValidSealedName(m.Name) {
			out = append(out, integrations.SealedName{Name: m.Name, UpdatedAt: m.UpdatedAt})
		}
	}
	return out, nil
}

func (s sealedStore) Available() bool { return s.sealer != nil }

// errNotIntegrationSecret refuses a name outside the integration namespace.
var errNotIntegrationSecret = errors.New("not an integration secret name")

func (s sealedStore) Open(name string) (string, bool, error) {
	if !integrations.ValidSealedName(name) {
		return "", false, errNotIntegrationSecret
	}
	return settings.StoreOpener(s.sealer, s.db)(name)
}

func (s sealedStore) Put(name, value, who string) error {
	if !integrations.ValidSealedName(name) {
		return errNotIntegrationSecret
	}
	if s.sealer == nil {
		return sealing.ErrNoKey
	}
	sealed, err := s.sealer.Seal(name, []byte(value))
	if err != nil {
		return err
	}
	return s.db.PutSecret(name, sealed, who, "api")
}

func (s sealedStore) Delete(name, who string) error {
	if !integrations.ValidSealedName(name) {
		return errNotIntegrationSecret
	}
	return s.db.DeleteSecret(name, who, "api")
}

// legacyBrokerID is the id of the broker the old mqtt.* keys describe: the
// instance the migration creates, or the broker served from the keys.
const legacyBrokerID = "mqtt"

// legacyPasswordRef is where the migration seals the old password.
const legacyPasswordRef = "secret:int.mqtt.password"

// legacyNotice is shown while the old keys drive the broker.
const legacyNotice = "The MQTT broker still comes from the mqtt settings of the config file. Set PANOPTICON_SECRETS_KEY and restart to move it into Settings > Integrations, or add it there by hand."

// deprecatedMQTTKeys are the old broker keys, in registry order.
func deprecatedMQTTKeys() []string {
	var out []string
	for _, k := range settings.Registry() {
		if k.Deprecated && strings.HasPrefix(k.Path, "mqtt.") {
			out = append(out, k.Path)
		}
	}
	return out
}

// legacyKeys lists the old keys set in the file, the environment or the
// database, with where.
func legacyKeys(eff settings.Effective) []brokers.LegacyKey {
	var out []brokers.LegacyKey
	for _, p := range deprecatedMQTTKeys() {
		switch src := eff.Values[p].Source; src {
		case "file", "env", "db":
			out = append(out, brokers.LegacyKey{Key: p, Source: src})
		}
	}
	return out
}

// brokerInstances lists the mqtt instances for the broker manager.
func brokerInstances(im *integrations.Manager) []brokers.Instance {
	if im == nil {
		return nil
	}
	var out []brokers.Instance
	for _, r := range im.RecordsOf(mqttbroker.ID) {
		base := r.Config.String(mqttbroker.FBaseTopic)
		if base == "" {
			base = mqttbroker.DefaultBaseTopic
		}
		out = append(out, brokers.Instance{ID: r.ID, Name: r.Name, Enabled: r.Enabled, CreatedAt: r.CreatedAt,
			Broker: r.Config.String(mqttbroker.FBroker), Agents: r.Config.Bool(mqttbroker.FAgents), BaseTopic: base})
	}
	return out
}

// migratedKey is the meta key set once the old mqtt.* keys have been moved
// into an instance, or an instance existed: from then on the old keys are
// ignored, so a broker the user deleted does not come back at the next
// start.
const migratedKey = "mqtt_keys_migrated"

// metaStore keeps the migration marker.
type metaStore interface {
	MetaDone(key string) (bool, error)
	SetMeta(key, value string) error
}

func markMigrated(meta metaStore, log *slog.Logger) {
	if meta == nil {
		return
	}
	if err := meta.SetMeta(migratedKey, "1"); err != nil {
		log.Warn("mqtt migration marker not stored", "err", err)
	}
}

// ignoredKeys logs once the old keys still set, which no longer apply, and
// returns them for the overview.
func ignoredKeys(eff settings.Effective, log *slog.Logger) brokers.Extra {
	keys := legacyKeys(eff)
	if len(keys) > 0 {
		names := make([]string, len(keys))
		for i, k := range keys {
			names[i] = k.Key + " (" + k.Source + ")"
		}
		log.Info("old mqtt settings ignored: MQTT brokers are integrations now; delete the mqtt block from the config file and clear the stored values",
			"keys", names)
	}
	return brokers.Extra{LegacyKeys: keys}
}

// passwordVariable is the variable the old password comes from: the one
// mqtt.password_env names, else the fixed fallback variable.
func passwordVariable(cfg config.MQTT) string {
	if cfg.PasswordEnv != "" {
		return cfg.PasswordEnv
	}
	if k, ok := settings.Lookup("mqtt.password_env"); ok {
		return settings.EnvName(k)
	}
	return ""
}

// migration is what the start learned about the old mqtt.* keys.
type migration struct {
	// Legacy is set when the old keys still drive the broker.
	Legacy bool
	Extra  brokers.Extra
}

// migrateMQTT moves the broker of the old mqtt.* keys into an mqtt
// integration instance, once. With an mqtt instance already there, or once
// a migration has run (the meta key migratedKey), the old keys are ignored
// and listed. Without PANOPTICON_SECRETS_KEY a broker that needs a password
// stays on the old keys, with a notice. The password is never logged.
func migrateMQTT(eff settings.Effective, im *integrations.Manager, sealed integrations.SealedStore, guard *integrations.Guard, meta metaStore, log *slog.Logger) migration {
	cfg := eff.Config.MQTT
	done := false
	if meta != nil {
		var err error
		if done, err = meta.MetaDone(migratedKey); err != nil {
			log.Warn("mqtt migration marker not read", "err", err)
		}
	}
	if len(im.RecordsOf(mqttbroker.ID)) > 0 || done {
		if !done {
			markMigrated(meta, log)
		}
		return migration{Extra: ignoredKeys(eff, log)}
	}
	if cfg.Broker == "" {
		return migration{}
	}
	needSecret := cfg.Username != "" && cfg.Password != ""
	if cfg.Username != "" && cfg.Password == "" {
		log.Warn("mqtt broker moved without a password: the variable is not set; enter the password in Settings > Integrations",
			"variable", passwordVariable(cfg))
	}
	if needSecret && (sealed == nil || !sealed.Available()) {
		log.Warn("mqtt broker kept on the old settings: storing its password needs " + sealing.KeyEnv)
		return migration{Legacy: true, Extra: brokers.Extra{Notice: legacyNotice}}
	}
	c := integrations.Config{
		mqttbroker.FBroker:          cfg.Broker,
		mqttbroker.FUsername:        cfg.Username,
		mqttbroker.FClientID:        cfg.ClientID,
		mqttbroker.FAgents:          true,
		mqttbroker.FBaseTopic:       orText(cfg.ServerStatus.BaseTopic, mqttbroker.DefaultBaseTopic),
		mqttbroker.FDiscoveryPrefix: orText(cfg.ServerStatus.DiscoveryPrefix, mqttbroker.DefaultDiscoveryPrefix),
		mqttbroker.FShutdownGrace:   durationText(cfg.ServerStatus.ShutdownGrace),
	}
	if nets := refusedBrokerNets(cfg.Broker, guard); len(nets) > 0 {
		c[integrations.FieldAllowNetworks] = nets
		log.Info("mqtt broker address added to the broker's allow_networks so the migrated connection keeps working", "networks", nets)
	}
	secretName := strings.TrimPrefix(legacyPasswordRef, "secret:")
	if needSecret {
		if err := sealed.Put(secretName, cfg.Password, "migration"); err != nil {
			log.Warn("mqtt broker kept on the old settings: its password could not be stored", "err", err)
			return migration{Legacy: true, Extra: brokers.Extra{Notice: legacyNotice}}
		}
		c[mqttbroker.FPassword] = legacyPasswordRef
	}
	if _, err := im.Create(integrations.Input{ID: legacyBrokerID, Type: mqttbroker.ID, Name: "MQTT broker", Config: c}, "migration"); err != nil {
		if needSecret {
			_ = sealed.Delete(secretName, "migration")
		}
		msg := redactValue(err.Error(), cfg.Password)
		log.Warn("mqtt broker kept on the old settings: it could not become an integration", "err", msg)
		return migration{Legacy: true, Extra: brokers.Extra{Notice: "The MQTT broker of the config file could not be moved into Settings > Integrations (" + msg + "); it still runs from the config file. Add it there by hand."}}
	}
	markMigrated(meta, log)
	log.Info("mqtt broker moved into the integrations: delete the mqtt block from the config file", "id", legacyBrokerID, "broker", brokers.DisplayAddress(cfg.Broker))
	return migration{Extra: brokers.Extra{LegacyKeys: legacyKeys(eff)}}
}

// legacyRun is the broker of the old keys while it runs (no secrets key).
// It stops as soon as an mqtt instance exists, without a restart.
type legacyRun struct {
	mu     sync.Mutex
	cancel context.CancelFunc
}

// startLegacy serves the broker of the old keys as the legacy broker.
func startLegacy(ctx context.Context, mgr *brokers.Manager, cfg config.MQTT) *legacyRun {
	in, bc := legacyBroker(cfg)
	lctx, cancel := context.WithCancel(ctx)
	mgr.SetLegacy(in)
	go mgr.ServeBroker(lctx, in.ID, bc)
	return &legacyRun{cancel: cancel}
}

// retire stops the legacy broker when an mqtt instance exists: the old keys
// are then ignored and listed, as after a migration. It reports whether it
// stopped it.
func (l *legacyRun) retire(eff settings.Effective, im *integrations.Manager, mgr *brokers.Manager, meta metaStore, log *slog.Logger) bool {
	if l == nil || len(im.RecordsOf(mqttbroker.ID)) == 0 {
		return false
	}
	l.mu.Lock()
	cancel := l.cancel
	l.cancel = nil
	l.mu.Unlock()
	if cancel == nil {
		return false
	}
	cancel()
	mgr.ClearLegacy()
	mgr.SetExtra(ignoredKeys(eff, log))
	markMigrated(meta, log)
	log.Info("mqtt broker of the config file stopped: an MQTT broker integration exists")
	mgr.Changed()
	return true
}

func redactValue(s, secret string) string {
	if len(secret) >= 4 {
		return strings.ReplaceAll(s, secret, "(hidden)")
	}
	return s
}

func orText(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func durationText(d *config.Duration) string {
	if d == nil {
		return mqttbroker.DefaultShutdownGrace
	}
	if d.Duration <= 0 {
		return "0s"
	}
	return d.Duration.String()
}

// refusedBrokerNets lists, as single-address CIDRs, the addresses of the
// broker host that the guard would refuse (loopback, this host, outside
// network.allow). The old connection was not guarded, so the migrated
// instance lists them to keep a working setup working.
func refusedBrokerNets(broker string, guard *integrations.Guard) []any {
	if guard == nil {
		return nil
	}
	u, err := url.Parse(broker)
	if err != nil || u.Hostname() == "" {
		return nil
	}
	var addrs []netip.Addr
	if a, err := netip.ParseAddr(u.Hostname()); err == nil {
		addrs = []netip.Addr{a}
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		addrs, _ = net.DefaultResolver.LookupNetIP(ctx, "ip", u.Hostname())
	}
	var out []any
	seen := map[string]bool{}
	for _, a := range addrs {
		a = a.Unmap()
		if guard.Check(a, nil) == nil {
			continue
		}
		p := netip.PrefixFrom(a, a.BitLen()).String()
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

// legacyBroker is the connection the old keys describe, served while no
// instance can hold it.
func legacyBroker(cfg config.MQTT) (brokers.Instance, integrations.BrokerConfig) {
	base := orText(cfg.ServerStatus.BaseTopic, mqttbroker.DefaultBaseTopic)
	var grace time.Duration = 10 * time.Minute
	if cfg.ServerStatus.ShutdownGrace != nil {
		grace = cfg.ServerStatus.ShutdownGrace.Duration
	}
	return brokers.Instance{ID: legacyBrokerID, Name: "MQTT broker (config file)", Enabled: true, Broker: brokers.DisplayAddress(cfg.Broker), Agents: true, BaseTopic: base},
		integrations.BrokerConfig{Broker: cfg.Broker, Username: cfg.Username, Password: cfg.Password, ClientID: cfg.ClientID, Agents: true,
			BaseTopic: base, DiscoveryPrefix: orText(cfg.ServerStatus.DiscoveryPrefix, mqttbroker.DefaultDiscoveryPrefix), ShutdownGrace: grace}
}

// errNoDefaultBroker is returned by record when no broker is known.
var errNoDefaultBroker = errors.New("no MQTT broker: add one in Settings > Integrations, or set mqtt.broker in the config file")

// recordBroker is the broker record and replay use: the default mqtt
// instance in the database the config names, with its password resolved,
// else the old mqtt.* keys. Without needPassword a password that cannot be
// read is left empty (replay only needs the topics).
func recordBroker(cfg config.Config, getenv func(string) string, needPassword bool) (integrations.BrokerConfig, error) {
	if c, ok, err := defaultBrokerFromDB(cfg, getenv, needPassword); err != nil {
		return integrations.BrokerConfig{}, err
	} else if ok {
		return c, nil
	}
	if cfg.MQTT.Broker == "" {
		return integrations.BrokerConfig{}, errNoDefaultBroker
	}
	_, c := legacyBroker(cfg.MQTT)
	return c, nil
}

// defaultBrokerFromDB reads the default mqtt instance from the database,
// when the database exists and holds one.
func defaultBrokerFromDB(cfg config.Config, getenv func(string) string, needPassword bool) (integrations.BrokerConfig, bool, error) {
	if cfg.Database == "" || !fileExists(cfg.Database) {
		return integrations.BrokerConfig{}, false, nil
	}
	db, err := store.Open(cfg.Database)
	if err != nil {
		return integrations.BrokerConfig{}, false, fmt.Errorf("open %s: %w", cfg.Database, err)
	}
	defer db.Close()
	recs, err := db.Integrations()
	if err != nil {
		return integrations.BrokerConfig{}, false, err
	}
	var list []brokers.Instance
	byID := map[string]integrations.Record{}
	for _, r := range recs {
		if r.Type == mqttbroker.ID {
			list = append(list, brokers.Instance{ID: r.ID, Enabled: r.Enabled, CreatedAt: r.CreatedAt})
			byID[r.ID] = r
		}
	}
	if len(list) == 0 {
		return integrations.BrokerConfig{}, false, nil
	}
	setting := ""
	if rows, err := db.SettingRows(""); err == nil {
		for _, row := range rows {
			if row.Key == "mqtt.default_broker" {
				_ = jsonString(row.Value, &setting)
			}
		}
	}
	m := brokers.New(brokers.Options{Instances: func() []brokers.Instance { return list }, Default: func() string { return setting }})
	id := m.DefaultID()
	rec := byID[id]
	sealer, _ := sealing.FromEnv(getenv)
	sec := &integrations.Secrets{Getenv: getenv, Dir: cfg.Integrations.SecretsDir, Sealed: sealedStore{sealer: sealer, db: db}}
	secrets := map[string]string{}
	if ref := rec.Config.String(mqttbroker.FPassword); ref != "" {
		v, err := sec.Resolve(ref)
		if err != nil && needPassword {
			return integrations.BrokerConfig{}, false, fmt.Errorf("MQTT broker %q: password: %w", id, err)
		}
		secrets[mqttbroker.FPassword] = v
	}
	return mqttbroker.BrokerConfig(id, rec.Config, secrets), true, nil
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

func jsonString(raw []byte, out *string) error { return json.Unmarshal(raw, out) }

// applyShutdownGrace sets the state's shutdown grace from the default
// broker instance; the state has one value, so the default broker's
// applies. Without an instance the value of the start stays.
func applyShutdownGrace(st interface{ SetShutdownGrace(time.Duration) }, im *integrations.Manager, mgr *brokers.Manager) {
	id := mgr.DefaultID()
	for _, r := range im.RecordsOf(mqttbroker.ID) {
		if r.ID == id {
			st.SetShutdownGrace(r.Config.Duration(mqttbroker.FShutdownGrace, 10*time.Minute))
			return
		}
	}
}
