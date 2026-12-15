package settings

import (
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/store"
)

func listFixture(t *testing.T) Effective {
	t.Helper()
	return mustStart(t, fileChannel, mergeEnv(tgEnv, map[string]string{"PANOPTICON_INT_SEND": "0123456789abcdef0123"}), map[string][]store.ListRow{
		"channels": {
			lrowOf("tg", `{"id":"tg","type":"mqtt"}`),
			lrowOf("tg2", `{"id":"tg2","type":"telegram","enabled":false,"settings":{"chat_id":"2","token_env":"secret:list:channels/tg2/settings.token_env"}}`),
			lrowOf("wh", `{"id":"wh","type":"webhook","enabled":false,"settings":{"url":"https://example.net/h","secret_env":"env:PANOPTICON_INT_WH"}}`),
			lrowOf("fl", `{"id":"fl","type":"webhook","enabled":false,"settings":{"url":"https://example.net/f","secret_env":"file:wh-secret"}}`),
		},
		"probes.checks":  {lrowOf("host1/web", `{"id":"web","node":"host1","type":"tcp","target":"192.0.2.10:22","interval":"30s"}`)},
		"ingest.senders": {lrowOf("a", `{"name":"a","token_env":"env:PANOPTICON_INT_SEND"}`)},
	}, nil)
}

func TestExportListRows(t *testing.T) {
	e := listFixture(t)
	out, err := Export(e, "")
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	for _, want := range []string{
		"channels:", "- id: tg2", "type: telegram", "chat_id: \"2\"", "- id: wh",
		"probes:", "checks:", "- id: web", "node: host1", "interval: 30s", "target: 192.0.2.10:22",
		"ingest:", "senders:", "- name: a",
		"# channels[tg2].settings.token_env: set PANOPTICON_CHANNELS_TG2_TOKEN",
		"# channels[wh].settings.secret_env: set PANOPTICON_INT_WH",
		"# channels[fl].settings.secret_env: file:wh-secret",
		"# ingest.senders[a].token_env: set PANOPTICON_INT_SEND",
		"# channels[tg]: hidden by an item of the config file that is not imported yet, not exported",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("export lacks %q:\n%s", want, got)
		}
	}
	for _, not := range []string{"token_env:", "secret_env: ", "secret:list:channels/tg2/settings.token_env", "type: mqtt"} {
		for _, line := range strings.Split(got, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "#") {
				continue
			}
			if strings.Contains(line, not) {
				t.Errorf("export holds %q outside a comment: %s", not, line)
			}
		}
	}
	// A section limits the lists.
	ch, err := Export(e, "channels")
	if err != nil || strings.Contains(string(ch), "probes") || !strings.Contains(string(ch), "- id: tg2") {
		t.Errorf("channels export: %v\n%s", err, ch)
	}
}

func TestExportListRowWithLiteralSecretIsCommentedOut(t *testing.T) {
	e := mustStart(t, "", nil, map[string][]store.ListRow{"channels": {
		lrowOf("a", `{"id":"a","type":"telegram","enabled":false,"settings":{"chat_id":"1","token":"sk-live-123"}}`)}}, nil)
	out, err := Export(e, "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "sk-live-123") {
		t.Fatalf("export holds the value:\n%s", out)
	}
	if !strings.Contains(string(out), "# channels[a]: not exported, the row is not in use") {
		t.Errorf("no note for the unused row:\n%s", out)
	}
}

func TestExportImportRoundTripLists(t *testing.T) {
	e := listFixture(t)
	out, err := Export(e, "")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := PlanImport(e, out)
	if err != nil {
		t.Fatalf("round trip: %v\n%s", err, out)
	}
	if len(plan.Added)+len(plan.Changed) != 0 || len(plan.Rows) != 0 || len(plan.Lists) != 0 {
		t.Fatalf("plan = %+v", plan)
	}
	want := []string{"channels[fl]", "channels[tg2]", "channels[wh]", "ingest.senders[a]", "probes.checks[host1/web]"}
	if got := append([]string(nil), plan.Unchanged...); strings.Join(sorted(got), " ") != strings.Join(want, " ") {
		t.Errorf("unchanged = %v, want %v", got, want)
	}
	// An edited row is Changed, and it keeps the reference the export left out.
	edited := strings.Replace(string(out), `chat_id: "2"`, `chat_id: "9"`, 1)
	plan, err = PlanImport(e, []byte(edited))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(plan.Changed, " ") != "channels[tg2]" || len(plan.Lists) != 1 || plan.Lists[0].List != "channels" {
		t.Fatalf("plan = %+v", plan)
	}
	var tg2 store.ListRow
	for _, r := range plan.Lists[0].Rows {
		if r.ID == "tg2" {
			tg2 = r
		}
	}
	if !strings.Contains(string(tg2.Config), `"token_env":"secret:list:channels/tg2/settings.token_env"`) || !strings.Contains(string(tg2.Config), `"chat_id":"9"`) {
		t.Errorf("tg2 = %s", tg2.Config)
	}
	if len(plan.Lists[0].Rows) != 1 || !plan.Lists[0].Keep {
		t.Errorf("the list put = %+v, want the one changed row, kept next to the others", plan.Lists[0])
	}
}

