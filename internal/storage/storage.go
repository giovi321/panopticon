// Package storage runs the nightly housekeeping of the SQLite database: a
// VACUUM INTO snapshot with a fixed number of copies kept, and the deletion
// of resolved issues past the retention period.
package storage

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/store"
)

// DB is the part of the store the housekeeping needs.
type DB interface {
	Snapshot(dest string) error
	PurgeResolved(cutoff time.Time) (store.Purged, error)
}

// Pruner is the part of the store that deletes the rows of the other stores
// (notices, MCP activity, triage spend, settings audit, history, and the
// stores later features register) and remembers when it last did. The Keeper
// uses it when the database it was given has these methods.
type Pruner interface {
	PruneStore(id string, cutoff time.Time) (int64, error)
	RecordRetentionRun(id string, at time.Time, result string)
}

// Policy returns how long each store keeps its rows, by store id; a missing
// id or 0 keeps everything. The Keeper calls it at every run, so a change in
// Settings applies to the next run without a restart. Issues and snapshots
// are not in it: they follow Options.
type Policy func() map[string]time.Duration

var (
	// ErrUnknownStore is returned by ApplyRetention for an id no store has.
	ErrUnknownStore = errors.New("unknown data store")
	// ErrSnapshotsOff is returned by SnapshotNow when storage.snapshot.keep is 0.
	ErrSnapshotsOff = errors.New("snapshots are off (storage.snapshot.keep is 0)")
)

// Clock is injected so tests can move time. After must behave like
// time.After.
type Clock struct {
	Now   func() time.Time
	After func(d time.Duration) <-chan time.Time
}

// RealClock is the wall clock.
func RealClock() Clock { return Clock{Now: time.Now, After: time.After} }

// Options configure a Keeper. Keep 0 switches snapshots off; ResolvedDays 0
// switches retention off.
type Options struct {
	Dir          string         // snapshot folder, created when missing
	Keep         int            // snapshots to keep
	At           string         // "HH:MM" in Zone
	Zone         *time.Location // nil means UTC
	ResolvedDays int            // delete resolved issues older than this
	Clock        Clock          // zero value means the wall clock
	Log          *slog.Logger   // nil means the default logger
}

// Keeper owns the daily run.
type Keeper struct {
	db DB

	// snapMu holds one snapshot at a time: they share a temp file name per
	// day, and a second one would unlink the first one's file.
	snapMu sync.Mutex

	mu      sync.Mutex
	opt     Options
	hour    int
	min     int
	last    time.Time
	lastErr error
	policy  Policy
	// changed wakes Run when SetOptions moved the time of day.
	changed chan struct{}
}

var (
	snapName = regexp.MustCompile(`^panopticon-\d{4}-\d{2}-\d{2}\.db$`)
	tmpName  = regexp.MustCompile(`^panopticon-\d{4}-\d{2}-\d{2}\.db\.tmp$`)
)

// check validates o and returns the hour and minute of At.
func check(o Options) (h, m int, err error) {
	if _, err := fmt.Sscanf(o.At, "%d:%d", &h, &m); err != nil || h < 0 || h > 23 || m < 0 || m > 59 || len(o.At) != 5 || o.At[2] != ':' {
		return 0, 0, fmt.Errorf("at %q: want HH:MM", o.At)
	}
	if o.Keep < 0 || o.ResolvedDays < 0 {
		return 0, 0, fmt.Errorf("keep and resolved days must not be negative")
	}
	return h, m, nil
}

