package demo

import (
	"maps"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/store"
)

var foldersNow = time.Date(2026, 12, 10, 10, 30, 0, 0, time.UTC)

func folderStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.SeedRules(engine.DefaultRules()); err != nil {
		t.Fatal(err)
	}
	return db
}

// folderLayout reads a screen back as folder paths and item ref to folder path.
func folderLayout(t *testing.T, db *store.Store, screen string) (map[string]bool, map[string]string) {
	t.Helper()
	folders, items, err := db.Folders(screen)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[int64]store.Folder{}
	for _, f := range folders {
		byID[f.ID] = f
	}
	var path func(id int64) string
	path = func(id int64) string {
		f := byID[id]
		if f.ParentID == nil {
			return f.Name
		}
		return path(*f.ParentID) + "/" + f.Name
	}
	paths := map[string]bool{}
	for _, f := range folders {
		paths[path(f.ID)] = true
	}
	placed := map[string]string{}
	for ref, id := range items {
		placed[ref] = path(id)
	}
	return paths, placed
}

func TestSeedFoldersLayout(t *testing.T) {
	db := folderStore(t)
	if err := SeedFolders(db, foldersNow); err != nil {
		t.Fatal(err)
	}

	paths, placed := folderLayout(t, db, "checks")
	wantPaths := map[string]bool{
		"Infrastructure": true, "Infrastructure/Remote access": true, "Infrastructure/Databases": true,
		"Public sites": true, "Public sites/Photos": true, "Lab": true,
	}
	if !maps.Equal(paths, wantPaths) {
		t.Fatalf("checks folders = %v, want %v", paths, wantPaths)
	}
	want := map[string]string{
		"heron/tcp22":    "Infrastructure/Remote access",
		"finch/tcp22":    "Infrastructure/Remote access",
		"pike/db":        "Infrastructure/Databases",
		"orion/web":      "Public sites/Photos",
		"orion/cert-web": "Public sites/Photos",
		"gw/dns-photos":  "Public sites/Photos",
	}
	if !maps.Equal(placed, want) {
		t.Fatalf("checks placements = %v, want %v", placed, want)
	}
	// Every placed ref is a demo check, and orion/telnet stays unfiled.
	refs := map[string]bool{}
	for _, c := range demoChecks() {
		refs[c.spec.Ref()] = true
	}
	for ref := range want {
		if !refs[ref] {
			t.Errorf("%s is not a demo check", ref)
		}
	}
	if !refs["orion/telnet"] {
		t.Error("orion/telnet is not a demo check")
	}

	rules, err := db.ListRules()
	if err != nil {
		t.Fatal(err)
	}
	id := map[string]string{}
	for _, r := range rules {
		id[r.Name] = strconv.FormatInt(r.ID, 10)
	}
	paths, placed = folderLayout(t, db, "rules")
	if !maps.Equal(paths, map[string]bool{"Storage": true, "Machines": true}) {
		t.Fatalf("rules folders = %v", paths)
	}
	want = map[string]string{
		id["Disk usage"]:           "Storage",
		id["RAID failed devices"]:  "Storage",
		id["Memory usage"]:         "Machines",
		id["Failed systemd units"]: "Machines",
		id["Machine unreachable"]:  "Machines",
	}
	if !maps.Equal(placed, want) {
		t.Fatalf("rules placements = %v, want %v", placed, want)
	}
}

func TestSeedFoldersOnce(t *testing.T) {
	db := folderStore(t)
	if err := SeedFolders(db, foldersNow); err != nil {
		t.Fatal(err)
	}
	checks, checkItems := folderLayout(t, db, "checks")
	rules, ruleItems := folderLayout(t, db, "rules")
	if err := SeedFolders(db, foldersNow.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	checks2, checkItems2 := folderLayout(t, db, "checks")
	rules2, ruleItems2 := folderLayout(t, db, "rules")
	if !maps.Equal(checks, checks2) || !maps.Equal(checkItems, checkItems2) ||
		!maps.Equal(rules, rules2) || !maps.Equal(ruleItems, ruleItems2) {
		t.Fatal("a second call changed the folders")
	}
}

func TestSeedFoldersKeepsOwnerFolders(t *testing.T) {
	for _, screen := range []string{"checks", "rules"} {
		t.Run(screen, func(t *testing.T) {
			db := folderStore(t)
			if _, err := db.CreateFolder(screen, nil, "Mine", foldersNow); err != nil {
				t.Fatal(err)
			}
			if err := SeedFolders(db, foldersNow); err != nil {
				t.Fatal(err)
			}
			paths, placed := folderLayout(t, db, screen)
			if !maps.Equal(paths, map[string]bool{"Mine": true}) || len(placed) != 0 {
				t.Fatalf("%s = %v %v, want only Mine", screen, paths, placed)
			}
			other := "rules"
			if screen == "rules" {
				other = "checks"
			}
			if paths, _ := folderLayout(t, db, other); len(paths) == 0 {
				t.Fatalf("%s was not seeded", other)
			}
		})
	}
}
