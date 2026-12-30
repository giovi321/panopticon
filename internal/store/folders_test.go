package store

import (
	"errors"
	"maps"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
)

func folderStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "f.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func mkFolder(t *testing.T, s *Store, screen string, parent *int64, name string) Folder {
	t.Helper()
	f, err := s.CreateFolder(screen, parent, name, time.Now())
	if err != nil {
		t.Fatalf("create %q: %v", name, err)
	}
	return f
}

func wantCreateErr(t *testing.T, s *Store, screen string, parent *int64, name string, want error) {
	t.Helper()
	if _, err := s.CreateFolder(screen, parent, name, time.Now()); !errors.Is(err, want) {
		t.Errorf("create %s %q = %v, want %v", screen, name, err, want)
	}
}

func TestCreateFolderNests(t *testing.T) {
	s := folderStore(t)
	top := mkFolder(t, s, "checks", nil, "Infrastructure")
	sub := mkFolder(t, s, "checks", &top.ID, "Remote access")
	folders, items, err := s.Folders("checks")
	if err != nil {
		t.Fatal(err)
	}
	if len(folders) != 2 {
		t.Fatalf("folders = %+v", folders)
	}
	if got := folders[0]; got.ID != top.ID || got.ParentID != nil || got.Name != "Infrastructure" || got.Screen != "checks" {
		t.Errorf("top = %+v", got)
	}
	if got := folders[1]; got.ID != sub.ID || got.ParentID == nil || *got.ParentID != top.ID || got.Position != 0 {
		t.Errorf("child = %+v", got)
	}
	if items == nil || len(items) != 0 {
		t.Errorf("items = %#v", items)
	}
}

func TestCreateFolderTopLevelClash(t *testing.T) {
	s := folderStore(t)
	top := mkFolder(t, s, "checks", nil, "Infrastructure")
	wantCreateErr(t, s, "checks", nil, "infrastructure", ErrFolderNameTaken)
	mkFolder(t, s, "rules", nil, "Infrastructure")
	mkFolder(t, s, "checks", &top.ID, "Infrastructure")
}

func TestCreateFolderSiblingClashIgnoresCase(t *testing.T) {
	s := folderStore(t)
	top := mkFolder(t, s, "checks", nil, "Infrastructure")
	mkFolder(t, s, "checks", &top.ID, "Docs")
	wantCreateErr(t, s, "checks", &top.ID, " docs ", ErrFolderNameTaken)
}

func TestCreateFolderName(t *testing.T) {
	s := folderStore(t)
	for _, name := range []string{"", "   ", strings.Repeat("x", 81)} {
		wantCreateErr(t, s, "checks", nil, name, ErrFolderName)
	}
	mkFolder(t, s, "checks", nil, strings.Repeat("é", 80))
	if f := mkFolder(t, s, "checks", nil, "  Docs  "); f.Name != "Docs" {
		t.Errorf("name = %q", f.Name)
	}
	folders, _, err := s.Folders("checks")
	if err != nil {
		t.Fatal(err)
	}
	if len(folders) != 2 || folders[0].Name != "Docs" {
		t.Errorf("stored = %+v", folders)
	}
}

func TestCreateFolderDepth(t *testing.T) {
	s := folderStore(t)
	var parent *int64
	for _, name := range []string{"l1", "l2", "l3", "l4", "l5", "l6"} {
		f := mkFolder(t, s, "checks", parent, name)
		parent = &f.ID
	}
	wantCreateErr(t, s, "checks", parent, "l7", ErrFolderTooDeep)
}

func TestCreateFolderParentOnOtherScreen(t *testing.T) {
	s := folderStore(t)
	rules := mkFolder(t, s, "rules", nil, "Docs")
	wantCreateErr(t, s, "checks", &rules.ID, "Sub", ErrFolderNotFound)
	missing := int64(999)
	wantCreateErr(t, s, "checks", &missing, "Sub", ErrFolderNotFound)
	wantCreateErr(t, s, "maps", nil, "Sub", ErrFolderScreen)
	if _, _, err := s.Folders("maps"); !errors.Is(err, ErrFolderScreen) {
		t.Errorf("list maps = %v", err)
	}
}