// New checks the options.
func New(db DB, o Options) (*Keeper, error) {
	h, m, err := check(o)
	if err != nil {
		return nil, err
	}
	if o.Zone == nil {
		o.Zone = time.UTC
	}
	if o.Clock.Now == nil || o.Clock.After == nil {
		o.Clock = RealClock()
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	return &Keeper{db: db, opt: o, hour: h, min: m, changed: make(chan struct{}, 1)}, nil
}

// SetOptions replaces Dir, Keep, At, Zone and ResolvedDays (a nil Zone keeps
// the current one); the clock and the log stay. The next run, and a run that
// is waiting for its time, use them. A refused set changes nothing. It is safe
// to call while Run and RunOnce work.
func (k *Keeper) SetOptions(o Options) error {
	h, m, err := check(o)
	if err != nil {
		return err
	}
	k.mu.Lock()
	if o.Zone == nil {
		o.Zone = k.opt.Zone
	}
	o.Clock, o.Log = k.opt.Clock, k.opt.Log
	k.opt, k.hour, k.min = o, h, m
	k.mu.Unlock()
	select {
	case k.changed <- struct{}{}:
	default:
	}
	return nil
}

// SetPolicy sets where the Keeper reads the retention of the stores beyond
// issues and snapshots; nil keeps all of them.
func (k *Keeper) SetPolicy(p Policy) {
	k.mu.Lock()
	k.policy = p
	k.mu.Unlock()
}

func (k *Keeper) retention() map[string]time.Duration {
	k.mu.Lock()
	p := k.policy
	k.mu.Unlock()
	if p == nil {
		return nil
	}
	return p()
}

// options returns the options now in force.
func (k *Keeper) options() Options {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.opt
}

// Last returns the time of the last successful snapshot (zero when none has
// succeeded since start) and the error of the most recent attempt (nil when
// that attempt succeeded, or none has run).
func (k *Keeper) Last() (time.Time, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.last, k.lastErr
}

// Next is the next run time after now.
func (k *Keeper) Next(now time.Time) time.Time {
	k.mu.Lock()
	zone, hour, min := k.opt.Zone, k.hour, k.min
	k.mu.Unlock()
	l := now.In(zone)
	n := time.Date(l.Year(), l.Month(), l.Day(), hour, min, 0, 0, zone)
	if !n.After(l) {
		n = time.Date(l.Year(), l.Month(), l.Day()+1, hour, min, 0, 0, zone)
	}
	return n
}

// Run waits for each scheduled time and runs the snapshot, then retention,
// until ctx ends.
func (k *Keeper) Run(ctx context.Context) {
	clock := k.options().Clock
	from := clock.Now()
	for {
		target := k.Next(from)
		select {
		case <-ctx.Done():
			return
		case <-k.changed:
			// The time of day or the zone moved: plan again from now.
			from = clock.Now()
			continue
		case <-clock.After(target.Sub(clock.Now())):
		}
		k.RunOnce()
		// Never schedule from before the target, or an early wake runs twice.
		from = clock.Now()
		if from.Before(target) {
			from = target
		}
	}
}

// RunOnce takes the snapshot (when enabled) and then applies retention to
// every store. The snapshot goes first, so it still holds what retention is
// about to delete.
func (k *Keeper) RunOnce() {
	// One set of options for the whole run, so a change made meanwhile
	// applies to the next run.
	o := k.options()
	if o.Keep > 0 {
		if _, err := k.takeSnapshot(o); err != nil {
			o.Log.Error("snapshot", "err", err)
		}
	}
	for _, id := range append([]string{"issues"}, k.otherStores()...) {
		if n, err := k.apply(id, o); err != nil {
			o.Log.Error("retention", "store", id, "err", err)
		} else if n > 0 && id != "issues" {
			o.Log.Info("retention", "store", id, "deleted", n)
		}
	}
}

// otherStores lists the stores whose retention comes from the policy.
func (k *Keeper) otherStores() []string {
	if _, ok := k.db.(Pruner); !ok {
		return nil
	}
	var out []string
	for _, id := range store.StoreIDs() {
		if id != "issues" && id != "snapshots" {
			out = append(out, id)
		}
	}
	return out
}

// ApplyRetention runs the nightly deletion for one store now and returns the
// rows (or snapshot files) deleted. A store whose retention is 0 deletes
// nothing. It does not take a snapshot first.
func (k *Keeper) ApplyRetention(id string) (int64, error) {
	return k.apply(id, k.options())
}

// apply is the deletion of one store, shared by the nightly run and
// ApplyRetention, and records the outcome for the page.
func (k *Keeper) apply(id string, o Options) (int64, error) {
	now := o.Clock.Now()
	var n int64
	var err error
	off := false
	switch id {
	case "issues":
		if off = o.ResolvedDays <= 0; !off {
			cutoff := now.AddDate(0, 0, -o.ResolvedDays)
			var p store.Purged
			if p, err = k.db.PurgeResolved(cutoff); err == nil && p.Issues > 0 {
				o.Log.Info("retention", "issues", p.Issues, "events", p.Events, "olderThan", cutoff.UTC().Format(time.RFC3339))
			}
			n = int64(p.Issues)
		}
	case "snapshots":
		if off = o.Keep <= 0; !off {
			var c int
			c, err = prune(o)
			n = int64(c)
		}
	default:
		pr, ok := k.db.(Pruner)
		if !ok {
			return 0, ErrUnknownStore
		}
		var cutoff time.Time // zero keeps everything, and still checks the id
		if d := k.retention()[id]; d > 0 {
			cutoff = now.Add(-d)
		} else {
			off = true
		}
		if n, err = pr.PruneStore(id, cutoff); errors.Is(err, store.ErrNoStore) {
			return 0, ErrUnknownStore
		}
	}
	if pr, ok := k.db.(Pruner); ok {
		switch {
		case err != nil:
			pr.RecordRetentionRun(id, now, "error: "+err.Error())
		case off:
			pr.RecordRetentionRun(id, now, "retention off, nothing deleted")
		default:
			pr.RecordRetentionRun(id, now, fmt.Sprintf("deleted %d", n))
		}
	}
	return n, err
}

// takeSnapshot writes the snapshot, one at a time, and records its time or
// error. It returns the file name.
func (k *Keeper) takeSnapshot(o Options) (string, error) {
	k.snapMu.Lock()
	defer k.snapMu.Unlock()
	name, err := k.snapshot(o)
	k.mu.Lock()
	k.lastErr = err
	if err == nil {
		k.last = o.Clock.Now()
	}
	k.mu.Unlock()
	if pr, ok := k.db.(Pruner); ok {
		if err != nil {
			pr.RecordRetentionRun("snapshots", o.Clock.Now(), "error: "+err.Error())
		} else {
			pr.RecordRetentionRun("snapshots", o.Clock.Now(), "snapshot taken")
		}
	}
	return name, err
}

// SnapshotNow takes the snapshot step of the nightly run, outside the
// schedule, and returns the file name. It refuses when snapshots are off. A
// snapshot taken on the same day as the nightly one replaces it.
func (k *Keeper) SnapshotNow() (string, error) {
	o := k.options()
	if o.Keep <= 0 {
		return "", ErrSnapshotsOff
	}
	return k.takeSnapshot(o)
}

// SnapshotInfo counts the snapshot files this feature wrote: how many, their
// total size and the date of the oldest ("2006-01-02"). A missing folder has
// none.
func (k *Keeper) SnapshotInfo() (rows, bytes int64, oldest string, err error) {
	ents, err := os.ReadDir(k.options().Dir)
	if os.IsNotExist(err) {
		return 0, 0, "", nil
	}
	if err != nil {
		return 0, 0, "", err
	}
	for _, e := range ents {
		if e.IsDir() || !snapName.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		rows++
		bytes += info.Size()
		if d := e.Name()[len("panopticon-") : len("panopticon-")+10]; oldest == "" || d < oldest {
			oldest = d
		}
	}
	return rows, bytes, oldest, nil
}

// snapshot writes the file and returns its name; the day in the name comes
// from one clock read.
func (k *Keeper) snapshot(o Options) (string, error) {
	if err := os.MkdirAll(o.Dir, 0o750); err != nil {
		return "", err
	}
	name := "panopticon-" + o.Clock.Now().In(o.Zone).Format("2006-01-02") + ".db"
	final := filepath.Join(o.Dir, name)
	tmp := final + ".tmp"
	if err := k.db.Snapshot(tmp); err != nil {
		os.Remove(tmp)
		return "", err
	}
	if err := os.Rename(tmp, final); err != nil {
		os.Remove(tmp)
		return "", err
	}
	_, err := prune(o)
	return name, err
}

// prune deletes snapshot files this feature wrote beyond the newest Keep, and
// leftover temp files. Other files in the folder are never touched.
func prune(o Options) (int, error) {
	ents, err := os.ReadDir(o.Dir)
	if err != nil {
		return 0, err
	}
	var snaps []string
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		switch {
		case snapName.MatchString(e.Name()):
			snaps = append(snaps, e.Name())
		case tmpName.MatchString(e.Name()):
			os.Remove(filepath.Join(o.Dir, e.Name()))
		}
	}
	sort.Strings(snaps) // the date in the name sorts oldest first
	removed := 0
	for len(snaps) > o.Keep {
		if err := os.Remove(filepath.Join(o.Dir, snaps[0])); err != nil {
			return removed, err
		}
		snaps = snaps[1:]
		removed++
	}
	return removed, nil
}
