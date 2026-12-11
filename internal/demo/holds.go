package demo

import (
	"time"

	"github.com/giovi321/panopticon/internal/engine"
)

// SeedHolds gives -demo one held map node, replaced at each start: heron,
// which has an open sample issue, is held for three days. The snoozed
// paperless-web sample shows the paused look of a node whose issues are all
// snoozed. Call it before the engine loads.
func SeedHolds(repo engine.HoldRepo, now time.Time) error {
	now = now.UTC().Truncate(time.Second)
	existing, err := repo.Holds()
	if err != nil {
		return err
	}
	for _, h := range existing {
		if err := repo.DeleteHold(h.Node); err != nil {
			return err
		}
	}
	return repo.PutHold(engine.Hold{
		Node:   "heron",
		Until:  now.Add(3 * 24 * time.Hour).Truncate(time.Hour),
		Note:   "Waiting for a new PSU",
		SetBy:  "alex",
		SetAt:  now.Add(-2 * time.Hour),
		Source: engine.HoldSourceWeb,
	})
}
