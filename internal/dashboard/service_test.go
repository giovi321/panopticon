package dashboard

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/store"
)

func newService(t *testing.T, now *time.Time) *Service {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return &Service{Store: db, Now: func() time.Time { return *now }}
}

func TestEveryApplyStoresAVersionAndRollbackIsOne(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	s := newService(t, &now)
	web := Meta{Actor: "alex", Source: store.SourceWeb}
	mcp := Meta{Actor: "ops-laptop", Source: store.SourceMCP, Note: "design"}

	d, err := s.Load("home")
	if err != nil || !d.IsDefault || d.Version != 0 {
		t.Fatalf("default: %+v %v", d, err)
	}
	a := Layout{Cards: []Card{{ID: "fleet", Type: "hosts", X: 0, Y: 0, W: 12, H: 8}}}
	d, err = s.Apply("home", nil, a, web)
	if err != nil || d.Version != 1 || d.IsDefault || d.Name != "Home" {
		t.Fatalf("first apply: %+v %v", d, err)
	}
	now = now.Add(time.Minute)
	name := "Desk"
	b := Layout{Cards: []Card{{ID: "p", Type: "issues", X: 0, Y: 0, W: 12, H: 8}}}
	if d, err = s.Apply("home", &name, b, mcp); err != nil || d.Version != 2 || d.Name != "Desk" {
		t.Fatalf("second apply: %+v %v", d, err)
	}
	vs, err := s.Versions("home")
	if err != nil || len(vs) != 2 || vs[0].N != 2 || vs[0].Actor != "ops-laptop" || vs[0].Source != "mcp" || vs[0].Note != "design" ||
		vs[1].Actor != "alex" || vs[1].Source != "web" || !vs[0].At.Equal(now) || vs[0].Cards != 1 {
		t.Fatalf("versions: %+v %v", vs, err)
	}
	// A refused layout stores nothing.
	if _, err := s.Apply("home", nil, Layout{Cards: []Card{{ID: "x", Type: "radar", W: 3, H: 3}}}, web); !errors.Is(err, ErrInvalid) {
		t.Fatalf("refused layout: %v", err)
	}
	if vs, _ = s.Versions("home"); len(vs) != 2 {
		t.Fatalf("a refused layout stored a version: %d", len(vs))
	}
	now = now.Add(time.Minute)
	d, err = s.Rollback("home", 1, Meta{Actor: "alex", Source: store.SourceWeb})
	if err != nil || d.Version != 3 || d.Name != "Desk" || len(d.Layout.Cards) != 1 || d.Layout.Cards[0].ID != "fleet" {
		t.Fatalf("rollback: %+v %v", d, err)
	}
	vs, _ = s.Versions("home")
	if len(vs) != 3 || vs[0].Note != "rollback to version 1" || vs[0].Source != "web" {
		t.Fatalf("the rollback is a version of its own: %+v", vs[0])
	}
	if _, err := s.Rollback("home", 99, web); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing version: %v", err)
	}
	if _, err := s.Load("desk"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other id: %v", err)
	}
	d, err = s.Reset("home", web)
	if err != nil || !d.IsDefault || d.Version != 4 {
		t.Fatalf("reset: %+v %v", d, err)
	}
	if v, _ := s.Version("home", 4); !strings.Contains(string(v.Layout), `"id":"issues"`) || v.Note == "" {
		t.Fatalf("reset version: %+v", v)
	}
	set, err := s.Settings()
	if err != nil || set.Advanced {
		t.Fatalf("settings: %+v %v", set, err)
	}
	if err := s.PutSettings(Settings{Advanced: true}); err != nil {
		t.Fatal(err)
	}
	if d, _ = s.Load("home"); !d.Advanced {
		t.Fatal("advanced switch lost")
	}
}
