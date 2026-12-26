package store

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/config"
)

// pruneBatch is how many rows one delete statement removes. The database has a
// single connection, so every statement ends before the next writer gets its
// turn: a long delete runs as many short ones.
const pruneBatch = 1000

// ErrNoStore is returned for a store id nobody registered.
var ErrNoStore = errors.New("unknown data store")

// StoreDef describes one store on the Data and retention page: the tables it
// owns, the settings key that sets how long its rows are kept, and how to
// delete the rows past that. Prune is nil for a store that is not rows (the
// snapshot files) and for one that is never pruned.
type StoreDef struct {
	ID, Label    string
	Tables       []string
	RetentionKey string
	// Oldest returns the time of the oldest row as text ("" when empty).
	Oldest func(s *Store) (string, error)
	// Prune deletes the rows older than cutoff and returns how many. It is
	// never called with a zero cutoff: that means keep everything.
	Prune func(s *Store, cutoff time.Time) (int64, error)
	// Retention reads from the config how long the store keeps its rows;
	// 0 or nil keeps everything. The nightly run prunes a registered store
	// with it, so a store that registers a Prune and a Retention needs no
	// other wiring.
	Retention func(cfg config.Config) time.Duration
}

// days turns a retention key in days into a duration; unset, zero and
// negative keep everything.
func days(p *int) time.Duration {
	if p == nil || *p <= 0 {
		return 0
	}
	return time.Duration(*p) * 24 * time.Hour
}

// RetentionPolicy reads the retention of every registered store that has a
// Retention function, by store id.
func RetentionPolicy(cfg config.Config) map[string]time.Duration {
	out := map[string]time.Duration{}
	for _, d := range storeDefs() {
		if d.Retention != nil {
			out[d.ID] = d.Retention(cfg)
		}
	}
	return out
}

// StoreInfo is a store as the page shows it. Retention and its source come
// from the settings and are added by the caller.
type StoreInfo struct {
	ID           string   `json:"id"`
	Label        string   `json:"label"`
	Tables       []string `json:"tables"`
	Rows         int64    `json:"rows"`
	Bytes        int64    `json:"bytes"`
	Oldest       string   `json:"oldest,omitempty"`
	RetentionKey string   `json:"retentionKey,omitempty"`
	// LastRun and LastResult describe the last retention run of the store
	// since the start: its time (RFC 3339) and a short result.
	LastRun    string `json:"lastRun,omitempty"`
	LastResult string `json:"lastResult,omitempty"`
}

var (
	defsMu sync.Mutex
	defs   = append([]StoreDef(nil), builtinStores...)
)

// RegisterStore adds a store to the page, after the ones already there. A
// later feature registers its tables and retention key here. It panics on an
// empty or repeated id, which is a programming error.
func RegisterStore(d StoreDef) {
	if d.ID == "" || d.Label == "" {
		panic("store: RegisterStore needs an id and a label")
	}
	defsMu.Lock()
	defer defsMu.Unlock()
	for _, e := range defs {
		if e.ID == d.ID {
			panic("store: data store " + d.ID + " registered twice")
		}
	}
	defs = append(defs, d)
}

// UnregisterStoreForTest removes a store registered by RegisterStore, so a
// test that registers one can clean up and run again. Production code never
// calls it; the built-in stores cannot be removed.
func UnregisterStoreForTest(id string) {
	defsMu.Lock()
	defer defsMu.Unlock()
	for i := len(builtinStores); i < len(defs); i++ {
		if defs[i].ID == id {
			defs = append(defs[:i], defs[i+1:]...)
			return
		}
	}
}

// unregisterStore removes a store; for tests.
func unregisterStore(id string) {
	defsMu.Lock()
	defer defsMu.Unlock()
	for i, e := range defs {
		if e.ID == id {
			defs = append(defs[:i:i], defs[i+1:]...)
			return
		}
	}
}