func TestFoldersSortByName(t *testing.T) {
	s := folderStore(t)
	for _, name := range []string{"b", "A", "c"} {
		mkFolder(t, s, "checks", nil, name)
	}
	folders, _, err := s.Folders("checks")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range folders {
		names = append(names, f.Name)
	}
	if got := strings.Join(names, ","); got != "A,b,c" {
		t.Errorf("order = %s", got)
	}
}

func strp(v string) *string { return &v }

func wantUpdateErr(t *testing.T, s *Store, id int64, c FolderChange, want error) {
	t.Helper()
	if _, err := s.UpdateFolder(id, c); !errors.Is(err, want) {
		t.Errorf("update %d %+v = %v, want %v", id, c, err, want)
	}
}

// getFolder reads a folder back through Folders.
func getFolder(t *testing.T, s *Store, screen string, id int64) Folder {
	t.Helper()
	folders, _, err := s.Folders(screen)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range folders {
		if f.ID == id {
			return f
		}
	}
	t.Fatalf("folder %d not listed in %s", id, screen)
	return Folder{}
}

// mkChain nests one folder per name under parent and returns them top down.
func mkChain(t *testing.T, s *Store, parent *int64, names ...string) []Folder {
	t.Helper()
	var chain []Folder
	for _, name := range names {
		f := mkFolder(t, s, "checks", parent, name)
		chain = append(chain, f)
		parent = &f.ID
	}
	return chain
}

func TestRenameFolder(t *testing.T) {
	s := folderStore(t)
	f := mkFolder(t, s, "checks", nil, "Infrastructure")
	mkFolder(t, s, "checks", nil, "Docs")
	got, err := s.UpdateFolder(f.ID, FolderChange{Name: strp(" Edge ")})
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != f.ID || got.Name != "Edge" || got.ParentID != nil || got.Screen != "checks" {
		t.Errorf("renamed = %+v", got)
	}
	if got := getFolder(t, s, "checks", f.ID); got.Name != "Edge" {
		t.Errorf("stored = %+v", got)
	}
	wantUpdateErr(t, s, f.ID, FolderChange{Name: strp("docs")}, ErrFolderNameTaken)
	if got, err := s.UpdateFolder(f.ID, FolderChange{Name: strp("EDGE")}); err != nil || got.Name != "EDGE" {
		t.Errorf("recase = %+v, %v", got, err)
	}
	wantUpdateErr(t, s, f.ID, FolderChange{Name: strp("")}, ErrFolderName)
	wantUpdateErr(t, s, 999, FolderChange{Name: strp("x")}, ErrFolderNotFound)
}

func TestMoveFolderIntoItself(t *testing.T) {
	s := folderStore(t)
	c := mkChain(t, s, nil, "A", "B", "C")
	wantUpdateErr(t, s, c[0].ID, FolderChange{Move: true, ParentID: &c[0].ID}, ErrFolderIntoItself)
	wantUpdateErr(t, s, c[0].ID, FolderChange{Move: true, ParentID: &c[2].ID}, ErrFolderIntoItself)
	if got := getFolder(t, s, "checks", c[0].ID); got.ParentID != nil {
		t.Errorf("moved anyway: %+v", got)
	}
}

func TestMoveFolderDepth(t *testing.T) {
	s := folderStore(t)
	sub := mkChain(t, s, nil, "S", "S2", "S3")
	target := mkChain(t, s, nil, "t1", "t2", "t3", "t4")
	wantUpdateErr(t, s, sub[0].ID, FolderChange{Move: true, ParentID: &target[3].ID}, ErrFolderTooDeep)
	got, err := s.UpdateFolder(sub[0].ID, FolderChange{Move: true, ParentID: &target[2].ID})
	if err != nil {
		t.Fatal(err)
	}
	if got.ParentID == nil || *got.ParentID != target[2].ID {
		t.Errorf("moved = %+v", got)
	}
}

