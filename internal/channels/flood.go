package channels

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
)

// Notices of the flood guard. KindFloodTripped tells a paging channel at once
// that its ceiling for the clock hour is reached; KindFloodSummary lists, at
// the hour's end, the pages the guard held. Neither is counted or held.
const (
	KindFloodTripped = "flood_tripped"
	KindFloodSummary = "flood_summary"
)

// maxFloodLines is how many issues a flood summary names.
const maxFloodLines = 50

// FloodLine is one delivery the flood guard held, with what the summary line
// shows of its issue now.
type FloodLine struct {
	DeliveryID int64
	IssueID    int64
	Ref        string
	Title      string
	State      string
	Severity   string
	Node       string
}

// FloodGroup is the flooded deliveries of one channel and one clock hour,
// oldest first. HourEnd is when their summary is due.
type FloodGroup struct {
	Channel string
	HourEnd time.Time
	Rows    []FloodLine
}

// FloodStore is what the flood guard needs from the database. Counts read
// the deliveries and notices tables, so they survive a restart.
type FloodStore interface {
	// FloodCount counts the pages a channel sent in [from, to): deliveries of
	// the kinds a maintenance window holds, the owner's releases included,
	// leaving out the recoveries of issues paged on their own on the channel,
	// plus the burst follow-ups created for the channel.
	FloodCount(channel string, from, to time.Time) (int, error)
	// PagedAlone says whether an issue had a page of a judged kind (raised,
	// worse, reminder, unfolded) sent on a channel: paged on its own, not
	// only listed in another page or a summary.
	PagedAlone(channel string, issueID int64) (bool, error)
	// FloodRow moves a pending or capped delivery to flooded, due at until;
	// false when it was neither any more.
	FloodRow(id int64, until, now time.Time) (bool, error)
	// DueFloods lists the flooded deliveries due at now, grouped by channel
	// and hour end.
	DueFloods(now time.Time) ([]FloodGroup, error)
	// FlushFlood stores the notice and marks the listed flooded deliveries as
	// covered by it, in one transaction.
	FlushFlood(ids []int64, n NewNotice, now time.Time) error
}

// floodHour is the clock hour of now in loc: its start and its end.
func floodHour(now time.Time, loc *time.Location) (time.Time, time.Time) {
	t := now.In(loc)
	start := t.Add(-time.Duration(t.Minute())*time.Minute - time.Duration(t.Second())*time.Second - time.Duration(t.Nanosecond()))
	return start, start.Add(time.Hour)
}

// floodOver reports whether a paging channel is at or over its ceiling in
// the clock hour of now, with the hour. A count that fails reports false
// (fail-open).
func (o *Outbox) floodOver(channel string, now time.Time) (over bool, from, to time.Time) {
	limit := o.Gate().FloodPerHour
	if limit <= 0 || !o.cur.Load().paging[channel] {
		return false, from, to
	}
	from, to = floodHour(now, o.Zone())
	n, err := o.store.FloodCount(channel, from, to)
	if err != nil {
		o.log.Error("flood guard: pages of the hour not counted; the page goes out", "channel", channel, "err", err)
		return false, from, to
	}
	return n >= limit, from, to
}

// floodCheck applies the flood guard to a delivery about to be sent on s,
// after the burst cap let it through. It returns hold true when the delivery
// was moved to flooded (or by someone else in the meantime): it is not sent,
// and covers nothing. tripped is true when the trip notice was queued. Only
// paging channels and the kinds a maintenance window holds are concerned; the
// owner's releases are never held (they count, decision 380), and neither is
// the recovery of an issue paged on its own on the channel (decision 379). A
// failing read or write sends the page.
func (o *Outbox) floodCheck(s *Spec, p Pending, now time.Time) (hold, tripped bool) {
	if p.GateSource == GateSourceReleased || !MaintenanceHolds(p.Kind) {
		return false, false
	}
	over, from, to := o.floodOver(s.ID, now)
	if !over {
		return false, false
	}
	if p.Kind == engine.EvRecovered {
		// The owner was paged about the issue: its recovery goes at once and
		// is not counted. A recovery of an issue only flooded, capped or
		// listed is held, so a wave of recoveries cannot flood the channel.
		alone, err := o.store.PagedAlone(s.ID, p.IssueID)
		if err != nil {
			o.log.Error("flood guard: issue pages not read; the recovery goes out", "channel", s.ID, "delivery", p.ID, "err", err)
			return false, false
		}
		if alone {
			return false, false
		}
	}
	moved, err := o.store.FloodRow(p.ID, to, now)
	if err != nil {
		o.log.Error("flood guard: delivery not held; it goes out", "channel", s.ID, "delivery", p.ID, "err", err)
		return false, false
	}
	if !moved {
		// Covered or moved since the batch was read: not sent either way.
		return true, false
	}
	return true, o.trip(s.ID, from, to, now)
}

