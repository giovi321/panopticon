// Package store persists the state in SQLite. Migrations are embedded and
// applied in order at start.
package store

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/giovi321/panopticon/internal/state"
)

//go:embed migrations/*.sql
var migrations embed.FS

type Store struct {
	db   *sql.DB
	path string

	data dataState
}

func Open(path string) (*Store, error) {
	tmp, err := tempDir(path)
	if err != nil {
		return nil, err
	}
	dsn := path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)&" + tempPragma(tmp)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db, path: path}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate %s: %w", path, err)
	}
	s.probeDBStat()
	return s, nil
}

// tempDir creates the folder for SQLite's temporary files (VACUUM and large
// sorts spill there) under the database folder, and returns it. The default
// places are /tmp and its kin, which a read-only container does not have.
func tempDir(dbPath string) (string, error) {
	dir := filepath.Join(filepath.Dir(dbPath), "tmp")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("temp folder %s: %w", dir, err)
	}
	return dir, nil
}

// tempPragma is the DSN pragma that points the driver's temp files at dir.
func tempPragma(dir string) string {
	return "_pragma=" + url.QueryEscape("temp_store_directory('"+strings.ReplaceAll(dir, "'", "''")+"')")
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

func (s *Store) migrate() error { return s.migrateTo(0) }

// migrateTo applies the migrations up to version max (0: all). A version
// with a Go step (goSteps) runs it after its SQL file, in the same
// transaction.
func (s *Store) migrateTo(max int) error {
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		return err
	}
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(names)
	for _, name := range names {
		base := strings.TrimPrefix(name, "migrations/")
		v, err := strconv.Atoi(strings.SplitN(base, "_", 2)[0])
		if err != nil {
			return fmt.Errorf("migration %s: name must start with a number", base)
		}
		var n int
		if err := s.db.QueryRow(`SELECT count(*) FROM schema_migrations WHERE version = ?`, v).Scan(&n); err != nil {
			return err
		}
		if n > 0 || (max > 0 && v > max) {
			continue
		}
		body, err := migrations.ReadFile(name)
		if err != nil {
			return err
		}
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(string(body)); err != nil {
			tx.Rollback()
			return fmt.Errorf("%s: %w", base, err)
		}
		if step, ok := goSteps[v]; ok {
			if err := step(tx); err != nil {
				tx.Rollback()
				return fmt.Errorf("%s (Go step): %w", base, err)
			}
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`, v, time.Now().UTC().Format(time.RFC3339)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func ts(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func parseTS(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

// DeleteItems removes items by id.
func (s *Store) DeleteItems(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range ids {
		if _, err := tx.Exec(`DELETE FROM items WHERE id = ?`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Save upserts nodes and items in one transaction.
func (s *Store) Save(nodes []state.Node, items []state.Item) error {
	if len(nodes) == 0 && len(items) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := saveNodes(tx, nodes); err != nil {
		return err
	}
	for _, it := range items {
		var num any
		if it.Num != nil {
			num = *it.Num
		}
		nodes := ""
		if len(it.Nodes) > 0 {
			b, err := json.Marshal(it.Nodes)
			if err != nil {
				return err
			}
			nodes = string(b)
		}
		_, err := tx.Exec(`INSERT INTO items (id, node, key, name, unit, kind, source, value, num, seen, class, nodes)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET name=excluded.name, unit=excluded.unit, kind=excluded.kind,
			source=excluded.source, value=excluded.value, num=excluded.num, seen=excluded.seen,
			class=excluded.class, nodes=excluded.nodes`,
			it.ID, it.Node, it.Key, it.Name, it.Unit, string(it.Kind), it.Source, it.Value, num, ts(it.Seen), it.Class, nodes)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func saveNodes(x execer, nodes []state.Node) error {
	for _, n := range nodes {
		tags := "[]"
		if len(n.Tags) > 0 {
			b, err := json.Marshal(n.Tags)
			if err != nil {
				return err
			}
			tags = string(b)
		}
		origin := n.Origin
		if origin == "" {
			origin = state.OriginReported
		}
		_, err := x.Exec(`INSERT INTO nodes (id, name, kind, parent, source, availability, availability_at, last_seen, origin, doc, tags, address, pos_x, pos_y, gone_since)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET name=excluded.name, kind=excluded.kind, parent=excluded.parent,
			source=excluded.source, availability=excluded.availability, availability_at=excluded.availability_at,
			last_seen=excluded.last_seen, origin=excluded.origin, doc=excluded.doc, tags=excluded.tags,
			address=excluded.address, pos_x=excluded.pos_x, pos_y=excluded.pos_y, gone_since=excluded.gone_since`,
			n.ID, n.Name, n.Kind, n.Parent, n.Source, n.Availability, ts(n.AvailabilityAt), ts(n.LastSeen),
			origin, n.Doc, tags, n.Address, nullable(n.X), nullable(n.Y), ts(n.GoneSince))
		if err != nil {
			return err
		}
	}
	return nil
}

// SaveNodes upserts nodes at once, for map edits that should not wait for
// the periodic flush.
func (s *Store) SaveNodes(nodes []state.Node) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := saveNodes(tx, nodes); err != nil {
		return err
	}
	return tx.Commit()
}

func nullable(v *float64) any {
	if v == nil {
		return nil
	}
	return *v
}

func fromNull(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	f := v.Float64
	return &f
}

// Load reads every node and item.
func (s *Store) Load() ([]state.Node, []state.Item, error) {
	var nodes []state.Node
	rows, err := s.db.Query(`SELECT id, name, kind, parent, source, availability, availability_at, last_seen,
		origin, doc, tags, address, pos_x, pos_y, gone_since FROM nodes`)
	if err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		var n state.Node
		var aat, ls, tags, gone string
		var x, y sql.NullFloat64
		if err := rows.Scan(&n.ID, &n.Name, &n.Kind, &n.Parent, &n.Source, &n.Availability, &aat, &ls,
			&n.Origin, &n.Doc, &tags, &n.Address, &x, &y, &gone); err != nil {
			rows.Close()
			return nil, nil, err
		}
		n.AvailabilityAt, n.LastSeen, n.GoneSince = parseTS(aat), parseTS(ls), parseTS(gone)
		n.X, n.Y = fromNull(x), fromNull(y)
		if err := json.Unmarshal([]byte(tags), &n.Tags); err != nil {
			rows.Close()
			return nil, nil, fmt.Errorf("node %s tags: %w", n.ID, err)
		}
		if len(n.Tags) == 0 {
			n.Tags = nil
		}
		nodes = append(nodes, n)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}

	var items []state.Item
	rows, err = s.db.Query(`SELECT id, node, key, name, unit, kind, source, value, num, seen, class, nodes FROM items`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var it state.Item
		var kind, seen, nodes string
		var num sql.NullFloat64
		if err := rows.Scan(&it.ID, &it.Node, &it.Key, &it.Name, &it.Unit, &kind, &it.Source, &it.Value, &num, &seen, &it.Class, &nodes); err != nil {
			return nil, nil, err
		}
		if nodes != "" {
			if err := json.Unmarshal([]byte(nodes), &it.Nodes); err != nil {
				return nil, nil, fmt.Errorf("item %s nodes: %w", it.ID, err)
			}
		}
		it.Kind, it.Seen = state.Kind(kind), parseTS(seen)
		if num.Valid {
			v := num.Float64
			it.Num = &v
		}
		items = append(items, it)
	}
	return nodes, items, rows.Err()
}

// DataVersion is SQLite's data_version: it changes when another connection,
// that is another process, commits a change. The pool holds one connection,
// so the server's own writes never move it.
func (s *Store) DataVersion() (int64, error) {
	var v int64
	err := s.db.QueryRow(`PRAGMA data_version`).Scan(&v)
	return v, err
}