func storeDefs() []StoreDef {
	defsMu.Lock()
	defer defsMu.Unlock()
	return append([]StoreDef(nil), defs...)
}

// StoreIDs lists the ids of the registered stores, in page order.
func StoreIDs() []string {
	var out []string
	for _, d := range storeDefs() {
		out = append(out, d.ID)
	}
	return out
}

type run struct {
	at     time.Time
	result string
}

// dataState is what the Data and retention page needs besides the tables.
type dataState struct {
	mu     sync.Mutex
	dbstat bool
	free   func(dir string) (uint64, error)
	snap   func() (rows, bytes int64, oldest string, err error)
	runs   map[string]run
	// scans counts the tables the size fallback counted; for tests.
	scans int
}

// probeDBStat checks, once at start, whether the driver has the dbstat table.
func (s *Store) probeDBStat() {
	var one int
	err := s.db.QueryRow(`SELECT 1 FROM dbstat LIMIT 1`).Scan(&one)
	s.data.mu.Lock()
	s.data.dbstat = err == nil
	s.data.mu.Unlock()
}

// SetFreeDisk replaces the probe of free disk space in a directory, which
// Compact uses; for tests.
func (s *Store) SetFreeDisk(f func(dir string) (uint64, error)) {
	s.data.mu.Lock()
	s.data.free = f
	s.data.mu.Unlock()
}

// SetSnapshotInfo gives the snapshots row its numbers: files kept, their
// total size and the date of the oldest.
func (s *Store) SetSnapshotInfo(f func() (rows, bytes int64, oldest string, err error)) {
	s.data.mu.Lock()
	s.data.snap = f
	s.data.mu.Unlock()
}

// RecordRetentionRun remembers the time and result of the last retention run
// of a store, for the page. It is kept in memory only.
func (s *Store) RecordRetentionRun(id string, at time.Time, result string) {
	s.data.mu.Lock()
	defer s.data.mu.Unlock()
	if s.data.runs == nil {
		s.data.runs = map[string]run{}
	}
	s.data.runs[id] = run{at, result}
}

// PruneStore deletes the rows of store id older than cutoff and returns how
// many. A zero cutoff deletes nothing.
func (s *Store) PruneStore(id string, cutoff time.Time) (int64, error) {
	for _, d := range storeDefs() {
		if d.ID != id {
			continue
		}
		if d.Prune == nil || cutoff.IsZero() {
			return 0, nil
		}
		return d.Prune(s, cutoff)
	}
	return 0, ErrNoStore
}

// DataStores lists every registered store with its rows, size and oldest row.
func (s *Store) DataStores() ([]StoreInfo, error) {
	s.data.mu.Lock()
	dbstat, snap := s.data.dbstat, s.data.snap
	runs := make(map[string]run, len(s.data.runs))
	for k, v := range s.data.runs {
		runs[k] = v
	}
	s.data.mu.Unlock()

	// Without dbstat the sizes come from the rows of every table, counted
	// once for the whole call.
	var all *fallbackTotals
	if !dbstat {
		var err error
		if all, err = s.fallbackTotals(); err != nil {
			return nil, fmt.Errorf("sizes: %w", err)
		}
	}

	var out []StoreInfo
	for _, d := range storeDefs() {
		info := StoreInfo{ID: d.ID, Label: d.Label, Tables: append([]string{}, d.Tables...), RetentionKey: d.RetentionKey}
		if d.ID == "snapshots" && len(d.Tables) == 0 {
			if snap != nil {
				var err error
				if info.Rows, info.Bytes, info.Oldest, err = snap(); err != nil {
					return nil, fmt.Errorf("snapshots: %w", err)
				}
			}
		} else {
			for _, t := range d.Tables {
				var n int64
				if err := s.db.QueryRow(`SELECT count(*) FROM ` + t).Scan(&n); err != nil {
					return nil, fmt.Errorf("%s: %w", d.ID, err)
				}
				info.Rows += n
			}
			var err error
			if info.Bytes, err = s.tablesBytes(d.Tables, info.Rows, all); err != nil {
				return nil, fmt.Errorf("%s size: %w", d.ID, err)
			}
			if d.Oldest != nil {
				if info.Oldest, err = d.Oldest(s); err != nil {
					return nil, fmt.Errorf("%s oldest: %w", d.ID, err)
				}
			}
		}
		if r, ok := runs[d.ID]; ok {
			info.LastRun, info.LastResult = r.at.UTC().Format(time.RFC3339), r.result
		}
		out = append(out, info)
	}
	return out, nil
}

