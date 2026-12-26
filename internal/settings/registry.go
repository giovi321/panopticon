// Package settings holds the registry of every Panopticon setting. The
// registry is the one table the loader, the config API schema and the
// Settings screen read.
package settings

import "strings"

// Class says when a changed value takes effect.
type Class int

const (
	// Bootstrap keys come from the environment only.
	Bootstrap Class = iota
	// Restart keys are stored in the database and read at the next start.
	Restart
	// Hot keys take effect within seconds of saving.
	Hot
)

// Key is one setting. Path is the dotted path of the setting (the YAML path
// of the export).
// Type is one of string, int, float, bool, duration, enum, secret, strings
// (a list of plain values), list (a list of objects, handled as rows of
// their own) and map. Min and Max bound int and float values, and durations
// in seconds. Default is nil when the setting has none, or when the loader
// derives it from another setting. A secret key is the *_env field: its
// settings value is the name of a variable, never the secret; the secret
// itself lives in the environment or in the `secrets` store. Env is a fixed
// variable name that replaces the one derived from Path. For a secret key
// it is the fallback variable that holds the secret, consulted after the
// variable the file names; it does not override that name.
type Key struct {
	Path, Section, Label, Type string
	Class                      Class
	Secret                     bool
	Env                        string
	Min, Max                   *float64
	Pattern                    string
	Default                    any
	Enum                       []string
	// Deprecated keys are read only to move their values elsewhere (the
	// old mqtt.* keys, now MQTT broker integrations, and the old
	// history.home_assistant.* and history.openobserve.* keys, now history
	// sources served by integrations); Hidden keys are set
	// through their own endpoint. Neither is served to the Settings screen
	// or copied from the file into the database.
	Deprecated, Hidden bool
}

// Sections, in the order of the Settings screen.
var Sections = []string{
	"general", "sign-in", "maintenance", "data", "channels", "vault", "probes",
	"history", "integrations", "ai-targets", "ai-tasks", "network",
}

// Registry returns every key. The slice is a copy.
func Registry() []Key { return append([]Key(nil), keys...) }

// Lookup returns the key at path.
func Lookup(path string) (Key, bool) {
	k, ok := byPath[path]
	return k, ok
}

// EnvName returns the environment variable that sets k: the fixed name when
// the registry has one, else PANOPTICON_ plus the path in upper case with
// dots as underscores. Lists and maps have no environment form and give "".
//
// For a secret key the result is not an override of the key's value (which
// is a variable name). It is the fixed fallback variable that holds the
// secret itself, consulted after the variable the file names and before the
// `secrets` store. A secret's trailing _env is dropped (mqtt.password_env
// gives PANOPTICON_MQTT_PASSWORD).
func EnvName(k Key) string {
	switch k.Type {
	case "list", "strings", "map":
		return ""
	}
	if k.Env != "" {
		return k.Env
	}
	p := k.Path
	if k.Secret {
		p = strings.TrimSuffix(p, "_env")
	}
	return "PANOPTICON_" + strings.ToUpper(strings.NewReplacer(".", "_").Replace(p))
}

func num(v float64) *float64 { return &v }

var byPath = func() map[string]Key {
	m := make(map[string]Key, len(keys))
	for _, k := range keys {
		m[k.Path] = k
	}
	return m
}()

// k builds a key; the options adjust it.
func k(path, section, label, typ string, class Class, opts ...func(*Key)) Key {
	key := Key{Path: path, Section: section, Label: label, Type: typ, Class: class}
	for _, o := range opts {
		o(&key)
	}
	return key
}

func def(v any) func(*Key)          { return func(k *Key) { k.Default = v } }
func rng(lo, hi float64) func(*Key) { return func(k *Key) { k.Min, k.Max = num(lo), num(hi) } }
func atLeast(lo float64) func(*Key) { return func(k *Key) { k.Min = num(lo) } }
func env(name string) func(*Key)    { return func(k *Key) { k.Env = name } }
func pat(p string) func(*Key)       { return func(k *Key) { k.Pattern = p } }
func enum(v ...string) func(*Key)   { return func(k *Key) { k.Enum = v } }

