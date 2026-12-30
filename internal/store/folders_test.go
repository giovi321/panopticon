package store

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
