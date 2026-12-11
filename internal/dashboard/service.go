package dashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/giovi321/panopticon/internal/store"
)

// ErrNotFound marks a dashboard or a layout version that does not exist.
var ErrNotFound = errors.New("not found")

// SettingsKey is the settings row of the dashboard switches.
const SettingsKey = "dashboard"

// Settings are the dashboard switches edited in Settings.
type Settings struct {
	// Advanced adds the Advanced tab with card CSS and applies the stored
	// card and dashboard CSS. Off by default.
	Advanced bool `json:"advanced"`
}

// Store keeps the dashboards, their versions and the dashboard settings; the
// SQLite store implements it.
type Store interface {
	Dashboard(id string) (store.DashboardRow, bool, error)
	Dashboards() ([]store.DashboardRow, error)
	CreateDashboard(id, name string, at time.Time) (store.DashboardRow, error)
	RenameDashboard(id, name string) (bool, error)
	SetDashboardOrder(ids []string) error
	DeleteDashboard(id string) error
	PutDashboardVersioned(id, name string, layout json.RawMessage, m store.VersionMeta) (int, error)
	ResetDashboardVersioned(id, name string, defaultLayout json.RawMessage, m store.VersionMeta) (int, error)
	DashboardVersions(id string, limit int) ([]store.DashboardVersion, error)
	DashboardVersionOf(id string, n int) (store.DashboardVersion, bool, error)
	Setting(key string) (json.RawMessage, bool, error)
	PutSetting(key string, value json.RawMessage) error
}

// Out is a dashboard as the API and the MCP tools show it.
type Out struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Layout    Layout `json:"layout"`
	IsDefault bool   `json:"isDefault"`
	UpdatedAt string `json:"updatedAt,omitempty"`
	// Advanced repeats the Settings switch, so the Status screen knows
	// whether to apply the CSS without a second request.
	Advanced bool `json:"advanced"`
	// Version is the number of the version this call stored; 0 on a read.
	Version int `json:"version,omitempty"`
}

// Meta says who changed a dashboard and from where.
type Meta struct {
	Actor  string
	Source string // store.SourceWeb or store.SourceMCP
	Note   string
}

// Service reads and writes dashboards. Every write stores a numbered
// version, whichever way it came in, so the web save and the MCP tools
// share one path.
type Service struct {
	Store Store
	Now   func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// known answers ErrNotFound for an id that is no page. Home always exists;
// any other id needs a row.
func (s *Service) known(id string) error {
	if id == HomeID {
		return nil
	}
	if cardID.MatchString(id) {
		_, ok, err := s.Store.Dashboard(id)
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
	}
	return fmt.Errorf("%w: dashboard %s does not exist", ErrNotFound, id)
}

// pageDefault is the layout a page shows while none is stored.
func pageDefault(id string) Layout {
	if id == HomeID {
		return Default()
	}
	return Layout{Version: 1, Cards: []Card{}}
}

// Settings reads the dashboard switches.
func (s *Service) Settings() (Settings, error) {
	var set Settings
	raw, ok, err := s.Store.Setting(SettingsKey)
	if err != nil || !ok {
		return set, err
	}
	err = json.Unmarshal(raw, &set)
	return set, err
}

// PutSettings stores the dashboard switches.
func (s *Service) PutSettings(set Settings) error {
	raw, _ := json.Marshal(set)
	return s.Store.PutSetting(SettingsKey, raw)
}

// Load returns the stored dashboard, or the default one.
func (s *Service) Load(id string) (Out, error) {
	if err := s.known(id); err != nil {
		return Out{}, err
	}
	set, err := s.Settings()
	if err != nil {
		return Out{}, err
	}
	out := Out{ID: id, Name: "Home", Layout: pageDefault(id), IsDefault: true, Advanced: set.Advanced}
	row, ok, err := s.Store.Dashboard(id)
	if err != nil || !ok {
		return out, err
	}
	out.Name = row.Name
	if len(row.Layout) == 0 {
		return out, nil
	}
	var l Layout
	if err := json.Unmarshal(row.Layout, &l); err != nil {
		return out, err
	}
	if l.Cards == nil {
		l.Cards = []Card{}
	}
	out.Layout, out.IsDefault = l, false
	out.UpdatedAt = row.UpdatedAt.UTC().Format(time.RFC3339)
	return out, nil
}

// Apply validates the layout and stores it, with a new version. A nil name
// keeps the current one. The layout is normalised in place by Validate.
func (s *Service) Apply(id string, name *string, l Layout, m Meta) (Out, error) {
	if err := s.known(id); err != nil {
		return Out{}, err
	}
	if err := l.Validate(); err != nil {
		return Out{}, err
	}
	cur, err := s.Load(id)
	if err != nil {
		return Out{}, err
	}
	nm := cur.Name
	if name != nil {
		if err := CheckName(*name); err != nil {
			return Out{}, err
		}
		nm = *name
	}
	raw, err := json.Marshal(l)
	if err != nil {
		return Out{}, err
	}
	n, err := s.Store.PutDashboardVersioned(id, nm, raw, store.VersionMeta{At: s.now(), Actor: m.Actor, Source: m.Source, Note: m.Note})
	if err != nil {
		return Out{}, err
	}
	out, err := s.Load(id)
	out.Version = n
	return out, err
}

// Reset deletes the stored layout, so the page default shows again, and
// records that default as a version. The page keeps its name.
func (s *Service) Reset(id string, m Meta) (Out, error) {
	if err := s.known(id); err != nil {
		return Out{}, err
	}
	cur, err := s.Load(id)
	if err != nil {
		return Out{}, err
	}
	raw, err := json.Marshal(pageDefault(id))
	if err != nil {
		return Out{}, err
	}
	note := m.Note
	if note == "" {
		note = "reset to the default layout"
		if id != HomeID {
			note = "reset to an empty page"
		}
	}
	n, err := s.Store.ResetDashboardVersioned(id, cur.Name, raw, store.VersionMeta{At: s.now(), Actor: m.Actor, Source: m.Source, Note: note})
	if err != nil {
		return Out{}, err
	}
	out, err := s.Load(id)
	out.Version = n
	return out, err
}

// MaxVersionList is the most versions one list returns.
const MaxVersionList = store.DashboardVersionKeep

// Versions lists the stored versions, newest first, without layouts.
func (s *Service) Versions(id string) ([]store.DashboardVersion, error) {
	if err := s.known(id); err != nil {
		return nil, err
	}
	return s.Store.DashboardVersions(id, MaxVersionList)
}

// Version returns one version with its layout.
func (s *Service) Version(id string, n int) (store.DashboardVersion, error) {
	if err := s.known(id); err != nil {
		return store.DashboardVersion{}, err
	}
	v, ok, err := s.Store.DashboardVersionOf(id, n)
	if err != nil {
		return store.DashboardVersion{}, err
	}
	if !ok {
		return store.DashboardVersion{}, fmt.Errorf("%w: version %d of dashboard %s does not exist or has left the history of the newest %d", ErrNotFound, n, id, store.DashboardVersionKeep)
	}
	return v, nil
}

// Rollback applies an older version again, as a new version of its own.
func (s *Service) Rollback(id string, n int, m Meta) (Out, error) {
	v, err := s.Version(id, n)
	if err != nil {
		return Out{}, err
	}
	l, err := Parse(v.Layout)
	if err != nil {
		return Out{}, fmt.Errorf("version %d no longer passes the checks: %w", n, err)
	}
	m.Note = fmt.Sprintf("rollback to version %d", n)
	return s.Apply(id, nil, l, m)
}
