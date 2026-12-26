package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func load(t *testing.T, body string, env map[string]string) (Config, error) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return Load(p, func(k string) string { return env[k] })
}

func TestLoad(t *testing.T) {
	full := `
listen: ":8080"
stale_after: 3m
mqtt:
  broker: tcp://198.51.100.65:1883
  username: panopticon
  password_env: MQTT_PW
ingest:
  senders:
    - {name: n8n, token_env: TOK_N8N}
auth:
  session_key_env: KEY
  basic:
    users: [{name: alex, password_hash_env: HASH}]
  oidc:
    issuer: https://auth.example/application/o/panopticon/
    client_id: panopticon
    client_secret_env: SECRET
    redirect_url: https://panopticon.example/auth/callback
    allowed_groups: [monitoring-users]
`
	env := map[string]string{"MQTT_PW": "pw", "TOK_N8N": "0123456789abcdef", "KEY": strings.Repeat("k", 32), "HASH": "$2a$12$abc", "SECRET": "s"}
	c, err := load(t, full, env)
	if err != nil {
		t.Fatal(err)
	}
	if c.StaleAfter.Minutes() != 3 || c.MQTT.Password != "pw" || c.Ingest.Senders[0].Token != env["TOK_N8N"] ||
		c.Auth.OIDC.ClientSecret != "s" || c.Auth.Basic.Users[0].PasswordHash != "$2a$12$abc" || c.MQTT.ServerStatus.BaseTopic != "server-status" {
		t.Fatalf("%+v", c)
	}
	if c.SettleWindow.Duration != 180*time.Second {
		t.Errorf("settle window default = %s, want 180s", c.SettleWindow.Duration)
	}
	if c, err := load(t, "auth: {mode: none}\nsettle_window: 0s\n", env); err != nil || c.SettleWindow.Duration != 0 {
		t.Errorf("settle_window 0s: %v %+v", err, c.SettleWindow)
	}

	bad := []struct{ name, body, want string }{
		{"bad mode", "auth: {mode: off}\n", "not valid"},
		{"hash missing", "auth:\n  basic:\n    users: [{name: alex, password_hash_env: NOPE}]\n", "bcrypt hash"},
		{"bad proxy", "auth:\n  trusted_proxies: [nope]\n  oidc: {issuer: i, client_id: c, client_secret_env: SECRET, redirect_url: r}\n", "trusted_proxies"},
		{"mqtt pw missing", "auth: {mode: none}\nmqtt: {broker: tcp://x:1, username: u, password_env: NOPE}\n", "NOPE is empty"},
		{"short token", "auth: {mode: none}\ningest: {senders: [{name: a, token_env: SHORTTOK}]}\n", "shorter than 16"},
	}
	env["SHORT"], env["SHORTTOK"] = "x", "x"
	for _, b := range bad {
		if _, err := load(t, b.body, env); err == nil || !strings.Contains(err.Error(), b.want) {
			t.Errorf("%s: %v, want %q", b.name, err, b.want)
		}
	}
}

