package settings

import (
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/config"
)

// notRegistered lists config paths that are not settings, with the reason.
var notRegistered = map[string]string{
	"integrations.allow_networks": "old name of network.allow; the loader moves it (config.LoadFile)",
	"auth.session_key_env":        "accepted and ignored: sessions are kept in the database, so no key is needed",
}

// registryOnly are keys the registry carries before the config struct has a
// field for them; the loader gains the field when the key is wired.
var registryOnly = map[string]bool{}

var durationType = reflect.TypeOf(config.Duration{})

// walk returns every config path that is a setting: a scalar, a Duration, or
// a slice or map taken as one entry. Inline structs are flattened, fields
// tagged "-" are skipped.
func walk(t reflect.Type, prefix string, out *[]string) {
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("yaml")
		if tag == "-" {
			continue
		}
		name, opts, _ := strings.Cut(tag, ",")
		path := prefix
		if opts != "inline" {
			if name == "" {
				name = strings.ToLower(f.Name)
			}
			path = name
			if prefix != "" {
				path = prefix + "." + name
			}
		}
		ft := f.Type
		for ft.Kind() == reflect.Ptr {
			ft = ft.Elem()
		}
		switch {
		case ft == durationType:
			*out = append(*out, path)
		case ft.Kind() == reflect.Struct:
			walk(ft, path, out)
		default:
			*out = append(*out, path)
		}
	}
}

func configPaths() []string {
	var out []string
	walk(reflect.TypeOf(config.Config{}), "", &out)
	sort.Strings(out)
	return out
}

func TestEveryScalarRegistered(t *testing.T) {
	paths := configPaths()
	if len(paths) < 50 {
		t.Fatalf("walk found only %d paths: %v", len(paths), paths)
	}
	for _, p := range paths {
		_, ok := Lookup(p)
		reason, skipped := notRegistered[p]
		switch {
		case ok && skipped:
			t.Errorf("%s is registered and also in notRegistered", p)
		case !ok && !skipped:
			t.Errorf("%s is neither registered nor in notRegistered", p)
		case skipped && reason == "":
			t.Errorf("%s is in notRegistered without a reason", p)
		}
	}
	have := map[string]bool{}
	for _, p := range paths {
		have[p] = true
	}
	for p := range notRegistered {
		if !have[p] {
			t.Errorf("notRegistered names %s, which is not a config path", p)
		}
	}
}

func TestRegistryPathsExist(t *testing.T) {
	have := map[string]bool{}
	for _, p := range configPaths() {
		have[p] = true
	}
	for _, k := range Registry() {
		if !have[k.Path] && !registryOnly[k.Path] {
			t.Errorf("registry key %s has no config field", k.Path)
		}
	}
	for p := range registryOnly {
		if _, ok := Lookup(p); !ok {
			t.Errorf("%s is expected in the registry", p)
		}
		if have[p] {
			t.Errorf("%s now has a config field: remove it from registryOnly", p)
		}
	}
}

func TestRegistryWellFormed(t *testing.T) {
	sections := map[string]bool{}
	for _, s := range Sections {
		sections[s] = true
	}
	types := map[string]bool{"string": true, "int": true, "float": true, "bool": true, "duration": true,
		"enum": true, "secret": true, "strings": true, "list": true, "map": true}
	seen := map[string]bool{}
	for _, k := range Registry() {
		if seen[k.Path] {
			t.Errorf("%s registered twice", k.Path)
		}
		seen[k.Path] = true
		if !sections[k.Section] {
			t.Errorf("%s: section %q is not known", k.Path, k.Section)
		}
		if !types[k.Type] {
			t.Errorf("%s: type %q is not known", k.Path, k.Type)
		}
		if k.Label == "" {
			t.Errorf("%s: no label", k.Path)
		}
		if k.Min != nil && k.Max != nil && *k.Min > *k.Max {
			t.Errorf("%s: min above max", k.Path)
		}
		if k.Pattern != "" {
			if _, err := regexp.Compile(k.Pattern); err != nil {
				t.Errorf("%s: pattern: %v", k.Path, err)
			}
		}
		if (k.Type == "enum") != (len(k.Enum) > 0) {
			t.Errorf("%s: enum values and type enum go together", k.Path)
		}
		if k.Secret != (k.Type == "secret") {
			t.Errorf("%s: Secret flag and type secret go together", k.Path)
		}
		if k.Class == Bootstrap && k.Secret && k.Env == "" && !strings.HasSuffix(k.Path, "_env") {
			t.Errorf("%s: bootstrap secret needs an environment name", k.Path)
		}
	}
}

