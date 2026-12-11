package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// DashboardRow is a stored dashboard page. Layout is the JSON document the
// dashboard package validates; an empty Layout (len == 0) means the page
// shows its default layout. Pages are ordered by Position, lowest first.
type DashboardRow struct {
	ID        string
	Name      string
	Layout    json.RawMessage
	Position  int
	UpdatedAt time.Time
}

// ErrDashboardExists is returned by CreateDashboard when the id is taken.
var ErrDashboardExists = errors.New("a dashboard with that id exists")

type rowScanner interface{ Scan(dest ...any) error }

func scanDashboard(r rowScanner) (DashboardRow, error) {
	var row DashboardRow
	var layout, updated string
	if err := r.Scan(&row.ID, &row.Name, &layout, &row.Position, &updated); err != nil {
		return DashboardRow{}, err
	}
	row.Layout = json.RawMessage(layout)
	row.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return row, nil
}

const dashboardColumns = `id, name, layout, position, updated_at`

// Dashboard returns the stored dashboard page id; ok is false when there is
// no such page.
func (s *Store) Dashboard(id string) (row DashboardRow, ok bool, err error) {
	row, err = scanDashboard(s.db.QueryRow(`SELECT `+dashboardColumns+` FROM dashboards WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return DashboardRow{}, false, nil
	}
	if err != nil {
		return DashboardRow{}, false, err
	}
	return row, true, nil
}

// Dashboards returns every page, ordered by position and then id.
func (s *Store) Dashboards() ([]DashboardRow, error) {
	rows, err := s.db.Query(`SELECT ` + dashboardColumns + ` FROM dashboards ORDER BY position, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DashboardRow{}
	for rows.Next() {
		r, err := scanDashboard(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CreateDashboard adds an empty page after the last one. It returns
// ErrDashboardExists when the id is taken.
func (s *Store) CreateDashboard(id, name string, at time.Time) (DashboardRow, error) {
	if id == "" {
		return DashboardRow{}, fmt.Errorf("dashboard id is empty")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return DashboardRow{}, err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRow(`SELECT count(*) FROM dashboards WHERE id = ?`, id).Scan(&n); err != nil {
		return DashboardRow{}, err
	}
	if n > 0 {
		return DashboardRow{}, ErrDashboardExists
	}
	t := ts(at)
	if _, err := tx.Exec(`INSERT INTO dashboards (id, name, layout, created_at, updated_at, position)
		VALUES (?, ?, '', ?, ?, (SELECT COALESCE(MAX(position), -1) + 1 FROM dashboards))`, id, name, t, t); err != nil {
		return DashboardRow{}, err
	}
	row, err := scanDashboard(tx.QueryRow(`SELECT `+dashboardColumns+` FROM dashboards WHERE id = ?`, id))
	if err != nil {
		return DashboardRow{}, err
	}
	return row, tx.Commit()
}

// RenameDashboard changes a page's name only; it reports false when the page
// does not exist. updated_at is left alone: it dates the layout.
func (s *Store) RenameDashboard(id, name string) (bool, error) {
	res, err := s.db.Exec(`UPDATE dashboards SET name = ? WHERE id = ?`, name, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// SetDashboardOrder sets each listed page's position to its index.
func (s *Store) SetDashboardOrder(ids []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, id := range ids {
		if _, err := tx.Exec(`UPDATE dashboards SET position = ? WHERE id = ?`, i, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// PutDashboard stores a dashboard, replacing its name and layout, and
// returns the time it was saved.
func (s *Store) PutDashboard(id, name string, layout json.RawMessage) (time.Time, error) {
	if id == "" {
		return time.Time{}, fmt.Errorf("dashboard id is empty")
	}
	if !json.Valid(layout) {
		return time.Time{}, fmt.Errorf("dashboard %s: layout is not valid JSON", id)
	}
	now := time.Now().UTC()
	at := now.Format(time.RFC3339Nano)
	_, err := s.db.Exec(`INSERT INTO dashboards (id, name, layout, created_at, updated_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET name = excluded.name, layout = excluded.layout, updated_at = excluded.updated_at`,
		id, name, string(layout), at, at)
	return now, err
}

// DeleteDashboard removes a stored dashboard page and its versions; a
// missing one is not an error.
func (s *Store) DeleteDashboard(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM dashboard_versions WHERE dashboard = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM dashboards WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// DashboardVersionKeep is how many versions of a dashboard layout are kept;
// older ones are deleted when a new one is stored.
const DashboardVersionKeep = 100

// Where a layout version came from.
const (
	SourceWeb = "web"
	SourceMCP = "mcp"
)

// DashboardVersion is one stored layout version. Layout is left empty in
// lists.
type DashboardVersion struct {
	Dashboard string          `json:"dashboard"`
	N         int             `json:"n"`
	At        time.Time       `json:"at"`
	Actor     string          `json:"actor"`
	Source    string          `json:"source"`
	Note      string          `json:"note,omitempty"`
	Name      string          `json:"name"`
	Cards     int             `json:"cards"`
	Layout    json.RawMessage `json:"layout,omitempty"`
}

// VersionMeta says who stored a layout, when, from where and why.
type VersionMeta struct {
	At     time.Time
	Actor  string
	Source string
	Note   string
}

func insertVersion(tx *sql.Tx, id, name string, layout json.RawMessage, m VersionMeta) (int, error) {
	var n int
	if err := tx.QueryRow(`SELECT COALESCE(MAX(n), 0) + 1 FROM dashboard_versions WHERE dashboard = ?`, id).Scan(&n); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`INSERT INTO dashboard_versions (dashboard, n, at, actor, source, note, name, layout) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		id, n, ts(m.At), m.Actor, m.Source, m.Note, name, string(layout)); err != nil {
		return 0, err
	}
	_, err := tx.Exec(`DELETE FROM dashboard_versions WHERE dashboard = ? AND n <= ?`, id, n-DashboardVersionKeep)
	return n, err
}

// PutDashboardVersioned stores a dashboard like PutDashboard and, in the
// same transaction, a numbered version of it. It returns the version number.
func (s *Store) PutDashboardVersioned(id, name string, layout json.RawMessage, m VersionMeta) (int, error) {
	if id == "" {
		return 0, fmt.Errorf("dashboard id is empty")
	}
	if !json.Valid(layout) {
		return 0, fmt.Errorf("dashboard %s: layout is not valid JSON", id)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	at := ts(m.At)
	if _, err := tx.Exec(`INSERT INTO dashboards (id, name, layout, created_at, updated_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET name = excluded.name, layout = excluded.layout, updated_at = excluded.updated_at`,
		id, name, string(layout), at, at); err != nil {
		return 0, err
	}
	n, err := insertVersion(tx, id, name, layout, m)
	if err != nil {
		return 0, err
	}
	return n, tx.Commit()
}

// ResetDashboardVersioned empties the page's layout, so its default shows
// again, and stores the default layout as a version of its own. The row, its
// name and its position stay.
func (s *Store) ResetDashboardVersioned(id, name string, defaultLayout json.RawMessage, m VersionMeta) (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE dashboards SET layout = '', updated_at = ? WHERE id = ?`, ts(m.At), id); err != nil {
		return 0, err
	}
	n, err := insertVersion(tx, id, name, defaultLayout, m)
	if err != nil {
		return 0, err
	}
	return n, tx.Commit()
}

// DashboardVersions lists the versions of a dashboard, newest first, without
// their layouts.
func (s *Store) DashboardVersions(id string, limit int) ([]DashboardVersion, error) {
	rows, err := s.db.Query(`SELECT n, at, actor, source, note, name, layout FROM dashboard_versions WHERE dashboard = ? ORDER BY n DESC LIMIT ?`, id, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DashboardVersion{}
	for rows.Next() {
		v := DashboardVersion{Dashboard: id}
		var at, layout string
		if err := rows.Scan(&v.N, &at, &v.Actor, &v.Source, &v.Note, &v.Name, &layout); err != nil {
			return nil, err
		}
		v.At = parseTS(at).UTC()
		var l struct {
			Cards []json.RawMessage `json:"cards"`
		}
		_ = json.Unmarshal([]byte(layout), &l)
		v.Cards = len(l.Cards)
		out = append(out, v)
	}
	return out, rows.Err()
}

// DashboardVersionOf returns one version with its layout; ok is false when
// it never existed or was dropped from the history.
func (s *Store) DashboardVersionOf(id string, n int) (v DashboardVersion, ok bool, err error) {
	var at, layout string
	v = DashboardVersion{Dashboard: id, N: n}
	err = s.db.QueryRow(`SELECT at, actor, source, note, name, layout FROM dashboard_versions WHERE dashboard = ? AND n = ?`, id, n).
		Scan(&at, &v.Actor, &v.Source, &v.Note, &v.Name, &layout)
	if errors.Is(err, sql.ErrNoRows) {
		return DashboardVersion{}, false, nil
	}
	if err != nil {
		return DashboardVersion{}, false, err
	}
	v.At = parseTS(at).UTC()
	v.Layout = json.RawMessage(layout)
	return v, true, nil
}
