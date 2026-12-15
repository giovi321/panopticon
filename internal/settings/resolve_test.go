package settings

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/sealing"
	"github.com/giovi321/panopticon/internal/store"
)

const retentionKey = "storage.retention.resolved_days"

// loadFile is a base config read from YAML: the config file a start could
// not import yet reads this way.
func loadFile(t *testing.T, body string) config.Config {
	t.Helper()
	c, _ := loadWithSources(t, body)
	return c
}

func loadWithSources(t *testing.T, body string) (config.Config, config.Sources) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte("auth: {mode: none}\n"+body), 0o600); err != nil {
		t.Fatal(err)
	}
	c, src, err := config.LoadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return c, src
}

// startFrom loads the file and resolves it the way the binary starts, with
// one environment for both steps.
func startFrom(t *testing.T, body string, env map[string]string, rows []store.StoredSetting, open Opener) (Effective, error) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte("auth: {mode: none}\n"+body), 0o600); err != nil {
		t.Fatal(err)
	}
	f, _, err := config.LoadFile(p)
	if err != nil {
		return Effective{}, err
	}
	return Resolve(f, envOf(env), rows, open)
}

func row(key, json string) store.StoredSetting {
	return store.StoredSetting{Key: key, Value: []byte(json), UpdatedAt: time.Date(2026, 12, 11, 14, 2, 0, 0, time.UTC), UpdatedBy: "alex"}
}

func envOf(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

// Precedence without a config file: environment, then database, then
// default. A config file not imported yet is the base: its values read as
// default and a stored value beats them.
func TestPrecedence(t *testing.T) {
	envName := "PANOPTICON_STORAGE_RETENTION_RESOLVED_DAYS"
	cases := []struct {
		name   string
		base   string // YAML of a base config; empty is config.Default
		env    map[string]string
		rows   []store.StoredSetting
		source string
		want   int
	}{
		{"default", "", nil, nil, "default", 400},
		{"db beats default", "", nil, []store.StoredSetting{row(retentionKey, "100")}, "db", 100},
		{"env beats db", "", map[string]string{envName: "300"}, []store.StoredSetting{row(retentionKey, "100")}, "env", 300},
		{"base reads as default", "storage: {retention: {resolved_days: 200}}\n", nil, nil, "default", 200},
		{"db beats base", "storage: {retention: {resolved_days: 200}}\n", nil, []store.StoredSetting{row(retentionKey, "100")}, "db", 100},
		{"env beats base and db", "storage: {retention: {resolved_days: 200}}\n", map[string]string{envName: "300"}, []store.StoredSetting{row(retentionKey, "100")}, "env", 300},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := config.Default()
			if c.base != "" {
				f = loadFile(t, c.base)
			}
			e, err := Resolve(f, envOf(c.env), c.rows, nil)
			if err != nil {
				t.Fatal(err)
			}
			r := e.Values[retentionKey]
			if r.Source != c.source || r.Value != c.want || *e.Config.Storage.Retention.ResolvedDays != c.want {
				t.Fatalf("source %q value %v config %d, want %s %d", r.Source, r.Value, *e.Config.Storage.Retention.ResolvedDays, c.source, c.want)
			}
			if r.EnvName != envName {
				t.Errorf("EnvName = %q", r.EnvName)
			}
			if c.source == "db" && (r.UpdatedBy != "alex" || r.UpdatedAt == "") {
				t.Errorf("db row metadata lost: %+v", r)
			}
			if r.Overridden != (c.source == "env" && len(c.rows) > 0) {
				t.Errorf("Overridden = %v", r.Overridden)
			}
		})
	}
}