func quoteList(names []string) string {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = "'" + strings.ReplaceAll(n, "'", "''") + "'"
	}
	return strings.Join(q, ",")
}

// fallbackTotals is what the size estimate without dbstat needs from the
// whole database.
type fallbackTotals struct{ pages, pageSize, rows int64 }

func (s *Store) fallbackTotals() (*fallbackTotals, error) {
	t := &fallbackTotals{}
	if err := s.db.QueryRow(`PRAGMA page_count`).Scan(&t.pages); err != nil {
		return nil, err
	}
	if err := s.db.QueryRow(`PRAGMA page_size`).Scan(&t.pageSize); err != nil {
		return nil, err
	}
	r, err := s.db.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		return nil, err
	}
	var names []string
	for r.Next() {
		var n string
		if err := r.Scan(&n); err != nil {
			r.Close()
			return nil, err
		}
		names = append(names, n)
	}
	r.Close()
	for _, n := range names {
		var c int64
		if err := s.db.QueryRow(`SELECT count(*) FROM "` + n + `"`).Scan(&c); err != nil {
			return nil, err
		}
		t.rows += c
		s.data.mu.Lock()
		s.data.scans++
		s.data.mu.Unlock()
	}
	return t, nil
}

// tablesBytes is the space the tables and their indexes take: from dbstat
// when the driver has it (all is nil), else the share of the database's
// pages that the rows of these tables make of all rows (at least a page per
// table).
func (s *Store) tablesBytes(tables []string, rows int64, all *fallbackTotals) (int64, error) {
	if len(tables) == 0 {
		return 0, nil
	}
	if all == nil {
		var n int64
		err := s.db.QueryRow(`SELECT coalesce(sum(pgsize), 0) FROM dbstat WHERE name IN
			(SELECT name FROM sqlite_master WHERE tbl_name IN (` + quoteList(tables) + `))`).Scan(&n)
		return n, err
	}
	est := all.pageSize * int64(len(tables))
	if all.rows > 0 {
		if share := all.pages * all.pageSize * rows / all.rows; share > est {
			est = share
		}
	}
	return est, nil
}

// pruneBatched runs del until a batch removes fewer than pruneBatch rows. del
// deletes at most pruneBatch rows per call.
func pruneBatched(del func() (int64, error)) (int64, error) {
	var total int64
	for {
		n, err := del()
		total += n
		if err != nil || n < pruneBatch {
			return total, err
		}
	}
}

func (s *Store) deleteLimited(q string, args ...any) func() (int64, error) {
	return func() (int64, error) {
		res, err := s.db.Exec(q, append(args, pruneBatch)...)
		if err != nil {
			return 0, err
		}
		return res.RowsAffected()
	}
}

// textBound turns cutoff into a string that sorts at or before every stored
// time text at or after cutoff. Times are RFC 3339 text of varying precision
// ("...:05Z" and "...:05.5Z" do not sort by time), so the bound is the second
// before the cutoff: a row inside the window is never older than it.
func textBound(cutoff time.Time) string {
	return cutoff.UTC().Truncate(time.Second).Add(-time.Second).Format("2006-01-02T15:04:05")
}

