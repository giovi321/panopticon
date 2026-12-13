package settings

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/giovi321/panopticon/internal/store"
)

const adoptFile = testBroker + `stale_after: 7m
vault:
  issues_dir: /vault/Issues
  grace: 15m
  timezone: Europe/Rome
probes:
  defaults: {interval: 45s, down_after: 3}
  checks:
    - {id: web, node: host1, type: http, target: "https://host1.example/", expect_status: 200, interval: 2m}
  groups:
    - {node: host1, min_down: 2}
ingest:
  senders:
    - {name: ha, token_env: PANOPTICON_INT_HA}
channels:
  - id: tg
    type: telegram
    events: [raised, cleared]
    settings: {chat_id: '1', token_env: TGTOK}
maintenance:
  paging_channels: [tg]
`

// trimmedFile is adoptFile with every adopted line deleted. The tg channel
// stays: its token variable lacks the PANOPTICON_INT_ prefix, so a saved row
// cannot name it.
const trimmedFile = testBroker + `channels:
  - id: tg
    type: telegram
    events: [raised, cleared]
    settings: {chat_id: '1', token_env: TGTOK}
`

func TestPlanAdoptCopiesFileValues(t *testing.T) {
	env := map[string]string{"TGTOK": "tok", "PANOPTICON_INT_HA": "0123456789abcdef0123"}
	before := mustStart(t, adoptFile, env, nil, nil)
	plan, err := PlanAdopt(before)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"stale_after", "vault.issues_dir", "vault.grace", "vault.timezone", "probes.defaults.interval", "probes.defaults.down_after", "maintenance.paging_channels"} {
		if !slices.Contains(plan.Added, want) {
			t.Errorf("adopt does not add %s; added %v, skipped %v", want, plan.Added, plan.SkippedWhy)
		}
	}
	for _, k := range plan.Skipped {
		if plan.SkippedWhy[k] == SkipFile {
			t.Errorf("%s skipped as set in the file", k)
		}
	}
	if plan.SkippedWhy["channels[tg]"] != SkipFileVariable {
		t.Errorf("channels[tg] should stay in the file; skipped %v", plan.SkippedWhy)
	}
	// Adopting changes nothing in use: the file still wins.
	next, ok := plan.After("alex")
	if !ok {
		t.Fatal("no rows planned")
	}
	if v := next.Values["vault.issues_dir"]; v.Source != "file" {
		t.Errorf("vault.issues_dir after adopt: source %s, want file", v.Source)
	}

	// Once the file is trimmed, the stored copies hold the same values.
	var rows []store.StoredSetting
	for _, r := range plan.Rows {
		rows = append(rows, store.StoredSetting{Key: r.Key, Value: r.Value, UpdatedBy: "alex"})
	}
	lists := map[string][]store.ListRow{}
	for _, l := range plan.Lists {
		lists[l.List] = l.Rows
	}
	f, src := loadFile(t, trimmedFile)
	after, err := Resolve(f, src, envOf(env), rows, nil, WithLists(lists))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"stale_after", "vault.issues_dir", "vault.grace", "vault.timezone", "probes.defaults.interval", "probes.defaults.down_after", "maintenance.paging_channels"} {
		b, a := before.Values[p], after.Values[p]
		if a.Source != "db" || !reflect.DeepEqual(jsonOf(t, a.Value), jsonOf(t, b.Value)) {
			t.Errorf("%s: before %v (%s), after %v (%s)", p, b.Value, b.Source, a.Value, a.Source)
		}
	}
	if !reflect.DeepEqual(after.Config.Channels, before.Config.Channels) {
		t.Errorf("channels changed:\nbefore %+v\nafter  %+v", before.Config.Channels, after.Config.Channels)
	}
	if jsonOf(t, after.Config.Probes.Checks) != jsonOf(t, before.Config.Probes.Checks) || jsonOf(t, after.Config.Probes.Groups) != jsonOf(t, before.Config.Probes.Groups) {
		t.Errorf("probes changed:\nbefore %+v %+v\nafter  %+v %+v", before.Config.Probes.Checks, before.Config.Probes.Groups, after.Config.Probes.Checks, after.Config.Probes.Groups)
	}
	if jsonOf(t, after.Config.Ingest.Senders) != jsonOf(t, before.Config.Ingest.Senders) {
		t.Errorf("senders changed:\nbefore %+v\nafter  %+v", before.Config.Ingest.Senders, after.Config.Ingest.Senders)
	}
}

func TestPlanAdoptTwiceIsUnchanged(t *testing.T) {
	env := map[string]string{"TGTOK": "tok", "PANOPTICON_INT_HA": "0123456789abcdef0123"}
	e := mustStart(t, adoptFile, env, nil, nil)
	plan, err := PlanAdopt(e)
	if err != nil {
		t.Fatal(err)
	}
	next, _ := plan.After("alex")
	again, err := PlanAdopt(next)
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Added)+len(again.Changed) != 0 {
		t.Errorf("second adopt adds %v and changes %v", again.Added, again.Changed)
	}
}

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
