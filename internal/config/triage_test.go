package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func loadTriage(t *testing.T, body string, env map[string]string) (Config, error) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "p.yaml")
	if err := os.WriteFile(p, []byte("auth:\n  mode: none\nvault:\n  issues_dir: /vault/ops-notes/Issues\n"+body), 0o644); err != nil {
		t.Fatal(err)
	}
	return Load(p, func(k string) string { return env[k] })
}

func TestTriageDefaults(t *testing.T) {
	c, err := loadTriage(t, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	tr := c.Triage
	if filepath.ToSlash(tr.VaultDir) != "/vault" || filepath.ToSlash(tr.DocsDir) != "/vault/ops-notes" || tr.MinInterval.Duration != 5*time.Minute {
		t.Errorf("defaults %+v", tr)
	}
	if strings.Join(tr.Order, ",") != "claudecode,claudeapi,webhook,mqtt" || tr.ClaudeAPI.Enabled || tr.ClaudeCode.Enabled {
		t.Errorf("order or enabled: %+v", tr)
	}
	if tr.ClaudeAPI.Model != "claude-opus-5-5" || !*tr.ClaudeAPI.Fallbacks || tr.ClaudeCode.Command != "/home/ops/bin/triage-run.sh --panopticon" {
		t.Errorf("target defaults %+v %+v", tr.ClaudeAPI, tr.ClaudeCode)
	}
	if tr.ClaudeCode.User != "triage" || tr.ClaudeCode.Port != 22 {
		t.Errorf("claudecode user and port defaults %+v", tr.ClaudeCode)
	}
}

func TestTriageValidation(t *testing.T) {
	cases := map[string]string{
		"triage:\n  claudeapi:\n    enabled: true\n":                                                                                      "environment variable ANTHROPIC_API_KEY is empty",
		"triage:\n  claudeapi:\n    enabled: true\n    api_key_env: K\n":                                                                  "tokens_per_issue and daily_cap_usd",
		"triage:\n  claudeapi:\n    enabled: true\n    api_key_env: K\n    tokens_per_issue: 1\n    daily_cap_usd: 1\n    effort: huge\n": "effort",
		"triage:\n  claudecode:\n    enabled: true\n    host: h\n":                                                                        "key_file and known_hosts",
		"triage:\n  order: [claudecode, claudecode]\n":                                                                                    "appears twice",
		"triage:\n  order: [gpt]\n":                                                                                                       "must be one of",
		"triage:\n  webhook:\n    enabled: true\n    url: ftp://x\n":                                                                      "http or https",
	}
	for body, want := range cases {
		if _, err := loadTriage(t, body, map[string]string{"K": "key"}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err %v, want %q", body, err, want)
		}
	}
	c, err := loadTriage(t, "triage:\n  claudeapi:\n    enabled: true\n    api_key_env: K\n    tokens_per_issue: 300000\n    daily_cap_usd: 5\n", map[string]string{"K": "key"})
	if err != nil || c.Triage.ClaudeAPI.APIKey != "key" {
		t.Errorf("valid api target: %v", err)
	}
}

func TestSmartReviewTaskDefaults(t *testing.T) {
	c, err := loadTriage(t, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if s := c.AI.Tasks.SmartReview; s.CapShare != 0.5 || s.Model == nil || *s.Model != "sonnet" {
		t.Errorf("defaults %+v", s)
	}
	c, err = loadTriage(t, "ai:\n  tasks:\n    smart-review:\n      cap_share: 0.25\n      model: sonnet\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	if s := c.AI.Tasks.SmartReview; s.CapShare != 0.25 || s.Model == nil || *s.Model != "sonnet" {
		t.Errorf("set values %+v", s)
	}
	c, err = loadTriage(t, "ai:\n  tasks:\n    smart-review:\n      model: \"\"\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	if s := c.AI.Tasks.SmartReview; s.Model == nil || *s.Model != "" {
		t.Errorf("explicit empty model %+v", s)
	}
	for _, v := range []string{"1.5", "-0.1"} {
		if _, err := loadTriage(t, "ai:\n  tasks:\n    smart-review:\n      cap_share: "+v+"\n", nil); err == nil || !strings.Contains(err.Error(), "cap_share") {
			t.Errorf("cap_share %s: err %v", v, err)
		}
	}
}
