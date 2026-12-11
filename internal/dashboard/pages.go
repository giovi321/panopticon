package dashboard

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/store"
)

// MaxPages is the most pages one installation holds, home included.
const MaxPages = 20

// maxSlugLen is the longest page id; it matches the card id pattern.
const maxSlugLen = 40

// Page is one dashboard page as the tab bar lists it.
type Page struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Position int    `json:"position"`
	// IsDefault is true while no layout is stored for the page.
	IsDefault bool   `json:"isDefault"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

// Slug turns a page name into an id: lower case ASCII letters and digits,
// runs of anything else become one dash, at most 40 characters, no dash at
// either end. A name without any usable character gives "page".
func Slug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
		} else {
			dash = true
		}
	}
	s := b.String()
	if len(s) > maxSlugLen {
		s = s[:maxSlugLen]
	}
	s = strings.TrimRight(s, "-")
	if s == "" {
		return "page"
	}
	return s
}

// Pages lists the pages in order. A store without a home row (older test
// stores) lists home first as the default page.
func (s *Service) Pages() ([]Page, error) {
	rows, err := s.Store.Dashboards()
	if err != nil {
		return nil, err
	}
	var out []Page
	hasHome := false
	for _, r := range rows {
		if r.ID == HomeID {
			hasHome = true
		}
	}
	if !hasHome {
		out = append(out, Page{ID: HomeID, Name: "Home", IsDefault: true})
	}
	for _, r := range rows {
		p := Page{ID: r.ID, Name: r.Name, IsDefault: len(r.Layout) == 0}
		if !p.IsDefault {
			p.UpdatedAt = r.UpdatedAt.UTC().Format(time.RFC3339)
		}
		out = append(out, p)
	}
	for i := range out {
		out[i].Position = i
	}
	return out, nil
}

// First returns the id of the first page, the one the Status screen opens.
func (s *Service) First() (string, error) {
	ps, err := s.Pages()
	if err != nil {
		return "", err
	}
	if len(ps) == 0 {
		return HomeID, nil
	}
	return ps[0].ID, nil
}

// Resolve maps an empty id to the first page and checks any other id.
func (s *Service) Resolve(id string) (string, error) {
	if id == "" {
		return s.First()
	}
	if err := s.known(id); err != nil {
		return "", err
	}
	return id, nil
}

// Create adds an empty page named name, with an id made from the name.
func (s *Service) Create(name string) (Out, error) {
	if err := CheckName(name); err != nil {
		return Out{}, err
	}
	ps, err := s.Pages()
	if err != nil {
		return Out{}, err
	}
	if len(ps) >= MaxPages {
		return Out{}, invalid("at most %d pages", MaxPages)
	}
	taken := map[string]bool{HomeID: true}
	for _, p := range ps {
		taken[p.ID] = true
	}
	base := Slug(name)
	id := base
	for n := 2; taken[id]; n++ {
		suffix := fmt.Sprintf("-%d", n)
		b := base
		if len(b)+len(suffix) > maxSlugLen {
			b = strings.TrimRight(b[:maxSlugLen-len(suffix)], "-")
		}
		id = b + suffix
	}
	if _, err := s.Store.CreateDashboard(id, name, s.now()); err != nil {
		if errors.Is(err, store.ErrDashboardExists) {
			return Out{}, invalid("a page with id %s exists", id)
		}
		return Out{}, err
	}
	return s.Load(id)
}

// UpdatePage renames a page, moves it, or both. position is the target
// index, 0 to the last page. The inputs are checked before anything changes.
func (s *Service) UpdatePage(id string, name *string, position *int) ([]Page, error) {
	if err := s.known(id); err != nil {
		return nil, err
	}
	if name == nil && position == nil {
		return nil, invalid("give a name or a position")
	}
	if name != nil {
		if err := CheckName(*name); err != nil {
			return nil, err
		}
	}
	ps, err := s.Pages()
	if err != nil {
		return nil, err
	}
	if position != nil && (*position < 0 || *position >= len(ps)) {
		return nil, invalid("position must be 0 to %d", len(ps)-1)
	}
	if name != nil {
		ok, err := s.Store.RenameDashboard(id, *name)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("%w: dashboard %s does not exist", ErrNotFound, id)
		}
	}
	if position != nil {
		ids := make([]string, 0, len(ps))
		for _, p := range ps {
			if p.ID != id {
				ids = append(ids, p.ID)
			}
		}
		ids = append(ids[:*position], append([]string{id}, ids[*position:]...)...)
		if err := s.Store.SetDashboardOrder(ids); err != nil {
			return nil, err
		}
	}
	return s.Pages()
}

// DeletePage removes a page with its versions and renumbers the rest.
// Home cannot be deleted.
func (s *Service) DeletePage(id string) ([]Page, error) {
	if err := s.known(id); err != nil {
		return nil, err
	}
	if id == HomeID {
		return nil, invalid("the %s page cannot be deleted", HomeID)
	}
	if err := s.Store.DeleteDashboard(id); err != nil {
		return nil, err
	}
	ps, err := s.Pages()
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(ps))
	for _, p := range ps {
		ids = append(ids, p.ID)
	}
	if err := s.Store.SetDashboardOrder(ids); err != nil {
		return nil, err
	}
	return s.Pages()
}
