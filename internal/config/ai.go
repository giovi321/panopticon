package config

import (
	"fmt"
	"slices"
)

// AI holds the AI targets the config file declares. A target in the file is
// managed by the file: a target saved in the UI with the same id is hidden.
type AI struct {
	Targets []AITarget `yaml:"targets"`
	Tasks   AITasks    `yaml:"tasks"`
}

// AITasks holds the limits of each task. The old names triage.min_interval
// and triage.max_bundle_bytes are aliases of the triage ones.
type AITasks struct {
	Triage      AITriageTask      `yaml:"triage"`
	SmartReview AISmartReviewTask `yaml:"smart-review"`
	NotifyGate  AINotifyGateTask  `yaml:"notify-gate"`
}

// AISmartReviewTask is how the SMART review task spends its targets.
type AISmartReviewTask struct {
	// CapShare is the share (above 0, up to 1) of a target's daily
	// cap the task may spend; 0 in the file means the default, 0.5. A target
	// without a cap (for example an ssh-agent target whose runner reports no
	// cost) is not limited by it.
	CapShare float64 `yaml:"cap_share"`
	// Model is a model hint sent with each review. Absent in the file it is
	// "sonnet" after loading; an explicit empty string uses the target's own.
	Model *string `yaml:"model"`
}

// AITriageTask is what a triage run sees and how often it runs.
type AITriageTask struct {
	// MinInterval is the shortest time between two runs for one issue.
	MinInterval Duration `yaml:"min_interval"`
	// MaxBundleBytes caps the context bundle.
	MaxBundleBytes int `yaml:"max_bundle_bytes"`
}

// AITargetTypes are the kinds of target, in the order the UI offers them.
var AITargetTypes = []string{"ssh-agent", "anthropic", "openai", "openrouter", "ollama", "openai-compatible", "webhook", "mqtt"}

// AITarget is one target as the file and the saved items write it. Only the
// section that matches Type is used. A field named *_env holds a reference
// to a secret, never the secret.
type AITarget struct {
	ID          string     `yaml:"id"`
	Name        string     `yaml:"name,omitempty"`
	Type        string     `yaml:"type"`
	Enabled     bool       `yaml:"enabled,omitempty"`
	Timeout     Duration   `yaml:"timeout,omitempty"`
	DailyCapUSD float64    `yaml:"daily_cap_usd,omitempty"`
	Notes       string     `yaml:"notes,omitempty"`
	SSH         *AISSH     `yaml:"ssh,omitempty"`
	API         *AIAPI     `yaml:"api,omitempty"`
	Webhook     *AIWebhook `yaml:"webhook,omitempty"`
	MQTT        *AIMQTT    `yaml:"mqtt,omitempty"`
	// ManagedBy is "base" for a target of the base config (a config file
	// not imported yet, or the old triage block) and "ui" for a saved one;
	// the loader sets it.
	ManagedBy string `yaml:"-"`
}

// AISSH is the section of an ssh-agent target.
type AISSH struct {
	Host          string `yaml:"host,omitempty"`
	Port          int    `yaml:"port,omitempty"`
	User          string `yaml:"user,omitempty"`
	Command       string `yaml:"command,omitempty"`
	AgentLabel    string `yaml:"agent_label,omitempty"`
	ModelHint     string `yaml:"model_hint,omitempty"`
	KeyEnv        string `yaml:"key_env,omitempty"`
	KnownHostsEnv string `yaml:"known_hosts_env,omitempty"`
	PinnedHost    string `yaml:"pinned_host,omitempty"`
}

// AIAPI is the section of the API target types.
type AIAPI struct {
	Endpoint      string  `yaml:"endpoint,omitempty"`
	Model         string  `yaml:"model,omitempty"`
	KeyEnv        string  `yaml:"key_env,omitempty"`
	Effort        string  `yaml:"effort,omitempty"`
	TokensPerRun  int64   `yaml:"tokens_per_run,omitempty"`
	InUSDPerMTok  float64 `yaml:"in_usd_per_mtok,omitempty"`
	OutUSDPerMTok float64 `yaml:"out_usd_per_mtok,omitempty"`
	Tools         string  `yaml:"tools,omitempty"`
}

// AIWebhook is the section of a webhook target.
type AIWebhook struct {
	URL       string `yaml:"url,omitempty"`
	SecretEnv string `yaml:"secret_env,omitempty"`
}

// AIMQTT is the section of an mqtt target.
type AIMQTT struct {
	Prefix string `yaml:"prefix,omitempty"`
	// Broker is the id of an MQTT broker integration; empty is the default.
	Broker string `yaml:"broker,omitempty"`
}

// validate checks what can be checked on a target's shape: an id that is
// unique, a known type, and no section of another type. The rules that
// depend on the type's fields live with the typed target.
func (a AI) validate() error {
	seen := map[string]bool{}
	for i, t := range a.Targets {
		if t.ID == "" {
			return fmt.Errorf("ai.targets[%d]: id is required", i)
		}
		if seen[t.ID] {
			return fmt.Errorf("ai.targets[%s]: id appears twice", t.ID)
		}
		seen[t.ID] = true
		if !slices.Contains(AITargetTypes, t.Type) {
			return fmt.Errorf("ai.targets[%s].type %q: must be one of %v", t.ID, t.Type, AITargetTypes)
		}
	}
	return nil
}
