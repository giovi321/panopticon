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
	db DB

	mu      sync.Mutex
	opt     Options
	hour    int
	min     int
	last    time.Time
	lastErr error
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

// RunOnce takes the snapshot (when enabled) and then applies retention. The
// snapshot goes first, so it still holds what retention is about to delete.
func (k *Keeper) RunOnce() {
	// One set of options for the whole run, so a change made meanwhile
	// applies to the next run.
	o := k.options()
	if o.Keep > 0 {
		err := k.snapshot(o)
		k.mu.Lock()
		k.lastErr = err
		if err == nil {
			k.last = o.Clock.Now()
		}
		k.mu.Unlock()
		if err != nil {
			o.Log.Error("snapshot", "err", err)
		}
	}
	if o.ResolvedDays > 0 {
		cutoff := o.Clock.Now().AddDate(0, 0, -o.ResolvedDays)
		p, err := k.db.PurgeResolved(cutoff)
		if err != nil {
			o.Log.Error("retention", "err", err)
		} else if p.Issues > 0 {
			o.Log.Info("retention", "issues", p.Issues, "events", p.Events, "olderThan", cutoff.UTC().Format(time.RFC3339))
		}
	}
}

func (k *Keeper) snapshot(o Options) error {
	if err := os.MkdirAll(o.Dir, 0o750); err != nil {
		return err
	}
	day := o.Clock.Now().In(o.Zone).Format("2006-01-02")
	final := filepath.Join(o.Dir, "panopticon-"+day+".db")
	tmp := final + ".tmp"
	if err := k.db.Snapshot(tmp); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, final); err != nil {
		os.Remove(tmp)
		return err
	}
	return prune(o)
}

// prune deletes snapshot files this feature wrote beyond the newest Keep, and
// leftover temp files. Other files in the folder are never touched.
func prune(o Options) error {
	ents, err := os.ReadDir(o.Dir)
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
			os.Remove(filepath.Join(o.Dir, e.Name()))
		}
	}
	sort.Strings(snaps) // the date in the name sorts oldest first
	for len(snaps) > o.Keep {
		if err := os.Remove(filepath.Join(o.Dir, snaps[0])); err != nil {
			return err
		}
		snaps = snaps[1:]
	}
	return nil
}