var builtinStores = []StoreDef{
	{
		ID: "issues", Label: "Issues and events",
		Tables:       []string{"issues", "events", "folds", "tracked", "deliveries", "delivery_attempts", "digest_events"},
		RetentionKey: "storage.retention.resolved_days",
		Oldest:       minText(`SELECT coalesce(min(opened), '') FROM issues`),
		Prune: func(s *Store, cutoff time.Time) (int64, error) {
			p, err := s.PurgeResolved(cutoff)
			return int64(p.Issues), err
		},
	},
	{
		ID: "history", Label: "History samples",
		Tables:       []string{"history", "history_series"},
		RetentionKey: "history.retention",
		Retention: func(c config.Config) time.Duration {
			if r := c.History.Retention; r != nil && r.Duration > 0 {
				return r.Duration
			}
			return 0
		},
		Oldest: func(s *Store) (string, error) {
			var t *int64
			if err := s.db.QueryRow(`SELECT min(t) FROM history`).Scan(&t); err != nil || t == nil {
				return "", err
			}
			return time.Unix(*t, 0).UTC().Format(time.RFC3339), nil
		},
		Prune: func(s *Store, cutoff time.Time) (int64, error) { return s.PruneHistory(cutoff) },
	},
	{
		ID: "notices", Label: "Notices",
		Tables:       []string{"notices"},
		RetentionKey: "storage.retention.notices_days",
		Retention:    func(c config.Config) time.Duration { return days(c.Storage.Retention.NoticesDays) },
		Oldest: func(s *Store) (string, error) {
			var t *int64
			if err := s.db.QueryRow(`SELECT min(created_ms) FROM notices`).Scan(&t); err != nil || t == nil {
				return "", err
			}
			return fromMS(*t).UTC().Format(time.RFC3339), nil
		},
		// A notice still waiting to be sent stays, however old.
		Prune: func(s *Store, cutoff time.Time) (int64, error) {
			return pruneBatched(s.deleteLimited(`DELETE FROM notices WHERE id IN
				(SELECT id FROM notices WHERE created_ms < ? AND status <> ? LIMIT ?)`, ms(cutoff), channels.StatusPending))
		},
	},
	{
		ID: "mcp_audit", Label: "MCP activity",
		Tables:       []string{"mcp_audit"},
		RetentionKey: "storage.retention.mcp_audit_days",
		Retention:    func(c config.Config) time.Duration { return days(c.Storage.Retention.MCPAuditDays) },
		Oldest:       minText(`SELECT coalesce(min(at), '') FROM mcp_audit`),
		Prune: func(s *Store, cutoff time.Time) (int64, error) {
			return pruneBatched(s.deleteLimited(`DELETE FROM mcp_audit WHERE id IN
				(SELECT id FROM mcp_audit WHERE at < ? LIMIT ?)`, textBound(cutoff)))
		},
	},
	{
		ID: "spend", Label: "AI spend",
		Tables:       []string{"ai_spend"},
		RetentionKey: "storage.retention.spend_days",
		Retention:    func(c config.Config) time.Duration { return days(c.Storage.Retention.SpendDays) },
		Oldest:       minText(`SELECT coalesce(min(day), '') FROM ai_spend`),
		Prune: func(s *Store, cutoff time.Time) (int64, error) {
			return pruneBatched(s.deleteLimited(`DELETE FROM ai_spend WHERE rowid IN
				(SELECT rowid FROM ai_spend WHERE day < ? LIMIT ?)`, cutoff.UTC().Format("2006-01-02")))
		},
	},
	{
		ID: "settings_audit", Label: "Settings audit",
		Tables:       []string{"settings_audit"},
		RetentionKey: "storage.retention.settings_audit_days",
		Retention:    func(c config.Config) time.Duration { return days(c.Storage.Retention.SettingsAuditDays) },
		Oldest:       minText(`SELECT coalesce(min(at), '') FROM settings_audit`),
		Prune: func(s *Store, cutoff time.Time) (int64, error) {
			return pruneBatched(s.deleteLimited(`DELETE FROM settings_audit WHERE id IN
				(SELECT id FROM settings_audit WHERE at < ? LIMIT ?)`, cutoff.UTC().Format(auditTimeFormat)))
		},
	},
	{
		ID: "auth_events", Label: "Sign-in events",
		Tables:       []string{"auth_events"},
		RetentionKey: "storage.retention.auth_events_days",
		Retention:    func(c config.Config) time.Duration { return days(c.Storage.Retention.AuthEventsDays) },
		Oldest:       minText(`SELECT coalesce(min(at), '') FROM auth_events`),
		Prune:        func(s *Store, cutoff time.Time) (int64, error) { return s.pruneAuthEvents(cutoff) },
	},
	{
		// Expired and revoked sessions only; a live session is never pruned.
		ID: "sessions", Label: "Sessions",
		Tables:       []string{"sessions"},
		RetentionKey: "storage.retention.sessions_days",
		Retention:    func(c config.Config) time.Duration { return days(c.Storage.Retention.SessionsDays) },
		Oldest:       minText(`SELECT coalesce(min(created_at), '') FROM sessions`),
		Prune:        func(s *Store, cutoff time.Time) (int64, error) { return s.pruneSessions(cutoff) },
	},
	{
		ID: "smart", Label: "SMART tests and reviews",
		Tables:       []string{"smart_tests", "smart_reviews"},
		RetentionKey: "storage.retention.smart_payload_days",
		Retention:    func(c config.Config) time.Duration { return days(c.Storage.Retention.SmartPayloadDays) },
		Oldest:       minText(`SELECT coalesce(min(started_at), '') FROM smart_tests`),
		// Rows stay: a drive's history is what a review reads. Only the
		// smartctl payload of old tests is cleared.
		Prune: func(s *Store, cutoff time.Time) (int64, error) { return s.pruneSmartPayloads(cutoff) },
	},
	{
		// A decision a held delivery still points to stays, and so does one a
		// kept decision supersedes (the hold behind a release), however old.
		ID: "gate", Label: "Notification gate",
		Tables:       []string{"gate_decisions", "gate_feedback"},
		RetentionKey: "storage.retention.gate_days",
		Retention:    func(c config.Config) time.Duration { return days(c.Storage.Retention.GateDays) },
		Oldest: func(s *Store) (string, error) {
			var t *int64
			if err := s.db.QueryRow(`SELECT min(created_ms) FROM gate_decisions`).Scan(&t); err != nil || t == nil {
				return "", err
			}
			return fromMS(*t).UTC().Format(time.RFC3339), nil
		},
		Prune: func(s *Store, cutoff time.Time) (int64, error) { return s.pruneGate(cutoff) },
	},
	{
		ID: "check_results", Label: "Check results",
		Tables:       []string{"check_results"},
		RetentionKey: "storage.retention.check_results_days",
		Retention:    func(c config.Config) time.Duration { return days(c.Storage.Retention.CheckResultsDays) },
		Oldest:       minUnix(`SELECT min(t) FROM check_results`),
		Prune:        func(s *Store, cutoff time.Time) (int64, error) { return s.PruneCheckResults(cutoff) },
	},
	{
		ID: "check_history", Label: "Check history",
		Tables:       []string{"check_rollups", "check_changes"},
		RetentionKey: "storage.retention.check_rollups_days",
		Retention:    func(c config.Config) time.Duration { return days(c.Storage.Retention.CheckRollupsDays) },
		Oldest: minUnix(`SELECT min(t) FROM
			(SELECT min(hour) AS t FROM check_rollups UNION ALL SELECT min(t) FROM check_changes)`),
		Prune: func(s *Store, cutoff time.Time) (int64, error) { return s.PruneCheckHistory(cutoff) },
	},
	{
		// A button stays valid until it expires; the row is kept 30 days
		// longer so a late press reads expired and not unknown.
		ID: "telegram_actions", Label: "Telegram buttons",
		Tables:    []string{"telegram_actions"},
		Retention: func(config.Config) time.Duration { return telegramActionsKeep },
		Oldest: func(s *Store) (string, error) {
			var t *int64
			if err := s.db.QueryRow(`SELECT min(created_ms) FROM telegram_actions`).Scan(&t); err != nil || t == nil {
				return "", err
			}
			return fromMS(*t).UTC().Format(time.RFC3339), nil
		},
		Prune: func(s *Store, cutoff time.Time) (int64, error) {
			return pruneBatched(s.deleteLimited(`DELETE FROM telegram_actions WHERE token IN
				(SELECT token FROM telegram_actions WHERE expires_ms < ? LIMIT ?)`, ms(cutoff)))
		},
	},
	// Files in the snapshot folder, not tables: the numbers come from
	// SetSnapshotInfo and the keeper deletes them.
	{ID: "snapshots", Label: "Snapshots", RetentionKey: "storage.snapshot.keep"},
}

