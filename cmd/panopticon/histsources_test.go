package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/history"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/integrations/homeassistant"
	"github.com/giovi321/panopticon/internal/integrations/openobserve"
	"github.com/giovi321/panopticon/internal/sealing"
	"github.com/giovi321/panopticon/internal/settings"
)

const (
	histToken = "ha-long-lived-token-value-1234"
	o2Secret  = "o2-password-value-5678"
)

// histFakeID is a type that serves history and reaches no network.
const histFakeID = "histfake"

type histFakeType struct{}

var histFakeOnce sync.Once

func registerHistFake() { histFakeOnce.Do(func() { integrations.Register(histFakeType{}) }) }

func (histFakeType) Manifest() integrations.Manifest {
	return integrations.Manifest{ID: histFakeID, Name: "History fake", Version: "1", Mode: integrations.ModePoll,
		Capabilities: []string{integrations.CapHistory}, KeyPrefix: "hf", SchemaVersion: 1, Interval: time.Hour, NoObjects: true}
}

func (histFakeType) Schema() integrations.Schema {
	return integrations.Schema{URLField: "url", Fields: []integrations.Field{
		{Key: "url", Label: "Address", Type: integrations.FieldURL, Required: true},
		{Key: "token", Label: "Token", Type: integrations.FieldSecret},
	}}
}

func (histFakeType) Validate(integrations.Config) error { return nil }

func (histFakeType) Test(context.Context, integrations.Config, integrations.Env) integrations.TestResult {
	return integrations.TestResult{OK: true}
}

func (histFakeType) New(cfg integrations.Config, env integrations.Env) (integrations.Instance, error) {
	return &histFakeInst{}, nil
}

type histFakeInst struct{}

func (*histFakeInst) Run(ctx context.Context, _ integrations.Sink) error { return nil }
func (*histFakeInst) Discover(context.Context) (integrations.Inventory, error) {
	return integrations.Inventory{}, nil
}
func (*histFakeInst) Health() integrations.InstanceHealth {
	return integrations.InstanceHealth{Connected: true}
}
func (*histFakeInst) Close(context.Context) error { return nil }
func (*histFakeInst) HistoryHold() time.Duration  { return 2 * time.Minute }
func (*histFakeInst) HistoryRef(ref integrations.ItemRef) string {
	return "q:" + ref.Key
}
func (*histFakeInst) History(ctx context.Context, ref integrations.ItemRef, from, to time.Time) ([]integrations.Point, error) {
	if ref.Key == "cpu" {
		return []integrations.Point{{At: from, Value: 1}, {At: to, Value: 2}}, nil
	}
	return nil, fmt.Errorf("%w: has no query mapped for this key", integrations.ErrNoHistory)
}

// mustNotLeakHistory fails when a secret shows in the logs, the
// integrations the API serves, the export or the history overview.
func (r *migRig) mustNotLeakHistory(t *testing.T, mig historyMigration, secrets ...string) {
	t.Helper()
	views, _ := json.Marshal(r.im.List())
	refs, _ := json.Marshal(r.im.SecretRefs())
	exp, _ := r.im.ExportYAML("")
	fetch := &history.Fetcher{}
	hb := historyBuilder{db: r.db, now: time.Now, disc: &history.Discovery{}, im: r.im, mig: mig, log: r.log}
	fetch.SetSources(hb.build(r.eff.Config.History))
	ov, _ := json.Marshal(historyOverview(&r.eff, r.im, fetch, mig))
	for what, s := range map[string]string{"logs": r.logs.String(), "integrations": string(views), "secret refs": string(refs),
		"export": string(exp), "history overview": string(ov), "notice": mig.Notice} {
		for _, sec := range secrets {
			if strings.Contains(s, sec) {
				t.Errorf("a secret appears in the %s", what)
			}
		}
	}
}

func storedSources(t *testing.T, r *migRig) string {
	t.Helper()
	rows, err := r.db.SettingRows(historySourcesKey)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Key == historySourcesKey {
			return string(row.Value)
		}
	}
	return ""
}

const haYAML = "history:\n  home_assistant:\n    url: http://127.0.0.1:1/\n    token_env: HA_TOK\n"