func TestMoveFolderToTop(t *testing.T) {
	s := folderStore(t)
	c := mkChain(t, s, nil, "A", "Docs")
	got, err := s.UpdateFolder(c[1].ID, FolderChange{Move: true})
	if err != nil {
		t.Fatal(err)
	}
	if got.ParentID != nil || getFolder(t, s, "checks", c[1].ID).ParentID != nil {
		t.Errorf("moved = %+v", got)
	}
	other := mkFolder(t, s, "checks", &c[0].ID, "docs")
	wantUpdateErr(t, s, other.ID, FolderChange{Move: true}, ErrFolderNameTaken)
	// A rename in the same change is what has to be free in the target.
	if got, err := s.UpdateFolder(other.ID, FolderChange{Move: true, Name: strp("Notes")}); err != nil || got.ParentID != nil || got.Name != "Notes" {
		t.Errorf("move and rename = %+v, %v", got, err)
	}
}

func TestMoveFolderOtherScreen(t *testing.T) {
	s := folderStore(t)
	f := mkFolder(t, s, "checks", nil, "Docs")
	rules := mkFolder(t, s, "rules", nil, "Edge")
	wantUpdateErr(t, s, f.ID, FolderChange{Move: true, ParentID: &rules.ID}, ErrFolderNotFound)
}

func TestFolderPositionStored(t *testing.T) {
	s := folderStore(t)
	a := mkFolder(t, s, "checks", nil, "a")
	b := mkFolder(t, s, "checks", nil, "b")
	three := 3
	got, err := s.UpdateFolder(a.ID, FolderChange{Position: &three})
	if err != nil {
		t.Fatal(err)
	}
	if got.Position != 3 || got.Name != "a" {
		t.Errorf("returned = %+v", got)
	}
	folders, _, err := s.Folders("checks")
	if err != nil {
		t.Fatal(err)
	}
	if len(folders) != 2 || folders[0].ID != a.ID || folders[0].Position != 3 || folders[1].ID != b.ID {
		t.Errorf("order = %+v", folders)
	}
}

// putItem places an item ref in a folder of the checks screen.
func putItem(t *testing.T, s *Store, ref string, folder int64) {
	t.Helper()
	if _, err := s.db.Exec(`INSERT INTO folder_items (screen, item_ref, folder_id) VALUES ('checks', ?, ?)`, ref, folder); err != nil {
		t.Fatalf("place %s: %v", ref, err)
	}
}

// deleteFolder deletes a folder and returns what the checks screen then holds.
func deleteFolder(t *testing.T, s *Store, id int64) ([]Folder, map[string]int64) {
	t.Helper()
	if err := s.DeleteFolder(id); err != nil {
		t.Fatal(err)
	}
	folders, items, err := s.Folders("checks")
	if err != nil {
		t.Fatal(err)
	}
	return folders, items
}

func TestDeleteFolderMovesToParent(t *testing.T) {
	s := folderStore(t)
	infra := mkFolder(t, s, "checks", nil, "Infrastructure")
	remote := mkFolder(t, s, "checks", &infra.ID, "Remote access")
	docs := mkFolder(t, s, "checks", &infra.ID, "Docs")
	putItem(t, s, "host1/ssh", remote.ID)
	putItem(t, s, "host2/ssh", docs.ID)
	folders, items := deleteFolder(t, s, remote.ID)
	if items["host1/ssh"] != infra.ID || items["host2/ssh"] != docs.ID {
		t.Errorf("items = %v", items)
	}
	if len(folders) != 2 || folders[0].ID != docs.ID || folders[1].ID != infra.ID {
		t.Errorf("folders = %+v", folders)
	}
}

func TestDeleteTopFolderUnfiles(t *testing.T) {
	s := folderStore(t)
	top := mkFolder(t, s, "checks", nil, "Infrastructure")
	docs := mkFolder(t, s, "checks", &top.ID, "Docs")
	putItem(t, s, "host1/web", top.ID)
	folders, items := deleteFolder(t, s, top.ID)
	if _, filed := items["host1/web"]; filed {
		t.Errorf("items = %v", items)
	}
	if len(folders) != 1 || folders[0].ID != docs.ID || folders[0].ParentID != nil {
		t.Errorf("folders = %+v", folders)
	}
}

