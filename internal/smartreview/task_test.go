package smartreview

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/giovi321/panopticon/internal/store"
)

func openStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func taskList(t *testing.T, db *store.Store) []string {
	t.Helper()
	m, err := db.TaskTargets()
	if err != nil {
		t.Fatal(err)
	}
	return m[Task]
}

func TestSeedClaudecode(t *testing.T) {
	db := openStore(t)
	if err := Seed(db, []string{"other", SeedTarget}); err != nil {
		t.Fatal(err)
	}
	if got := taskList(t, db); !reflect.DeepEqual(got, []string{SeedTarget}) {
		t.Fatalf("list = %v, want [%s]", got, SeedTarget)
	}
	if done, _ := db.MetaDone(SeedMetaKey); !done {
		t.Errorf("meta key %s not set", SeedMetaKey)
	}
}

func TestSeedSkippedWithoutTarget(t *testing.T) {
	db := openStore(t)
	if err := Seed(db, []string{"other"}); err != nil {
		t.Fatal(err)
	}
	if got := taskList(t, db); len(got) != 0 {
		t.Fatalf("list = %v, want empty", got)
	}
	// The target may appear later (moved into the database): seed then.
	if err := Seed(db, []string{SeedTarget}); err != nil {
		t.Fatal(err)
	}
	if got := taskList(t, db); !reflect.DeepEqual(got, []string{SeedTarget}) {
		t.Fatalf("list = %v after the target appeared", got)
	}
}

func TestSeedRunsOnce(t *testing.T) {
	db := openStore(t)
	ids := []string{SeedTarget}
	if err := Seed(db, ids); err != nil {
		t.Fatal(err)
	}
	// The owner removes it; a restart does not add it back.
	if err := db.PutTaskTargets(Task, nil, "alex", "ui"); err != nil {
		t.Fatal(err)
	}
	if err := Seed(db, ids); err != nil {
		t.Fatal(err)
	}
	if got := taskList(t, db); len(got) != 0 {
		t.Fatalf("list = %v, want empty after the owner removed it", got)
	}
}

func TestSeedKeepsOwnerList(t *testing.T) {
	db := openStore(t)
	if err := db.PutTaskTargets(Task, []string{"mine"}, "alex", "ui"); err != nil {
		t.Fatal(err)
	}
	if err := Seed(db, []string{SeedTarget, "mine"}); err != nil {
		t.Fatal(err)
	}
	if got := taskList(t, db); !reflect.DeepEqual(got, []string{"mine"}) {
		t.Fatalf("list = %v, want [mine]", got)
	}
}
