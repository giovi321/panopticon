package settings

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"

	"github.com/giovi321/panopticon/internal/sealing"
	"github.com/giovi321/panopticon/internal/store"
)

const noFieldKey = "storage.retention.notices_days"

// A registered key whose config field does not exist yet keeps its parsed value
// and source, and does not stop the start.
func TestKeyWithoutConfigField(t *testing.T) {
	f := loadFile(t, "")
	e, err := Resolve(f, envOf(map[string]string{"PANOPTICON_STORAGE_RETENTION_NOTICES_DAYS": "5"}), nil, nil)
	if err != nil {
		t.Fatalf("env: %v", err)
	}
	if v := e.Values[noFieldKey]; v.Source != "env" || v.Value != 5 {
		t.Errorf("env: %+v", v)
	}
	e, err = Resolve(f, envOf(nil), []store.StoredSetting{row(noFieldKey, "7"), row("network.allow", `["198.51.100.0/24"]`)}, nil)
	if err != nil {
		t.Fatalf("stored: %v", err)
	}
	if v := e.Values[noFieldKey]; v.Source != "db" || v.Value != 7 || v.UpdatedBy != "alex" {
		t.Errorf("stored: %+v", v)
	}
	if v := e.Values["network.allow"]; v.Source != "db" {
		t.Errorf("list key: %+v", v)
	}
	if v := e.Values["storage.retention.mcp_audit_days"]; v.Source != "default" || v.Value != 0 {
		t.Errorf("default: %+v", v)
	}
	next, err := Candidate(e, "data", map[string]json.RawMessage{noFieldKey: json.RawMessage(`9`)})
	if err != nil {
		t.Fatalf("candidate: %v", err)
	}
	if v := next.Values[noFieldKey]; v.Source != "db" || v.Value != 9 {
		t.Errorf("candidate: %+v", v)
	}
	if _, err := Candidate(e, "data", map[string]json.RawMessage{noFieldKey: json.RawMessage(`-1`)}); err == nil {
		t.Error("a negative value was accepted for a key without a field")
	}
}

// A JSON null is not a value.
func TestCandidateRejectsNull(t *testing.T) {
	f := loadFile(t, "")
	cur, err := Resolve(f, envOf(nil), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{retentionKey, "storage.snapshot.at", "probes.from_map", "stale_after", "network.allow"} {
		k, _ := Lookup(key)
		_, err := Candidate(cur, k.Section, map[string]json.RawMessage{key: json.RawMessage(`null`)})
		if err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("%s: null accepted or unnamed: %v", key, err)
		}
	}
}