func TestDeleteFolderMergesRecursively(t *testing.T) {
	s := folderStore(t)
	p := mkFolder(t, s, "checks", nil, "P")
	d := mkFolder(t, s, "checks", &p.ID, "D")
	gone := mkChain(t, s, &d.ID, "Apps", "Web")
	kept := mkChain(t, s, &p.ID, "apps", "web")
	putItem(t, s, "host1/w1", gone[1].ID)
	putItem(t, s, "host1/d", d.ID)
	putItem(t, s, "host1/w2", kept[1].ID)
	putItem(t, s, "host1/p", kept[0].ID)
	folders, items := deleteFolder(t, s, d.ID)
	want := map[string]int64{"host1/w1": kept[1].ID, "host1/w2": kept[1].ID, "host1/d": p.ID, "host1/p": kept[0].ID}
	if !maps.Equal(items, want) {
		t.Errorf("items = %v, want %v", items, want)
	}
	// Sorted by name: apps, P, web.
	if len(folders) != 3 || folders[0].ID != kept[0].ID || folders[1].ID != p.ID || folders[2].ID != kept[1].ID {
		t.Fatalf("folders = %+v", folders)
	}
	if *folders[0].ParentID != p.ID || *folders[2].ParentID != kept[0].ID {
		t.Errorf("parents = %+v", folders)
	}
}

