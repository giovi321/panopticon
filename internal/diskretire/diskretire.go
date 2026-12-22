// Package diskretire marks a disk removed at once, rather than waiting for
// the silence that retires its items on its own. An admin names the disk and,
// optionally, the disk that replaced it; the disk's items leave the state,
// its open issues resolve with a note, and a record keeps the link between
// the two disks. Retained values the broker replays for the removed disk are
// dropped again; a disk that really reports again (a timed value newer than
// its retirement) ends the retirement and comes back as a normal disk.
package diskretire

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/giovi321/panopticon/internal/disklayout"
	"github.com/giovi321/panopticon/internal/disks"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/smartreview"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

// MaxNote is the longest note, in characters.
const MaxNote = 500

// Store keeps the retirements; the SQLite store implements it.
type Store interface {
	PutDiskRetirement(store.DiskRetirement) (int64, error)
	DiskRetirements(node string) ([]store.DiskRetirement, error)
	ActiveDiskRetirements() ([]store.DiskRetirement, error)
	MarkDiskReturned(id int64, at time.Time) error
}

// Issues resolves the issues of a removed disk; *engine.Engine implements it.
type Issues interface {
	RetireItems(node, prefix, who, note string, forget func()) ([]int64, error)
}

// Service retires disks and keeps retired disks out of the state.
type Service struct {
	State  *state.State
	Store  Store
	Issues Issues
	Now    func() time.Time
	Log    *slog.Logger

	mu     sync.Mutex
	active []store.DiskRetirement
}

// Request is one "disk removed" action.
type Request struct {
	// Component is the disk's component, disk-<serial slug>.
	Component string
	// Host is the disk's host; needed only when the component is on more
	// than one host.
	Host string
	// ReplacedBy is the component of the disk that replaced it, on the same
	// host; empty for none.
	ReplacedBy string
	Note       string
	// By is who asked.
	By string
}

// Result is what a retirement did.
type Result struct {
	Retirement     store.DiskRetirement `json:"retirement"`
	ResolvedIssues []int64              `json:"resolvedIssues"`
	RemovedItems   int                  `json:"removedItems"`
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{engine.ErrInvalid}, a...)...)
}

// Load reads the retirements still in force.
func (s *Service) Load() error {
	act, err := s.Store.ActiveDiskRetirements()
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.active = act
	s.mu.Unlock()
	return nil
}