func TestEnvNameDefault(t *testing.T) {
	k, ok := Lookup("storage.retention.resolved_days")
	if !ok {
		t.Fatal("storage.retention.resolved_days not registered")
	}
	if got, want := EnvName(k), "PANOPTICON_STORAGE_RETENTION_RESOLVED_DAYS"; got != want {
		t.Errorf("EnvName = %q, want %q", got, want)
	}
}

func TestEnvNameFixedAndSecret(t *testing.T) {
	cases := map[string]string{
		"auth.mode":                        "PANOPTICON_AUTH_MODE",
		"auth.oidc.issuer":                 "PANOPTICON_OIDC_ISSUER",
		"auth.oidc.client_id":              "PANOPTICON_OIDC_CLIENT_ID",
		"auth.oidc.client_secret_env":      "PANOPTICON_OIDC_CLIENT_SECRET",
		"mqtt.password_env":                "PANOPTICON_MQTT_PASSWORD",
		"history.home_assistant.token_env": "PANOPTICON_HA_TOKEN",
	}
	for path, want := range cases {
		k, ok := Lookup(path)
		if !ok {
			t.Errorf("%s not registered", path)
			continue
		}
		if got := EnvName(k); got != want {
			t.Errorf("EnvName(%s) = %q, want %q", path, got, want)
		}
	}
	for _, k := range Registry() {
		if (k.Type == "list" || k.Type == "strings" || k.Type == "map") && EnvName(k) != "" {
			t.Errorf("%s: lists and maps have no environment form, got %q", k.Path, EnvName(k))
		}
	}
}

func TestBootstrapKeys(t *testing.T) {
	// auth.mode is hot: only its value none (sign-in off) is kept to the file
	// and the environment, and the saved value is refused.
	want := []string{"listen", "database", "mqtt.broker", "mqtt.username", "mqtt.client_id"}
	for _, p := range want {
		k, ok := Lookup(p)
		if !ok {
			t.Errorf("%s not registered", p)
			continue
		}
		if k.Class != Bootstrap {
			t.Errorf("%s: class %v, want Bootstrap", p, k.Class)
		}
	}
	n := 0
	for _, k := range Registry() {
		if k.Class == Bootstrap {
			n++
		}
	}
	if n != len(want) {
		t.Errorf("%d bootstrap keys, want exactly %d", n, len(want))
	}
}

func TestSecretKeysHaveNoDefault(t *testing.T) {
	n := 0
	for _, k := range Registry() {
		if !k.Secret {
			continue
		}
		n++
		if k.Default != nil {
			t.Errorf("%s: secret key has a default", k.Path)
		}
	}
	if n == 0 {
		t.Error("no secret keys registered")
	}
}

func TestNewRetentionKeys(t *testing.T) {
	for _, p := range []string{"storage.retention.notices_days", "storage.retention.mcp_audit_days",
		"storage.retention.spend_days", "storage.retention.settings_audit_days"} {
		k, ok := Lookup(p)
		if !ok {
			t.Errorf("%s is not in the registry", p)
			continue
		}
		if k.Class != Hot || k.Type != "int" || k.Default != 0 || k.Section != "data" || k.Min == nil || *k.Min != 0 {
			t.Errorf("%s: want int, default 0, min 0, section data: %+v", p, k)
		}
	}
}

func TestLookupMissing(t *testing.T) {
	if _, ok := Lookup("no.such.key"); ok {
		t.Error("Lookup found a key that does not exist")
	}
}