// A child may carry the deleted folder's own name, which is free once that
// folder is gone: no merge into it and no clash with it.
func TestDeleteFolderWithChildOfSameName(t *testing.T) {
	s := folderStore(t)
	p := mkFolder(t, s, "checks", nil, "P")
	for _, parent := range []*int64{&p.ID, nil} {
		c := mkChain(t, s, parent, "Docs", "Docs")
		putItem(t, s, "host1/"+c[1].Name, c[1].ID)
		_, items := deleteFolder(t, s, c[0].ID)
		got := getFolder(t, s, "checks", c[1].ID)
		if (got.ParentID == nil) != (parent == nil) || parent != nil && *got.ParentID != *parent {
			t.Errorf("child = %+v", got)
		}
		if items["host1/Docs"] != c[1].ID {
			t.Errorf("items = %v", items)
		}
		deleteFolder(t, s, c[1].ID)
		if _, err := s.db.Exec(`DELETE FROM folder_items`); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDeleteFolderTwiceIsNotFound(t *testing.T) {
	s := folderStore(t)
	f := mkFolder(t, s, "checks", nil, "Docs")
	if err := s.DeleteFolder(f.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteFolder(f.ID); !errors.Is(err, ErrFolderNotFound) {
		t.Errorf("second delete = %v", err)
	}
}

func TestDeleteFolderIsOneTransaction(t *testing.T) {
	s := folderStore(t)
	p := mkFolder(t, s, "checks", nil, "P")
	d := mkFolder(t, s, "checks", &p.ID, "D")
	sub := mkFolder(t, s, "checks", &d.ID, "Apps")
	mkFolder(t, s, "checks", &p.ID, "apps")
	putItem(t, s, "host1/web", sub.ID)
	putItem(t, s, "host2/web", d.ID)
	deleteFolder(t, s, d.ID)
	for _, q := range []string{
		`SELECT count(*) FROM pragma_foreign_key_check`,
		`SELECT count(*) FROM folder_items WHERE folder_id NOT IN (SELECT id FROM folders)`,
	} {
		var n int
		if err := s.db.QueryRow(q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("%s = %d", q, n)
		}
	}
}

func wantPlacements(t *testing.T, s *Store, screen string, want map[string]int64) {
	t.Helper()
	_, items, err := s.Folders(screen)
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(items, want) {
		t.Errorf("%s placements = %v, want %v", screen, items, want)
	}
}

func mustPlace(t *testing.T, s *Store, screen string, folder *int64, refs ...string) {
	t.Helper()
	if err := s.PlaceItems(screen, refs, folder); err != nil {
		t.Fatalf("place %v: %v", refs, err)
	}
}

func TestPlaceItems(t *testing.T) {
	s := folderStore(t)
	f := mkFolder(t, s, "checks", nil, "F")
	g := mkFolder(t, s, "checks", nil, "G")
	mustPlace(t, s, "checks", &f.ID, "host1/web", "host2/db")
	wantPlacements(t, s, "checks", map[string]int64{"host1/web": f.ID, "host2/db": f.ID})
	mustPlace(t, s, "checks", &g.ID, "host1/web")
	wantPlacements(t, s, "checks", map[string]int64{"host1/web": g.ID, "host2/db": f.ID})
	mustPlace(t, s, "checks", nil, "host1/web")
	wantPlacements(t, s, "checks", map[string]int64{"host2/db": f.ID})
}

func TestPlaceItemsValidates(t *testing.T) {
	s := folderStore(t)
	checks := mkFolder(t, s, "checks", nil, "F")
	rules := mkFolder(t, s, "rules", nil, "F")
	many := func(n int) []string {
		refs := make([]string, n)
		for i := range refs {
			refs[i] = "host1/c" + strconv.Itoa(i)
		}
		return refs
	}
	long := "host1/" + strings.Repeat("x", 195)
	missing := int64(999)
	for _, c := range []struct {
		name   string
		screen string
		refs   []string
		folder *int64
		want   error
	}{
		{"no refs", "checks", nil, &checks.ID, ErrFolderRef},
		{"501 refs", "checks", many(501), &checks.ID, ErrFolderRef},
		{"empty ref", "checks", []string{""}, &checks.ID, ErrFolderRef},
		{"check ref without slash", "checks", []string{"host1"}, &checks.ID, ErrFolderRef},
		{"rule ref not a number", "rules", []string{"x"}, &rules.ID, ErrFolderRef},
		{"rule ref zero", "rules", []string{"0"}, &rules.ID, ErrFolderRef},
		{"rule ref negative", "rules", []string{"-1"}, &rules.ID, ErrFolderRef},
		{"rule ref padded", "rules", []string{"05"}, &rules.ID, ErrFolderRef},
		{"ref of 201 characters", "checks", []string{long}, &checks.ID, ErrFolderRef},
		{"one bad ref of two", "checks", []string{"host1/web", "host2"}, &checks.ID, ErrFolderRef},
		{"bad ref when unfiling", "checks", []string{""}, nil, ErrFolderRef},
		{"folder of the other screen", "checks", []string{"host1/web"}, &rules.ID, ErrFolderNotFound},
		{"missing folder", "checks", []string{"host1/web"}, &missing, ErrFolderNotFound},
		{"unknown screen", "maps", []string{"host1/web"}, nil, ErrFolderScreen},
	} {
		if err := s.PlaceItems(c.screen, c.refs, c.folder); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	wantPlacements(t, s, "checks", map[string]int64{})
	wantPlacements(t, s, "rules", map[string]int64{})

	// The limits themselves are allowed.
	mustPlace(t, s, "checks", &checks.ID, many(500)...)
	mustPlace(t, s, "checks", &checks.ID, long[:200])
}

func TestDeleteRuleRemovesPlacement(t *testing.T) {
	s := folderStore(t)
	r, err := s.InsertRule(engine.Rule{Name: "down", Type: engine.TypeAvailability, Severity: engine.SevCritical, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	ref := strconv.FormatInt(r.ID, 10)
	checks := mkFolder(t, s, "checks", nil, "F")
	rules := mkFolder(t, s, "rules", nil, "F")
	mustPlace(t, s, "rules", &rules.ID, ref)
	// Only a row written past PlaceItems can give the checks screen this ref.
	if _, err := s.db.Exec(`INSERT INTO folder_items (screen, item_ref, folder_id) VALUES ('checks', ?, ?)`, ref, checks.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteRule(r.ID); err != nil {
		t.Fatal(err)
	}
	wantPlacements(t, s, "rules", map[string]int64{})
	wantPlacements(t, s, "checks", map[string]int64{ref: checks.ID})
	if err := s.DeleteRule(r.ID); !errors.Is(err, engine.ErrNotFound) {
		t.Errorf("second delete = %v, want %v", err, engine.ErrNotFound)
	}
}
