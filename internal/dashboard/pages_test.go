package dashboard

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/store"
)

func ids(t *testing.T, s *Service) []string {
	t.Helper()
	ps, err := s.Pages()
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.ID
		if p.Position != i {
			t.Fatalf("page %s has position %d, want %d", p.ID, p.Position, i)
		}
	}
	return out
}

func wantIDs(t *testing.T, s *Service, want ...string) {
	t.Helper()
	if got := ids(t, s); !reflect.DeepEqual(got, want) {
		t.Fatalf("pages = %v, want %v", got, want)
	}
}

func ptr[T any](v T) *T { return &v }

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{
		"Home": "home", "Rack & UPS": "rack-ups", "  Über  Disks ": "ber-disks", "!!!": "page",
		strings.Repeat("a", 39) + " b": strings.Repeat("a", 39), // cut to 40, then no trailing dash
	} {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCreateRenameMoveDelete(t *testing.T) {
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	s := newService(t, &now)

	d, err := s.Create("Rack")
	if err != nil || d.ID != "rack" || !d.IsDefault || len(d.Layout.Cards) != 0 || d.Name != "Rack" {
		t.Fatalf("create: %+v %v", d, err)
	}
	if d, err = s.Create("rack!"); err != nil || d.ID != "rack-2" {
		t.Fatalf("second create: %+v %v", d, err)
	}
	if _, err := s.Create(""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty name: %v", err)
	}
	wantIDs(t, s, "home", "rack", "rack-2")

	ps, err := s.UpdatePage("rack-2", nil, ptr(0))
	if err != nil || len(ps) != 3 || ps[0].ID != "rack-2" || ps[0].Position != 0 {
		t.Fatalf("move: %+v %v", ps, err)
	}
	wantIDs(t, s, "rack-2", "home", "rack")
	if first, err := s.First(); err != nil || first != "rack-2" {
		t.Fatalf("first: %q %v", first, err)
	}
	if id, err := s.Resolve(""); err != nil || id != "rack-2" {
		t.Fatalf("resolve empty: %q %v", id, err)
	}
	if id, err := s.Resolve("rack"); err != nil || id != "rack" {
		t.Fatalf("resolve rack: %q %v", id, err)
	}
	for _, bad := range []string{"nope", "Bad Id"} {
		if _, err := s.Resolve(bad); !errors.Is(err, ErrNotFound) {
			t.Fatalf("resolve %q: %v", bad, err)
		}
	}

	ps, err = s.UpdatePage("home", ptr("Desk"), nil)
	if err != nil {
		t.Fatal(err)
	}
	var home *Page
	for i := range ps {
		if ps[i].ID == "home" {
			home = &ps[i]
		}
	}
	if home == nil || home.Name != "Desk" {
		t.Fatalf("rename: %+v", ps)
	}
	if d, _ = s.Load("home"); d.Name != "Desk" {
		t.Fatalf("renamed home loads as %q", d.Name)
	}

	for _, c := range []struct {
		name string
		pos  *int
	}{{"", ptr(3)}, {"", ptr(-1)}, {"", nil}} {
		var nm *string
		if c.name != "" {
			nm = &c.name
		}
		if _, err := s.UpdatePage("rack", nm, c.pos); !errors.Is(err, ErrInvalid) {
			t.Fatalf("update rack %v: %v", c.pos, err)
		}
		wantIDs(t, s, "rack-2", "home", "rack")
	}
	if _, err := s.UpdatePage("rack", ptr(""), nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty rename: %v", err)
	}
	if _, err := s.UpdatePage("nope", ptr("x"), nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update unknown: %v", err)
	}

	if _, err := s.DeletePage("home"); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "cannot be deleted") {
		t.Fatalf("delete home: %v", err)
	}
	if _, err := s.DeletePage("nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete unknown: %v", err)
	}
	if _, err := s.Apply("rack", nil, Layout{Cards: []Card{{ID: "p", Type: "issues", X: 0, Y: 0, W: 12, H: 8}}}, Meta{Actor: "ops-laptop", Source: store.SourceWeb}); err != nil {
		t.Fatal(err)
	}
	ps, err = s.DeletePage("rack")
	if err != nil || len(ps) != 2 || ps[0].ID != "rack-2" || ps[1].ID != "home" || ps[0].Position != 0 || ps[1].Position != 1 {
		t.Fatalf("delete: %+v %v", ps, err)
	}
	wantIDs(t, s, "rack-2", "home")
	if _, err := s.Load("rack"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("load deleted: %v", err)
	}
	if _, err := s.Versions("rack"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("versions of deleted: %v", err)
	}
	// Apply on an unknown id is refused and creates no row.
	if _, err := s.Apply("ghost", nil, Layout{}, Meta{Source: store.SourceWeb}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("apply unknown: %v", err)
	}
	wantIDs(t, s, "rack-2", "home")
}