// secret marks a *_env key. Its value is a variable name, never the secret.
func secret(k *Key) { k.Secret = true }

func deprecated(k *Key) { k.Deprecated = true }
func hidden(k *Key)     { k.Hidden = true }

// Shown reports whether the Settings screen offers k.
func Shown(k Key) bool { return !k.Deprecated && !k.Hidden }

const (
	hhmm = `^([01][0-9]|2[0-3]):[0-5][0-9]$`
	hurl = `^https?://[^/\s]+`
)

var keys = []Key{
	// general
	k("listen", "general", "Listen address", "string", Bootstrap, def("127.0.0.1:8080")),
	k("database", "general", "Database path", "string", Bootstrap, def("panopticon.db")),
	k("stale_after", "general", "Stale after", "duration", Restart, def("5m"), atLeast(1)),
	k("settle_window", "general", "Settle window", "duration", Restart, def("3m"), atLeast(0)),
	k("boot_grace", "general", "Boot grace", "duration", Restart, def("5m"), atLeast(0)),
	k("public_url", "general", "Public URL", "string", Restart, pat(hurl)),

	// The old broker keys: read at start to create the first MQTT broker
	// integration, ignored once one exists.
	k("mqtt.broker", "general", "MQTT broker", "string", Bootstrap, deprecated),
	k("mqtt.username", "general", "MQTT user name", "string", Bootstrap, deprecated),
	k("mqtt.password_env", "general", "MQTT password", "secret", Restart, secret, deprecated),
	k("mqtt.client_id", "general", "MQTT client id", "string", Bootstrap, def("panopticon"), deprecated),
	k("mqtt.server_status.base_topic", "general", "Agent base topic", "string", Restart, def("server-status"), deprecated),
	k("mqtt.server_status.discovery_prefix", "general", "Home Assistant discovery prefix", "string", Restart, def("homeassistant"), deprecated),
	k("mqtt.server_status.shutdown_grace", "general", "Shutdown grace", "duration", Restart, def("10m"), atLeast(0), deprecated),
	// The default MQTT broker integration, set with PUT /api/brokers/default.
	k("mqtt.default_broker", "general", "Default MQTT broker", "string", Hot, def(""), hidden),

	k("auth.basic.users", "general", "Basic auth users", "list", Restart),

	// sign-in. auth.mode none is accepted from the file or the environment
	// only (it switches sign-in off, and only on a loopback address); every
	// other value and every other key here is hot: the authenticator reads
	// them again when the section changes. auth.session_key_env is not a
	// setting: the file may still name it, and it is ignored.
	k("auth.mode", "sign-in", "Sign-in method", "enum", Hot, enum("local", "oidc", "both", "none"), env("PANOPTICON_AUTH_MODE")),
	k("auth.oidc.issuer", "sign-in", "OIDC issuer", "string", Hot, pat(hurl), env("PANOPTICON_OIDC_ISSUER")),
	k("auth.oidc.client_id", "sign-in", "OIDC client id", "string", Hot, env("PANOPTICON_OIDC_CLIENT_ID")),
	k("auth.oidc.client_secret_env", "sign-in", "OIDC client secret", "secret", Hot, secret, env("PANOPTICON_OIDC_CLIENT_SECRET")),
	k("auth.oidc.redirect_url", "sign-in", "OIDC redirect URL", "string", Hot, pat(hurl)),
	k("auth.oidc.scopes", "sign-in", "OIDC scopes", "strings", Hot),
	k("auth.oidc.allowed_groups", "sign-in", "OIDC allowed groups", "strings", Hot),
	k("auth.oidc.admin_groups", "sign-in", "OIDC administrator groups", "strings", Hot),
	k("auth.oidc.name", "sign-in", "Provider name on the sign-in page", "string", Hot),
	k("auth.session_ttl", "sign-in", "Session idle lifetime", "duration", Hot, def("12h"), atLeast(60)),
	k("auth.session_max", "sign-in", "Session absolute lifetime", "duration", Hot, def("720h"), atLeast(60)),
	k("auth.trusted_proxies", "sign-in", "Trusted proxies", "strings", Hot),

	k("ingest.senders", "general", "Ingest senders", "list", Hot),

	// maintenance
	k("maintenance.paging_channels", "maintenance", "Paging channels", "strings", Hot),
	k("maintenance.switch_for", "maintenance", "Maintenance switch duration", "duration", Hot, def("2h"), atLeast(60)),
	k("digest.timezone", "maintenance", "Digest time zone", "string", Hot),

	// data
	k("storage.retention.resolved_days", "data", "Keep resolved issues for (days)", "int", Hot, def(400), atLeast(0)),
	k("storage.retention.notices_days", "data", "Keep notices for (days)", "int", Hot, def(0), atLeast(0)),
	k("storage.retention.mcp_audit_days", "data", "Keep MCP activity for (days)", "int", Hot, def(0), atLeast(0)),
	k("storage.retention.spend_days", "data", "Keep AI spend for (days)", "int", Hot, def(0), atLeast(0)),
	k("storage.retention.settings_audit_days", "data", "Keep settings activity for (days)", "int", Hot, def(0), atLeast(0)),
	k("storage.retention.auth_events_days", "data", "Keep sign-in events for (days)", "int", Hot, def(365), atLeast(0)),
	k("storage.retention.sessions_days", "data", "Keep ended sessions for (days)", "int", Hot, def(7), atLeast(0)),
	k("storage.retention.smart_payload_days", "data", "Keep SMART report payloads for (days)", "int", Hot, def(730), atLeast(0)),
	k("storage.retention.gate_days", "data", "Keep notification gate decisions for (days)", "int", Hot, def(400), atLeast(0)),
	k("storage.retention.check_results_days", "data", "Keep check results for (days)", "int", Hot, def(7), atLeast(0)),
	k("storage.retention.check_rollups_days", "data", "Keep check history for (days)", "int", Hot, def(400), atLeast(0)),
	k("storage.snapshot.keep", "data", "Snapshots to keep", "int", Hot, def(7), atLeast(0)),
	k("storage.snapshot.at", "data", "Snapshot and retention time", "string", Hot, def("03:30"), pat(hhmm)),
	k("storage.snapshot.dir", "data", "Snapshot folder", "string", Hot),

	// channels
	k("channels", "channels", "Channels", "list", Hot),
	// Telegram inline buttons, shared by every Telegram channel. No buttons
	// are sent while no user id is allowed.
	k("telegram.buttons", "channels", "Telegram buttons", "bool", Hot, def(true)),
	k("telegram.inbound", "channels", "Telegram button presses arrive by", "enum", Hot, def("poll"), enum("poll")),
	k("telegram.allowed_user_ids", "channels", "Telegram user ids allowed to press", "strings", Hot, def([]string{})),
	k("telegram.button_ttl", "channels", "Page buttons work for", "duration", Hot, def("168h"), atLeast(60)),
	k("telegram.snooze_for", "channels", "Snooze button length", "duration", Hot, def("24h"), atLeast(60)),

	// vault and outbox
	k("vault.issues_dir", "vault", "Issue notes folder", "string", Restart),
	k("vault.poll_every", "vault", "Read notes back every", "duration", Hot, def("1m"), atLeast(1)),
	k("vault.timezone", "vault", "Vault time zone", "string", Restart, def("UTC")),
	k("vault.grace", "vault", "Note grace", "duration", Hot, def("10m"), rng(60, 86400)),
	k("vault.note_link", "vault", "Note link template", "string", Restart),
	k("outbox.backoff_base", "vault", "Retry backoff, first", "duration", Hot, def("30s"), atLeast(1)),
	k("outbox.backoff_max", "vault", "Retry backoff, longest", "duration", Hot, def("30m"), atLeast(1)),
	k("outbox.max_attempts", "vault", "Delivery attempts", "int", Hot, def(20), atLeast(1)),

	// probes
	k("probes.from_map", "probes", "Probe map nodes", "bool", Hot, def(false)),
	k("probes.from_map_port", "probes", "Map probe port", "int", Hot, def(22), rng(1, 65535)),
	k("probes.defaults.interval", "probes", "Default interval", "duration", Hot, def("1m"), atLeast(5)),
	k("probes.defaults.timeout", "probes", "Default timeout", "duration", Hot, def("5s"), atLeast(1)),
	k("probes.defaults.down_after", "probes", "Down after failures", "int", Hot, def(2), atLeast(1)),
	k("probes.defaults.back_after", "probes", "Up after successes", "int", Hot, def(2), atLeast(1)),
	k("probes.concurrency", "probes", "Concurrent probes", "int", Restart, def(16), atLeast(1)),
	k("probes.checks", "probes", "Probe checks", "list", Hot),
	k("probes.groups", "probes", "Probe groups", "list", Hot),

	// history
	k("history.retention", "history", "Own history retention", "duration", Hot, def("168h"), atLeast(0)),
	k("history.sample_every", "history", "Sample at least every", "duration", Hot, def("5m"), atLeast(10)),
	k("history.sources", "history", "Source order", "strings", Hot, def([]string{"home_assistant", "own"})),
	k("history.home_assistant.url", "history", "Home Assistant URL", "string", Hot, pat(hurl), deprecated),
	k("history.home_assistant.token_env", "history", "Home Assistant token", "secret", Hot, secret, env("PANOPTICON_HA_TOKEN"), deprecated),
	k("history.home_assistant.timeout", "history", "Home Assistant timeout", "duration", Hot, def("10s"), atLeast(1), deprecated),
	k("history.home_assistant.registry_refresh", "history", "Home Assistant registry refresh", "duration", Hot, def("10m"), atLeast(60), deprecated),
	k("history.openobserve.url", "history", "OpenObserve URL", "string", Hot, pat(hurl), deprecated),
	k("history.openobserve.org", "history", "OpenObserve organisation", "string", Hot, def("default"), deprecated),
	k("history.openobserve.stream", "history", "OpenObserve stream", "string", Hot, deprecated),
	k("history.openobserve.user", "history", "OpenObserve user", "string", Hot, deprecated),
	k("history.openobserve.password_env", "history", "OpenObserve password", "secret", Hot, secret, deprecated),
	k("history.openobserve.token_env", "history", "OpenObserve token", "secret", Hot, secret, deprecated),
	k("history.openobserve.step", "history", "OpenObserve query step", "duration", Hot, def("1m"), atLeast(1), deprecated),
	k("history.openobserve.timeout", "history", "OpenObserve timeout", "duration", Hot, def("15s"), atLeast(1), deprecated),
	k("history.openobserve.map", "history", "OpenObserve key map", "list", Hot, deprecated),

	// integrations
	k("integrations.secrets_dir", "integrations", "Secrets folder", "string", Restart),
	k("integrations.instances", "integrations", "Integration instances", "list", Restart),

	// ai-targets: the four fixed triage targets, until targets are rows
	k("triage.claudecode.enabled", "ai-targets", "Claude Code on", "bool", Hot, def(false)),
	k("triage.claudecode.host", "ai-targets", "Claude Code host", "string", Hot),
	k("triage.claudecode.port", "ai-targets", "Claude Code SSH port", "int", Hot, def(22), rng(1, 65535)),
	k("triage.claudecode.user", "ai-targets", "Claude Code SSH user", "string", Hot, def("triage")),
	k("triage.claudecode.key_file", "ai-targets", "Claude Code key file", "string", Hot),
	k("triage.claudecode.known_hosts", "ai-targets", "Claude Code known_hosts line", "string", Hot),
	k("triage.claudecode.command", "ai-targets", "Claude Code command", "string", Hot, def("/home/ops/bin/triage-run.sh --panopticon")),
	k("triage.claudecode.model", "ai-targets", "Claude Code model", "enum", Hot, def("opus"), enum("sonnet", "opus")),
	k("triage.claudecode.timeout", "ai-targets", "Claude Code timeout", "duration", Hot, def("5m30s"), atLeast(1)),
	k("triage.claudecode.daily_cap_usd", "ai-targets", "Claude Code daily cap (USD)", "float", Hot, def(0.0), atLeast(0)),

	k("triage.claudeapi.enabled", "ai-targets", "Claude API on", "bool", Hot, def(false)),
	k("triage.claudeapi.api_key_env", "ai-targets", "Claude API key", "secret", Hot, secret, env("ANTHROPIC_API_KEY")),
	k("triage.claudeapi.base_url", "ai-targets", "Claude API base URL", "string", Hot, pat(hurl)),
	k("triage.claudeapi.model", "ai-targets", "Claude API model", "string", Hot, def("claude-opus-5-5")),
	k("triage.claudeapi.effort", "ai-targets", "Claude API effort", "enum", Hot, def("high"), enum("low", "medium", "high", "xhigh", "max")),
	k("triage.claudeapi.timeout", "ai-targets", "Claude API timeout", "duration", Hot, def("10m"), atLeast(1)),
	k("triage.claudeapi.tokens_per_issue", "ai-targets", "Claude API tokens per issue", "int", Hot, atLeast(1)),
	k("triage.claudeapi.daily_cap_usd", "ai-targets", "Claude API daily cap (USD)", "float", Hot, atLeast(0)),
	k("triage.claudeapi.input_usd_per_mtok", "ai-targets", "Claude API input price (USD per million tokens)", "float", Hot, def(4.0), atLeast(0)),
	k("triage.claudeapi.output_usd_per_mtok", "ai-targets", "Claude API output price (USD per million tokens)", "float", Hot, def(20.0), atLeast(0)),
	k("triage.claudeapi.fallbacks", "ai-targets", "Claude API refusal fallback", "bool", Hot, def(true)),

	k("triage.webhook.enabled", "ai-targets", "Webhook on", "bool", Hot, def(false)),
	k("triage.webhook.url", "ai-targets", "Webhook URL", "string", Hot, pat(hurl)),
	k("triage.webhook.secret_env", "ai-targets", "Webhook signing secret", "secret", Hot, secret),
	k("triage.webhook.timeout", "ai-targets", "Webhook timeout", "duration", Hot, def("1m"), atLeast(1)),

	k("triage.mqtt.enabled", "ai-targets", "MQTT target on", "bool", Hot, def(false)),
	k("triage.mqtt.prefix", "ai-targets", "MQTT target topic prefix", "string", Hot, def("homelab/triage")),
	k("triage.mqtt.broker", "ai-targets", "MQTT target broker", "string", Hot, def("")),
	k("triage.mqtt.timeout", "ai-targets", "MQTT target timeout", "duration", Hot, def("10m"), atLeast(1)),

	k("ai.targets", "ai-targets", "AI targets", "list", Hot),

	// ai-tasks: what a triage run sees and the order of the targets
	k("triage.order", "ai-tasks", "Target order", "strings", Hot, def([]string{"claudecode", "claudeapi", "webhook", "mqtt"})),
	k("triage.min_interval", "ai-tasks", "Shortest time between runs of one issue", "duration", Hot, def("5m"), atLeast(0)),
	k("triage.max_bundle_bytes", "ai-tasks", "Context bundle limit (bytes)", "int", Hot, def(120000), atLeast(8000)),
	k("ai.tasks.triage.min_interval", "ai-tasks", "Shortest time between runs of one issue", "duration", Hot, def("5m"), atLeast(0)),
	k("ai.tasks.triage.max_bundle_bytes", "ai-tasks", "Context bundle limit (bytes)", "int", Hot, def(120000), atLeast(8000)),
	// Applies to any target with a daily cap; a target without one (for example an ssh-agent target whose runner reports no cost) is not limited by it.
	k("ai.tasks.smart-review.cap_share", "ai-tasks", "Share of a target's daily cap (targets with a cap)", "float", Hot, def(0.5), rng(0, 1)),
	k("ai.tasks.smart-review.model", "ai-tasks", "Model hint for coding agents (empty: the target's own)", "string", Hot, def("sonnet")),
	// The notify-gate task and the notification gate.
	k("ai.tasks.notify-gate.cap_share", "ai-tasks", "Share of a target's daily cap (targets with a cap)", "float", Hot, def(0.2), rng(0, 1)),
	k("ai.tasks.notify-gate.model", "ai-tasks", "Model hint for coding agents (empty: the target's own)", "string", Hot, def("sonnet")),
	k("ai.tasks.notify-gate.max_bundle_bytes", "ai-tasks", "Decision bundle limit (bytes)", "int", Hot, def(40000), atLeast(4000)),
	k("gate.enabled", "ai-tasks", "Notification gate on", "bool", Hot, def(false)),
	k("gate.paused_until", "ai-tasks", "Paused until (RFC 3339, empty: not paused)", "string", Hot, def("")),
	k("gate.kinds", "ai-tasks", "Judged event kinds", "strings", Hot, def([]string{"raised", "worse", "reminder", "unfolded"})),
	k("gate.timeout", "ai-tasks", "Send anyway after", "duration", Hot, def("2m30s"), atLeast(1)),
	k("gate.runner_deadline", "ai-tasks", "Runner deadline", "duration", Hot, def("1m30s"), atLeast(15)),
	k("gate.batch_window", "ai-tasks", "Batch window", "duration", Hot, def("30s"), atLeast(1)),
	k("gate.availability.batch_window", "ai-tasks", "Batch window, availability rules", "duration", Hot, def("0s"), atLeast(0)),
	k("gate.availability.timeout", "ai-tasks", "Send anyway after, availability rules", "duration", Hot, def("1m"), atLeast(30)),
	k("gate.max_runs_per_day", "ai-tasks", "AI runs per day (UTC)", "int", Hot, def(300), atLeast(1)),
	k("gate.max_hold", "ai-tasks", "Page a held issue still open after", "duration", Hot, def("72h"), atLeast(3600)),
	k("gate.max_hold_critical", "ai-tasks", "Page a held critical issue still open after", "duration", Hot, def("12h"), atLeast(3600)),
	k("gate.hold_alarm_per_hour", "ai-tasks", "Alarm above this many holds per hour", "int", Hot, def(10), atLeast(1)),
	k("gate.instructions", "ai-tasks", "Owner instructions for the gate", "string", Hot, def("")),
	k("gate.feedback_examples", "ai-tasks", "Past verdicts shown to the gate", "int", Hot, def(20), rng(0, 100)),
	k("gate.late_review.at", "ai-tasks", "Late review time", "string", Hot, def("07:30"), pat(hhmm)),
	k("gate.late_review.critical_every", "ai-tasks", "Late review of critical holds every (0s: off)", "duration", Hot, def("1h"), atLeast(0)),
	k("gate.summary.day", "ai-tasks", "Summary day of the month", "int", Hot, def(15), rng(1, 31)),
	k("gate.summary.at", "ai-tasks", "Summary time", "string", Hot, def("09:00"), pat(hhmm)),
	k("gate.summary.channels", "ai-tasks", "Summary channels (empty: paging channels)", "strings", Hot, def([]string{})),
	k("gate.summary.send_empty", "ai-tasks", "Send the summary when nothing was held", "bool", Hot, def(true)),
	// The burst cap applies with the gate off too.
	k("gate.burst.max_pages", "ai-tasks", "Pages per rule and node in the window (0: off)", "int", Hot, def(1), rng(0, 50)),
	k("gate.burst.window", "ai-tasks", "Burst window", "duration", Hot, def("15m"), rng(60, 86400)),
	k("gate.bundle.related_max", "ai-tasks", "Related issues shown to the gate", "int", Hot, def(20), rng(0, 100)),
	k("gate.bundle.related_max_bytes", "ai-tasks", "Related issues, byte limit", "int", Hot, def(16384), rng(1024, 65536)),
	// The flood guard applies with the gate off too.
	k("gate.flood.max_per_hour", "ai-tasks", "Pages per channel per hour (0: off)", "int", Hot, def(10), rng(0, 1000)),
	k("triage.vault_dir", "ai-tasks", "Vault folder", "string", Restart),
	k("triage.docs_dir", "ai-tasks", "Docs folder", "string", Restart),
	k("triage.issues_dir", "ai-tasks", "Issue notes folder", "string", Restart),

	// network
	k("network.allow", "network", "Outbound allowlist", "strings", Hot),
}
