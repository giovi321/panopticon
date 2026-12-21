// Package config loads the Panopticon config file and the secrets it names
// from the environment. The file holds no secret values, only variable names.
package config

import (
	"fmt"
	"net"
	"net/netip"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Duration is a time.Duration written as "5m" or "90s" in the file.
type Duration struct{ time.Duration }

func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	var s string
	if err := n.Decode(&s); err != nil {
		return err
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("duration %q: %w", s, err)
	}
	d.Duration = v
	return nil
}

// MarshalYAML writes the duration as text, the form the file reads.
func (d Duration) MarshalYAML() (any, error) { return d.Duration.String(), nil }

type Config struct {
	Listen     string   `yaml:"listen"`
	Database   string   `yaml:"database"`
	StaleAfter Duration `yaml:"stale_after"`
	// SettleWindow is how long a child's raise waits for a failure-passing
	// ancestor to go down before it opens its own issue. Default 180s;
	// "0s" opens at once.
	SettleWindow *Duration `yaml:"settle_window"`
	// BootGrace is how long, after a node comes back, delivery-failure
	// raises on it and availability raises of the nodes that depend on it
	// wait. Default 300s; "0s" switches it off.
	BootGrace   *Duration   `yaml:"boot_grace"`
	Maintenance Maintenance `yaml:"maintenance"`
	Digest      Digest      `yaml:"digest"`
	MQTT        MQTT        `yaml:"mqtt"`
	Ingest      Ingest      `yaml:"ingest"`
	Auth        Auth        `yaml:"auth"`
	Probes      Probes      `yaml:"probes"`
	Triage      Triage      `yaml:"triage"`
	AI          AI          `yaml:"ai"`
	Storage     Storage     `yaml:"storage"`
	History     History     `yaml:"history"`
	// Integrations are the integration instances and their limits.
	Integrations Integrations `yaml:"integrations"`
	// Network is the outbound allowlist (network.allow).
	Network Network `yaml:"network"`
	// Gate is the notification gate (gate.*).
	Gate Gate `yaml:"gate"`
	// Telegram holds the inline button keys shared by every Telegram
	// channel (telegram.*).
	Telegram TelegramButtons `yaml:"telegram"`
	Notify   `yaml:",inline"`
}

// Maintenance configures the maintenance windows.
type Maintenance struct {
	// PagingChannels are the channel ids a window holds and digests collect
	// for. Only telegram and webhook channels can be listed; empty means
	// every telegram and webhook channel.
	PagingChannels []string `yaml:"paging_channels"`
	// SwitchFor is how long a window opened by POST /api/maintenance/switch
	// lasts after the last "on". Default 2h.
	SwitchFor Duration `yaml:"switch_for"`
}

// Digest configures rule digests ("digest: daily HH:MM").
type Digest struct {
	// Timezone of the digest times and of the times in maintenance notices.
	// Default: vault.timezone.
	Timezone string `yaml:"timezone"`
}

// Auth configures who may use the UI and the API. Basic and OIDC can both be
// on: the browser signs in through OIDC, scripts use basic auth. Mode "none"
// switches auth off, which is allowed only on a loopback address.
type Auth struct {
	Mode string `yaml:"mode"`
	// SessionKeyEnv is accepted and ignored: sessions are kept in the
	// database, so no signing key is needed.
	SessionKeyEnv string `yaml:"session_key_env"`
	SessionKey    string `yaml:"-"`
	// SessionTTL is the idle lifetime of a session; SessionMax is the
	// absolute one.
	SessionTTL Duration `yaml:"session_ttl"`
	SessionMax Duration `yaml:"session_max"`
	// TrustedProxies lists the addresses or networks whose X-Forwarded-For
	// and X-Forwarded-Proto headers are believed. Empty: none.
	TrustedProxies []string `yaml:"trusted_proxies"`
	Basic          Basic    `yaml:"basic"`
	OIDC           *OIDC    `yaml:"oidc"`
}

