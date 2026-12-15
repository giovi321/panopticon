package ai_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/settings"
)

func loadTriage(t *testing.T, triage string, env map[string]string) config.Config {
	t.Helper()
	p := filepath.Join(t.TempDir(), "p.yaml")
	body := "auth:\n  mode: none\nvault:\n  issues_dir: /vault/ops-notes/Issues\n" + triage
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(p, func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func byID(ts []ai.TargetConfig) map[string]ai.TargetConfig {
	m := map[string]ai.TargetConfig{}
	for _, x := range ts {
		m[x.ID] = x
	}
	return m
}

const legacyBlock = `triage:
  order: [claudecode, claudeapi]
  claudecode:
    enabled: true
    host: host1
    key_file: /secrets/triage_key
    known_hosts: "host1 ssh-ed25519 AAAA"
    daily_cap_usd: 4
  claudeapi:
    enabled: true
    api_key_env: LEGACY_KEY
    tokens_per_issue: 20000
    daily_cap_usd: 3
`

func TestFromLegacyKeepsIDs(t *testing.T) {
	c := loadTriage(t, legacyBlock, map[string]string{"LEGACY_KEY": "x"})
	targets, tasks := ai.FromLegacy(c.Triage)
	if len(targets) != 2 || targets[0].ID != "claudecode" || targets[1].ID != "claudeapi" {
		t.Fatalf("targets = %+v", targets)
	}
	if got := tasks["triage"]; !reflect.DeepEqual(got, []string{"claudecode", "claudeapi"}) {
		t.Fatalf("triage list = %v", got)
	}
	cc := targets[0]
	if cc.Type != ai.TypeSSHAgent || !cc.Enabled || cc.ManagedBy != ai.ManagedBase || cc.DailyCapUSD != 4 ||
		cc.SSH.Host != "host1" || cc.SSH.Port != 22 || cc.SSH.User != "triage" || cc.SSH.KeyRef != "file:/secrets/triage_key" ||
		cc.SSH.PinnedHostKey != "host1 ssh-ed25519 AAAA" || cc.SSH.ModelHint != "opus" {
		t.Errorf("claudecode = %+v %+v", cc, cc.SSH)
	}
	ap := targets[1]
	if ap.Type != ai.TypeAnthropic || ap.API.KeyRef != "env:LEGACY_KEY" || ap.API.TokensPerRun != 20000 || ap.DailyCapUSD != 3 {
		t.Errorf("claudeapi = %+v %+v", ap, ap.API)
	}
	for _, x := range targets {
		if err := ai.Validate(x); err != nil {
			t.Errorf("%s does not validate: %v", x.ID, err)
		}
	}
	// The blocks the file does not declare are not migrated.
	if _, ok := byID(targets)["webhook"]; ok {
		t.Error("webhook migrated without a block")
	}
}

func TestFromLegacyOrderFollowsFile(t *testing.T) {
	c := loadTriage(t, strings.Replace(legacyBlock, "[claudecode, claudeapi]", "[claudeapi, claudecode]", 1), map[string]string{"LEGACY_KEY": "x"})
	_, tasks := ai.FromLegacy(c.Triage)
	if got := tasks["triage"]; !reflect.DeepEqual(got, []string{"claudeapi", "claudecode"}) {
		t.Fatalf("triage list = %v", got)
	}
}

func TestLegacyDisabledBlockMigratesDisabled(t *testing.T) {
	c := loadTriage(t, "triage:\n  claudecode:\n    enabled: false\n    host: host1\n  webhook:\n    url: https://example.net/hook\n", nil)
	targets, tasks := ai.FromLegacy(c.Triage)
	m := byID(targets)
	if len(targets) != 2 || m["claudecode"].ID == "" || m["webhook"].ID == "" {
		t.Fatalf("targets = %+v", targets)
	}
	for id, x := range m {
		if x.Enabled || x.ManagedBy != ai.ManagedBase {
			t.Errorf("%s: enabled=%v managed_by=%s", id, x.Enabled, x.ManagedBy)
		}
	}
	if got := tasks["triage"]; !reflect.DeepEqual(got, []string{"claudecode", "webhook"}) {
		t.Errorf("triage list = %v", got)
	}
}

func TestNoLegacyBlockNoTargets(t *testing.T) {
	c := loadTriage(t, "", nil)
	targets, tasks := ai.FromLegacy(c.Triage)
	if len(targets) != 0 || len(tasks) != 0 {
		t.Fatalf("targets = %+v tasks = %v", targets, tasks)
	}
	if got := c.Triage.Present; len(got) != 0 {
		t.Errorf("present = %v", got)
	}
}

func TestLegacyDeprecationLine(t *testing.T) {
	p := filepath.Join(t.TempDir(), "p.yaml")
	if err := os.WriteFile(p, []byte("auth:\n  mode: none\ntriage:\n  min_interval: 10m\n  webhook:\n    enabled: false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, src, err := config.LoadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	d := src.Deprecated()
	if len(d) != 1 || !strings.Contains(d[0], "triage.webhook") || !strings.Contains(d[0], "ai.targets") || strings.Contains(d[0], "min_interval") {
		t.Fatalf("deprecated = %v", d)
	}
}

func TestFileRowHidesDBRow(t *testing.T) {
	file := []ai.TargetConfig{{ID: "claudecode", Type: ai.TypeSSHAgent, ManagedBy: ai.ManagedBase}}
	db := []ai.TargetConfig{
		{ID: "claudecode", Type: ai.TypeAnthropic, ManagedBy: "ui"},
		{ID: "extra", Type: ai.TypeOllama, ManagedBy: "ui"},
	}
	merged, hidden := settings.MergeList(file, db, func(t ai.TargetConfig) string { return t.ID })
	if len(merged) != 2 || merged[0].Type != ai.TypeSSHAgent || merged[1].ID != "extra" {
		t.Fatalf("merged = %+v", merged)
	}
	if !reflect.DeepEqual(hidden, []string{"claudecode"}) {
		t.Fatalf("hidden = %v", hidden)
	}
}

func TestFileRoundTrip(t *testing.T) {
	c := loadTriage(t, legacyBlock, map[string]string{"LEGACY_KEY": "x"})
	targets, _ := ai.FromLegacy(c.Triage)
	for _, x := range targets {
		back := ai.FromFile(x.ToFile(), ai.ManagedBase)
		if !reflect.DeepEqual(back, x) {
			t.Errorf("%s: %+v != %+v", x.ID, back, x)
		}
	}
}

// Every field of the file form has a counterpart in the typed form and the
// other way round, so a field added to one side only fails here.
func TestFieldsMirror(t *testing.T) {
	pairs := []struct {
		file, typed reflect.Type
		rename      map[string]string // file field name -> typed field name
	}{
		{reflect.TypeOf(config.AITarget{}), reflect.TypeOf(ai.TargetConfig{}), map[string]string{}},
		{reflect.TypeOf(config.AISSH{}), reflect.TypeOf(ai.SSHConfig{}), map[string]string{"KeyEnv": "KeyRef", "KnownHostsEnv": "KnownHostsRef", "PinnedHost": "PinnedHostKey"}},
		{reflect.TypeOf(config.AIAPI{}), reflect.TypeOf(ai.APIConfig{}), map[string]string{"KeyEnv": "KeyRef"}},
		{reflect.TypeOf(config.AIWebhook{}), reflect.TypeOf(ai.WebhookConfig{}), map[string]string{"SecretEnv": "SecretRef"}},
		{reflect.TypeOf(config.AIMQTT{}), reflect.TypeOf(ai.MQTTConfig{}), map[string]string{}},
	}
	for _, p := range pairs {
		typed := map[string]bool{}
		for i := 0; i < p.typed.NumField(); i++ {
			typed[p.typed.Field(i).Name] = true
		}
		for i := 0; i < p.file.NumField(); i++ {
			name := p.file.Field(i).Name
			if r, ok := p.rename[name]; ok {
				name = r
			}
			if !typed[name] {
				t.Errorf("%s.%s has no field %s in %s", p.file, p.file.Field(i).Name, name, p.typed)
			}
			delete(typed, name)
		}
		delete(typed, "ManagedBy") // set by the source, not written
		for name := range typed {
			t.Errorf("%s.%s has no counterpart in %s", p.typed, name, p.file)
		}
	}
}

// A target with every field set survives the conversion both ways.
func TestFileRoundTripEveryField(t *testing.T) {
	x := ai.TargetConfig{ID: "i", Name: "n", Type: ai.TypeSSHAgent, Enabled: true, Timeout: 3 * time.Second, DailyCapUSD: 1.5, Notes: "o", ManagedBy: "ui",
		SSH:     &ai.SSHConfig{Host: "h", Port: 2, User: "u", Command: "c", AgentLabel: "l", ModelHint: "m", KeyRef: "k", KnownHostsRef: "kh", PinnedHostKey: "p"},
		API:     &ai.APIConfig{Endpoint: "e", Model: "m", KeyRef: "k", Effort: "f", TokensPerRun: 7, InUSDPerMTok: 1, OutUSDPerMTok: 2, Tools: "read"},
		Webhook: &ai.WebhookConfig{URL: "u", SecretRef: "s"},
		MQTT:    &ai.MQTTConfig{Prefix: "p"},
	}
	if back := ai.FromFile(x.ToFile(), "ui"); !reflect.DeepEqual(back, x) {
		t.Errorf("%+v != %+v", back, x)
	}
}

func TestLegacyFallbacksNamedInDeprecation(t *testing.T) {
	p := filepath.Join(t.TempDir(), "p.yaml")
	if err := os.WriteFile(p, []byte("auth:\n  mode: none\ntriage:\n  claudeapi:\n    enabled: false\n    fallbacks: false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, src, err := config.LoadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	d := strings.Join(src.Deprecated(), "\n")
	if len(src.Deprecated()) != 2 || !strings.Contains(d, "triage.claudeapi.fallbacks") {
		t.Fatalf("deprecated = %v", src.Deprecated())
	}
}