func TestHistoryMigrationHomeAssistant(t *testing.T) {
	r := newMigRig(t, haYAML, map[string]string{"HA_TOK": histToken, sealing.KeyEnv: migKey})
	mig := migrateHistory(r.eff, r.im, r.sealed, &integrations.Guard{}, r.db, r.db, r.log)
	if mig.LegacyHA || mig.LegacyO2 || mig.Notice != "" || mig.Bound[history.SourceHA] != "home-assistant" || !mig.Rewrote {
		t.Fatalf("migration %+v", mig)
	}
	v, err := r.im.Get("home-assistant")
	if err != nil {
		t.Fatal(err)
	}
	if v.Type != homeassistant.ID || v.Name != "Home Assistant" || v.Config.String("url") != "http://127.0.0.1:1/" ||
		v.Config.String("token") != "secret:int.home-assistant.token" {
		t.Errorf("instance %+v", v)
	}
	if nets := v.Config.Strings(integrations.FieldAllowNetworks); len(nets) != 1 || nets[0] != "127.0.0.1/32" {
		t.Errorf("allow_networks %v", nets)
	}
	for _, k := range []string{"include", "entities"} {
		if _, ok := v.Config[k]; ok {
			t.Errorf("the moved instance picks entities (%s)", k)
		}
	}
	if got, ok, err := r.sealed.Open("int.home-assistant.token"); err != nil || !ok || got != histToken {
		t.Errorf("sealed token: found %v err %v", ok, err)
	}
	if got := storedSources(t, r); got != `["home-assistant","own"]` {
		t.Errorf("stored history.sources %s", got)
	}
	if done, _ := r.db.MetaDone(historyMigratedKey); !done {
		t.Error("marker not set")
	}
	r.mustNotLeakHistory(t, mig, histToken)

	// Once marked, the old keys are ignored and listed, nothing is created
	// again.
	again := migrateHistory(r.eff, r.im, r.sealed, &integrations.Guard{}, r.db, r.db, r.log)
	if len(again.Bound) != 0 || again.Rewrote || len(r.im.RecordsOf(homeassistant.ID)) != 1 {
		t.Errorf("second run %+v", again)
	}
	if !strings.Contains(r.logs.String(), "old history settings ignored") {
		t.Error("ignored keys not logged")
	}
	keys := historyLegacyKeys(&r.eff, r.im)
	if len(keys) == 0 || keys[0].Key != "history.home_assistant.url" || keys[0].Source != "file" {
		t.Errorf("legacy keys %+v", keys)
	}
}

// An instance with the same address is bound, nothing is created, and the
// file's history.sources stays (listed for the user to update).
func TestHistoryMigrationBindsExisting(t *testing.T) {
	r := newMigRig(t, haYAML+"  sources: [home_assistant, own]\n", map[string]string{"HA_TOK": histToken, "PANOPTICON_INT_X": "t"})
	if _, err := r.im.Create(integrations.Input{ID: "ha-main", Type: homeassistant.ID, Name: "Home",
		Config: integrations.Config{"url": "HTTP://127.0.0.1:1", "token": "env:PANOPTICON_INT_X"}}, "test"); err != nil {
		t.Fatal(err)
	}
	mig := migrateHistory(r.eff, r.im, r.sealed, &integrations.Guard{}, r.db, r.db, r.log)
	if mig.LegacyHA || mig.Notice != "" || mig.Bound[history.SourceHA] != "ha-main" || mig.Rewrote {
		t.Fatalf("migration %+v", mig)
	}
	if n := len(r.im.RecordsOf(homeassistant.ID)); n != 1 {
		t.Errorf("%d instances", n)
	}
	if got := storedSources(t, r); got != "" {
		t.Errorf("file history.sources rewritten in the database: %s", got)
	}
	found := false
	for _, k := range historyLegacyKeys(&r.eff, r.im) {
		found = found || (k.Key == historySourcesKey && k.Source == "file")
	}
	if !found {
		t.Error("history.sources from the file not listed")
	}
	r.mustNotLeakHistory(t, mig, histToken)
}

const o2YAML = "history:\n  sources: [openobserve, own]\n  openobserve:\n    url: http://127.0.0.1:2\n    org: metrics\n    stream: hosts\n" +
	"    user: reader\n    password_env: O2_PW\n    step: 30s\n    timeout: 20s\n    map:\n      - {key: \"cpu/*\", query: \"up{instance=\\\"{node}\\\"}\"}\n"

