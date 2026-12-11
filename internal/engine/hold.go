package engine

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// EvHold is the event kind of a node hold change. It is a core event and is
// never sent to a paging channel.
const EvHold = "hold"

// Sources of a hold.
const (
	HoldSourceWeb    = "web"
	HoldSourceMCP    = "mcp"
	HoldSourceTriage = "triage"
)

// MaxHoldNote is the longest hold note, in characters after trimming.
const MaxHoldNote = 500

// NoticeHoldEnded is the notice kind of a hold end, the same string as
// channels.KindHoldEnded.
const NoticeHoldEnded = "hold_ended"

// Hold pauses paging for one map node until Until.
type Hold struct {
	Node   string    `json:"node"`
	Until  time.Time `json:"until"`
	Note   string    `json:"note"`
	SetBy  string    `json:"setBy"`
	SetAt  time.Time `json:"setAt"`
	Source string    `json:"source"`
}

// HoldRepo stores node holds.
type HoldRepo interface {
	Holds() ([]Hold, error)
	// PutHold inserts or replaces the hold of a node.
	PutHold(Hold) error
	// DeleteHold removes a hold; ErrNotFound when the node has none.
	DeleteHold(node string) error
}

// holdTime formats a hold end for thread events.
func holdTime(t time.Time) string { return t.UTC().Format("Mon 2 Jan 15:04 UTC") }

func (e *Engine) holdsOffLocked() error {
	if e.holdRepo == nil {
		return fmt.Errorf("%w: holds are off", ErrConflict)
	}
	return nil
}

// holdEventLocked adds a hold event to each active issue of the node.
func (e *Engine) holdEventLocked(node string, now time.Time, text string) {
	for _, p := range e.active {
		if p.Node == node && (p.State == StateOpen || p.State == StateSnoozed) {
			e.eventLocked(p, Event{At: now, Kind: EvHold, Who: "core", Text: text})
		}
	}
}

func (e *Engine) annotateHeldLocked(p *Issue) {
	if h, ok := e.holds[p.Node]; ok && p.State != StateResolved {
		p.HeldUntil = h.Until
	}
}

// HoldNotifier sends the notice of a hold that ended with issues still
// open. *channels.Outbox implements it; ref makes a retry safe.
type HoldNotifier interface {
	Notice(kind, title, body, ref string) error
}

// SetHoldNotifier sets where hold end notices go; nil switches them off.
func (e *Engine) SetHoldNotifier(n HoldNotifier) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.holdNotifier = n
}

// maxHoldNoticeLines is the longest issue list in a hold end notice.
const maxHoldNoticeLines = 50

// endHoldsLocked ends the holds whose time has come, sends one notice for
// each that leaves issues open, and drops ended spans older than one hour.
// It reports whether a hold ended.
func (e *Engine) endHoldsLocked(now time.Time) bool {
	ended := false
	nodes := make([]string, 0, len(e.holds))
	for node, h := range e.holds {
		if !now.Before(h.Until) {
			nodes = append(nodes, node)
		}
	}
	sort.Strings(nodes)
	for _, node := range nodes {
		h := *e.holds[node]
		name := node
		if n, ok := e.st.Node(node); ok {
			name = nodeName(n)
		}
		var open []*Issue
		for _, p := range e.active {
			if p.Node == node && !p.Informational && (p.State == StateOpen || p.State == StateSnoozed) {
				open = append(open, p)
			}
		}
		sort.Slice(open, func(i, j int) bool { return open[i].ID < open[j].ID })
		if len(open) > 0 && e.holdNotifier != nil {
			lines := make([]string, 0, maxHoldNoticeLines+1)
			for i, p := range open {
				if i == maxHoldNoticeLines {
					lines = append(lines, fmt.Sprintf("... and %d more", len(open)-maxHoldNoticeLines))
					break
				}
				lines = append(lines, fmt.Sprintf("%s %s", LocalRef(p.ID), p.Title))
			}
			ref := fmt.Sprintf("hold:%s:%d:%d", node, h.SetAt.UnixMilli(), h.Until.UnixMilli())
			if err := e.holdNotifier.Notice(NoticeHoldEnded, name+": hold ended, still open",
				strings.Join(lines, "\n"), ref); err != nil {
				e.log.Error("hold end notice", "node", node, "err", err)
				continue
			}
		}
		if err := e.holdRepo.DeleteHold(node); err != nil && !errors.Is(err, ErrNotFound) {
			e.log.Error("delete hold", "node", node, "err", err)
			continue
		}
		e.endedHolds = append(e.endedHolds, Hold{Node: node, SetAt: h.SetAt, Until: h.Until})
		delete(e.holds, node)
		e.holdEventLocked(node, now, "Hold on "+name+" ended")
		ended = true
	}
	kept := e.endedHolds[:0]
	for _, h := range e.endedHolds {
		if now.Sub(h.Until) <= time.Hour {
			kept = append(kept, h)
		}
	}
	e.endedHolds = kept
	return ended
}