func TestSessionKeyIgnoredAndNewKeys(t *testing.T) {
	body := "auth:\n  session_key_env: NOPE\n  session_max: 48h\n  trusted_proxies: [192.0.2.1, 198.51.100.0/24]\n  oidc: {issuer: i, client_id: c, client_secret_env: SECRET, redirect_url: r, admin_groups: [ops], name: Example}\n"
	c, err := load(t, body, map[string]string{"SECRET": "s"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Auth.SessionMax.Hours() != 48 || len(c.Auth.TrustedProxies) != 2 || c.Auth.OIDC.AdminGroups[0] != "ops" || c.Auth.OIDC.Name != "Example" {
		t.Fatalf("%+v", c.Auth)
	}
	if c, _ = load(t, "auth: {mode: none}\n", nil); c.Auth.SessionMax.Hours() != 720 {
		t.Errorf("session_max default %v", c.Auth.SessionMax)
	}
}

func TestLoopback(t *testing.T) {
	for addr, want := range map[string]bool{"127.0.0.1:8080": true, "localhost:1": true, "[::1]:8080": true, ":8080": false, "0.0.0.0:8080": false, "198.51.100.5:80": false} {
		if Loopback(addr) != want {
			t.Errorf("Loopback(%q) != %v", addr, want)
		}
	}
}

func TestStorageDefaultsAndValidation(t *testing.T) {
	c := Default()
	if *c.Storage.Snapshot.Keep != 7 || c.Storage.Snapshot.At != "03:30" || *c.Storage.Retention.ResolvedDays != 400 {
		t.Fatalf("defaults: %+v", c.Storage)
	}
	load := func(body string) (Config, error) {
		p := filepath.Join(t.TempDir(), "c.yaml")
		if err := os.WriteFile(p, []byte("auth:\n  mode: none\n"+body), 0o600); err != nil {
			t.Fatal(err)
		}
		return Load(p, func(string) string { return "" })
	}
	c, err := load("storage:\n  snapshot:\n    keep: 0\n    at: \"23:05\"\n  retention:\n    resolved_days: 0\n")
	if err != nil || *c.Storage.Snapshot.Keep != 0 || *c.Storage.Retention.ResolvedDays != 0 || c.Storage.Snapshot.At != "23:05" {
		t.Fatalf("zero values: %+v %v", c.Storage, err)
	}
	for _, bad := range []string{
		"storage:\n  snapshot:\n    keep: -1\n",
		"storage:\n  snapshot:\n    at: \"25:00\"\n",
		"storage:\n  snapshot:\n    at: \"3:30\"\n",
		"storage:\n  retention:\n    resolved_days: -5\n",
	} {
		if _, err := load(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestResolveIsRepeatableAndValidateKeepsReceiver(t *testing.T) {
	env := map[string]string{"MQTT_PW": "pw", "TOK": "0123456789abcdef"}
	env["TG"] = "t"
	c, err := load(t, "auth: {mode: none}\nmqtt: {broker: 'tcp://h:1', username: u, password_env: MQTT_PW}\ningest: {senders: [{name: n, token_env: TOK}]}\nchannels:\n  - {id: tg, type: telegram, settings: {chat_id: '1', token_env: TG}}\n", env)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Resolve(func(k string) string { return env[k] }); err != nil {
		t.Fatalf("second resolve: %v", err)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if c.MQTT.Password != "pw" || c.Ingest.Senders[0].Token != env["TOK"] {
		t.Fatalf("Validate changed the receiver: %+v", c.MQTT)
	}
	cl := c.Clone()
	cl.Ingest.Senders[0].Name = "other"
	cl.StaleAfter.Duration = 1
	if c.Ingest.Senders[0].Name != "n" || c.StaleAfter.Duration == 1 {
		t.Fatal("Clone shares memory with the original")
	}
	c.Maintenance.SwitchFor.Duration = 1
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "maintenance.switch_for") {
		t.Fatalf("validate error = %v", err)
	}
}

// The retention of notices, MCP activity, triage spend and the settings audit
// defaults to 0, which keeps everything.
func TestNewRetentionKeysDefaultToKeepEverything(t *testing.T) {
	c, err := load(t, "auth: {mode: none}\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	r := c.Storage.Retention
	for name, p := range map[string]*int{"notices": r.NoticesDays, "mcp_audit": r.MCPAuditDays, "spend": r.SpendDays, "settings_audit": r.SettingsAuditDays} {
		if p == nil || *p != 0 {
			t.Errorf("%s_days default: %v", name, p)
		}
	}
	c, err = load(t, "auth: {mode: none}\nstorage: {retention: {notices_days: 30, mcp_audit_days: 90, spend_days: 400, settings_audit_days: 365}}\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	r = c.Storage.Retention
	if *r.NoticesDays != 30 || *r.MCPAuditDays != 90 || *r.SpendDays != 400 || *r.SettingsAuditDays != 365 {
		t.Errorf("%+v", r)
	}
	for _, key := range []string{"notices_days", "mcp_audit_days", "spend_days", "settings_audit_days"} {
		if _, err := load(t, "auth: {mode: none}\nstorage: {retention: {"+key+": -1}}\n", nil); err == nil {
			t.Errorf("%s: -1 accepted", key)
		}
	}
}

// With nothing configured the install starts in local mode; the old start
// error is gone.
func TestNoAuthBlockLoads(t *testing.T) {
	c, err := load(t, "listen: ':8080'\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.Auth.EffectiveMode() != "local" {
		t.Errorf("mode %q", c.Auth.EffectiveMode())
	}
	c, err = load(t, "auth: {oidc: {issuer: i, client_id: c, client_secret_env: SECRET, redirect_url: r}}\n", map[string]string{"SECRET": "s"})
	if err != nil || c.Auth.EffectiveMode() != "oidc" {
		t.Errorf("legacy oidc block: %v %q", err, c.Auth.EffectiveMode())
	}
	for _, m := range []string{"local", "oidc", "both"} {
		body := "auth: {mode: " + m + ", oidc: {issuer: i, client_id: c, client_secret_env: SECRET, redirect_url: r}}\n"
		if _, err := load(t, body, map[string]string{"SECRET": "s"}); err != nil {
			t.Errorf("mode %s: %v", m, err)
		}
	}
	// Where the provider is used, its values are required.
	if _, err := load(t, "auth: {mode: both, oidc: {issuer: i}}\n", nil); err == nil || !strings.Contains(err.Error(), "required") {
		t.Errorf("partial block in both mode: %v", err)
	}
	if _, err := load(t, "auth: {mode: local, oidc: {issuer: i}}\n", nil); err != nil {
		t.Errorf("partial block in local mode: %v", err)
	}
}

func TestCheckRetentionDays(t *testing.T) {
	base := "auth: {mode: none}\n"
	c, err := load(t, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := c.Storage.Retention
	if r.CheckResultsDays == nil || *r.CheckResultsDays != 7 || r.CheckRollupsDays == nil || *r.CheckRollupsDays != 400 {
		t.Fatalf("defaults: %v %v", r.CheckResultsDays, r.CheckRollupsDays)
	}
	c, err = load(t, base+"storage: {retention: {check_results_days: 0, check_rollups_days: 0}}\n", nil)
	if err != nil || *c.Storage.Retention.CheckResultsDays != 0 || *c.Storage.Retention.CheckRollupsDays != 0 {
		t.Fatalf("explicit zeros: %+v %v", c.Storage.Retention, err)
	}
	for _, key := range []string{"check_results_days", "check_rollups_days"} {
		_, err := load(t, base+"storage: {retention: {"+key+": -1}}\n", nil)
		if err == nil || !strings.Contains(err.Error(), "storage.retention."+key) {
			t.Errorf("%s: error %v, want one naming the key", key, err)
		}
	}
}