// ParseProxies reads a list of addresses and CIDR networks; a bare address is
// a network of one.
func ParseProxies(list []string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, s := range list {
		s = strings.TrimSpace(s)
		if p, err := netip.ParsePrefix(s); err == nil {
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(s)
		if err != nil {
			return nil, fmt.Errorf("auth.trusted_proxies: %q is not an address or a network", s)
		}
		a = a.Unmap()
		out = append(out, netip.PrefixFrom(a, a.BitLen()))
	}
	return out, nil
}

type Basic struct {
	Users []BasicUser `yaml:"users"`
}

// BasicUser names the variable holding a bcrypt hash made by
// "panopticon hash-password".
type BasicUser struct {
	Name            string `yaml:"name"`
	PasswordHashEnv string `yaml:"password_hash_env"`
	PasswordHash    string `yaml:"-"`
}

type OIDC struct {
	Issuer          string   `yaml:"issuer"`
	ClientID        string   `yaml:"client_id"`
	ClientSecretEnv string   `yaml:"client_secret_env"`
	ClientSecret    string   `yaml:"-"`
	RedirectURL     string   `yaml:"redirect_url"`
	Scopes          []string `yaml:"scopes"`
	// AllowedGroups, when set, requires one of these in the groups claim.
	AllowedGroups []string `yaml:"allowed_groups"`
	// AdminGroups, when set, makes only these groups administrators; the
	// rest of the allowed users are viewers.
	AdminGroups []string `yaml:"admin_groups"`
	// Name labels the provider on the sign-in page.
	Name string `yaml:"name"`
}

// Loopback reports whether a listen address binds only to the local host.
func Loopback(listen string) bool {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

type MQTT struct {
	// Broker is a URL such as tcp://198.51.100.65:1883. Empty switches MQTT off.
	Broker       string       `yaml:"broker"`
	Username     string       `yaml:"username"`
	PasswordEnv  string       `yaml:"password_env"`
	Password     string       `yaml:"-"`
	ClientID     string       `yaml:"client_id"`
	ServerStatus ServerStatus `yaml:"server_status"`
	// DefaultBroker is the id of the default MQTT broker integration;
	// empty means the earliest created.
	DefaultBroker string `yaml:"default_broker"`
}

type ServerStatus struct {
	BaseTopic       string `yaml:"base_topic"`
	DiscoveryPrefix string `yaml:"discovery_prefix"`
	// ShutdownGrace is how long an offline that follows an agent's
	// shutdown event reads unknown instead of down. Default 10m; "0s"
	// switches it off.
	ShutdownGrace *Duration `yaml:"shutdown_grace"`
}

type Ingest struct {
	Senders []Sender `yaml:"senders"`
}

// Sender is one client of POST /api/ingest with its own bearer token.
type Sender struct {
	Name     string `yaml:"name"`
	TokenEnv string `yaml:"token_env"`
	Token    string `yaml:"-"`
}

// Default returns the config used when no file is given.
func Default() Config {
	c := Config{Auth: Auth{Mode: "none"}}
	c.applyDefaults()
	_ = c.Notify.resolve(func(string) string { return "" }) // no channels: only defaults
	_ = c.resolveParity()
	_ = c.Triage.resolve("", func(string) string { return "" })
	return c
}

func (c *Config) applyDefaults() {
	if c.Listen == "" {
		c.Listen = "127.0.0.1:8080"
	}
	if c.Database == "" {
		c.Database = "panopticon.db"
	}
	if c.StaleAfter.Duration == 0 {
		c.StaleAfter.Duration = 5 * time.Minute
	}
	if c.SettleWindow == nil {
		c.SettleWindow = &Duration{180 * time.Second}
	}
	if c.BootGrace == nil {
		c.BootGrace = &Duration{300 * time.Second}
	}
	if c.Maintenance.SwitchFor.Duration == 0 {
		c.Maintenance.SwitchFor.Duration = 2 * time.Hour
	}
	c.Storage.applyDefaults()
	c.Gate.applyDefaults()
	c.Telegram.applyDefaults()
	c.AI.Tasks.NotifyGate.applyDefaults()
	c.Probes.applyDefaults()
	c.History.applyDefaults()
	if c.Auth.SessionTTL.Duration == 0 {
		c.Auth.SessionTTL.Duration = 12 * time.Hour
	}
	if c.Auth.SessionMax.Duration == 0 {
		c.Auth.SessionMax.Duration = 30 * 24 * time.Hour
	}
	if c.MQTT.ClientID == "" {
		c.MQTT.ClientID = "panopticon"
	}
	if c.MQTT.ServerStatus.BaseTopic == "" {
		c.MQTT.ServerStatus.BaseTopic = "server-status"
	}
	if c.MQTT.ServerStatus.DiscoveryPrefix == "" {
		c.MQTT.ServerStatus.DiscoveryPrefix = "homeassistant"
	}
	if c.MQTT.ServerStatus.ShutdownGrace == nil {
		c.MQTT.ServerStatus.ShutdownGrace = &Duration{10 * time.Minute}
	}
}

// Load reads the file at path and resolves the secrets it names through getenv.
// A named variable that is empty is an error: a sender without a token or a
// broker user without a password would fail later and less clearly.
func Load(path string, getenv func(string) string) (Config, error) {
	c, _, err := LoadWithSources(path, getenv)
	return c, err
}

// LoadWithSources is Load plus a record of which keys the file sets.
func LoadWithSources(path string, getenv func(string) string) (Config, Sources, error) {
	c, src, err := LoadFile(path)
	if err != nil {
		return Config{}, Sources{}, err
	}
	if err := c.Resolve(getenv); err != nil {
		return Config{}, Sources{}, err
	}
	return c, src, nil
}

// LoadFile reads the file at path, records which keys it sets and applies the
// defaults. It reads no secret and runs no check: a secret may come from a
// fixed variable or from the database, so the caller finishes with Resolve
// once every source is known.
func LoadFile(path string) (Config, Sources, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Config{}, Sources{}, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return Config{}, Sources{}, fmt.Errorf("%s: %w", path, err)
	}
	src := Sources{paths: map[string]bool{}}
	collectSources(&doc, "", src.paths)
	var c Config
	if doc.Kind != 0 {
		if err := doc.Decode(&c); err != nil {
			return Config{}, Sources{}, fmt.Errorf("%s: %w", path, err)
		}
	}
	src.moveAllowNetworks(&c)
	src.deprecated = append(src.deprecated, c.Triage.markLegacy(src.InFile)...)
	c.applyDefaults()
	return c, src, nil
}

// Resolve applies the defaults, reads the secrets the config names through
// getenv, and runs every check the loader runs. It is safe to run on a
// config that is already resolved, so a caller can change fields and resolve
// again.
func (c *Config) Resolve(getenv func(string) string) error {
	c.applyDefaults()
	if c.SettleWindow.Duration < 0 {
		return fmt.Errorf("settle_window: must not be negative")
	}
	if c.MQTT.ServerStatus.ShutdownGrace.Duration < 0 {
		return fmt.Errorf("mqtt.server_status.shutdown_grace: must not be negative")
	}
	if c.BootGrace.Duration < 0 {
		return fmt.Errorf("boot_grace: must not be negative")
	}
	if c.Maintenance.SwitchFor.Duration < time.Minute {
		return fmt.Errorf("maintenance.switch_for: at least 1m")
	}
	if err := c.Storage.validate(); err != nil {
		return err
	}
	if c.MQTT.Username != "" {
		if c.MQTT.PasswordEnv == "" {
			return fmt.Errorf("mqtt.username is set but mqtt.password_env is not")
		}
		c.MQTT.Password = getenv(c.MQTT.PasswordEnv)
		if c.MQTT.Password == "" {
			return fmt.Errorf("mqtt password: environment variable %s is empty", c.MQTT.PasswordEnv)
		}
	}
	seen := map[string]bool{}
	for i := range c.Ingest.Senders {
		s := &c.Ingest.Senders[i]
		if s.Name == "" || s.TokenEnv == "" {
			return fmt.Errorf("ingest.senders[%d]: name and token_env are required", i)
		}
		if seen[s.Name] {
			return fmt.Errorf("ingest.senders: %q appears twice", s.Name)
		}
		seen[s.Name] = true
		s.Token = getenv(s.TokenEnv)
		if len(s.Token) < 16 {
			return fmt.Errorf("ingest sender %q: environment variable %s is empty or shorter than 16 characters", s.Name, s.TokenEnv)
		}
	}
	if err := c.Auth.resolve(getenv); err != nil {
		return err
	}
	if err := c.Probes.validate(); err != nil {
		return err
	}
	if err := c.Network.validate(); err != nil {
		return err
	}
	if err := c.Integrations.validate(); err != nil {
		return err
	}
	if err := c.History.resolve(getenv); err != nil {
		return err
	}
	if err := c.Notify.resolve(getenv); err != nil {
		return err
	}
	if err := c.resolveParity(); err != nil {
		return err
	}
	// The new task keys and the old ones are the same setting: a value in
	// the new one wins, and both read the same afterwards.
	if v := c.AI.Tasks.Triage.MinInterval; v.Duration != 0 {
		c.Triage.MinInterval = v
	}
	if v := c.AI.Tasks.Triage.MaxBundleBytes; v != 0 {
		c.Triage.MaxBundleBytes = v
	}
	if err := c.Triage.resolve(c.Vault.IssuesDir, getenv); err != nil {
		return err
	}
	c.AI.Tasks.Triage.MinInterval = c.Triage.MinInterval
	c.AI.Tasks.Triage.MaxBundleBytes = c.Triage.MaxBundleBytes
	if err := c.AI.validate(); err != nil {
		return err
	}
	if s := &c.AI.Tasks.SmartReview; s.Model == nil {
		m := "sonnet"
		s.Model = &m
	}
	if s := &c.AI.Tasks.SmartReview; s.CapShare == 0 {
		s.CapShare = 0.5
	} else if s.CapShare < 0 || s.CapShare > 1 {
		return fmt.Errorf("ai.tasks.smart-review.cap_share: must be above 0 and at most 1")
	}
	if err := c.AI.Tasks.NotifyGate.validate(); err != nil {
		return err
	}
	if err := c.Gate.validate(); err != nil {
		return err
	}
	return c.Telegram.validate()
}

// resolveParity checks the paging channels and the digest time zone.
func (c *Config) resolveParity() error {
	if c.Digest.Timezone == "" {
		c.Digest.Timezone = c.Vault.Timezone
	}
	if _, err := time.LoadLocation(c.Digest.Timezone); err != nil {
		return fmt.Errorf("digest.timezone %q: %w", c.Digest.Timezone, err)
	}
	types := map[string]string{}
	for _, ch := range c.Channels {
		types[ch.ID] = ch.Type
	}
	seen := map[string]bool{}
	for _, id := range c.Maintenance.PagingChannels {
		t, ok := types[id]
		if !ok {
			return fmt.Errorf("maintenance.paging_channels: no channel %q", id)
		}
		if t != "telegram" && t != "webhook" {
			return fmt.Errorf("maintenance.paging_channels: %q is a %s channel; only telegram and webhook channels page", id, t)
		}
		if seen[id] {
			return fmt.Errorf("maintenance.paging_channels: %q appears twice", id)
		}
		seen[id] = true
	}
	return nil
}

// EffectiveMode is the sign-in mode the config means: the configured one, else
// oidc when an auth.oidc block exists, else local.
func (a *Auth) EffectiveMode() string {
	if a.Mode != "" {
		return a.Mode
	}
	if a.OIDC != nil {
		return "oidc"
	}
	return "local"
}

func (a *Auth) resolve(getenv func(string) string) error {
	if _, err := ParseProxies(a.TrustedProxies); err != nil {
		return err
	}
	switch a.Mode {
	case "none":
		return nil
	case "", "local", "oidc", "both":
	default:
		return fmt.Errorf("auth.mode: %q is not valid; use local, oidc, both or none, or leave it out", a.Mode)
	}
	seen := map[string]bool{}
	for i := range a.Basic.Users {
		u := &a.Basic.Users[i]
		if u.Name == "" || u.PasswordHashEnv == "" || strings.Contains(u.Name, ":") {
			return fmt.Errorf("auth.basic.users[%d]: name (without colons) and password_hash_env are required", i)
		}
		if seen[u.Name] {
			return fmt.Errorf("auth.basic.users: %q appears twice", u.Name)
		}
		seen[u.Name] = true
		u.PasswordHash = getenv(u.PasswordHashEnv)
		if !strings.HasPrefix(u.PasswordHash, "$2") {
			return fmt.Errorf("auth user %q: environment variable %s must hold a bcrypt hash from panopticon hash-password", u.Name, u.PasswordHashEnv)
		}
	}
	o := a.OIDC
	if o != nil && o.ClientSecretEnv != "" {
		o.ClientSecret = getenv(o.ClientSecretEnv)
	}
	// The values are needed only where the provider is used; a partial block
	// in local mode is a draft and is not an error.
	if m := a.EffectiveMode(); m == "oidc" || m == "both" {
		if o == nil || o.Issuer == "" || o.ClientID == "" || o.RedirectURL == "" || o.ClientSecretEnv == "" {
			return fmt.Errorf("auth.oidc: issuer, client_id, client_secret_env and redirect_url are required")
		}
		if o.ClientSecret == "" {
			return fmt.Errorf("auth.oidc: environment variable %s is empty", o.ClientSecretEnv)
		}
	}
	return nil
}