// A nil value in a draft clears the stored value, validated as a whole with the
// other keys of the draft.
func TestCandidateClearsKey(t *testing.T) {
	f := loadFile(t, "")
	cur, err := Resolve(f, envOf(nil), []store.StoredSetting{row(retentionKey, "100"), row("storage.snapshot.keep", "3")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	next, err := Candidate(cur, "data", map[string]json.RawMessage{retentionKey: nil, "storage.snapshot.keep": json.RawMessage(`4`)})
	if err != nil {
		t.Fatal(err)
	}
	if v := next.Values[retentionKey]; v.Source != "default" || v.Value != 400 {
		t.Errorf("cleared key: %+v", v)
	}
	if v := next.Values["storage.snapshot.keep"]; v.Source != "db" || v.Value != 4 {
		t.Errorf("saved key: %+v", v)
	}
	want, err := Clear(cur, retentionKey)
	if err != nil {
		t.Fatal(err)
	}
	if got := want.Values[retentionKey]; got.Source != "default" || got.Value != 400 {
		t.Errorf("Clear: %+v", got)
	}
	// A clear of a key the environment sets removes the hidden row and is
	// allowed.
	f2 := loadFile(t, "")
	cur2, _ := Resolve(f2, envOf(map[string]string{"PANOPTICON_STORAGE_RETENTION_RESOLVED_DAYS": "200"}), []store.StoredSetting{row(retentionKey, "100")}, nil)
	n2, err := Candidate(cur2, "data", map[string]json.RawMessage{retentionKey: nil})
	if err != nil {
		t.Fatal(err)
	}
	if v := n2.Values[retentionKey]; v.Source != "env" || v.Overridden {
		t.Errorf("hidden row not cleared: %+v", v)
	}
}

func TestRejectsNonFinite(t *testing.T) {
	k, _ := Lookup("triage.claudeapi.daily_cap_usd")
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if err := check(k, v); err == nil {
			t.Errorf("%v accepted", v)
		}
	}
	f := loadFile(t, "")
	if _, err := Resolve(f, envOf(map[string]string{"PANOPTICON_TRIAGE_CLAUDEAPI_DAILY_CAP_USD": "NaN"}), nil, nil); err == nil {
		t.Error("NaN from the environment accepted")
	}
}

// A stored row that fails its checks does not stop the start: the key reads as
// default and carries the error text.
func TestBadStoredRowIsSkipped(t *testing.T) {
	f := loadFile(t, "")
	e, err := Resolve(f, envOf(nil), []store.StoredSetting{row(retentionKey, `"x"`), row("storage.snapshot.keep", "3"), row("storage.snapshot.at", `null`)}, nil)
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}
	v := e.Values[retentionKey]
	if v.Source != "default" || v.Value != 400 || !strings.Contains(v.Error, retentionKey) || v.Overridden {
		t.Errorf("bad row: %+v", v)
	}
	if e.Values["storage.snapshot.keep"].Source != "db" {
		t.Errorf("a good row was dropped with the bad one")
	}
	if e.Values["storage.snapshot.at"].Error == "" {
		t.Errorf("null row not reported")
	}
	if got := e.BadRows(); len(got) != 2 || got[0] != "storage.retention.resolved_days" {
		t.Errorf("BadRows = %v", got)
	}
}