// SetHold holds a node until the given time, or replaces its hold.
func (e *Engine) SetHold(node string, until time.Time, note, who, source string) (Hold, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.holdsOffLocked(); err != nil {
		return Hold{}, err
	}
	n, ok := e.st.Node(node)
	if !ok {
		return Hold{}, ErrNotFound
	}
	now := e.now().UTC().Truncate(time.Second)
	until = until.UTC().Truncate(time.Second)
	if !until.After(now) {
		return Hold{}, fmt.Errorf("%w: until must be in the future", ErrInvalid)
	}
	if until.After(now.Add(MaxMute)) {
		return Hold{}, fmt.Errorf("%w: until must be within 366 days", ErrInvalid)
	}
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > MaxHoldNote {
		return Hold{}, fmt.Errorf("%w: note is longer than %d characters", ErrInvalid, MaxHoldNote)
	}
	switch source {
	case HoldSourceWeb, HoldSourceMCP, HoldSourceTriage:
	default:
		return Hold{}, fmt.Errorf("%w: unknown source %q", ErrInvalid, source)
	}
	if who == "" {
		who = "me"
	}
	h := Hold{Node: node, Until: until.UTC().Truncate(time.Second), Note: note, SetBy: who,
		SetAt: now.UTC().Truncate(time.Second), Source: source}
	if old, ok := e.holds[node]; ok {
		h.SetAt = old.SetAt
	}
	if err := e.holdRepo.PutHold(h); err != nil {
		return Hold{}, err
	}
	e.holds[node] = &h
	e.holdEventLocked(node, now, "Held with "+nodeName(n)+" until "+holdTime(until))
	e.notifyLocked()
	return h, nil
}

// EndHold ends the hold of a node by hand.
func (e *Engine) EndHold(node, who string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.holdsOffLocked(); err != nil {
		return err
	}
	h, ok := e.holds[node]
	if !ok {
		return ErrNotFound
	}
	if err := e.holdRepo.DeleteHold(node); err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	now := e.now()
	name := node
	if n, ok := e.st.Node(node); ok {
		name = nodeName(n)
	}
	e.endedHolds = append(e.endedHolds, Hold{Node: node, SetAt: h.SetAt, Until: now})
	delete(e.holds, node)
	e.holdEventLocked(node, now, "Hold on "+name+" ended")
	e.notifyLocked()
	return nil
}

// Holds returns the active holds, sorted by Until then Node; never nil.
func (e *Engine) Holds() []Hold {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]Hold, 0, len(e.holds))
	for _, h := range e.holds {
		out = append(out, *h)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Until.Equal(out[j].Until) {
			return out[i].Until.Before(out[j].Until)
		}
		return out[i].Node < out[j].Node
	})
	return out
}

// HoldOf returns the active hold of a node.
func (e *Engine) HoldOf(node string) (Hold, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	h, ok := e.holds[node]
	if !ok {
		return Hold{}, false
	}
	return *h, true
}

// HeldAt reports whether the node was held at the given instant: by an
// active hold, or by a hold that ended less than an hour ago.
func (e *Engine) HeldAt(node string, at time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if h, ok := e.holds[node]; ok && !at.Before(h.SetAt) && at.Before(h.Until) {
		return true
	}
	for _, h := range e.endedHolds {
		if h.Node == node && !at.Before(h.SetAt) && !at.After(h.Until) {
			return true
		}
	}
	return false
}

// NodePauses returns the end of each active hold and, for nodes whose every
// counted issue is snoozed, the latest snooze end.
func (e *Engine) NodePauses() (held, snoozed map[string]time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	held = map[string]time.Time{}
	snoozed = map[string]time.Time{}
	for node, h := range e.holds {
		held[node] = h.Until
	}
	allSnoozed := map[string]bool{}
	for _, p := range e.active {
		if p.Informational || p.Node == "" || (p.State != StateOpen && p.State != StateSnoozed) {
			continue
		}
		if _, seen := allSnoozed[p.Node]; !seen {
			allSnoozed[p.Node] = true
		}
		if p.State == StateOpen {
			allSnoozed[p.Node] = false
		} else if p.SnoozedUntil.After(snoozed[p.Node]) {
			snoozed[p.Node] = p.SnoozedUntil
		}
	}
	for node, all := range allSnoozed {
		if !all {
			delete(snoozed, node)
		}
	}
	return held, snoozed
}
