package gate

import (
	"fmt"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

const (
	// MetaAlarmLast is when the last hold-rate alarm was queued (Unix ms).
	MetaAlarmLast = "gate_alarm_last"
	// AlarmEvery is the least time between two alarms.
	AlarmEvery = 6 * time.Hour
	// DefaultHoldAlarmPerHour is the alarm threshold when none is set.
	DefaultHoldAlarmPerHour = 10
	// alarmLines bounds the holds an alarm lists.
	alarmLines = 30
)

// alarm sends one notice to the paging channels when the gate held more
// than cfg.HoldAlarmPerHour events in the last hour, at most once per
// AlarmEvery. A notice that could not be queued is tried at the next tick.
func (b *Backstops) alarm(cfg Config, now time.Time) {
	limit := cfg.HoldAlarmPerHour
	if limit <= 0 {
		limit = DefaultHoldAlarmPerHour
	}
	from := now.Add(-time.Hour)
	n, err := b.Store.HoldsSince(from)
	if err != nil {
		b.log().Error("gate alarm: holds unreadable", "err", err)
		return
	}
	if n <= limit {
		return
	}
	last, err := b.metaTime(MetaAlarmLast)
	if err != nil {
		b.log().Error("gate alarm: last alarm unreadable", "err", err)
		return
	}
	if !last.IsZero() && now.Sub(last) < AlarmEvery {
		return
	}
	if b.Notices == nil {
		b.log().Error("gate alarm: no channels to tell", "holds", n)
		return
	}
	ds, err := b.Store.GateDecisions(channels.GateFilter{Since: from, Limit: 500})
	if err != nil {
		b.log().Error("gate alarm: holds unreadable", "err", err)
		return
	}
	// Only the gate's own holds count: recoveries of held issues and holds
	// of a rule whose gate mode is never are not the gate holding.
	var hs []channels.GateDecision
	for i := len(ds) - 1; i >= 0; i-- { // oldest first
		d := ds[i]
		if d.Applied && (d.Decision == channels.GateHold || d.Decision == channels.GateAttach) && gateJudged(d) {
			hs = append(hs, d)
		}
	}
	n = len(hs)
	if n <= limit {
		return
	}
	var lines []string
	for i, d := range hs {
		if i == alarmLines {
			lines = append(lines, fmt.Sprintf("... and %d more", n-i))
			break
		}
		title := ""
		if is, ok, err := b.Store.Issue(d.IssueID); err == nil && ok {
			title = clean(is.Title, clipTitle)
		}
		lines = append(lines, fmt.Sprintf("%s %s: %s", engine.LocalRef(d.IssueID), title, clean(d.Reason, 160)))
	}
	title := fmt.Sprintf("Gate held %d events in the last hour", n)
	// The ref is stable for one burst (the hour of its first hold), so a
	// repeat is dropped by the notices table even if the meta key was not
	// written.
	ref := fmt.Sprintf("gate-alarm:%d", hs[0].Created.Truncate(time.Hour).UnixMilli())
	if err := b.Notices.GateNotice(nil, channels.KindGateAlarm, title, strings.Join(lines, "\n"), ref, ""); err != nil {
		b.log().Error("gate alarm not queued", "err", err)
		return
	}
	b.log().Warn("gate hold-rate alarm sent", "holds", n, "limit", limit)
	if err := b.setMetaTime(MetaAlarmLast, now); err != nil {
		b.log().Error("gate alarm: last alarm not written", "err", err)
	}
}
