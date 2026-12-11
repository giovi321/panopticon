package demo

import (
	"fmt"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/maint"
)

// MaintRepo keeps maintenance windows in memory for -demo, so the
// Maintenance screen has windows to show and create and end round trips
// leave the database alone. Windows created in a demo run are gone after a
// restart.
type MaintRepo struct {
	mu      sync.Mutex
	windows []maint.Window
	next    int64
}

// NewMaintRepo seeds one recently ended, one active and one scheduled
// window around now. Their start notices and summaries count as sent, so a
// demo run with channels configured pages nothing for them.
func NewMaintRepo(now time.Time) *MaintRepo {
	now = now.UTC().Truncate(time.Minute)
	r := &MaintRepo{}
	seed := []maint.Window{
		{
			Scope: "node:nimbus", From: now.Add(-26 * time.Hour), Until: now.Add(-24 * time.Hour),
			EndedAt: now.Add(-25*time.Hour + 20*time.Minute), Reason: "Docker engine upgrade", CreatedBy: "alex",
			Source: maint.SourceAPI, Created: now.Add(-26 * time.Hour), Started: true, Summarized: true,
		},
		{
			Scope: "node:sw-attic", From: now.Add(-20 * time.Minute), Until: now.Add(100 * time.Minute),
			Reason: "Attic switch firmware", CreatedBy: "alex", Source: maint.SourceAPI,
			Created: now.Add(-21 * time.Minute), Started: true,
		},
		{
			Scope: "all", From: now.Add(26 * time.Hour), Until: now.Add(28 * time.Hour),
			Reason: "UPS battery swap", CreatedBy: "alex", Source: maint.SourceAPI, Created: now.Add(-2 * time.Hour),
		},
	}
	for _, w := range seed {
		r.InsertWindow(w)
	}
	return r
}

func (r *MaintRepo) Windows() ([]maint.Window, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]maint.Window(nil), r.windows...), nil
}

func (r *MaintRepo) InsertWindow(w maint.Window) (maint.Window, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.next++
	w.ID = r.next
	r.windows = append(r.windows, w)
	return w, nil
}

func (r *MaintRepo) UpdateWindow(w maint.Window) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.windows {
		if r.windows[i].ID == w.ID {
			r.windows[i] = w
			return nil
		}
	}
	return fmt.Errorf("%w: maintenance window %d", engine.ErrNotFound, w.ID)
}

// IssuesTouching has nothing to report: demo issues are not stored, so
// a demo window's summary lists no issues.
func (r *MaintRepo) IssuesTouching(from, to time.Time) ([]engine.Issue, error) {
	return nil, nil
}

var _ maint.Repo = (*MaintRepo)(nil)
