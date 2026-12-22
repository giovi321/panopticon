package settings

import (
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/store"
)

func resolved(t *testing.T, file string, env map[string]string, rows []store.StoredSetting, open Opener) Effective {
	t.Helper()
	f := loadFile(t, file)
	e, err := Resolve(f, envOf(env), rows, open)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestImportDiffClasses(t *testing.T) {
	e := resolved(t, "", map[string]string{"PANOPTICON_STORAGE_SNAPSHOT_AT": "04:00"},
		[]store.StoredSetting{row(retentionKey, "100"), row(noFieldKey, "7")}, nil)
	in := `
storage:
  retention:
    resolved_days: 200
    notices_days: 7
  snapshot:
    keep: 30
    at: "05:00"
`
	plan, err := PlanImport(e, []byte(in))
	if err != nil {
		t.Fatal(err)
	}
	eq := func(name string, got []string, want string) {
		if len(got) != 1 || got[0] != want {
			t.Errorf("%s = %v, want [%s]", name, got, want)
		}
	}
	eq("added", plan.Added, "storage.snapshot.keep")
	eq("changed", plan.Changed, retentionKey)
	eq("unchanged", plan.Unchanged, noFieldKey)
	eq("skipped", plan.Skipped, "storage.snapshot.at")
	if got := plan.SkippedWhy["storage.snapshot.at"]; got != SkipEnv {
		t.Errorf("reason for an environment key = %q", got)
	}
	if len(plan.Rows) != 2 {
		t.Fatalf("rows: %+v", plan.Rows)
	}
	for _, r := range plan.Rows {
		if r.Delete || (r.Key != retentionKey && r.Key != "storage.snapshot.keep") {
			t.Errorf("row %+v", r)
		}
	}
}

func TestImportRefusesSecret(t *testing.T) {
	e := resolved(t, "", nil, nil, nil)
	cases := map[string]string{
		"registry secret":  "triage:\n  claudeapi:\n    api_key_env: sk-live-abcdef\n",
		"literal api key":  "triage:\n  claudeapi:\n    api_key: sk-live-abcdef\n",
		"nested in a list": "triage:\n  targets:\n    - id: api1\n      api_key: sk-live-abcdef\n",
		"password":         "history:\n  openobserve:\n    password: hunter2hunter2\n",
	}
	for name, in := range cases {
		plan, err := PlanImport(e, []byte(in))
		if err == nil {
			t.Errorf("%s: accepted, plan %+v", name, plan)
			continue
		}
		if strings.Contains(err.Error(), "sk-live-abcdef") || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: error holds the value: %v", name, err)
		}
		if !strings.Contains(err.Error(), "api_key") && !strings.Contains(err.Error(), "password") {
			t.Errorf("%s: error does not name the key: %v", name, err)
		}
	}
	// Mixed with a good key: still refused whole.
	if _, err := PlanImport(e, []byte("storage:\n  snapshot:\n    keep: 5\ntriage:\n  claudeapi:\n    api_key_env: sk-1\n")); err == nil {
		t.Error("mixed import accepted")
	}
}