func TestSecretEnvNameIsFallbackVariable(t *testing.T) {
	k, ok := Lookup("mqtt.password_env")
	if !ok || !k.Secret {
		t.Fatalf("mqtt.password_env: %+v", k)
	}
	// The key's value is a variable name; EnvName is the fixed fallback
	// variable that holds the password itself, not an override of that name.
	if got := EnvName(k); got != "PANOPTICON_MQTT_PASSWORD" {
		t.Errorf("fallback variable = %q", got)
	}
	if k.Default != nil {
		t.Errorf("secret key has a default: %v", k.Default)
	}
}

// The sign-in keys are registered in their own section, hot, with the fixed
// variables of the sign-in design; the session key is not a setting.
func TestSignInKeys(t *testing.T) {
	want := map[string]string{
		"auth.mode":                   "PANOPTICON_AUTH_MODE",
		"auth.oidc.issuer":            "PANOPTICON_OIDC_ISSUER",
		"auth.oidc.client_id":         "PANOPTICON_OIDC_CLIENT_ID",
		"auth.oidc.client_secret_env": "PANOPTICON_OIDC_CLIENT_SECRET",
		"auth.oidc.redirect_url":      "",
		"auth.oidc.scopes":            "",
		"auth.oidc.allowed_groups":    "",
		"auth.oidc.admin_groups":      "",
		"auth.oidc.name":              "",
		"auth.session_ttl":            "",
		"auth.session_max":            "",
		"auth.trusted_proxies":        "",
	}
	for p, envName := range want {
		k, ok := Lookup(p)
		if !ok {
			t.Errorf("%s not registered", p)
			continue
		}
		if k.Section != "sign-in" || k.Class != Hot {
			t.Errorf("%s: section %q class %v, want sign-in, hot", p, k.Section, k.Class)
		}
		if envName != "" && EnvName(k) != envName {
			t.Errorf("%s: variable %q, want %q", p, EnvName(k), envName)
		}
	}
	if _, ok := Lookup("auth.session_key_env"); ok {
		t.Error("auth.session_key_env must not be a setting")
	}
	if k, _ := Lookup("auth.oidc.client_secret_env"); !k.Secret {
		t.Error("the client secret must be a secret key")
	}
}

func TestSmartReviewTaskKeys(t *testing.T) {
	k, ok := Lookup("ai.tasks.smart-review.cap_share")
	if !ok {
		t.Fatal("ai.tasks.smart-review.cap_share is not in the registry")
	}
	if k.Type != "float" || k.Class != Hot || k.Section != "ai-tasks" || k.Default != 0.5 ||
		k.Min == nil || *k.Min != 0 || k.Max == nil || *k.Max != 1 {
		t.Errorf("cap_share = %+v", k)
	}
	m, ok := Lookup("ai.tasks.smart-review.model")
	if !ok || m.Type != "string" || m.Class != Hot || m.Section != "ai-tasks" || m.Default != "sonnet" {
		t.Errorf("model = %+v (%v)", m, ok)
	}
}

// The loaded config and the registry agree: absent gives "sonnet", saved empty gives "".
func TestSmartReviewModelDefaultVsEmpty(t *testing.T) {
	k, _ := Lookup("ai.tasks.smart-review.model")
	var cfg config.Config
	if _, ok := readValue(&cfg, k); ok {
		t.Fatal("an absent model reads as set; the registry default would be hidden")
	}
	if err := writeValue(&cfg, k, ""); err != nil {
		t.Fatal(err)
	}
	if v, ok := readValue(&cfg, k); !ok || v != "" {
		t.Fatalf("explicit empty reads %v %v", v, ok)
	}
}

// The old history source keys are read only to move them into integrations;
// the order, retention and sampling stay on Settings.
func TestHistoryKeysDeprecated(t *testing.T) {
	for _, k := range Registry() {
		if k.Section != "history" {
			continue
		}
		old := strings.HasPrefix(k.Path, "history.home_assistant.") || strings.HasPrefix(k.Path, "history.openobserve.")
		if old != k.Deprecated || Shown(k) == old {
			t.Errorf("%s: deprecated %v shown %v", k.Path, k.Deprecated, Shown(k))
		}
	}
}

