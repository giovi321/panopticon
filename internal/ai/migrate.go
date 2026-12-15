package ai

import (
	"strings"

	"github.com/giovi321/panopticon/internal/config"
)

// ManagedBase marks a target of the base config: a config file the start
// could not import yet, or the old triage block. Its key and host key
// references may name any variable or path.
const ManagedBase = "base"

// Ids of the targets that come from the old triage block.
const (
	LegacyClaudeCode = "claudecode"
	LegacyClaudeAPI  = "claudeapi"
	LegacyWebhook    = "webhook"
	LegacyMQTT       = "mqtt"
)

// FromLegacy turns the old triage block into targets and task lists. A block
// the file declares becomes a file-managed target with its old id (claudecode
// as an ssh-agent, claudeapi as an anthropic target), disabled when the block
// says enabled: false, so the spend recorded under that id carries on. The
// task list for triage follows triage.order, keeping the targets that exist;
// without a declared order it is the fixed order of the old targets (claudecode, claudeapi, webhook, mqtt).
func FromLegacy(t config.Triage) ([]TargetConfig, map[string][]string) {
	var out []TargetConfig
	have := map[string]bool{}
	add := func(x TargetConfig) {
		x.ManagedBy = ManagedBase
		out = append(out, x)
		have[x.ID] = true
	}
	if t.Has(LegacyClaudeCode) {
		c := t.ClaudeCode
		add(TargetConfig{
			ID: LegacyClaudeCode, Name: "Claude Code", Type: TypeSSHAgent, Enabled: c.Enabled,
			Timeout: c.Timeout.Duration, DailyCapUSD: c.DailyCapUSD,
			SSH: &SSHConfig{Host: c.Host, Port: c.Port, User: c.User, Command: c.Command, AgentLabel: "Claude Code",
				ModelHint: c.Model, KeyRef: refFile(c.KeyFile), PinnedHostKey: strings.TrimSpace(c.KnownHosts)},
		})
	}
	if t.Has(LegacyClaudeAPI) {
		c := t.ClaudeAPI
		add(TargetConfig{
			ID: LegacyClaudeAPI, Name: "Claude API", Type: TypeAnthropic, Enabled: c.Enabled,
			Timeout: c.Timeout.Duration, DailyCapUSD: c.DailyCapUSD,
			API: &APIConfig{Endpoint: c.BaseURL, Model: c.Model, KeyRef: refEnv(c.APIKeyEnv), Effort: c.Effort,
				TokensPerRun: c.TokensPerIssue, InUSDPerMTok: c.InputUSDPerMTok, OutUSDPerMTok: c.OutputUSDPerMTok, Tools: "read"},
		})
	}
	if t.Has(LegacyWebhook) {
		c := t.Webhook
		add(TargetConfig{
			ID: LegacyWebhook, Name: "Webhook", Type: TypeWebhook, Enabled: c.Enabled, Timeout: c.Timeout.Duration,
			Webhook: &WebhookConfig{URL: c.URL, SecretRef: refEnv(c.SecretEnv)},
		})
	}
	if t.Has(LegacyMQTT) {
		c := t.MQTT
		add(TargetConfig{
			ID: LegacyMQTT, Name: "MQTT", Type: TypeMQTT, Enabled: c.Enabled, Timeout: c.Timeout.Duration,
			MQTT: &MQTTConfig{Prefix: c.Prefix, Broker: c.Broker},
		})
	}
	names := t.Order
	if len(names) == 0 {
		names = config.TargetNames
	}
	var order []string
	for _, id := range names {
		if have[id] {
			order = append(order, id)
		}
	}
	tasks := map[string][]string{}
	if len(order) > 0 {
		tasks[TaskTriage] = order
	}
	return out, tasks
}

func refEnv(name string) string {
	if name == "" {
		return ""
	}
	return "env:" + name
}

func refFile(path string) string {
	if path == "" {
		return ""
	}
	return "file:" + path
}
