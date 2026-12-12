package settings

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/store"
)

var aiEnv = map[string]string{"PANOPTICON_INT_K": "k", "PANOPTICON_INT_A": "a"}

const pinnedRow = `{"id":"a1","type":"ssh-agent","enabled":true,"ssh":{"host":"host1","key_env":"env:PANOPTICON_INT_K","pinned_host":"host1 ssh-ed25519 AAAAC3NzaC1lZDI1NTE5"}}`

// A host key line is public: a row that holds one is saved, and it shows in
// the audit copy and in the export.
func TestPinnedHostSavesAndShowsUnredacted(t *testing.T) {
	e := mustStart(t, "", aiEnv, nil, nil)
	next, rows, err := CandidateList(e, "ai.targets", rawRows(pinnedRow))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || !strings.Contains(string(rows[0].Config), "AAAAC3NzaC1lZDI1NTE5") {
		t.Fatalf("rows = %+v", rows)
	}
	if got := string(RedactRow(rows[0].Config)); !strings.Contains(got, "AAAAC3NzaC1lZDI1NTE5") || strings.Contains(got, "withheld") {
		t.Errorf("audit copy: %s", got)
	}
	if len(next.Config.AI.Targets) != 1 || next.Config.AI.Targets[0].SSH.PinnedHost == "" {
		t.Errorf("targets = %+v", next.Config.AI.Targets)
	}
	e = mustStart(t, "", aiEnv, map[string][]store.ListRow{"ai.targets": {lrowOf("a1", pinnedRow)}}, nil)
	out, err := Export(e, "")
	if err != nil || !strings.Contains(string(out), "pinned_host: host1 ssh-ed25519 AAAAC3NzaC1lZDI1NTE5") {
		t.Fatalf("export: %v\n%s", err, out)
	}
	in := "ai:\n  targets:\n    - id: a2\n      type: ssh-agent\n      enabled: true\n      ssh:\n        host: host2\n        key_env: env:PANOPTICON_INT_K\n        pinned_host: host2 ssh-ed25519 BBBB\n"
	if _, err := PlanImport(mustStart(t, "", aiEnv, nil, nil), []byte(in)); err != nil {
		t.Errorf("import: %v", err)
	}
}

// An invalid target cannot be saved or imported, and a saved one that fails
// at the start is not used.
func TestInvalidTargetRefusedOnSaveImportAndStart(t *testing.T) {
	e := mustStart(t, "", aiEnv, nil, nil)
	const paidNoCap = `{"id":"p1","type":"anthropic","enabled":true,"api":{"model":"m1","key_env":"env:PANOPTICON_INT_A","in_usd_per_mtok":3,"out_usd_per_mtok":15}}`
	_, _, err := CandidateList(e, "ai.targets", rawRows(paidNoCap))
	if err == nil || !strings.Contains(err.Error(), "daily_cap_usd") || !strings.Contains(err.Error(), "p1") {
		t.Fatalf("save: %v", err)
	}
	if _, _, err := CandidateList(e, "ai.targets", rawRows(strings.Replace(paidNoCap, `"enabled":true`, `"enabled":false`, 1))); err != nil {
		t.Errorf("a disabled target needs no cap: %v", err)
	}
	if _, _, err := CandidateList(e, "ai.targets", rawRows(`{"id":"w1","type":"anthropic","ssh":{"host":"h"}}`)); err == nil {
		t.Error("a section of another type was accepted")
	}
	in := "ai:\n  targets:\n    - id: p1\n      type: anthropic\n      enabled: true\n      api:\n        model: m1\n        key_env: env:PANOPTICON_INT_A\n        in_usd_per_mtok: 3\n        out_usd_per_mtok: 15\n"
	if _, err := PlanImport(e, []byte(in)); err == nil || !strings.Contains(err.Error(), "daily_cap_usd") {
		t.Errorf("import: %v", err)
	}
	start := mustStart(t, "", aiEnv, map[string][]store.ListRow{"ai.targets": {lrowOf("p1", paidNoCap), lrowOf("a1", pinnedRow)}}, nil)
	if len(start.Config.AI.Targets) != 1 || start.Config.AI.Targets[0].ID != "a1" {
		t.Errorf("targets in use = %+v", start.Config.AI.Targets)
	}
	if bad := start.BadLists(); len(bad) != 1 || bad[0] != "ai.targets[p1]" {
		t.Errorf("bad lists = %v", bad)
	}
}

// The old task keys and the new ones are one setting.
func TestTriageLimitAliases(t *testing.T) {
	const newMin, oldMin = "ai.tasks.triage.min_interval", "triage.min_interval"
	e := mustStart(t, "triage:\n  min_interval: 10m\n  max_bundle_bytes: 50000\n", nil, nil, nil)
	if e.Config.Triage.MinInterval.Duration.Minutes() != 10 || e.Config.AI.Tasks.Triage.MinInterval.Duration.Minutes() != 10 ||
		e.Config.Triage.MaxBundleBytes != 50000 || e.Config.AI.Tasks.Triage.MaxBundleBytes != 50000 {
		t.Errorf("old keys in the file: %+v %+v", e.Config.Triage, e.Config.AI.Tasks)
	}
	if v := e.Values[newMin].Value; v != "10m0s" && v != "10m" {
		t.Errorf("new key shows %v", v)
	}
	e = mustStart(t, "ai:\n  tasks:\n    triage:\n      min_interval: 20m\n", nil, nil, nil)
	if e.Config.Triage.MinInterval.Duration.Minutes() != 20 {
		t.Errorf("new key in the file: runs on %v", e.Config.Triage.MinInterval)
	}
	e = mustStart(t, "triage:\n  min_interval: 10m\nai:\n  tasks:\n    triage:\n      min_interval: 20m\n", nil, nil, nil)
	if e.Config.Triage.MinInterval.Duration.Minutes() != 20 {
		t.Errorf("both in the file, the new one wins: %v", e.Config.Triage.MinInterval)
	}
	// Stored values: the new key and the old key each reach the run.
	for key, want := range map[string]float64{newMin: 7, oldMin: 9} {
		e, err := startFrom(t, "", nil, []store.StoredSetting{{Key: key, Value: json.RawMessage(`"` + map[string]string{newMin: "7m", oldMin: "9m"}[key] + `"`)}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if e.Config.Triage.MinInterval.Duration.Minutes() != want || e.Config.AI.Tasks.Triage.MinInterval.Duration.Minutes() != want {
			t.Errorf("stored %s: run %v, page %v", key, e.Config.Triage.MinInterval, e.Config.AI.Tasks.Triage.MinInterval)
		}
	}
	e = mustStart(t, "", nil, nil, nil)
	if e.Config.Triage.MinInterval.Duration.Minutes() != 5 || e.Config.AI.Tasks.Triage.MaxBundleBytes != 120000 {
		t.Errorf("defaults: %+v %+v", e.Config.Triage, e.Config.AI.Tasks)
	}
}
