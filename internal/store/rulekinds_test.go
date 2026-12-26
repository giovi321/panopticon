package store

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/engine"
)

// oldDB builds a database at schema 0009, the last one before rule kind
// lists, with rules written the old way (one sel_kind).
func oldDB(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	names, _ := fs.Glob(migrations, "migrations/*.sql")
	sort.Strings(names)
	for _, name := range names {
		v, _ := strconv.Atoi(strings.SplitN(strings.TrimPrefix(name, "migrations/"), "_", 2)[0])
		if v > 9 {
			continue
		}
		body, _ := migrations.ReadFile(name)
		if _, err := db.Exec(string(body)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := db.Exec(`INSERT INTO schema_migrations VALUES (?, 'x')`, v); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []struct{ name, typ, node, key, kind string }{
		{"Host unreachable", "availability", "*", "", "host"},
		{"VM unreachable", "availability", "*", "", "vm"},
		{"Disk usage", "threshold", "*", "fs_usage/*", ""},
	} {
		if _, err := db.Exec(`INSERT INTO rules (name, type, sel_node, sel_key, sel_kind, raise_cond, clear_cond) VALUES (?, ?, ?, ?, ?, '', '')`,
			r.name, r.typ, r.node, r.key, r.kind); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMigrationKeepsOldRules(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.db")
	oldDB(t, path)
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rs, err := s.ListRules()
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 3 {
		t.Fatalf("rules %d, want 3 untouched", len(rs))
	}
	want := map[string][]string{"Host unreachable": {"host"}, "VM unreachable": {"vm"}, "Disk usage": {}}
	for _, r := range rs {
		if !reflect.DeepEqual(r.Selector.Kinds, want[r.Name]) || len(r.Selector.Tags) != 0 || r.Selector.Tags == nil {
			t.Errorf("%s: kinds %v tags %v", r.Name, r.Selector.Kinds, r.Selector.Tags)
		}
	}
	// Saving through the new columns round-trips lists and tags.
	r := rs[1]
	r.Selector.Kinds, r.Selector.Tags = []string{"vm", "lxc"}, []string{"prod"}
	if err := s.UpdateRule(r); err != nil {
		t.Fatal(err)
	}
	rs, _ = s.ListRules()
	if !reflect.DeepEqual(rs[1].Selector, r.Selector) {
		t.Fatalf("round trip %+v", rs[1].Selector)
	}
}

func TestSeedsOnlyFreshDatabases(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.db")
	oldDB(t, path)
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SeedRules(engine.DefaultRules()); err != nil {
		t.Fatal(err)
	}
	if rs, _ := s.ListRules(); len(rs) != 3 {
		t.Fatalf("existing database got %d rules, want 3", len(rs))
	}
	s.Close()
	s, err = Open(filepath.Join(t.TempDir(), "fresh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SeedRules(engine.DefaultRules()); err != nil {
		t.Fatal(err)
	}
	rs, _ := s.ListRules()
	i := slices.IndexFunc(rs, func(r engine.Rule) bool { return r.Name == "Machine unreachable" })
	if i < 0 || !reflect.DeepEqual(rs[i].Selector.Kinds, []string{"host", "vm"}) {
		t.Fatalf("seeded %+v", rs)
	}
}

// An upgraded install keeps its own rules: nothing is inserted or changed,
// whether or not the seeded mark is already there.
func TestSeedRulesLeavesExistingRulesAlone(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, x := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		r, err := engine.Rule{Name: "Public URL down: " + x, Selector: engine.Selector{Node: "host1", Key: "probe/" + x + "/up"},
			Raise: "[VALUE] == false", RaiseFor: "1m", Clear: "[VALUE] == true", Enabled: true}.Normalize()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.InsertRule(r); err != nil {
			t.Fatal(err)
		}
	}
	before, err := s.ListRules()
	if err != nil || len(before) != 7 {
		t.Fatalf("rules %d, %v", len(before), err)
	}
	for _, mark := range []string{"absent", "present"} {
		if err := s.SeedRules(engine.DefaultRules()); err != nil {
			t.Fatal(err)
		}
		after, err := s.ListRules()
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(after, before) {
			t.Fatalf("mark %s: rules changed: %+v", mark, after)
		}
	}
}