func TestCreateKeepsIDWithinLimit(t *testing.T) {
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	s := newService(t, &now)
	long := strings.Repeat("a", 60)
	a, err := s.Create(long)
	if err != nil || len(a.ID) != 40 {
		t.Fatalf("first: %q %v", a.ID, err)
	}
	b, err := s.Create(long)
	if err != nil || b.ID != strings.Repeat("a", 38)+"-2" {
		t.Fatalf("second: %q %v", b.ID, err)
	}
	if h, err := s.Create("Home"); err != nil || h.ID != "home-2" {
		t.Fatalf("home name: %q %v", h.ID, err)
	}
}

func TestMaxPages(t *testing.T) {
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	s := newService(t, &now)
	for i := 0; i < MaxPages-1; i++ { // home is the first page
		if _, err := s.Create("Page"); err != nil {
			t.Fatalf("create %d: %v", i, err)
		}
	}
	if ps, _ := s.Pages(); len(ps) != MaxPages {
		t.Fatalf("pages = %d", len(ps))
	}
	if _, err := s.Create("One more"); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "at most 20 pages") {
		t.Fatalf("over the limit: %v", err)
	}
}

func TestResetPerPage(t *testing.T) {
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	s := newService(t, &now)
	web := Meta{Actor: "alex", Source: store.SourceWeb}
	card := Layout{Cards: []Card{{ID: "s", Type: "stat", X: 0, Y: 0, W: 3, H: 2}}}

	if _, err := s.Create("Rack"); err != nil {
		t.Fatal(err)
	}
	if d, err := s.Apply("rack", nil, card, web); err != nil || d.IsDefault || len(d.Layout.Cards) != 1 {
		t.Fatalf("apply: %+v %v", d, err)
	}
	d, err := s.Reset("rack", web)
	if err != nil || len(d.Layout.Cards) != 0 || !d.IsDefault || d.Name != "Rack" || d.UpdatedAt != "" {
		t.Fatalf("reset rack: %+v %v", d, err)
	}
	if v, err := s.Version("rack", d.Version); err != nil || v.Note != "reset to an empty page" {
		t.Fatalf("reset rack note: %+v %v", v, err)
	}
	wantIDs(t, s, "home", "rack")

	if _, err := s.UpdatePage("home", ptr("Desk"), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply("home", nil, card, web); err != nil {
		t.Fatal(err)
	}
	d, err = s.Reset("home", web)
	if err != nil || len(d.Layout.Cards) != len(Default().Cards) || !d.IsDefault || d.Name != "Desk" {
		t.Fatalf("reset home: %+v %v", d, err)
	}
	if v, err := s.Version("home", d.Version); err != nil || v.Note != "reset to the default layout" {
		t.Fatalf("reset home note: %+v %v", v, err)
	}
}

func TestPagesListState(t *testing.T) {
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	s := newService(t, &now)
	if _, err := s.Create("Rack"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply("rack", nil, Layout{Cards: []Card{{ID: "s", Type: "stat", X: 0, Y: 0, W: 3, H: 2}}}, Meta{Source: store.SourceWeb}); err != nil {
		t.Fatal(err)
	}
	ps, err := s.Pages()
	if err != nil || len(ps) != 2 {
		t.Fatalf("pages: %+v %v", ps, err)
	}
	if !ps[0].IsDefault || ps[0].UpdatedAt != "" || ps[1].IsDefault || ps[1].UpdatedAt != now.Format(time.RFC3339) {
		t.Fatalf("state: %+v", ps)
	}
}

// noHomeStore lists no home row, like the stores of older tests.
type noHomeStore struct{ Store }

func (noHomeStore) Dashboards() ([]store.DashboardRow, error) { return nil, nil }
func (noHomeStore) Dashboard(id string) (store.DashboardRow, bool, error) {
	return store.DashboardRow{}, false, nil
}

func TestPagesListsMissingHomeFirst(t *testing.T) {
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	real := newService(t, &now)
	s := &Service{Store: noHomeStore{Store: real.Store}}
	ps, err := s.Pages()
	if err != nil || len(ps) != 1 || ps[0].ID != HomeID || ps[0].Name != "Home" || !ps[0].IsDefault || ps[0].Position != 0 {
		t.Fatalf("pages: %+v %v", ps, err)
	}
	if d, err := s.Load(HomeID); err != nil || d.Name != "Home" || !d.IsDefault || len(d.Layout.Cards) != len(Default().Cards) {
		t.Fatalf("load: %+v %v", d, err)
	}
}

func TestBlankNamesRefused(t *testing.T) {
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	s := newService(t, &now)
	for _, n := range []string{"", " ", "\t \n"} {
		if _, err := s.Create(n); !errors.Is(err, ErrInvalid) {
			t.Fatalf("Create(%q) = %v, want ErrInvalid", n, err)
		}
	}
	a, err := s.Create("Ops")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdatePage(a.ID, ptr("   "), nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("rename to blanks = %v, want ErrInvalid", err)
	}
}
