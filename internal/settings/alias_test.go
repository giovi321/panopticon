package settings

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/giovi321/panopticon/internal/store"
)

const (
	oldMin = "triage.min_interval"
	newMin = "ai.tasks.triage.min_interval"
)

func envFor(t *testing.T, path string) string {
	t.Helper()
	k, ok := Lookup(path)
	if !ok {
		t.Fatalf("no key %s", path)
	}
	return EnvName(k)
}

func minutes(e Effective) float64 { return e.Config.Triage.MinInterval.Duration.Minutes() }

// The source order env > file > db > default holds across both names.
func TestAliasPrecedenceAcrossNames(t *testing.T) {
	db := func(key, v string) []store.StoredSetting { return []store.StoredSetting{row(key, `"`+v+`"`)} }
	cases := []struct {
		name   string
		file   string
		env    map[string]string
		rows   []store.StoredSetting
		want   float64
		source string // source shown for both names
	}{
		{"old in env, new in db", "", map[string]string{envFor(t, oldMin): "11m"}, db(newMin, "3m"), 11, "env"},
		{"new in env, old in file", "triage:\n  min_interval: 8m\n", map[string]string{envFor(t, newMin): "12m"}, nil, 12, "env"},
		{"old in file, new in db", "triage:\n  min_interval: 8m\n", nil, db(newMin, "3m"), 8, "file"},
		{"new in file, old in db", "ai:\n  tasks:\n    triage:\n      min_interval: 6m\n", nil, db(oldMin, "3m"), 6, "file"},
		{"both in db, new wins", "", nil, append(db(oldMin, "4m"), db(newMin, "3m")...), 3, "db"},
		{"old in db only", "", nil, db(oldMin, "4m"), 4, "db"},
	}
	for _, c := range cases {
		e, err := startFrom(t, c.file, c.env, c.rows, nil)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := minutes(e); got != c.want || e.Config.AI.Tasks.Triage.MinInterval.Duration.Minutes() != c.want {
			t.Errorf("%s: run %v page %v, want %v", c.name, got, e.Config.AI.Tasks.Triage.MinInterval.Duration.Minutes(), c.want)
		}
		if e.Values[oldMin].Source != c.source || e.Values[newMin].Source != c.source {
			t.Errorf("%s: sources %q and %q, want %q", c.name, e.Values[oldMin].Source, e.Values[newMin].Source, c.source)
		}
	}
}

// A name set in the file or the environment locks the other one.
func TestAliasLocksOtherName(t *testing.T) {
	e, err := startFrom(t, "triage:\n  min_interval: 8m\n", nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var blocked ErrNotEditable
	_, err = Candidate(e, "ai-tasks", map[string]json.RawMessage{newMin: json.RawMessage(`"1m"`)})
	if !errors.As(err, &blocked) {
		t.Fatalf("saving the new name while the old is set in the file: %v", err)
	}
	e, err = startFrom(t, "", map[string]string{envFor(t, newMin): "9m"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Candidate(e, "ai-tasks", map[string]json.RawMessage{oldMin: json.RawMessage(`"1m"`)}); !errors.As(err, &blocked) {
		t.Fatalf("saving the old name while the new is in the environment: %v", err)
	}
}

// A save under one name reaches the run even when the other name is stored.
func TestAliasSaveIsNotIgnored(t *testing.T) {
	e, err := startFrom(t, "", nil, []store.StoredSetting{row(newMin, `"3m"`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	next, err := Candidate(e, "ai-tasks", map[string]json.RawMessage{oldMin: json.RawMessage(`"20m"`)})
	if err != nil {
		t.Fatal(err)
	}
	if got := minutes(next); got != 20 {
		t.Errorf("saved 20m under the old name, the run uses %v", got)
	}
	next, err = Candidate(e, "ai-tasks", map[string]json.RawMessage{oldMin: nil})
	if err != nil {
		t.Fatal(err)
	}
	if got := minutes(next); got != 5 {
		t.Errorf("cleared the old name, the run uses %v (want the default 5)", got)
	}
}
