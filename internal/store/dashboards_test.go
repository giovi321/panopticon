package store

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDashboardRoundTrip(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if r, ok, err := s.Dashboard("home"); !ok || err != nil || r.Name != "Home" || len(r.Layout) != 0 {
		t.Fatalf("fresh database: %+v ok %v err %v", r, ok, err)
	}
	if _, err := s.PutDashboard("home", "Home", json.RawMessage(`{"version":1,"cards":[]}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutDashboard("home", "Desk", json.RawMessage(`{"version":1,"cards":[],"css":""}`)); err != nil {
		t.Fatal(err)
	}
	row, ok, err := s.Dashboard("home")
	if err != nil || !ok || row.Name != "Desk" || string(row.Layout) != `{"version":1,"cards":[],"css":""}` || row.UpdatedAt.IsZero() {
		t.Fatalf("row %+v ok %v err %v", row, ok, err)
	}
	if _, err := s.PutDashboard("home", "Home", json.RawMessage(`{`)); err == nil {
		t.Fatal("invalid JSON stored")
	}
	if err := s.DeleteDashboard("home"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Dashboard("home"); ok {
		t.Fatal("deleted dashboard still there")
	}
}

func TestDashboardPagesMigration(t *testing.T) {
	dir := t.TempDir()
	saved := openAt(t, filepath.Join(dir, "a.db"), 24)
	if _, err := saved.PutDashboard("home", "Desk", json.RawMessage(`{"version":1,"cards":[],"css":"x"}`)); err != nil {
		t.Fatal(err)
	}
	bare := openAt(t, filepath.Join(dir, "b.db"), 24)
	for _, s := range []*Store{saved, bare} {
		defer s.Close()
		if err := s.migrateTo(0); err != nil {
			t.Fatal(err)
		}
	}
	if r, ok, _ := saved.Dashboard("home"); !ok || r.Name != "Desk" || r.Position != 0 || !strings.Contains(string(r.Layout), `"css":"x"`) {
		t.Fatalf("saved home: %+v %v", r, ok)
	}
	if r, ok, _ := bare.Dashboard("home"); !ok || r.Name != "Home" || r.Position != 0 || len(r.Layout) != 0 {
		t.Fatalf("inserted home: %+v %v", r, ok)
	}
}

func dashboardIDs(t *testing.T, s *Store) []string {
	t.Helper()
	rows, err := s.Dashboards()
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for i, r := range rows {
		if r.Position != i {
			t.Fatalf("row %s position %d, want %d", r.ID, r.Position, i)
		}
		ids = append(ids, r.ID)
	}
	return ids
}

func TestDashboardPagesCRUD(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	if got := strings.Join(dashboardIDs(t, s), ","); got != "home" {
		t.Fatalf("fresh ids %s", got)
	}
	row, err := s.CreateDashboard("lab", "Lab", at)
	if err != nil || row.ID != "lab" || row.Name != "Lab" || row.Position != 1 || len(row.Layout) != 0 || !row.UpdatedAt.Equal(at) {
		t.Fatalf("create: %+v %v", row, err)
	}
	if _, err := s.CreateDashboard("lab", "Again", at); !errors.Is(err, ErrDashboardExists) {
		t.Fatalf("duplicate create: %v", err)
	}
	if r, _, _ := s.Dashboard("lab"); r.Name != "Lab" {
		t.Fatalf("duplicate create changed the row: %+v", r)
	}
	if got := strings.Join(dashboardIDs(t, s), ","); got != "home,lab" {
		t.Fatalf("ids %s", got)
	}
	if err := s.SetDashboardOrder([]string{"lab", "home"}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(dashboardIDs(t, s), ","); got != "lab,home" {
		t.Fatalf("ordered ids %s", got)
	}
	before, _, _ := s.Dashboard("lab")
	if ok, err := s.RenameDashboard("lab", "Rack"); !ok || err != nil {
		t.Fatalf("rename: %v %v", ok, err)
	}
	after, ok, _ := s.Dashboard("lab")
	if !ok || after.Name != "Rack" || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatalf("renamed: %+v (before %+v)", after, before)
	}
	if ok, err := s.RenameDashboard("nope", "x"); ok || err != nil {
		t.Fatalf("rename missing: %v %v", ok, err)
	}
	m := VersionMeta{At: at, Actor: "t", Source: SourceWeb}
	if _, err := s.PutDashboardVersioned("lab", "Rack", json.RawMessage(`{"version":1,"cards":[]}`), m); err != nil {
		t.Fatal(err)
	}
	if vs, _ := s.DashboardVersions("lab", 10); len(vs) != 1 {
		t.Fatalf("versions before delete: %d", len(vs))
	}
	if err := s.DeleteDashboard("lab"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Dashboard("lab"); ok {
		t.Fatal("deleted page still there")
	}
	if vs, err := s.DashboardVersions("lab", 10); err != nil || len(vs) != 0 {
		t.Fatalf("versions after delete: %v %v", vs, err)
	}
}

func TestResetKeepsTheRow(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	if _, err := s.CreateDashboard("lab", "Lab", at); err != nil {
		t.Fatal(err)
	}
	if err := s.SetDashboardOrder([]string{"lab", "home"}); err != nil {
		t.Fatal(err)
	}
	m := VersionMeta{At: at, Actor: "t", Source: SourceWeb}
	one := json.RawMessage(`{"version":1,"cards":[{"id":"a","type":"gauge","x":0,"y":0,"w":3,"h":3}]}`)
	if _, err := s.PutDashboardVersioned("home", "Desk", one, m); err != nil {
		t.Fatal(err)
	}
	def := json.RawMessage(`{"version":1,"cards":[]}`)
	m.At = at.Add(time.Hour)
	if _, err := s.ResetDashboardVersioned("home", "Desk", def, m); err != nil {
		t.Fatal(err)
	}
	r, ok, _ := s.Dashboard("home")
	if !ok || r.Name != "Desk" || r.Position != 1 || len(r.Layout) != 0 || !r.UpdatedAt.Equal(m.At) {
		t.Fatalf("after reset: %+v %v", r, ok)
	}
	vs, _ := s.DashboardVersions("home", 10)
	if len(vs) != 2 {
		t.Fatalf("versions: %d", len(vs))
	}
}