func TestHistoryMigrationOpenObserve(t *testing.T) {
	r := newMigRig(t, o2YAML, map[string]string{"O2_PW": o2Secret, sealing.KeyEnv: migKey})
	mig := migrateHistory(r.eff, r.im, r.sealed, &integrations.Guard{}, r.db, r.db, r.log)
	if mig.LegacyO2 || mig.Notice != "" || mig.Bound[history.SourceO2] != "openobserve-1" {
		t.Fatalf("migration %+v", mig)
	}
	v, err := r.im.Get("openobserve-1")
	if err != nil {
		t.Fatal(err)
	}
	c := v.Config
	if v.Type != openobserve.ID || c.String(openobserve.FURL) != "http://127.0.0.1:2" || c.String(openobserve.FOrg) != "metrics" ||
		c.String(openobserve.FStream) != "hosts" || c.String(openobserve.FUser) != "reader" || c.String(openobserve.FStep) != "30s" ||
		c.String(openobserve.FTimeout) != "20s" || c.String(openobserve.FPassword) != "secret:int.openobserve-1.password" ||
		c.String(openobserve.FToken) != "" {
		t.Errorf("config %+v", c)
	}
	m, err := openobserve.ParseMap(c)
	if err != nil || len(m) != 1 || m[0].Key != "cpu/*" || m[0].Query != `up{instance="{node}"}` {
		t.Errorf("map %+v %v", m, err)
	}
	if got, ok, _ := r.sealed.Open("int.openobserve-1.password"); !ok || got != o2Secret {
		t.Error("password not sealed")
	}
	// The file sets history.sources: the type name stays and still works.
	if got := storedSources(t, r); got != "" {
		t.Errorf("stored %s", got)
	}
	r.mustNotLeakHistory(t, mig, o2Secret)

	// From the default or the database, the type name is replaced by the id.
	d := newMigRig(t, strings.Replace(o2YAML, "  sources: [openobserve, own]\n", "", 1), map[string]string{"O2_PW": o2Secret, sealing.KeyEnv: migKey})
	if err := d.db.PutSetting(historySourcesKey, []byte(`["own","openobserve"]`)); err != nil {
		t.Fatal(err)
	}
	d.eff.Values[historySourcesKey] = settings.Resolved{Source: "db"}
	d.eff.Config.History.Sources = []string{"own", "openobserve"}
	if mig := migrateHistory(d.eff, d.im, d.sealed, &integrations.Guard{}, d.db, d.db, d.log); !mig.Rewrote {
		t.Fatalf("not rewritten: %+v", mig)
	}
	if got := storedSources(t, d); got != `["own","openobserve-1"]` {
		t.Errorf("stored %s", got)
	}
}

// Without the secrets key nothing is created, no marker is set and the old
// source keeps serving under its type name, with the notice.
func TestHistoryMigrationLegacyWithoutKey(t *testing.T) {
	r := newMigRig(t, haYAML, map[string]string{"HA_TOK": histToken})
	mig := migrateHistory(r.eff, r.im, r.sealed, &integrations.Guard{}, r.db, r.db, r.log)
	if !mig.LegacyHA || mig.Notice != historyNotice || len(mig.Bound) != 0 || mig.Rewrote {
		t.Fatalf("migration %+v", mig)
	}
	if n := len(r.im.RecordsOf(homeassistant.ID)); n != 0 {
		t.Errorf("%d instances created", n)
	}
	if done, _ := r.db.MetaDone(historyMigratedKey); done {
		t.Error("marker set")
	}
	hb := historyBuilder{db: r.db, now: time.Now, disc: &history.Discovery{}, im: r.im, mig: mig, log: r.log}
	f := &history.Fetcher{}
	f.SetSources(hb.build(r.eff.Config.History))
	if got := f.Configured(); len(got) != 2 || got[0] != history.SourceHA || got[1] != history.SourceOwn {
		t.Errorf("sources %v", got)
	}
	ov := historyOverview(&r.eff, r.im, f, mig)
	if ov.Notice != historyNotice || ov.Labels[history.SourceHA] != "Home Assistant" || len(ov.Missing) != 0 {
		t.Errorf("overview %+v", ov)
	}
	r.mustNotLeakHistory(t, mig, histToken)
}

// A URL with an empty token variable moves without the secret, with a
// warning, even without the secrets key.
func TestHistoryMigrationEmptyToken(t *testing.T) {
	r := newMigRig(t, haYAML, map[string]string{})
	mig := migrateHistory(r.eff, r.im, r.sealed, &integrations.Guard{}, r.db, r.db, r.log)
	if mig.LegacyHA || mig.Bound[history.SourceHA] != "home-assistant" {
		t.Fatalf("migration %+v", mig)
	}
	if !strings.Contains(r.logs.String(), "moved without a token") || !strings.Contains(r.logs.String(), "HA_TOK") {
		t.Error("no warning naming the variable")
	}
}