func minText(q string) func(*Store) (string, error) {
	return func(s *Store) (string, error) {
		var v string
		err := s.db.QueryRow(q).Scan(&v)
		return v, err
	}
}

// minUnix is the Oldest of a table whose times are Unix seconds.
func minUnix(q string) func(*Store) (string, error) {
	return func(s *Store) (string, error) {
		var t *int64
		if err := s.db.QueryRow(q).Scan(&t); err != nil || t == nil {
			return "", err
		}
		return time.Unix(*t, 0).UTC().Format(time.RFC3339), nil
	}
}

// CompactResult is the database file size before and after Compact.
type CompactResult struct {
	Before int64 `json:"before"`
	After  int64 `json:"after"`
}

// ErrFreeDiskUnknown is wrapped by the error Compact returns when it cannot
// read the free disk space, and so cannot tell that the compaction is safe.
var ErrFreeDiskUnknown = errors.New("free disk space unknown")

// LowDiskError is returned by Compact when the free space where the database
// lives is below what the compaction needs.
type LowDiskError struct{ Need, Have uint64 }

func (e *LowDiskError) Error() string {
	return fmt.Sprintf("not enough free disk space to compact: need at least %d bytes, %d free", e.Need, e.Have)
}

// Compact runs VACUUM. The database has one connection, so every read and
// write waits until it ends. VACUUM writes every page of the new database
// into the log, and its temporary copy lands in the database folder, so it
// needs 2 x database + log free there. It refuses to start when the free
// space is below that, or cannot be read.
func (s *Store) Compact() (CompactResult, error) {
	st, err := os.Stat(s.path)
	if err != nil {
		return CompactResult{}, err
	}
	var wal int64
	if w, err := os.Stat(s.path + "-wal"); err == nil {
		wal = w.Size()
	}
	need := uint64(2*st.Size() + wal)
	s.data.mu.Lock()
	free := s.data.free
	s.data.mu.Unlock()
	if free == nil {
		free = freeDisk
	}
	have, err := free(filepath.Dir(s.path))
	if err != nil {
		return CompactResult{}, fmt.Errorf("%w: %v", ErrFreeDiskUnknown, err)
	}
	if have < need {
		return CompactResult{}, &LowDiskError{Need: need, Have: have}
	}
	if _, err := s.db.Exec(`VACUUM`); err != nil {
		return CompactResult{}, fmt.Errorf("vacuum: %w", err)
	}
	// Under WAL the vacuumed pages sit in the log until a checkpoint moves
	// them into the file and cuts it. A reader that holds the log open stops
	// the cut, so the size after may still include it.
	if _, err := s.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		slog.Warn("compact: checkpoint failed, the size after may include the log", "err", err)
	}
	res := CompactResult{Before: st.Size()}
	if st, err := os.Stat(s.path); err == nil {
		res.After = st.Size()
	}
	return res, nil
}
