// Package ai holds the AI targets: where the model-backed tasks run. A target
// is a typed row (an SSH-reached coding agent, a model API, a webhook or an
// MQTT topic); a task lists the targets it tries, in order.
package ai

import (
	"slices"
	"time"

	"github.com/giovi321/panopticon/internal/config"
)

// Target types.
const (
	TypeSSHAgent         = "ssh-agent"
	TypeAnthropic        = "anthropic"
	TypeOpenAI           = "openai"
	TypeOpenRouter       = "openrouter"
	TypeOllama           = "ollama"
	TypeOpenAICompatible = "openai-compatible"
	TypeWebhook          = "webhook"
	TypeMQTT             = "mqtt"
)

// Tasks.
const (
	TaskTriage      = "triage"
	TaskSmartReview = "smart-review"
	// TaskNotifyGate is the notification gate's decision on paging events.
	TaskNotifyGate = "notify-gate"
)

// Types lists the target types.
var Types = slices.Clone(config.AITargetTypes)

// TargetConfig is one target. Only the section that matches Type is set. A
// field named *Ref holds a reference to a secret, never the secret.
type TargetConfig struct {
	ID, Name, Type string
	Enabled        bool
	Timeout        time.Duration
	// DailyCapUSD bounds the spend of the target per UTC day, summed over
	// its tasks; 0 is no cap.
	DailyCapUSD float64
	Notes       string
	// ManagedBy is ManagedBase for a target of the base config (a config
	// file the start could not import yet, or the old triage block) and "ui"
	// for one saved in Settings.
	ManagedBy string

	SSH     *SSHConfig
	API     *APIConfig
	Webhook *WebhookConfig
	MQTT    *MQTTConfig
}

// SSHConfig reaches a coding agent through a forced command on a host.
type SSHConfig struct {
	Host string
	Port int
	User string
	// Command is the command line sent over SSH; the session id is appended.
	Command string
	// AgentLabel names the agent in notes and in the issue thread.
	AgentLabel string
	// ModelHint is passed to the runner in the payload.
	ModelHint string
	// KeyRef refers to the private key.
	KeyRef string
	// KnownHostsRef refers to a known_hosts file; PinnedHostKey is the host
	// key line pinned in the UI, or a file holding the keys (file:PATH or an
	// absolute path, read at build time). One of them is needed.
	KnownHostsRef, PinnedHostKey string
}

// APIConfig calls a model API.
type APIConfig struct {
	// Endpoint is empty for the provider's own address.
	Endpoint, Model string
	// KeyRef refers to the API key.
	KeyRef string
	Effort string
	// TokensPerRun bounds the tokens of one run; 0 is the provider default.
	TokensPerRun int64
	// Prices in USD per million tokens.
	InUSDPerMTok, OutUSDPerMTok float64
	// Tools is off, read (the default) or read-write.
	Tools string
}

// WebhookConfig posts the payload to a URL.
type WebhookConfig struct {
	URL string
	// SecretRef refers to the HMAC signing secret.
	SecretRef string
}

// MQTTConfig publishes the payload under a topic prefix.
type MQTTConfig struct {
	Prefix string
	// Broker is the MQTT broker integration the target uses; empty is the
	// default broker.
	Broker string
}

// TasksAccept reports whether a task can use a target of targetType. An
// unknown task or type is refused. smart-review and notify-gate need an
// answer in the call, so a webhook or an MQTT target cannot be added to them.
func TasksAccept(task, targetType string) bool {
	if !slices.Contains(Types, targetType) {
		return false
	}
	switch task {
	case TaskTriage:
		return true
	case TaskSmartReview, TaskNotifyGate:
		return targetType != TypeWebhook && targetType != TypeMQTT
	}
	return false
}

// FromFile turns a target of the config file or a saved item into the typed
// target; managedBy says where it came from.
func FromFile(t config.AITarget, managedBy string) TargetConfig {
	out := TargetConfig{
		ID: t.ID, Name: t.Name, Type: t.Type, Enabled: t.Enabled,
		Timeout: t.Timeout.Duration, DailyCapUSD: t.DailyCapUSD, Notes: t.Notes, ManagedBy: managedBy,
	}
	if s := t.SSH; s != nil {
		out.SSH = &SSHConfig{Host: s.Host, Port: s.Port, User: s.User, Command: s.Command, AgentLabel: s.AgentLabel,
			ModelHint: s.ModelHint, KeyRef: s.KeyEnv, KnownHostsRef: s.KnownHostsEnv, PinnedHostKey: s.PinnedHost}
	}
	if a := t.API; a != nil {
		out.API = &APIConfig{Endpoint: a.Endpoint, Model: a.Model, KeyRef: a.KeyEnv, Effort: a.Effort, TokensPerRun: a.TokensPerRun,
			InUSDPerMTok: a.InUSDPerMTok, OutUSDPerMTok: a.OutUSDPerMTok, Tools: a.Tools}
	}
	if w := t.Webhook; w != nil {
		out.Webhook = &WebhookConfig{URL: w.URL, SecretRef: w.SecretEnv}
	}
	if m := t.MQTT; m != nil {
		out.MQTT = &MQTTConfig{Prefix: m.Prefix, Broker: m.Broker}
	}
	return out
}

// ToFile is the inverse of FromFile.
func (t TargetConfig) ToFile() config.AITarget {
	out := config.AITarget{
		ID: t.ID, Name: t.Name, Type: t.Type, Enabled: t.Enabled,
		Timeout: config.Duration{Duration: t.Timeout}, DailyCapUSD: t.DailyCapUSD, Notes: t.Notes,
	}
	if s := t.SSH; s != nil {
		out.SSH = &config.AISSH{Host: s.Host, Port: s.Port, User: s.User, Command: s.Command, AgentLabel: s.AgentLabel,
			ModelHint: s.ModelHint, KeyEnv: s.KeyRef, KnownHostsEnv: s.KnownHostsRef, PinnedHost: s.PinnedHostKey}
	}
	if a := t.API; a != nil {
		out.API = &config.AIAPI{Endpoint: a.Endpoint, Model: a.Model, KeyEnv: a.KeyRef, Effort: a.Effort, TokensPerRun: a.TokensPerRun,
			InUSDPerMTok: a.InUSDPerMTok, OutUSDPerMTok: a.OutUSDPerMTok, Tools: a.Tools}
	}
	if w := t.Webhook; w != nil {
		out.Webhook = &config.AIWebhook{URL: w.URL, SecretEnv: w.SecretRef}
	}
	if m := t.MQTT; m != nil {
		out.MQTT = &config.AIMQTT{Prefix: m.Prefix, Broker: m.Broker}
	}
	return out
}