// Sources named by instance id follow the instances at run time: added,
// switched off and deleted without a rebuild.
func TestInstanceSourcesAtRunTime(t *testing.T) {
	registerHistFake()
	r := newMigRig(t, "history:\n  sources: [metrics, own]\n", map[string]string{"PANOPTICON_INT_TOK": histToken})
	hb := historyBuilder{db: r.db, now: time.Now, disc: &history.Discovery{}, im: r.im, log: r.log}
	f := &history.Fetcher{}
	f.SetSources(hb.build(r.eff.Config.History))
	if f.Has("metrics") {
		t.Fatal("a missing instance is served")
	}
	ov := historyOverview(&r.eff, r.im, f, historyMigration{})
	if len(ov.Missing) != 1 || ov.Missing[0].ID != "metrics" || ov.Missing[0].Why != "is not an integration" {
		t.Errorf("missing %+v", ov.Missing)
	}
	if _, err := r.im.Create(integrations.Input{ID: "metrics", Type: histFakeID, Name: "Metrics",
		Config: integrations.Config{"url": "http://192.0.2.10", "token": "env:PANOPTICON_INT_TOK"}}, "test"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "instance serves history", func() bool { return f.Has("metrics") })
	if got := f.Configured(); len(got) != 2 || got[0] != "metrics" {
		t.Errorf("order %v", got)
	}
	if l := f.Label("metrics"); l != "Metrics (metrics)" {
		t.Errorf("label %q", l)
	}
	now := time.Now().UTC().Truncate(time.Second)
	items := []history.ItemRef{{ID: "n/cpu", Node: "n", Key: "cpu"}, {ID: "n/mem", Node: "n", Key: "mem"}}
	got, _ := f.Fetch(context.Background(), items, now.Add(-time.Hour), now, "metrics")
	if got[0].Source != "metrics" || got[0].Ref != "q:cpu" || got[0].Hold != 2*time.Minute || len(got[0].Points) != 2 {
		t.Errorf("series %+v", got[0])
	}
	if got[1].Source != history.SourceNone || !strings.Contains(got[1].Note, "Metrics (metrics) has no query mapped") {
		t.Errorf("uncovered %+v", got[1])
	}
	ov = historyOverview(&r.eff, r.im, f, historyMigration{})
	if len(ov.Missing) != 0 || len(ov.Candidates) != 1 || ov.Candidates[0].Type != histFakeID || ov.Labels["metrics"] != "Metrics (metrics)" {
		t.Errorf("overview %+v", ov)
	}

	off := false
	if _, err := r.im.Update("metrics", integrations.Patch{Enabled: &off}, "test"); err != nil {
		t.Fatal(err)
	}
	if f.Has("metrics") {
		t.Error("a switched off instance is served")
	}
	ov = historyOverview(&r.eff, r.im, f, historyMigration{})
	if len(ov.Missing) != 1 || ov.Missing[0].Why != "is switched off" || ov.Candidates[0].Enabled {
		t.Errorf("missing %+v", ov.Missing)
	}
	if err := r.im.Delete("metrics", false, "test"); err != nil {
		t.Fatal(err)
	}
	if f.Has("metrics") {
		t.Error("a deleted instance is served")
	}
	r.mustNotLeakHistory(t, historyMigration{}, histToken)
}

// The type names mean every enabled instance of the type.
func TestTypeNameGroup(t *testing.T) {
	r := newMigRig(t, "", map[string]string{"PANOPTICON_INT_X": "t"})
	hb := historyBuilder{db: r.db, now: time.Now, disc: &history.Discovery{}, im: r.im, log: r.log}
	f := &history.Fetcher{}
	h := r.eff.Config.History
	f.SetSources(hb.build(h))
	if f.Has(history.SourceHA) {
		t.Fatal("served without instances")
	}
	if _, err := r.im.Create(integrations.Input{ID: "ha-a", Type: homeassistant.ID,
		Config: integrations.Config{"url": "http://127.0.0.1:1", "token": "env:PANOPTICON_INT_X"}}, "test"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "group serves", func() bool { return f.Has(history.SourceHA) })
	if f.Label(history.SourceHA) != "Home Assistant" {
		t.Errorf("label %q", f.Label(history.SourceHA))
	}
}

func TestSameURL(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"http://h:8123", "http://h:8123/", true},
		{"HTTP://H:8123", "http://h:8123", true},
		{"http://h", "http://h:80", true},
		{"https://h", "http://h", false},
		{"http://h:8123", "http://h:8124", false},
	} {
		if got := sameURL(c.a, c.b); got != c.want {
			t.Errorf("%s %s: %v", c.a, c.b, got)
		}
	}
}
