package config

import (
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Triage configures the agent triage (PLAN A8): the context bundle, the
// targets and their order. Without a triage section nothing is triaged.
type Triage struct {
	// VaultDir is the root of the vault copy; doc paths of map nodes
	// (ops-notes/X.md) are relative to it. Default: two levels
	// above vault.issues_dir.
	VaultDir string `yaml:"vault_dir"`
	// DocsDir is ops-notes in the vault copy, where notes are
	// found by the vault-casing rule. Default: the parent of vault.issues_dir.
	DocsDir string `yaml:"docs_dir"`
	// IssuesDir is the issue notes; default vault.issues_dir.
	IssuesDir string `yaml:"issues_dir"`
	// Order is the fallback order of the targets. Default [claudecode,
	// claudeapi, webhook, mqtt], keeping only the enabled ones.
	Order []string `yaml:"order"`
	// MinInterval is the shortest time between two runs for one issue.
	// Default 5m.
	MinInterval Duration `yaml:"min_interval"`
	// MaxBundleBytes caps the context bundle. Default 120000.
	MaxBundleBytes int `yaml:"max_bundle_bytes"`

	// Present lists the old blocks the config file declares (claudecode,
	// claudeapi, webhook, mqtt, and order), recorded before defaults fill
	// them in. A block present in the file becomes an AI target with its id.
	Present []string `yaml:"-"`

	ClaudeCode ClaudeCodeTarget `yaml:"claudecode"`
	ClaudeAPI  ClaudeAPITarget  `yaml:"claudeapi"`
	Webhook    WebhookTarget    `yaml:"webhook"`
	MQTT       MQTTTarget       `yaml:"mqtt"`
}

// ClaudeCodeTarget runs Claude Code headless on the triage host through a confined
// SSH gate.
type ClaudeCodeTarget struct {
	Enabled bool   `yaml:"enabled"`
	Host    string `yaml:"host"`
	Port    int    `yaml:"port"`
	User    string `yaml:"user"`
	// KeyFile is the private key, mounted into the container.
	KeyFile string `yaml:"key_file"`
	// KnownHosts pins the host key of the triage host: the path of a
	// known_hosts file (an absolute path or file:PATH), or a known_hosts
	// line or public key.
	KnownHosts string `yaml:"known_hosts"`
	// Command is sent as the SSH command with the session id appended.
	// Default /home/ops/bin/triage-run.sh --panopticon.
	Command string `yaml:"command"`
	// Model is sonnet or opus. Default opus.
	Model   string   `yaml:"model"`
	Timeout Duration `yaml:"timeout"`
	// DailyCapUSD stops runs for the day once the cost the gate reports
	// reaches it; 0 means no cap.
	DailyCapUSD float64 `yaml:"daily_cap_usd"`
}

// ClaudeAPITarget runs the loop with the Anthropic Go SDK. Disabled unless
// enabled with a key, a per-issue token budget and a daily cap.
type ClaudeAPITarget struct {
	Enabled   bool   `yaml:"enabled"`
	APIKeyEnv string `yaml:"api_key_env"`
	APIKey    string `yaml:"-"`
	// BaseURL overrides the API address (tests, proxies).
	BaseURL string `yaml:"base_url"`
	// Model, default claude-opus-5-5.
	Model string `yaml:"model"`
	// Effort is low, medium, high, xhigh or max. Default high.
	Effort  string   `yaml:"effort"`
	Timeout Duration `yaml:"timeout"`
	// TokensPerIssue bounds input plus output tokens of one run.
	TokensPerIssue int64 `yaml:"tokens_per_issue"`
	// DailyCapUSD bounds the spend per day (UTC); required when enabled.
	DailyCapUSD float64 `yaml:"daily_cap_usd"`
	// Prices in USD per million tokens; defaults are those of
	// claude-opus-5-5.
	InputUSDPerMTok  float64 `yaml:"input_usd_per_mtok"`
	OutputUSDPerMTok float64 `yaml:"output_usd_per_mtok"`
	// Fallbacks turns on the API's server-side refusal fallback. Default on.
	Fallbacks *bool `yaml:"fallbacks"`
}

// WebhookTarget POSTs the bundle as JSON and reads the answer from the
// response body, or later from POST /api/issues/{ref}/notes.
type WebhookTarget struct {
	Enabled   bool     `yaml:"enabled"`
	URL       string   `yaml:"url"`
	SecretEnv string   `yaml:"secret_env"`
	Secret    string   `yaml:"-"`
	Timeout   Duration `yaml:"timeout"`
}

// MQTTTarget publishes the bundle and waits for the answer on a reply topic.
type MQTTTarget struct {
	Enabled bool `yaml:"enabled"`
	// Prefix: requests go to <prefix>/requests/<issue>, answers come on
	// <prefix>/replies/<session>. Default homelab/triage.
	Prefix string `yaml:"prefix"`
	// Broker is the id of an MQTT broker integration; empty is the default.
	Broker  string   `yaml:"broker"`
	Timeout Duration `yaml:"timeout"`
}

// markLegacy records which old blocks the file declares, before the defaults
// fill them in, and returns the deprecation lines: one naming the new form,
// and one for the options that have no equivalent in it. It returns nil when
// the file declares none.
func (t *Triage) markLegacy(inFile func(string) bool) []string {
	var present []string
	for _, n := range []string{"order", "claudecode", "claudeapi", "webhook", "mqtt"} {
		if inFile("triage." + n) {
			present = append(present, n)
		}
	}
	t.Present = present
	if len(present) == 0 {
		return nil
	}
	names := make([]string, len(present))
	for i, n := range present {
		names[i] = "triage." + n
	}
	notes := []string{strings.Join(names, ", ") + " is the old form of the AI targets: declare them under ai.targets (one entry per target, with the same id) and the order of the triage task under ai.tasks.triage; the old keys still work"}
	if inFile("triage.claudeapi.fallbacks") {
		notes = append(notes, "triage.claudeapi.fallbacks has no equivalent in ai.targets and is ignored there")
	}
	return notes
}

// Has reports whether the old block name is declared in the file or switched
// on.
func (t Triage) Has(name string) bool {
	return slices.Contains(t.Present, name) || t.Enabled(name)
}

// TargetNames are the triage targets Panopticon has.
var TargetNames = []string{"claudecode", "claudeapi", "webhook", "mqtt"}

// Enabled reports whether a target is switched on.
func (t Triage) Enabled(name string) bool {
	switch name {
	case "claudecode":
		return t.ClaudeCode.Enabled
	case "claudeapi":
		return t.ClaudeAPI.Enabled
	case "webhook":
		return t.Webhook.Enabled
	case "mqtt":
		return t.MQTT.Enabled
	}
	return false
}

func (t *Triage) resolve(issuesDir string, getenv func(string) string) error {
	if t.IssuesDir == "" {
		t.IssuesDir = issuesDir
	}
	if t.DocsDir == "" && t.IssuesDir != "" {
		t.DocsDir = filepath.Dir(t.IssuesDir)
	}
	if t.VaultDir == "" && t.DocsDir != "" {
		t.VaultDir = filepath.Dir(t.DocsDir)
	}
	if t.MinInterval.Duration == 0 {
		t.MinInterval.Duration = 5 * time.Minute
	}
	if t.MinInterval.Duration < 0 {
		return fmt.Errorf("triage.min_interval: must not be negative")
	}
	if t.MaxBundleBytes == 0 {
		t.MaxBundleBytes = 120000
	}
	if t.MaxBundleBytes < 8000 {
		return fmt.Errorf("triage.max_bundle_bytes: at least 8000")
	}
	if len(t.Order) == 0 {
		t.Order = append([]string(nil), TargetNames...)
	}
	seen := map[string]bool{}
	for _, n := range t.Order {
		ok := false
		for _, k := range TargetNames {
			ok = ok || n == k
		}
		if !ok {
			return fmt.Errorf("triage.order: %q: must be one of %v", n, TargetNames)
		}
		if seen[n] {
			return fmt.Errorf("triage.order: %q appears twice", n)
		}
		seen[n] = true
	}

	cc := &t.ClaudeCode
	if cc.Port == 0 {
		cc.Port = 22
	}
	if cc.User == "" {
		cc.User = "triage"
	}
	if cc.Command == "" {
		cc.Command = "/home/ops/bin/triage-run.sh --panopticon"
	}
	if cc.Model == "" {
		cc.Model = "opus"
	}
	if cc.Timeout.Duration == 0 {
		cc.Timeout.Duration = 330 * time.Second
	}
	if cc.Enabled {
		if cc.Host == "" || cc.KeyFile == "" || cc.KnownHosts == "" {
			return fmt.Errorf("triage.claudecode: host, key_file and known_hosts are required")
		}
		if cc.Model != "sonnet" && cc.Model != "opus" {
			return fmt.Errorf("triage.claudecode.model %q: must be sonnet or opus", cc.Model)
		}
		if cc.DailyCapUSD < 0 {
			return fmt.Errorf("triage.claudecode.daily_cap_usd: must not be negative")
		}
	}

	ap := &t.ClaudeAPI
	if ap.APIKeyEnv == "" {
		ap.APIKeyEnv = "ANTHROPIC_API_KEY"
	}
	if ap.Model == "" {
		ap.Model = "claude-opus-5-5"
	}
	if ap.Effort == "" {
		ap.Effort = "high"
	}
	if ap.Timeout.Duration == 0 {
		ap.Timeout.Duration = 10 * time.Minute
	}
	if ap.InputUSDPerMTok == 0 {
		ap.InputUSDPerMTok = 4
	}
	if ap.OutputUSDPerMTok == 0 {
		ap.OutputUSDPerMTok = 20
	}
	if ap.Fallbacks == nil {
		on := true
		ap.Fallbacks = &on
	}
	if ap.Enabled {
		ap.APIKey = getenv(ap.APIKeyEnv)
		if ap.APIKey == "" {
			return fmt.Errorf("triage.claudeapi: environment variable %s is empty", ap.APIKeyEnv)
		}
		if ap.TokensPerIssue <= 0 || ap.DailyCapUSD <= 0 {
			return fmt.Errorf("triage.claudeapi: tokens_per_issue and daily_cap_usd must be set and positive")
		}
		switch ap.Effort {
		case "low", "medium", "high", "xhigh", "max":
		default:
			return fmt.Errorf("triage.claudeapi.effort %q: must be low, medium, high, xhigh or max", ap.Effort)
		}
	}

	wh := &t.Webhook
	if wh.Timeout.Duration == 0 {
		wh.Timeout.Duration = 60 * time.Second
	}
	if wh.Enabled {
		u, err := url.Parse(wh.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("triage.webhook.url: an http or https URL is required")
		}
		if wh.SecretEnv == "" {
			return fmt.Errorf("triage.webhook.secret_env is required for the HMAC signature")
		}
		wh.Secret = getenv(wh.SecretEnv)
		if wh.Secret == "" {
			return fmt.Errorf("triage.webhook: environment variable %s is empty", wh.SecretEnv)
		}
	}

	mq := &t.MQTT
	if mq.Prefix == "" {
		mq.Prefix = "homelab/triage"
	}
	mq.Prefix = strings.TrimRight(mq.Prefix, "/")
	if mq.Timeout.Duration == 0 {
		mq.Timeout.Duration = 10 * time.Minute
	}
	return nil
}