func TestImportRefusesInvalid(t *testing.T) {
	e := resolved(t, "", nil, nil, nil)
	for name, in := range map[string]string{
		"out of range":  "storage:\n  snapshot:\n    keep: -3\n",
		"unknown key":   "nosuch:\n  key: 1\n",
		"wrong type":    "storage:\n  snapshot:\n    keep: many\n",
		"list":          "channels:\n  - id: tg1\n    kind: telegram\n",
		"not yaml":      "a: [1, 2\n",
		"not a mapping": "- a\n- b\n",
	} {
		if _, err := PlanImport(e, []byte(in)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// One bad key refuses the good one next to it.
	if _, err := PlanImport(e, []byte("storage:\n  snapshot:\n    keep: 5\n    at: \"9pm\"\n")); err == nil {
		t.Error("partly invalid import accepted")
	}
}

func TestImportCrossFieldRefused(t *testing.T) {
	e := resolved(t, "channels:\n  - {id: tg1, type: webhook, url: \"https://hooks.example.net/x\"}\n", nil, nil, nil)
	_, err := PlanImport(e, []byte("maintenance:\n  paging_channels: [nosuch]\n"))
	if err == nil || !strings.Contains(err.Error(), "paging_channels") {
		t.Fatalf("a paging channel that does not exist: %v", err)
	}
}

func TestImportEmptyIsEmptyPlan(t *testing.T) {
	e := resolved(t, "", nil, nil, nil)
	plan, err := PlanImport(e, []byte("# nothing\n"))
	if err != nil || len(plan.Rows) != 0 {
		t.Errorf("plan %+v, err %v", plan, err)
	}
}

func TestImportRefusesSecondDocument(t *testing.T) {
	e := resolved(t, "", nil, nil, nil)
	const plain = "sk-live-abcdef"
	for name, in := range map[string]string{
		"secret in document 2":  "storage: {snapshot: {keep: 30}}\n---\ntriage: {claudeapi: {api_key: " + plain + "}}\n",
		"setting in document 2": "storage: {snapshot: {keep: 30}}\n---\nstale_after: 10m\n",
		"empty document 2":      "storage: {snapshot: {keep: 30}}\n---\n",
		"two empty documents":   "---\n---\n",
	} {
		_, err := PlanImport(e, []byte(in))
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if !strings.Contains(err.Error(), "one YAML document") || strings.Contains(err.Error(), plain) {
			t.Errorf("%s: error %v", name, err)
		}
	}
	// A leading marker, and a document end marker, are one document.
	for _, in := range []string{"---\nstorage: {snapshot: {keep: 30}}\n", "storage: {snapshot: {keep: 30}}\n...\n"} {
		plan, err := PlanImport(e, []byte(in))
		if err != nil || len(plan.Added) != 1 {
			t.Errorf("single document %q: %+v, %v", in, plan, err)
		}
	}
}

func TestImportEnvKeyNeedsVariableName(t *testing.T) {
	e := resolved(t, "", nil, nil, nil)
	plan, err := PlanImport(e, []byte("triage:\n  claudeapi:\n    api_key_env: ANTHROPIC_API_KEY\nstorage: {snapshot: {keep: 30}}\n"))
	if err != nil {
		t.Fatalf("variable name refused: %v", err)
	}
	if len(plan.Rows) != 1 || plan.Rows[0].Key != "storage.snapshot.keep" {
		t.Errorf("rows: %+v", plan.Rows)
	}
	if len(plan.Skipped) != 1 || plan.Skipped[0] != "triage.claudeapi.api_key_env" {
		t.Errorf("skipped: %v", plan.Skipped)
	}
	if got := plan.SkippedWhy["triage.claudeapi.api_key_env"]; got != SkipVariable {
		t.Errorf("reason for a variable name = %q", got)
	}
	for _, lit := range []string{"sk-live-abcdef", "123:ABC", "has space", "7up"} {
		_, err := PlanImport(e, []byte("triage:\n  claudeapi:\n    api_key_env: \""+lit+"\"\n"))
		if err == nil {
			t.Errorf("%q accepted", lit)
			continue
		}
		if strings.Contains(err.Error(), lit) || !strings.Contains(err.Error(), "api_key_env") || !strings.Contains(err.Error(), "name of an environment variable") {
			t.Errorf("%q: error %v", lit, err)
		}
	}
	// A secret-like field outside the registry stays refused with its value.
	if _, err := PlanImport(e, []byte("triage:\n  claudeapi:\n    api_key: ANTHROPIC_API_KEY\n")); err == nil {
		t.Error("a literal api_key accepted")
	}
}

func TestImportSkipReasonsBootstrapAndEnv(t *testing.T) {
	e := resolved(t, "", nil, nil, nil)
	plan, err := PlanImport(e, []byte("listen: 127.0.0.1:9\nstorage: {snapshot: {keep: 3}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := plan.SkippedWhy["listen"]; got != "bootstrap" {
		t.Errorf("reason for a bootstrap key = %q", got)
	}
	if _, ok := plan.SkippedWhy["storage.snapshot.keep"]; ok {
		t.Errorf("a stored key has a skip reason: %v", plan.SkippedWhy)
	}
}