// Valid per key, invalid across fields.
func TestCandidateCrossField(t *testing.T) {
	f := loadFile(t, "channels:\n  - {id: bus, type: mqtt}\n  - {id: tg, type: telegram, enabled: false, settings: {chat_id: '1', token_env: TG}}\n")
	cur, err := Resolve(f, envOf(map[string]string{"TG": "x"}), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Candidate(cur, "maintenance", map[string]json.RawMessage{"maintenance.paging_channels": json.RawMessage(`["bus"]`)})
	if err == nil || !strings.Contains(err.Error(), "maintenance.paging_channels") {
		t.Fatalf("err = %v", err)
	}
	next, err := Candidate(cur, "maintenance", map[string]json.RawMessage{"maintenance.paging_channels": json.RawMessage(`["tg"]`)})
	if err != nil {
		t.Fatal(err)
	}
	if got := next.Config.Maintenance.PagingChannels; len(got) != 1 || got[0] != "tg" {
		t.Fatalf("paging channels = %v", got)
	}
	if v := next.Values["maintenance.paging_channels"]; v.Source != "db" {
		t.Fatalf("source = %q", v.Source)
	}
	if len(cur.Config.Maintenance.PagingChannels) != 0 {
		t.Fatal("Candidate changed the current config")
	}
}

// A key the environment sets is refused; one the base sets can be saved.
func TestCandidateRefusesEnvKey(t *testing.T) {
	f := loadFile(t, "maintenance: {switch_for: 1h}\n")
	cur, err := Resolve(f, envOf(map[string]string{"PANOPTICON_DIGEST_TIMEZONE": "UTC"}), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Candidate(cur, "maintenance", map[string]json.RawMessage{
		"maintenance.switch_for": json.RawMessage(`"3h"`),
		"digest.timezone":        json.RawMessage(`"Europe/Zurich"`),
	})
	var ne ErrNotEditable
	if !errors.As(err, &ne) {
		t.Fatalf("err = %v", err)
	}
	if len(ne.Keys) != 1 || ne.Keys[0] != "digest.timezone" {
		t.Fatalf("keys = %v", ne.Keys)
	}
}

func TestCandidateRejectsBadValues(t *testing.T) {
	f := loadFile(t, "")
	cur, err := Resolve(f, envOf(nil), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for key, v := range map[string]string{
		"storage.retention.resolved_days": `-1`,
		"storage.snapshot.at":             `"25:00"`,
		"vault.grace":                     `"5s"`,
		"probes.from_map":                 `"yes"`,
		"no.such.key":                     `1`,
	} {
		sec := "data"
		if k, ok := Lookup(key); ok {
			sec = k.Section
		}
		if _, err := Candidate(cur, sec, map[string]json.RawMessage{key: json.RawMessage(v)}); err == nil {
			t.Errorf("%s = %s accepted", key, v)
		}
	}
	if _, err := Candidate(cur, "vault", map[string]json.RawMessage{retentionKey: json.RawMessage(`5`)}); err == nil {
		t.Error("a key outside its section accepted")
	}
}

func TestRestartPending(t *testing.T) {
	f := loadFile(t, "")
	cur, err := Resolve(f, envOf(nil), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	next, err := Candidate(cur, "probes", map[string]json.RawMessage{"probes.concurrency": json.RawMessage(`32`)})
	if err != nil {
		t.Fatal(err)
	}
	v := next.Values["probes.concurrency"]
	if !v.RestartPending || v.Value != 32 || v.Source != "db" {
		t.Fatalf("%+v", v)
	}
	if next.Config.Probes.Concurrency != 16 {
		t.Fatalf("a restart key reached the running config: %d", next.Config.Probes.Concurrency)
	}
	if cur.Values["probes.concurrency"].RestartPending {
		t.Fatal("Candidate changed the current values")
	}
	// A second save keeps the first one pending.
	again, err := Candidate(next, "data", map[string]json.RawMessage{retentionKey: json.RawMessage(`50`)})
	if err != nil {
		t.Fatal(err)
	}
	if !again.Values["probes.concurrency"].RestartPending || again.Config.Probes.Concurrency != 16 {
		t.Fatal("pending flag lost on a later save")
	}
	if *again.Config.Storage.Retention.ResolvedDays != 50 {
		t.Fatal("a hot key did not apply")
	}
	// Saving the running value back clears the flag.
	back, err := Candidate(again, "probes", map[string]json.RawMessage{"probes.concurrency": json.RawMessage(`16`)})
	if err != nil {
		t.Fatal(err)
	}
	if back.Values["probes.concurrency"].RestartPending {
		t.Fatal("flag stays after the value returns to the running one")
	}
	// The next start reads the stored value and nothing is pending.
	started, err := Resolve(f, envOf(nil), []store.StoredSetting{row("probes.concurrency", "32")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if started.Values["probes.concurrency"].RestartPending || started.Config.Probes.Concurrency != 32 {
		t.Fatalf("%+v %d", started.Values["probes.concurrency"], started.Config.Probes.Concurrency)
	}
}

func TestDerivedValuesFollowStoredBase(t *testing.T) {
	f := loadFile(t, "")
	e, err := Resolve(f, envOf(nil), []store.StoredSetting{row("vault.timezone", `"UTC"`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if e.Config.Digest.Timezone != "UTC" {
		t.Fatalf("digest time zone = %q, want the stored vault zone", e.Config.Digest.Timezone)
	}
}

func TestDBKeys(t *testing.T) {
	f := loadFile(t, "")
	e, err := Resolve(f, envOf(map[string]string{"PANOPTICON_MAINTENANCE_SWITCH_FOR": "1h"}), []store.StoredSetting{row(retentionKey, "10"), row("maintenance.switch_for", `"3h"`), row("stacklight", `{}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := e.DBKeys(); len(got) != 1 || got[0] != retentionKey {
		t.Fatalf("DBKeys = %v", got)
	}
}

func TestResolveReportsBadEnvValue(t *testing.T) {
	f := loadFile(t, "")
	_, err := Resolve(f, envOf(map[string]string{"PANOPTICON_PROBES_FROM_MAP_PORT": "99999"}), nil, nil)
	if err == nil || !strings.Contains(err.Error(), "PANOPTICON_PROBES_FROM_MAP_PORT") {
		t.Fatalf("err = %v", err)
	}
}

func TestSubscribeNotified(t *testing.T) {
	f := loadFile(t, "")
	e, err := Resolve(f, envOf(nil), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	live := NewLive(&e)
	data, vault := live.Subscribe("data"), live.Subscribe("vault")
	next, err := Candidate(e, "data", map[string]json.RawMessage{retentionKey: json.RawMessage(`50`)})
	if err != nil {
		t.Fatal(err)
	}
	live.Swap(&next, []string{"data"})
	select {
	case <-data:
	case <-time.After(100 * time.Millisecond):
		t.Fatal("data subscriber not notified")
	}
	select {
	case <-vault:
		t.Fatal("vault subscriber notified")
	case <-time.After(50 * time.Millisecond):
	}
	if got := *live.Get().Config.Storage.Retention.ResolvedDays; got != 50 {
		t.Fatalf("Get after Swap: %d", got)
	}
	// Two swaps before a read coalesce into one notice, and a slow reader never blocks Swap.
	live.Swap(&next, []string{"data"})
	live.Swap(&next, []string{"data"})
	<-data
	select {
	case <-data:
		t.Fatal("notices did not coalesce")
	default:
	}
}

func TestClearFallsBack(t *testing.T) {
	f := loadFile(t, "")
	rows := []store.StoredSetting{row("storage.snapshot.keep", "3"), row(retentionKey, "100")}
	env := envOf(map[string]string{"PANOPTICON_STORAGE_RETENTION_RESOLVED_DAYS": "200"})
	e, err := Resolve(f, env, rows, nil)
	if err != nil {
		t.Fatal(err)
	}
	if e.Values["storage.snapshot.keep"].Source != "db" || !e.Values[retentionKey].Overridden {
		t.Fatalf("setup: %+v %+v", e.Values["storage.snapshot.keep"], e.Values[retentionKey])
	}
	n, err := Clear(e, "storage.snapshot.keep", retentionKey)
	if err != nil {
		t.Fatal(err)
	}
	if v := n.Values["storage.snapshot.keep"]; v.Source != "default" || v.Value != 7 {
		t.Errorf("cleared db key: %+v", v)
	}
	if v := n.Values[retentionKey]; v.Source != "env" || v.Overridden {
		t.Errorf("cleared overridden key: %+v", v)
	}
	if len(n.DBKeys()) != 0 {
		t.Errorf("db keys: %v", n.DBKeys())
	}
}

// A stored row that breaks a check across keys does not stop the start: the
// row is dropped and its key carries the loader's message. Here the webhook
// was switched on in the page, and its stored secret was sealed with a key the
// process no longer has.
func TestStoredRowNeedingUnreadableSecretIsDropped(t *testing.T) {
	rows := []store.StoredSetting{
		row("triage.webhook.enabled", "true"),
		row("triage.webhook.url", `"https://host1.example.net/hook"`),
		row("storage.snapshot.keep", "3"),
	}
	e, err := startFrom(t, "", nil, rows, fakeSecrets{secretKey: "!wrong-key"}.open)
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}
	if e.Config.Triage.Webhook.Enabled {
		t.Error("the webhook runs without its secret")
	}
	v := e.Values["triage.webhook.enabled"]
	if v.Source != "default" || v.Value != false || !strings.Contains(v.Error, "triage.webhook") || v.UpdatedBy != "" {
		t.Errorf("dropped row: %+v", v)
	}
	for _, k := range []string{"triage.webhook.url", "storage.snapshot.keep"} {
		if e.Values[k].Source != "db" || e.Values[k].Error != "" {
			t.Errorf("%s dropped with the failing row: %+v", k, e.Values[k])
		}
	}
	if !e.Values[secretKey].Unreadable {
		t.Errorf("secret: %+v", e.Values[secretKey])
	}
	if got := e.BadRows(); len(got) != 1 || got[0] != "triage.webhook.enabled" {
		t.Errorf("BadRows = %v", got)
	}
	// Other saves go on; the mark stays on the dropped key.
	next, err := Candidate(e, "data", map[string]json.RawMessage{"storage.snapshot.keep": json.RawMessage(`4`)})
	if err != nil {
		t.Fatalf("unrelated save: %v", err)
	}
	if next.Values["triage.webhook.enabled"].Error == "" {
		t.Error("mark lost on a later save")
	}
	// Saving the same value again is refused with the loader's message.
	_, err = Candidate(e, "ai-targets", map[string]json.RawMessage{"triage.webhook.enabled": json.RawMessage(`true`)})
	if err == nil || !strings.Contains(err.Error(), "triage.webhook") {
		t.Errorf("save of the failing value: %v", err)
	}
	// Clearing the dropped key removes the mark.
	cleared, err := Clear(e, "triage.webhook.enabled")
	if err != nil {
		t.Fatal(err)
	}
	if v := cleared.Values["triage.webhook.enabled"]; v.Error != "" || v.Source != "default" {
		t.Errorf("after clear: %+v", v)
	}
}

// A stored paging channel the file no longer has does not stop the start.
func TestStoredRowNamingRemovedChannelIsDropped(t *testing.T) {
	rows := []store.StoredSetting{
		row("maintenance.paging_channels", `["tg"]`),
		row("maintenance.switch_for", `"3h"`),
	}
	file := "channels:\n  - {id: bus, type: mqtt}\n"
	e, err := startFrom(t, file, nil, rows, nil)
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}
	v := e.Values["maintenance.paging_channels"]
	if v.Source != "default" || !strings.Contains(v.Error, `no channel "tg"`) {
		t.Errorf("dropped row: %+v", v)
	}
	if len(e.Config.Maintenance.PagingChannels) != 0 {
		t.Errorf("config = %v", e.Config.Maintenance.PagingChannels)
	}
	if v := e.Values["maintenance.switch_for"]; v.Source != "db" || e.Config.Maintenance.SwitchFor.Duration != 3*time.Hour {
		t.Errorf("good row: %+v", v)
	}
	// A page save of the same value is still refused whole.
	_, err = Candidate(e, "maintenance", map[string]json.RawMessage{
		"maintenance.paging_channels": json.RawMessage(`["tg"]`),
		"maintenance.switch_for":      json.RawMessage(`"4h"`),
	})
	if err == nil || !strings.Contains(err.Error(), "maintenance.paging_channels") {
		t.Errorf("save: %v", err)
	}
}

// A config the file and the environment break still fails the start, stored
// rows or not.
func TestBrokenFileStillFailsWithStoredRows(t *testing.T) {
	file := "triage: {webhook: {enabled: true, url: 'https://host1.example.net/hook', secret_env: WH}}\n"
	_, err := startFrom(t, file, nil, []store.StoredSetting{row("storage.snapshot.keep", "3")}, nil)
	if err == nil || !strings.Contains(err.Error(), "WH") {
		t.Fatalf("err = %v", err)
	}
}

// A draft value the loader would not use (a zero it treats as unset) is
// refused, and an environment zero keeps its source.
func TestCandidateRefusesValueNotUsed(t *testing.T) {
	const key = "triage.min_interval"
	e, err := startFrom(t, "", nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Candidate(e, "ai-tasks", map[string]json.RawMessage{key: json.RawMessage(`"0s"`)}); err == nil || !strings.Contains(err.Error(), key) {
		t.Errorf("zero accepted: %v", err)
	}
	e, err = startFrom(t, "", map[string]string{"PANOPTICON_TRIAGE_MIN_INTERVAL": "0s"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	v := e.Values[key]
	if v.Source != "env" || v.Error == "" || v.EnvName != "PANOPTICON_TRIAGE_MIN_INTERVAL" {
		t.Errorf("environment zero: %+v", v)
	}
	var blocked ErrNotEditable
	if _, err := Candidate(e, "ai-tasks", map[string]json.RawMessage{key: json.RawMessage(`"1m"`)}); !errors.As(err, &blocked) {
		t.Errorf("save over an environment key: %v", err)
	}
}

// Two stored rows failing for different reasons: only those two are left out,
// each with its own message; the good rows stay.
func TestTwoFailingStoredRowsDroppedOnTheirOwn(t *testing.T) {
	rows := []store.StoredSetting{
		row("maintenance.paging_channels", `["tg"]`),
		row("triage.webhook.enabled", "true"),
		row("maintenance.switch_for", `"3h"`),
		row("triage.webhook.url", `"https://host1.example.net/hook"`),
		row("storage.snapshot.keep", "3"),
	}
	e, err := startFrom(t, "channels:\n  - {id: bus, type: mqtt}\n", nil, rows, fakeSecrets{secretKey: "!wrong-key"}.open)
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}
	if got := e.BadRows(); len(got) != 2 || got[0] != "maintenance.paging_channels" || got[1] != "triage.webhook.enabled" {
		t.Fatalf("BadRows = %v", got)
	}
	if v := e.Values["maintenance.paging_channels"]; !strings.Contains(v.Error, `no channel "tg"`) || strings.Contains(v.Error, "webhook") {
		t.Errorf("paging_channels: %+v", v)
	}
	v := e.Values["triage.webhook.enabled"]
	if !strings.Contains(v.Error, "triage.webhook.secret_env is required") || !strings.Contains(v.Error, "stored secret triage.webhook.secret_env cannot be read") {
		t.Errorf("webhook.enabled: %+v", v)
	}
	for _, k := range []string{"maintenance.switch_for", "triage.webhook.url", "storage.snapshot.keep"} {
		if v := e.Values[k]; v.Source != "db" || v.Error != "" {
			t.Errorf("%s: %+v", k, v)
		}
	}
}

// After the secret is entered again, a row left out for want of it comes back.
func TestRefreshBringsBackDroppedRow(t *testing.T) {
	rows := []store.StoredSetting{
		row("triage.webhook.enabled", "true"),
		row("triage.webhook.url", `"https://host1.example.net/hook"`),
	}
	table := fakeSecrets{secretKey: "!wrong-key"}
	e, err := startFrom(t, "", nil, rows, table.open)
	if err != nil {
		t.Fatal(err)
	}
	if e.Values["triage.webhook.enabled"].Error == "" {
		t.Fatal("row not dropped")
	}
	table[secretKey] = "entered-again"
	next, err := Refresh(e, secretKey)
	if err != nil {
		t.Fatal(err)
	}
	if v := next.Values["triage.webhook.enabled"]; v.Source != "db" || v.Error != "" || v.Value != true {
		t.Errorf("after refresh: %+v", v)
	}
	if !next.Config.Triage.Webhook.Enabled || next.Config.Triage.Webhook.Secret != "entered-again" {
		t.Errorf("config: %+v", next.Config.Triage.Webhook.Enabled)
	}
	if len(next.BadRows()) != 0 {
		t.Errorf("BadRows = %v", next.BadRows())
	}
}

// A secret that fails to open once and then reads fine: the start still
// reports the error it first met, never a nil error with an empty config.
func TestStartKeepsErrorWhenRerunSucceeds(t *testing.T) {
	seen := map[string]bool{}
	open := func(name string) (string, bool, error) {
		if !seen[name] {
			seen[name] = true
			return "", true, sealing.ErrWrongKey
		}
		return "pw", true, nil
	}
	e, err := startFrom(t, "mqtt: {broker: 'tcp://host1:1883', username: u}\n", nil, nil, open)
	if err == nil {
		t.Fatalf("start succeeded with %+v", e.Config.MQTT)
	}
}

// A dropped row that still fails after a refresh carries the message of that
// run, not the one it had when it was dropped.
func TestRefreshStoresFreshMessageForDroppedRow(t *testing.T) {
	rows := []store.StoredSetting{
		row("triage.webhook.enabled", "true"),
		row("triage.webhook.url", `"https://host1.example.net/hook"`),
	}
	table := fakeSecrets{secretKey: "!wrong-key"}
	e, err := startFrom(t, "", nil, rows, table.open)
	if err != nil {
		t.Fatal(err)
	}
	if v := e.Values["triage.webhook.enabled"]; !strings.Contains(v.Error, "another PANOPTICON_SECRETS_KEY") {
		t.Fatalf("first message: %q", v.Error)
	}
	table[secretKey] = "!no-key"
	next, err := Refresh(e, secretKey)
	if err != nil {
		t.Fatal(err)
	}
	for _, msg := range []string{next.Values["triage.webhook.enabled"].Error, next.dropped["triage.webhook.enabled"].msg} {
		if !strings.Contains(msg, "is not set or not usable") || strings.Contains(msg, "another PANOPTICON_SECRETS_KEY") {
			t.Errorf("message after refresh: %q", msg)
		}
	}
}