// Retire marks a disk removed: the record is stored, the disk's open,
// snoozed and ignored issues get the note "Disk removed by <who>; replaced by
// <serial>" and resolve, and the disk's items (the agent's and the derived
// ones) leave the state. An unknown disk is engine.ErrNotFound; a bad
// replacement or note is engine.ErrInvalid.
func (s *Service) Retire(in Request) (Result, error) {
	in.Component, in.Host, in.ReplacedBy = strings.TrimSpace(in.Component), strings.TrimSpace(in.Host), strings.TrimSpace(in.ReplacedBy)
	in.Note = strings.TrimSpace(in.Note)
	if !strings.HasPrefix(in.Component, disks.ComponentPrefix) {
		return Result{}, invalid("component must be a disk component such as disk-abc123")
	}
	if utf8.RuneCountInString(in.Note) > MaxNote {
		return Result{}, invalid("note is longer than %d characters", MaxNote)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var found []disks.Row
	for _, r := range disks.Collect(s.State, in.Host) {
		if r.ID == in.Component {
			found = append(found, r)
		}
	}
	switch {
	case len(found) == 0:
		return Result{}, fmt.Errorf("disk %s %w", in.Component, engine.ErrNotFound)
	case len(found) > 1:
		return Result{}, invalid("disk %s is on more than one host: give the host", in.Component)
	}
	row := found[0]
	for _, a := range s.active {
		if a.Node == row.Host && a.Component == row.ID {
			return Result{}, fmt.Errorf("%w: disk %s of %s is already retired", engine.ErrConflict, row.ID, row.Host)
		}
	}
	rec := store.DiskRetirement{
		Node: row.Host, Component: row.ID, Serial: row.Serial, Device: deviceOf(row.Name), Model: row.Model,
		RetiredAt: s.now(), RetiredBy: in.By, Note: in.Note, LastSeen: s.lastReport(row.Host, row.ID),
	}
	if in.ReplacedBy != "" {
		if in.ReplacedBy == in.Component {
			return Result{}, invalid("a disk cannot replace itself")
		}
		rep, ok := disks.Find(s.State, row.Host, in.ReplacedBy)
		if !ok {
			return Result{}, invalid("replacedBy %s is not a disk of %s", in.ReplacedBy, row.Host)
		}
		rec.ReplacedBy, rec.ReplacedBySerial, rec.ReplacedByDevice = rep.ID, rep.Serial, deviceOf(rep.Name)
	}
	id, err := s.Store.PutDiskRetirement(rec)
	if err != nil {
		return Result{}, err
	}
	rec.ID = id
	s.active = append(s.active, rec)

	res := Result{Retirement: rec}
	res.ResolvedIssues, res.RemovedItems, err = s.removeLocked(rec, in.By, s.keysOf(rec, s.State.Items(rec.Node)))
	return res, err
}

// deviceOf is the device of an agent's disk name ("sda" of "Disk sda"); a
// name set in the agent's config gives none.
func deviceOf(name string) string {
	if !strings.HasPrefix(strings.TrimSpace(name), "Disk ") {
		return ""
	}
	return disks.Device(name)
}

// lastReport is the time of the newest report the agent sent for a disk.
func (s *Service) lastReport(node, component string) time.Time {
	var at time.Time
	for _, it := range s.State.Items(node) {
		if strings.HasPrefix(it.Key, component+"/") && !derived[it.Source] && it.Seen.After(at) {
			at = it.Seen
		}
	}
	return at
}

// removeLocked resolves the disk's issues with its note, by who, and removes
// the items under the engine's lock, so no evaluation sees them in between.
func (s *Service) removeLocked(rec store.DiskRetirement, who string, keys []string) ([]int64, int, error) {
	removed := 0
	forget := func() {
		for _, k := range keys {
			if s.State.ForgetItem(rec.Node, k) {
				removed++
			}
		}
	}
	if s.Issues == nil {
		forget()
		return []int64{}, removed, nil
	}
	ids, err := s.Issues.RetireItems(rec.Node, rec.Component+"/", who, IssueNote(rec), forget)
	if err != nil {
		forget()
		return []int64{}, removed, err
	}
	return ids, removed, nil
}

// IssueNote is the note a retired disk's issues get.
func IssueNote(r store.DiskRetirement) string {
	who := r.RetiredBy
	if who == "" {
		who = "an admin"
	}
	t := "Disk removed by " + who
	if r.ReplacedBy != "" {
		rep := r.ReplacedBySerial
		if rep == "" {
			rep = r.ReplacedBy
		}
		t += "; replaced by " + rep
	}
	if r.Note != "" {
		t += ". " + r.Note
	}
	return t
}

// derived are the sources whose items Panopticon writes itself: they are
// not a report from the disk.
var derived = map[string]bool{disks.Source: true, disklayout.Source: true, smartreview.ItemSource: true}

// since is the time after which a report from the agent counts as the disk
// coming back: its newest report before the retirement, or the retirement
// itself when it had none with a time.
func since(rec store.DiskRetirement) time.Time {
	if !rec.LastSeen.IsZero() {
		return rec.LastSeen
	}
	return rec.RetiredAt
}

// keysOf lists the keys of a retired disk's items in items (one node's).
func (s *Service) keysOf(rec store.DiskRetirement, items []state.Item) []string {
	var keys []string
	for _, it := range items {
		if strings.HasPrefix(it.Key, rec.Component+"/") {
			keys = append(keys, it.Key)
		}
	}
	return keys
}

// returned reports whether the agent sent a value for a retired disk newer
// than its last report before the retirement.
func returned(rec store.DiskRetirement, items []state.Item) bool {
	for _, it := range items {
		if strings.HasPrefix(it.Key, rec.Component+"/") && !derived[it.Source] && it.Seen.After(since(rec)) {
			return true
		}
	}
	return false
}

// Sweep drops the items a retired disk got back (a retained replay, or a
// derived item written again) and resolves any issue raised on them, and
// ends the retirement of a disk that reported again.
func (s *Service) Sweep() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.active) == 0 {
		return
	}
	items := map[string][]state.Item{}
	for _, rec := range s.active {
		if _, ok := items[rec.Node]; !ok {
			items[rec.Node] = s.State.Items(rec.Node)
		}
	}
	keep := s.active[:0]
	for _, rec := range s.active {
		its := items[rec.Node]
		if !returned(rec, its) {
			keep = append(keep, rec)
			if keys := s.keysOf(rec, its); len(keys) > 0 {
				if _, _, err := s.removeLocked(rec, "core", keys); err != nil && s.Log != nil {
					s.Log.Warn("disk retirement: sweep", "component", rec.Component, "err", err)
				}
			}
			continue
		}
		if err := s.Store.MarkDiskReturned(rec.ID, s.now()); err != nil {
			if s.Log != nil {
				s.Log.Warn("disk retirement: mark returned", "component", rec.Component, "err", err)
			}
			keep = append(keep, rec)
			continue
		}
		if s.Log != nil {
			s.Log.Info("retired disk reported again", "node", rec.Node, "component", rec.Component)
		}
	}
	s.active = keep
}

// List gives the retirements of a host, or of all hosts, newest first.
func (s *Service) List(node string) ([]store.DiskRetirement, error) {
	return s.Store.DiskRetirements(node)
}

// NodeDisk names one disk of one host.
type NodeDisk struct{ Node, Component string }

// Replaces gives, per disk, the retirements still in force that name it as
// the replacement, newest first: of one host, or of every host when node is
// empty.
func (s *Service) Replaces(node string) (map[NodeDisk][]store.DiskRetirement, error) {
	all, err := s.Store.DiskRetirements(node)
	if err != nil {
		return nil, err
	}
	out := map[NodeDisk][]store.DiskRetirement{}
	for _, r := range all {
		if r.ReplacedBy != "" && r.ReturnedAt.IsZero() {
			k := NodeDisk{r.Node, r.ReplacedBy}
			out[k] = append(out[k], r)
		}
	}
	return out, nil
}

// Run sweeps once at the start and then every minute until ctx ends.
func (s *Service) Run(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	s.Sweep()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.Sweep()
		}
	}
}
