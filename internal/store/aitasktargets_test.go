package store

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestAITargetsAndTaskListsRoundTrip(t *testing.T) {
	s := openTemp(t)
	row := ListRow{ID: "t1", Config: json.RawMessage(`{"id":"t1","type":"ollama","api":{"model":"m1"}}`)}
	redact := func(r json.RawMessage) json.RawMessage { return r }
	if err := s.PutConfig(nil, []ListPut{{List: "ai.targets", Rows: []ListRow{row}, Redact: redact}}, "alex", "ui"); err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListRows("ai.targets")
	if err != nil || len(rows) != 1 || rows[0].ID != "t1" || string(rows[0].Config) != string(row.Config) || rows[0].ManagedBy != "ui" {
		t.Fatalf("rows = %+v err = %v", rows, err)
	}
	if err := s.PutTaskTargets("triage", []string{"t1", "claudecode"}, "alex", "ui"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutTaskTargets("smart-review", []string{"t1"}, "alex", "ui"); err != nil {
		t.Fatal(err)
	}
	got, err := s.TaskTargets()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{"triage": {"t1", "claudecode"}, "smart-review": {"t1"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("task lists = %v", got)
	}
	// Reordering replaces the list; an unchanged list writes no audit row.
	if err := s.PutTaskTargets("triage", []string{"claudecode", "t1"}, "alex", "ui"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutTaskTargets("triage", []string{"claudecode", "t1"}, "alex", "ui"); err != nil {
		t.Fatal(err)
	}
	got, _ = s.TaskTargets()
	if !reflect.DeepEqual(got["triage"], []string{"claudecode", "t1"}) {
		t.Fatalf("triage = %v", got["triage"])
	}
	if n := countRows(t, s, `SELECT count(*) FROM settings_audit WHERE key = 'ai.task_targets[triage]'`); n != 2 {
		t.Errorf("%d audit rows for triage, want 2", n)
	}
	if err := s.PutTaskTargets("triage", []string{"a", "a"}, "alex", "ui"); err == nil {
		t.Error("a repeated id was stored")
	}
	if err := s.PutTaskTargets("triage", nil, "alex", "ui"); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.TaskTargets(); len(got["triage"]) != 0 || len(got["smart-review"]) != 1 {
		t.Errorf("after clearing triage: %v", got)
	}
}
