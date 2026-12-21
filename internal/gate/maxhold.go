package gate

import (
	"fmt"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

// Default maximum holds, used when the settings carry none.
const (
	DefaultMaxHold         = 72 * time.Hour
	DefaultMaxHoldCritical = 12 * time.Hour
)

// maxHold pages every held issue still open past its maximum hold:
// cfg.MaxHold after the first hold of its current held stretch, or
// cfg.MaxHoldCritical when the issue is critical now. Every hold of the
// stretch is released with source max_hold, no AI asked. An issue of a rule
// whose gate mode is now never (the owner's choice) and a snoozed or ignored
// issue are left alone; a snooze that ends makes the issue open again. The
// release ends the stretch, so an issue pages once per stretch; it runs
// while the gate is paused or switched off too, since it only adds pages.
func (b *Backstops) maxHold(cfg Config, now time.Time) {
	held, err := b.Store.HeldOpen(now)
	if err != nil {
		b.log().Error("gate max hold: held issues unreadable", "err", err)
		return
	}
	never, err := b.neverRules()
	if err != nil {
		b.log().Error("gate max hold: rules unreadable", "err", err)
		return
	}
	for _, h := range held {
		if never[h.RuleID] || quietState(h.State) {
			continue
		}
		limit := maxHoldOf(cfg, h.Severity)
		if now.Sub(h.FirstHoldAt) < limit {
			continue
		}
		ids, _, _, err := b.stretchOf(h)
		if err != nil {
			b.log().Error("gate max hold: holds unreadable", "issue", h.IssueID, "err", err)
			continue
		}
		if len(ids) == 0 {
			ids = []int64{h.Last.ID}
		}
		d := channels.NewGateDecision{Decision: channels.GateNotify, Source: channels.GateSourceMaxHold, Reason: maxHoldReason(limit)}
		n, err := b.Store.ReleaseHeldOf(ids, d, now)
		if err != nil {
			b.log().Error("gate max hold: release failed", "issue", h.IssueID, "err", err)
			continue
		}
		if n == 0 {
			if b.stuck == nil {
				b.stuck = map[int64]bool{}
			}
			if !b.stuck[h.Last.ID] {
				b.stuck[h.Last.ID] = true
				b.log().Error("gate max hold: the issue is held but no row moved", "issue", h.IssueID, "hold", h.Last.ID)
			}
			continue
		}
		b.log().Info("gate max hold paged a held issue", "issue", h.IssueID, "rows", n, "held_since", h.FirstHoldAt)
	}
}

// maxHoldOf is the maximum hold of an issue of a severity, defaults applied.
func maxHoldOf(cfg Config, severity string) time.Duration {
	limit := cfg.MaxHold
	if limit <= 0 {
		limit = DefaultMaxHold
	}
	if severity == engine.SevCritical {
		c := cfg.MaxHoldCritical
		if c <= 0 {
			c = min(DefaultMaxHoldCritical, limit)
		}
		limit = c
	}
	return limit
}

// maxHoldReason is "held 72 h and still open"; a limit that is not whole
// hours is written as a Go duration.
func maxHoldReason(limit time.Duration) string {
	if limit%time.Hour == 0 {
		return fmt.Sprintf("held %d h and still open", int(limit/time.Hour))
	}
	return fmt.Sprintf("held %s and still open", limit)
}
