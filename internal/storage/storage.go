// Package storage runs the nightly housekeeping of the SQLite database: a
// VACUUM INTO snapshot with a fixed number of copies kept, and the deletion
// of resolved issues past the retention period.
package storage

import (
	"context"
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
	db   DB
	opt  Options
	hour int
	min  int

	mu      sync.Mutex
	last    time.Time
	lastErr error
}

var (
	snapName = regexp.MustCompile(`^panopticon-\d{4}-\d{2}-\d{2}\.db$`)
	tmpName  = regexp.MustCompile(`^panopticon-\d{4}-\d{2}-\d{2}\.db\.tmp$`)
)

// New checks the options.
func New(db DB, o Options) (*Keeper, error) {
	var h, m int
	if _, err := fmt.Sscanf(o.At, "%d:%d", &h, &m); err != nil || h < 0 || h > 23 || m < 0 || m > 59 || len(o.At) != 5 || o.At[2] != ':' {
		return nil, fmt.Errorf("at %q: want HH:MM", o.At)
	}
	if o.Keep < 0 || o.ResolvedDays < 0 {
		return nil, fmt.Errorf("keep and resolved days must not be negative")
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
	return &Keeper{db: db, opt: o, hour: h, min: m}, nil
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
	l := now.In(k.opt.Zone)
	n := time.Date(l.Year(), l.Month(), l.Day(), k.hour, k.min, 0, 0, k.opt.Zone)
	if !n.After(l) {
		n = time.Date(l.Year(), l.Month(), l.Day()+1, k.hour, k.min, 0, 0, k.opt.Zone)
	}
	return n
}

// Run waits for each scheduled time and runs the snapshot, then retention,
// until ctx ends.
func (k *Keeper) Run(ctx context.Context) {
	from := k.opt.Clock.Now()
	for {
		target := k.Next(from)
		select {
		case <-ctx.Done():
			return
		case <-k.opt.Clock.After(target.Sub(k.opt.Clock.Now())):
		}
		k.RunOnce()
		// Never schedule from before the target, or an early wake runs twice.
		from = k.opt.Clock.Now()
		if from.Before(target) {
			from = target
		}
	}
}

// RunOnce takes the snapshot (when enabled) and then applies retention. The
// snapshot goes first, so it still holds what retention is about to delete.
func (k *Keeper) RunOnce() {
	if k.opt.Keep > 0 {
		err := k.snapshot()
		k.mu.Lock()
		k.lastErr = err
		if err == nil {
			k.last = k.opt.Clock.Now()
		}
		k.mu.Unlock()
		if err != nil {
			k.opt.Log.Error("snapshot", "err", err)
		}
	}
	if k.opt.ResolvedDays > 0 {
		cutoff := k.opt.Clock.Now().AddDate(0, 0, -k.opt.ResolvedDays)
		p, err := k.db.PurgeResolved(cutoff)
		if err != nil {
			k.opt.Log.Error("retention", "err", err)
		} else if p.Issues > 0 {
			k.opt.Log.Info("retention", "issues", p.Issues, "events", p.Events, "olderThan", cutoff.UTC().Format(time.RFC3339))
		}
	}
}

func (k *Keeper) snapshot() error {
	if err := os.MkdirAll(k.opt.Dir, 0o750); err != nil {
		return err
	}
	day := k.opt.Clock.Now().In(k.opt.Zone).Format("2006-01-02")
	final := filepath.Join(k.opt.Dir, "panopticon-"+day+".db")
	tmp := final + ".tmp"
	if err := k.db.Snapshot(tmp); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, final); err != nil {
		os.Remove(tmp)
		return err
	}
	return k.prune()
}

// prune deletes snapshot files this feature wrote beyond the newest Keep, and
// leftover temp files. Other files in the folder are never touched.
func (k *Keeper) prune() error {
	ents, err := os.ReadDir(k.opt.Dir)
	if err != nil {
		return err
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
			os.Remove(filepath.Join(k.opt.Dir, e.Name()))
		}
	}
	sort.Strings(snaps) // the date in the name sorts oldest first
	for len(snaps) > k.opt.Keep {
		if err := os.Remove(filepath.Join(k.opt.Dir, snaps[0])); err != nil {
			return err
		}
		snaps = snaps[1:]
	}
	return nil
}