// The loader treats a zero for some keys as unset and applies the default; the
// report says so instead of claiming a stored value.
func TestStoredZeroTreatedAsUnset(t *testing.T) {
	f := loadFile(t, "")
	e, err := Resolve(f, envOf(nil), []store.StoredSetting{row("triage.min_interval", `"0s"`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	v := e.Values["triage.min_interval"]
	if v.Source != "default" || v.Value != "5m0s" || v.Error == "" {
		t.Errorf("%+v", v)
	}
	if e.Config.Triage.MinInterval.Duration.String() != "5m0s" {
		t.Errorf("config = %v", e.Config.Triage.MinInterval)
	}
}

// A draft that breaks a cross-field rule is refused whole: the valid key next
// to it is not applied either.
func TestCandidateCrossFieldRefusesWhole(t *testing.T) {
	f := loadFile(t, "channels:\n  - {id: bus, type: mqtt}\n")
	cur, err := Resolve(f, envOf(nil), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Candidate(cur, "maintenance", map[string]json.RawMessage{
		"maintenance.paging_channels": json.RawMessage(`["bus"]`),
		"maintenance.switch_for":      json.RawMessage(`"3h"`),
	})
	if err == nil || !strings.Contains(err.Error(), "maintenance.paging_channels") {
		t.Fatalf("err = %v", err)
	}
	if cur.Values["maintenance.switch_for"].Source != "default" || len(cur.rows) != 0 {
		t.Fatalf("current settings changed: %+v", cur.Values["maintenance.switch_for"])
	}
}

// A secret key whose fixed variable is set is loaded from it, before the
// variable a base config names.
func TestFixedSecretVariableIsLoaded(t *testing.T) {
	f := loadFile(t, "mqtt: {broker: 'tcp://host1:1883', username: u, password_env: PW}\n")
	e, err := Resolve(f, envOf(map[string]string{"PANOPTICON_MQTT_PASSWORD": "from-fixed"}), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if e.Config.MQTT.Password != "from-fixed" {
		t.Errorf("password = %q", e.Config.MQTT.Password)
	}
	e, err = Resolve(f, envOf(map[string]string{"PW": "from-file-var", "PANOPTICON_MQTT_PASSWORD": "from-fixed"}), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if e.Config.MQTT.Password != "from-fixed" {
		t.Errorf("the fixed variable must win: %q", e.Config.MQTT.Password)
	}
	// Not in the file: the fixed variable fills the field.
	f2 := loadFile(t, "")
	e, err = Resolve(f2, envOf(map[string]string{"PANOPTICON_TRIAGE_WEBHOOK_SECRET": "s"}), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if v := e.Values["triage.webhook.secret_env"]; v.Source != "env" || v.Value != "PANOPTICON_TRIAGE_WEBHOOK_SECRET" {
		t.Errorf("%+v", v)
	}
}

type fakeSecrets map[string]string

func (f fakeSecrets) open(name string) (string, bool, error) {
	v, ok := f[name]
	if !ok {
		return "", false, nil
	}
	switch v {
	case "!wrong-key":
		return "", true, sealing.ErrWrongKey
	case "!no-key":
		return "", true, sealing.ErrNoKey
	case "!damaged":
		return "", true, sealing.ErrCorrupt
	}
	return v, true, nil
}

const secretKey = "triage.webhook.secret_env"

// The three secret sources, in order: the fixed variable, the stored secret,
// the variable a base config names (a config file not imported yet).
func TestSecretSourceOrder(t *testing.T) {
	file := "mqtt: {broker: 'tcp://host1:1883', username: u, password_env: PW}\n"
	f := loadFile(t, file)
	stored := fakeSecrets{"mqtt.password_env": "from-table"}.open
	cases := []struct {
		name string
		env  map[string]string
		want string
		src  string
	}{
		{"fixed variable first", map[string]string{"PW": "from-file-var", "PANOPTICON_MQTT_PASSWORD": "from-fixed"}, "from-fixed", "env"},
		{"stored secret second", map[string]string{"PW": "from-file-var"}, "from-table", "db"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e, err := Resolve(f, envOf(c.env), nil, stored)
			if err != nil {
				t.Fatal(err)
			}
			if e.Config.MQTT.Password != c.want {
				t.Fatalf("password = %q, want %q", e.Config.MQTT.Password, c.want)
			}
			if got := e.Values["mqtt.password_env"].Source; got != c.src {
				t.Fatalf("source = %q, want %q", got, c.src)
			}
		})
	}
	// The base's variable last.
	e, err := Resolve(f, envOf(map[string]string{"PW": "from-file-var"}), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if e.Config.MQTT.Password != "from-file-var" || e.Values["mqtt.password_env"].Source != "default" {
		t.Errorf("base variable: %q %+v", e.Config.MQTT.Password, e.Values["mqtt.password_env"])
	}
	// Not in the base: the source says where it came from.
	f2 := loadFile(t, "")
	e, err = Resolve(f2, envOf(nil), nil, fakeSecrets{secretKey: "s3"}.open)
	if err != nil {
		t.Fatal(err)
	}
	v := e.Values[secretKey]
	if v.Source != "db" || v.Unreadable || v.Value != "" {
		t.Errorf("stored: %+v", v)
	}
	e, err = Resolve(f2, envOf(map[string]string{"PANOPTICON_TRIAGE_WEBHOOK_SECRET": "s"}), nil, fakeSecrets{secretKey: "s3"}.open)
	if err != nil {
		t.Fatal(err)
	}
	if v := e.Values[secretKey]; v.Source != "env" {
		t.Errorf("fixed beats stored: %+v", v)
	}
	e, err = Resolve(f2, envOf(nil), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if v := e.Values[secretKey]; v.Source != "default" {
		t.Errorf("none: %+v", v)
	}
}

// A secret sealed with another key reads as unset and unreadable; start goes on.
func TestStoredSecretWithOtherKeyIsUnreadable(t *testing.T) {
	f := loadFile(t, "")
	e, err := Resolve(f, envOf(nil), nil, fakeSecrets{secretKey: "!wrong-key"}.open)
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}
	if v := e.Values[secretKey]; !v.Unreadable || v.Value != "" {
		t.Errorf("%+v", v)
	}
}

// The stored secret reaches the loader: an enabled webhook starts on it.
func TestStoredSecretIsLoaded(t *testing.T) {
	f := loadFile(t, "triage: {webhook: {enabled: true, url: 'https://host1.example.net/hook', secret_env: WH}}\n")
	e, err := Resolve(f, envOf(nil), nil, fakeSecrets{secretKey: "webhook-secret"}.open)
	if err != nil {
		t.Fatal(err)
	}
	if e.Config.Triage.Webhook.Secret != "webhook-secret" {
		t.Fatalf("secret = %q", e.Config.Triage.Webhook.Secret)
	}
	if _, err := Resolve(f, envOf(nil), nil, nil); err == nil {
		t.Fatal("an unset variable must still fail the loader without a stored secret")
	}
}

func TestBootstrapEnvFirst(t *testing.T) {
	f := loadFile(t, "")
	c, err := ApplyBootstrapEnv(f, envOf(map[string]string{"PANOPTICON_DATABASE": "/data/p.db", "PANOPTICON_LISTEN": "127.0.0.1:9"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Database != "/data/p.db" || c.Listen != "127.0.0.1:9" {
		t.Fatalf("%q %q", c.Database, c.Listen)
	}
	if f.Database == "/data/p.db" {
		t.Fatal("the input changed")
	}
	if _, err := ApplyBootstrapEnv(f, envOf(map[string]string{"PANOPTICON_LISTEN": ""})); err != nil {
		t.Fatal(err)
	}
}

func TestSaveLockSerialises(t *testing.T) {
	f := loadFile(t, "")
	e, _ := Resolve(f, envOf(nil), nil, nil)
	live := NewLive(&e)
	var wg sync.WaitGroup
	for i := 1; i <= 20; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			live.Lock()
			defer live.Unlock()
			cur := live.Get()
			next, err := Candidate(*cur, "data", map[string]json.RawMessage{
				fmt.Sprintf("storage.retention.%s", []string{"notices_days", "mcp_audit_days", "spend_days", "settings_audit_days"}[n%4]): json.RawMessage(fmt.Sprint(n)),
			})
			if err != nil {
				t.Error(err)
				return
			}
			live.Swap(&next, []string{"data"})
		}(i)
	}
	wg.Wait()
	got := 0
	for _, k := range []string{"notices_days", "mcp_audit_days", "spend_days", "settings_audit_days"} {
		if live.Get().Values["storage.retention."+k].Source == "db" {
			got++
		}
	}
	if got != 4 {
		t.Fatalf("a concurrent save was lost: %d of 4 keys kept", got)
	}
}

// The file load and the resolve see the same environment: a file that relies
// on the fixed variable or on a stored secret starts.
func TestStartWithOneEnvironment(t *testing.T) {
	e, err := startFrom(t, "mqtt: {broker: 'tcp://host1:1883', username: u}\n", map[string]string{"PANOPTICON_MQTT_PASSWORD": "pw"}, nil, nil)
	if err != nil {
		t.Fatalf("fixed variable: %v", err)
	}
	if e.Config.MQTT.Password != "pw" || e.Values["mqtt.password_env"].Source != "env" {
		t.Errorf("fixed variable: %q %+v", e.Config.MQTT.Password, e.Values["mqtt.password_env"])
	}
	webhook := "triage: {webhook: {enabled: true, url: 'https://host1.example.net/hook', secret_env: WH}}\n"
	e, err = startFrom(t, webhook, nil, nil, fakeSecrets{secretKey: "stored"}.open)
	if err != nil {
		t.Fatalf("stored secret: %v", err)
	}
	if e.Config.Triage.Webhook.Secret != "stored" {
		t.Errorf("stored secret = %q", e.Config.Triage.Webhook.Secret)
	}
	if _, err := startFrom(t, webhook, nil, nil, nil); err == nil {
		t.Error("no secret anywhere must still fail the start")
	}
}

// The name the loader reads a stored secret under is never shown.
func TestStoredSecretNameNotShown(t *testing.T) {
	_, err := startFrom(t, "mqtt: {broker: 'tcp://host1:1883', username: u}\n", nil, nil, fakeSecrets{"mqtt.password_env": ""}.open)
	if err == nil || strings.Contains(err.Error(), secretPrefix) || !strings.Contains(err.Error(), "stored secret mqtt.password_env") {
		t.Errorf("start: %v", err)
	}
	e, err := startFrom(t, "", nil, nil, fakeSecrets{secretKey: ""}.open)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Candidate(e, "ai-targets", map[string]json.RawMessage{
		"triage.webhook.enabled": json.RawMessage(`true`),
		"triage.webhook.url":     json.RawMessage(`"https://host1.example.net/hook"`),
	})
	if err == nil || strings.Contains(err.Error(), secretPrefix) || !strings.Contains(err.Error(), "stored secret "+secretKey) {
		t.Errorf("save: %v", err)
	}
}

// A restart-class secret changed in the table stays out of the running config
// until the restart, whatever is saved in between.
func TestRestartSecretIsFrozen(t *testing.T) {
	table := fakeSecrets{"mqtt.password_env": "one"}
	e, err := startFrom(t, "mqtt: {broker: 'tcp://host1:1883', username: u}\n", nil, nil, table.open)
	if err != nil {
		t.Fatal(err)
	}
	if e.Config.MQTT.Password != "one" {
		t.Fatalf("start = %q", e.Config.MQTT.Password)
	}
	table["mqtt.password_env"] = "two"
	next, err := Candidate(e, "data", map[string]json.RawMessage{"storage.snapshot.keep": json.RawMessage(`30`)})
	if err != nil {
		t.Fatal(err)
	}
	if next.Config.MQTT.Password != "one" {
		t.Errorf("a later save moved the new secret in: %q", next.Config.MQTT.Password)
	}
	if !next.Values["mqtt.password_env"].RestartPending {
		t.Error("changed secret not restart pending")
	}
	r, err := Refresh(next, "mqtt.password_env")
	if err != nil {
		t.Fatal(err)
	}
	if r.Config.MQTT.Password != "one" || !r.Values["mqtt.password_env"].RestartPending {
		t.Errorf("after refresh: %q %+v", r.Config.MQTT.Password, r.Values["mqtt.password_env"])
	}
}

// A feature the file switches on whose only secret is a stored secret that
// cannot be opened fails the start, and the error names the stored secret, the
// cause and the way out.
func TestUnreadableStoredSecretIsNamedAtStart(t *testing.T) {
	hook := "url: 'https://host1.example.net/hook'"
	cases := []struct {
		name, file, key, secret, want string
	}{
		{"webhook without a variable", "triage: {webhook: {enabled: true, " + hook + "}}\n", secretKey, "!wrong-key",
			"stored secret triage.webhook.secret_env cannot be read: it was stored with another PANOPTICON_SECRETS_KEY. Start with the old key, or set PANOPTICON_TRIAGE_WEBHOOK_SECRET"},
		{"mqtt user", "mqtt: {broker: 'tcp://host1:1883', username: u}\n", "mqtt.password_env", "!wrong-key",
			"stored secret mqtt.password_env cannot be read: it was stored with another PANOPTICON_SECRETS_KEY"},
		{"named variable unset", "triage: {webhook: {enabled: true, " + hook + ", secret_env: WH}}\n", secretKey, "!wrong-key",
			"stored secret triage.webhook.secret_env cannot be read"},
		{"no key", "mqtt: {broker: 'tcp://host1:1883', username: u}\n", "mqtt.password_env", "!no-key",
			"stored secret mqtt.password_env cannot be read: PANOPTICON_SECRETS_KEY is not set or not usable"},
		{"damaged", "mqtt: {broker: 'tcp://host1:1883', username: u}\n", "mqtt.password_env", "!damaged",
			"stored secret mqtt.password_env cannot be read: it is damaged"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := startFrom(t, c.file, nil, nil, fakeSecrets{c.key: c.secret}.open)
			if err == nil {
				t.Fatal("start succeeded")
			}
			if !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "sealing:") {
				t.Errorf("err = %v", err)
			}
		})
	}
	// An error that has nothing to do with the secret does not mention it.
	_, err := startFrom(t, "digest: {timezone: Nowhere/Never}\n", nil, nil, fakeSecrets{secretKey: "!wrong-key"}.open)
	if err == nil || strings.Contains(err.Error(), "stored secret") {
		t.Errorf("unrelated error: %v", err)
	}
}