// trip queues the notice that a channel's ceiling is reached, once per
// channel and hour (the ref keeps a second one out).
func (o *Outbox) trip(channel string, from, to, now time.Time) bool {
	limit := o.Gate().FloodPerHour
	n := NewNotice{Channel: channel, Kind: KindFloodTripped,
		Title: fmt.Sprintf("Flood guard: more than %d pages this hour", limit),
		Body:  fmt.Sprintf("The rest come as one summary at %s.", to.In(o.Zone()).Format("15:04")),
		Ref:   fmt.Sprintf("flood:%s:%d", channel, from.UnixMilli())}
	if err := o.store.InsertNotices([]NewNotice{n}, now); err != nil {
		o.log.Error("flood guard: trip notice not queued", "channel", channel, "err", err)
		return false
	}
	return true
}

// floodOn reports whether the flood guard acts on a channel.
func (o *Outbox) floodOn(channel string) bool {
	return o.Gate().FloodPerHour > 0 && o.cur.Load().paging[channel]
}

// floodLock is the lock that serialises, per channel, the flood count with
// what it decides: a send of the channel's worker, or a burst follow-up
// queued by the dispatch pass. Without it both could read 9 and let 11 out.
func (o *Outbox) floodLock(channel string) *sync.Mutex {
	mu, _ := o.floodMu.LoadOrStore(channel, &sync.Mutex{})
	return mu.(*sync.Mutex)
}

// floodBurst moves the capped rows of a burst group into the hour's flood
// summary when the channel is at its ceiling. It reports whether it did, and
// the rows still capped when it did not: all of them, or those a failed move
// left behind, which then get the burst follow-up (fail-open). A move that
// fails never stops the dispatch pass.
func (o *Outbox) floodBurst(g BurstGroup, now time.Time) (bool, []BurstLine) {
	over, from, to := o.floodOver(g.Channel, now)
	if !over {
		return false, g.Rows
	}
	for i, r := range g.Rows {
		if _, err := o.store.FloodRow(r.DeliveryID, to, now); err != nil {
			o.log.Error("flood guard: capped delivery not held; the burst follow-up goes", "channel", g.Channel, "delivery", r.DeliveryID, "err", err)
			if i > 0 {
				o.trip(g.Channel, from, to, now)
			}
			return false, g.Rows[i:]
		}
	}
	o.trip(g.Channel, from, to, now)
	return true, nil
}

// flushFloods queues, for each channel and hour whose end has come, one
// summary of the deliveries the flood guard held, and marks them covered by
// it. With the guard off every waiting row is flushed at once. It reports how
// many notices it queued.
func (o *Outbox) flushFloods(now time.Time) (int, error) {
	cut := now
	if o.Gate().FloodPerHour <= 0 {
		cut = time.UnixMilli(1<<62 - 1)
	}
	groups, err := o.store.DueFloods(cut)
	if err != nil || len(groups) == 0 {
		return 0, err
	}
	n := 0
	for _, g := range groups {
		nn, ids := floodSummary(g)
		if err := o.store.FlushFlood(ids, nn, now); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// severityRank orders a flood summary: critical, then warning, then the rest.
func severityRank(s string) int {
	switch s {
	case engine.SevCritical:
		return 0
	case engine.SevWarning:
		return 1
	}
	return 2
}

// floodSummary is the summary notice of a group and the deliveries it
// covers: title "N alerts held by the flood guard", one line per issue
// "<SEVERITY> <node> <ref> <title> (<state now>)", critical first, then
// warning, then the rest, oldest first inside a severity; at most 50 and
// within the Telegram cut, then "... and N more". The ref names the channel,
// the hour and the newest row, so a restart queues it once and rows flooded
// again in the same hour after the guard was switched off get their own.
func floodSummary(g FloodGroup) (NewNotice, []int64) {
	ids := make([]int64, len(g.Rows))
	var issues []FloodLine
	seen := map[int64]bool{}
	newest := int64(0)
	for i, r := range g.Rows {
		ids[i] = r.DeliveryID
		newest = max(newest, r.DeliveryID)
		if !seen[r.IssueID] {
			seen[r.IssueID] = true
			issues = append(issues, r)
		}
	}
	sort.SliceStable(issues, func(i, j int) bool {
		a, b := severityRank(issues[i].Severity), severityRank(issues[j].Severity)
		if a != b {
			return a < b
		}
		return issues[i].DeliveryID < issues[j].DeliveryID
	})
	lines := make([]string, len(issues))
	for i, l := range issues {
		node := l.Node
		if node == "" {
			node = "no node"
		}
		lines[i] = fmt.Sprintf("%s %s %s %s (%s)", strings.ToUpper(l.Severity), node, l.Ref, l.Title, stateWord(l.State))
	}
	title := fmt.Sprintf("%d %s held by the flood guard", len(issues), plural(len(issues), "alert", "alerts"))
	return NewNotice{Channel: g.Channel, Kind: KindFloodSummary, Title: title, Body: fitLines(lines, maxFloodLines, maxNoticeBody),
		Ref: fmt.Sprintf("flood-summary:%s:%d:%d", g.Channel, g.HourEnd.Add(-time.Hour).UnixMilli(), newest)}, ids
}