func TestGateKeysRegistered(t *testing.T) {
	want := []struct {
		path, section, typ string
		def                any
	}{
		{"gate.enabled", "ai-tasks", "bool", false},
		{"gate.paused_until", "ai-tasks", "string", ""},
		{"gate.kinds", "ai-tasks", "strings", []string{"raised", "worse", "reminder", "unfolded"}},
		{"gate.timeout", "ai-tasks", "duration", "2m30s"},
		{"gate.runner_deadline", "ai-tasks", "duration", "1m30s"},
		{"gate.batch_window", "ai-tasks", "duration", "30s"},
		{"gate.availability.batch_window", "ai-tasks", "duration", "0s"},
		{"gate.availability.timeout", "ai-tasks", "duration", "1m"},
		{"gate.max_runs_per_day", "ai-tasks", "int", 300},
		{"gate.max_hold", "ai-tasks", "duration", "72h"},
		{"gate.max_hold_critical", "ai-tasks", "duration", "12h"},
		{"gate.hold_alarm_per_hour", "ai-tasks", "int", 10},
		{"gate.instructions", "ai-tasks", "string", ""},
		{"gate.feedback_examples", "ai-tasks", "int", 20},
		{"gate.late_review.at", "ai-tasks", "string", "07:30"},
		{"gate.late_review.critical_every", "ai-tasks", "duration", "1h"},
		{"gate.summary.day", "ai-tasks", "int", 15},
		{"gate.summary.at", "ai-tasks", "string", "09:00"},
		{"gate.summary.channels", "ai-tasks", "strings", []string{}},
		{"gate.summary.send_empty", "ai-tasks", "bool", true},
		{"gate.bundle.related_max", "ai-tasks", "int", 20},
		{"gate.bundle.related_max_bytes", "ai-tasks", "int", 16384},
		{"ai.tasks.notify-gate.cap_share", "ai-tasks", "float", 0.2},
		{"ai.tasks.notify-gate.model", "ai-tasks", "string", "sonnet"},
		{"ai.tasks.notify-gate.max_bundle_bytes", "ai-tasks", "int", 40000},
		{"telegram.buttons", "channels", "bool", true},
		{"telegram.inbound", "channels", "enum", "poll"},
		{"telegram.allowed_user_ids", "channels", "strings", []string{}},
		{"telegram.button_ttl", "channels", "duration", "168h"},
		{"telegram.snooze_for", "channels", "duration", "24h"},
		{"storage.retention.gate_days", "data", "int", 400},
		{"storage.retention.check_results_days", "data", "int", 7},
		{"storage.retention.check_rollups_days", "data", "int", 400},
	}
	for _, w := range want {
		k, ok := Lookup(w.path)
		if !ok {
			t.Errorf("%s is not registered", w.path)
			continue
		}
		if k.Section != w.section || k.Type != w.typ || k.Class != Hot || !Shown(k) || !reflect.DeepEqual(k.Default, w.def) {
			t.Errorf("%s = section %s type %s class %v default %#v, want %s %s Hot %#v", w.path, k.Section, k.Type, k.Class, k.Default, w.section, w.typ, w.def)
		}
	}
	if k, _ := Lookup("gate.batch_window"); k.Min == nil || *k.Min != 1 {
		t.Errorf("gate.batch_window min %v, want 1 s (0 would read as the default)", k.Min)
	}
	if k, _ := Lookup("telegram.inbound"); !reflect.DeepEqual(k.Enum, []string{"poll"}) {
		t.Errorf("telegram.inbound enum %v, want only poll in phase 1", k.Enum)
	}
	for _, p := range []string{"gate.summary.weekly", "gate.summary.vault", "gate.recheck_after", "gate.cache_ttl", "telegram.webhook_secret_env"} {
		if _, ok := Lookup(p); ok {
			t.Errorf("%s is a later phase key and must not be registered", p)
		}
	}
}