func sorted(s []string) []string {
	out := append([]string(nil), s...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func TestImportAddsAndSkipsListRows(t *testing.T) {
	e := mustStart(t, fileChannel, tgEnv, nil, nil)
	in := `channels:
  - id: tg
    type: mqtt
  - id: mq
    type: mqtt
    events: [raised]
  - id: tg9
    type: telegram
    enabled: false
    settings:
      chat_id: "9"
      token_env: secret:list:channels/tg9/settings.token_env
probes:
  checks:
    - id: web
      node: host1
      type: tcp
      target: 192.0.2.10
`
	plan, err := PlanImport(e, []byte(in))
	if err != nil {
		t.Fatal(err)
	}
	// An item with the id of a base item (a config file still read) is
	// skipped, with the reason.
	if got := strings.Join(plan.Added, " "); got != "channels[mq] channels[tg9] probes.checks[host1/web]" {
		t.Errorf("added = %v", plan.Added)
	}
	if len(plan.Skipped) != 1 || plan.SkippedWhy["channels[tg]"] != SkipDeclared {
		t.Errorf("skipped = %v %v", plan.Skipped, plan.SkippedWhy)
	}
	if len(plan.Lists) != 2 {
		t.Fatalf("lists = %+v", plan.Lists)
	}
	next, ok := plan.After("alex")
	if !ok {
		t.Fatal("no effective after the plan")
	}
	var ids []string
	for _, c := range next.Config.Channels {
		ids = append(ids, c.ID)
	}
	if strings.Join(ids, ",") != "tg,mq,tg9" || len(next.Config.Probes.Checks) != 1 {
		t.Errorf("channels %v checks %d", ids, len(next.Config.Probes.Checks))
	}
	for _, it := range next.Lists["channels"] {
		if it.Source == "db" && it.UpdatedBy != "alex" {
			t.Errorf("%s updatedBy = %q", it.ID, it.UpdatedBy)
		}
	}
	// The current settings are untouched.
	if len(e.Config.Channels) != 1 {
		t.Errorf("current channels = %d", len(e.Config.Channels))
	}
	// A bare variable name becomes an env reference.
	plan, err = PlanImport(e, []byte("channels:\n  - id: wh\n    type: webhook\n    enabled: false\n    settings: {url: 'https://example.net/h', secret_env: PANOPTICON_INT_WH}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Lists) != 1 || !strings.Contains(string(plan.Lists[0].Rows[0].Config), `"secret_env":"env:PANOPTICON_INT_WH"`) {
		t.Errorf("plan = %+v", plan.Lists)
	}
}

func TestImportListCrossFieldAndLoaderChecks(t *testing.T) {
	e := mustStart(t, "", nil, nil, nil)
	// The channel the import adds satisfies the paging check of the same import.
	in := "maintenance:\n  paging_channels: [wh]\nchannels:\n  - id: wh\n    type: webhook\n    settings: {url: 'https://example.net/h', secret_env: env:PANOPTICON_INT_WH}\n"
	if _, err := PlanImport(e, []byte(in)); err == nil || !strings.Contains(err.Error(), "PANOPTICON_INT_WH") {
		t.Errorf("a channel whose secret is unset: %v", err)
	}
	e2 := mustStart(t, "", map[string]string{"PANOPTICON_INT_WH": "s"}, nil, nil)
	plan, err := PlanImport(e2, []byte(in))
	if err != nil {
		t.Fatal(err)
	}
	if next, _ := plan.After("a"); len(next.Config.Maintenance.PagingChannels) != 1 {
		t.Errorf("paging = %v", next.Config.Maintenance.PagingChannels)
	}
	for name, bad := range map[string]string{
		"unknown field": "channels:\n  - id: a\n    type: mqtt\n    colour: red\n",
		"bad type":      "channels:\n  - id: a\n    type: fax\n",
		"no id":         "channels:\n  - type: mqtt\n",
		"twice":         "channels:\n  - {id: a, type: mqtt}\n  - {id: a, type: mqtt}\n",
		"not a list":    "channels: {id: a}\n",
		"item not map":  "channels:\n  - a\n",
		"alias":         "x: &r {id: a, type: mqtt}\nchannels:\n  - *r\n",
	} {
		if _, err := PlanImport(e, []byte(bad)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Lists the database does not keep stay refused.
	for _, bad := range []string{"integrations:\n  instances:\n    - {id: a, type: x}\n", "auth:\n  basic:\n    users:\n      - {name: a}\n"} {
		if _, err := PlanImport(e, []byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestImportRefusesSecretsInEveryShape(t *testing.T) {
	e := mustStart(t, "", nil, nil, nil)
	const lit = "sk-live-abcdef"
	cases := map[string]string{
		"row token":                  "channels:\n  - {id: a, type: telegram, settings: {chat_id: '1', token: " + lit + "}}\n",
		"row token env literal":      "channels:\n  - {id: a, type: telegram, settings: {chat_id: '1', token_env: " + lit + "}}\n",
		"row token env bad prefix":   "channels:\n  - {id: a, type: telegram, settings: {chat_id: '1', token_env: 'env:HOME'}}\n",
		"row sender token":           "ingest:\n  senders:\n    - {name: a, token: " + lit + "}\n",
		"row sender token env":       "ingest:\n  senders:\n    - {name: a, token_env: " + lit + "}\n",
		"sequence value":             "triage:\n  claudeapi:\n    api_key: [" + lit + "]\n",
		"mapping value":              "triage:\n  claudeapi:\n    api_key: {v: " + lit + "}\n",
		"tagged null":                "triage:\n  claudeapi:\n    api_key: !!null " + lit + "\n",
		"tagged str":                 "triage:\n  claudeapi:\n    api_key: !!str " + lit + "\n",
		"tagged binary":              "triage:\n  claudeapi:\n    api_key: !!binary c2stbGl2ZS1hYmNkZWY=\n",
		"alias value":                "x: &v " + lit + "\ntriage:\n  claudeapi:\n    api_key: *v\n",
		"alias in row":               "x: &v " + lit + "\nchannels:\n  - {id: a, type: telegram, settings: {chat_id: '1', token: *v}}\n",
		"merge key":                  "x: &m {api_key: " + lit + "}\ntriage:\n  claudeapi:\n    <<: *m\n",
		"env key holds mapping":      "triage:\n  claudeapi:\n    api_key_env: {v: " + lit + "}\n",
		"env key holds sequence":     "triage:\n  claudeapi:\n    api_key_env: [" + lit + "]\n",
		"env key tagged":             "triage:\n  claudeapi:\n    api_key_env: !!null " + lit + "\n",
		"env key alias":              "x: &v " + lit + "\ntriage:\n  claudeapi:\n    api_key_env: *v\n",
		"history password":           "history:\n  openobserve:\n    password: " + lit + "\n",
		"history token env literal":  "history:\n  openobserve:\n    token_env: " + lit + "\n",
		"unknown env key literal":    "nosuch:\n  thing_env: " + lit + "\n",
		"unknown secret key mapping": "nosuch:\n  password: {a: " + lit + "}\n",
	}
	for name, in := range cases {
		plan, err := PlanImport(e, []byte(in))
		if err == nil {
			t.Errorf("%s: accepted, plan %+v", name, plan)
			continue
		}
		if strings.Contains(err.Error(), lit) || strings.Contains(err.Error(), "c2stbGl2ZS1hYmNkZWY") {
			t.Errorf("%s: the error holds the value: %v", name, err)
		}
		// Refused for what it is, not as an unknown setting by accident.
		if m := err.Error(); !strings.Contains(m, "secret") && !strings.Contains(m, "environment variable") && !strings.Contains(m, "reference") {
			t.Errorf("%s: refused for another reason: %v", name, err)
		}
	}
	// Empty and null values of secret-named fields are not values.
	for _, ok := range []string{
		"channels:\n  - {id: a, type: mqtt, settings: {token: '', password: null, api_key: }}\n",
		"channels:\n  - {id: a, type: mqtt, settings: {token: ~}}\n",
		"channels:\n  - {id: a, type: mqtt, settings: {secret: []}}\n",
	} {
		if _, err := PlanImport(e, []byte(ok)); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
}
