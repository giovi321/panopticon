package channels

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
)

// Notice kinds: messages to the paging channels that are not an event of a
// single issue.
const (
	KindMaintenanceStarted = "maintenance_started"
	KindMaintenanceSummary = "maintenance_summary"
	KindDigest             = "digest"
	KindMuteEnded          = "mute_ended"
	KindHoldEnded          = "hold_ended"
	// KindWebhookForward is a post of a webhook instance in forward mode.
	KindWebhookForward = "webhook_forward"
	// KindGatePaused tells the paging channels that the notification gate
	// is paused until a time: a pause is never silent.
	KindGatePaused = "gate_paused"
)

// IsNotice reports whether a delivery kind is a notice.
func IsNotice(kind string) bool {
	switch kind {
	case KindMaintenanceStarted, KindMaintenanceSummary, KindDigest, KindMuteEnded, KindHoldEnded, KindWebhookForward,
		KindGateSummary, KindGateAlarm, KindGatePaused, KindBurstSummary, KindFloodTripped, KindFloodSummary:
		return true
	}
	return false
}

// Muter tells whether a maintenance window holds paging for a node at a
// time. internal/maint implements it.
type Muter interface {
	Muted(node string, at time.Time) bool
}

// MuterFunc makes a function a Muter.
type MuterFunc func(node string, at time.Time) bool

// Muted calls f.
func (f MuterFunc) Muted(node string, at time.Time) bool { return f(node, at) }

// MaintenanceHolds reports whether a maintenance window holds an event kind
// on the paging channels. Everything the core writes is held (raised, worse,
// reminder, recovered, closed, folded, unfolded, better); what a person did
// (decisions, comments, triage requests) still goes out.
func MaintenanceHolds(kind string) bool {
	switch kind {
	case engine.EvDecision, engine.EvComment, engine.EvTriageRequested:
		return false
	}
	return true
}

// DigestEvent is an event of a digest rule held for a paging channel until
// Due, the rule's next daily time after the event.
type DigestEvent struct {
	RuleID  int64
	Channel string
	EventID int64
	Due     time.Time
}

// DueDigest is a held digest event whose time has come, with what the
// digest line shows.
type DueDigest struct {
	ID      int64
	RuleID  int64
	Rule    string
	Channel string
	Due     time.Time
	IssueID int64
	Title   string
	Event   engine.Event
	EventID int64
}

// NewNotice is a notice to queue for one channel. Ref makes it unique per
// channel and kind, so a notice queued twice (after a restart) is stored
// once; "" for no such check.
type NewNotice struct {
	Channel string
	Kind    string
	Title   string
	Body    string
	Ref     string
	// IssueID is the issue the notice is about, or 0 for none. The
	// delivery then carries that issue and its link.
	IssueID int64
	// Data is JSON the notice's kind defines (a gate summary lists its
	// decision ids); empty for most kinds.
	Data string
}

// PendingNotice is a queued notice that is due.
type PendingNotice struct {
	ID       int64
	Channel  string
	Kind     string
	Title    string
	Body     string
	Created  time.Time
	Attempts int
	// IssueID is the issue the notice is about, or 0.
	IssueID int64
	// Data is the notice's JSON data, as NewNotice.Data.
	Data string
}

// NoticeStore is what notices and digests need from the database.
type NoticeStore interface {
	InsertNotices(ns []NewNotice, now time.Time) error
	DueNotices(channel string, now time.Time, limit int) ([]PendingNotice, error)
	RecordNoticeAttempt(id int64, at time.Time, sendErr string, status string, next time.Time) error
	// DueDigests lists the held digest events whose time has come and that
	// are in no notice yet.
	DueDigests(now time.Time) ([]DueDigest, error)
	// FlushDigest stores the notice and marks the digest events as sent in
	// it, in one transaction.
	FlushDigest(ids []int64, n NewNotice, now time.Time) error
}

// SetPaging names the paging channels: the ones maintenance windows hold
// and digests collect for. By default every Telegram and webhook channel.
// Only those two types can page; others are refused.
func (o *Outbox) SetPaging(ids []string) error {
	o.setMu.Lock()
	defer o.setMu.Unlock()
	ss, err := o.cur.Load().withPaging(ids)
	if err != nil {
		return err
	}
	o.cur.Store(ss)
	return nil
}

// Paging lists the paging channels.
func (o *Outbox) Paging() []string {
	var out []string
	for id := range o.cur.Load().paging {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// SetMaintenance switches on holding paging inside maintenance windows.
func (o *Outbox) SetMaintenance(m Muter) { o.maint = m }

// SetHolds switches on holding paging for held nodes (the engine's node
// holds). The check is made with no outbox lock taken beyond the dispatch
// lock, which no notice path takes.
func (o *Outbox) SetHolds(m Muter) { o.holds = m }

// SetZone sets the time zone of digest times and of times in notices.
func (o *Outbox) SetZone(loc *time.Location) {
	if loc != nil {
		o.zone.Store(loc)
	}
}

// Zone is the time zone of digests and notices.
func (o *Outbox) Zone() *time.Location { return o.zone.Load() }

// Notice queues one notice per enabled paging channel. ref keeps a notice
// from being queued twice.
func (o *Outbox) Notice(kind, title, body, ref string) error {
	return o.noticeFor(kind, title, body, ref, 0)
}

// noticeFor is Notice about one issue (0 for none).
func (o *Outbox) noticeFor(kind, title, body, ref string, issueID int64) error {
	var ns []NewNotice
	for _, id := range o.Paging() {
		if s := o.cur.Load().byID[id]; s != nil && s.Enabled {
			ns = append(ns, NewNotice{Channel: id, Kind: kind, Title: title, Body: body, Ref: ref, IssueID: issueID})
		}
	}
	if len(ns) == 0 {
		return nil
	}
	if err := o.store.InsertNotices(ns, o.now()); err != nil {
		return err
	}
	o.wakeAll()
	return nil
}

// ErrHeld is what NoticeTo returns when a maintenance window or a node hold
// kept the notice from at least one paging channel. The notice still went to
// every other channel.
var ErrHeld = errors.New("held for paging channels by maintenance or a node hold")

// CheckForwardChannels reports the first id that is not a channel or is a vault
// channel, which cannot take forwarded notices. A disabled channel is fine.
func (o *Outbox) CheckForwardChannels(ids []string) error {
	ss := o.cur.Load()
	for _, id := range ids {
		s := ss.byID[id]
		if s == nil {
			return fmt.Errorf("channel %q does not exist", id)
		}
		if s.Type == "vault" {
			return fmt.Errorf("channel %q is a vault channel, which cannot take forwarded notices", id)
		}
	}
	return nil
}

// NoticeTo queues a notice that is about a node (or none, with "") to the
// listed channels, or to the paging channels when the list is empty. A listed
// channel that does not exist is an error and nothing is queued; one that is
// disabled is skipped. When node is in a maintenance window or held, the
// paging channels do not get the notice (a listed channel that does not page
// still does) and NoticeTo returns ErrHeld. ref keeps a notice from being
// queued twice.
func (o *Outbox) NoticeTo(node string, to []string, kind, title, body, ref string) error {
	ss := o.cur.Load()
	ids := to
	if len(ids) == 0 {
		for id := range ss.paging {
			ids = append(ids, id)
		}
		sort.Strings(ids)
	}
	if err := o.CheckForwardChannels(ids); err != nil {
		return err
	}
	held := false
	if node != "" {
		at := o.now()
		held = (o.holds != nil && o.holds.Muted(node, at)) || (o.maint != nil && o.maint.Muted(node, at))
	}
	var ns []NewNotice
	skipped := false
	seen := map[string]bool{}
	for _, id := range ids {
		s := ss.byID[id]
		if seen[id] || !s.Enabled {
			continue
		}
		seen[id] = true
		if held && ss.paging[id] {
			skipped = true
			continue
		}
		ns = append(ns, NewNotice{Channel: id, Kind: kind, Title: title, Body: body, Ref: ref})
	}
	if len(ns) > 0 {
		if err := o.store.InsertNotices(ns, o.now()); err != nil {
			return err
		}
		o.wakeAll()
	}
	if skipped {
		return ErrHeld
	}
	return nil
}

const maxDigestLines = 100

// flushDigests turns the held digest events whose time has come into one
// notice per rule and channel. It reports how many notices it queued.
func (o *Outbox) flushDigests(now time.Time) (int, error) {
	due, err := o.store.DueDigests(now)
	if err != nil || len(due) == 0 {
		return 0, err
	}
	type key struct {
		rule    int64
		channel string
	}
	groups := map[key][]DueDigest{}
	var keys []key
	for _, d := range due {
		k := key{d.RuleID, d.Channel}
		if _, ok := groups[k]; !ok {
			keys = append(keys, k)
		}
		groups[k] = append(groups[k], d)
	}
	n := 0
	for _, k := range keys {
		g := groups[k]
		sort.Slice(g, func(i, j int) bool { return g[i].EventID < g[j].EventID })
		ids := make([]int64, len(g))
		last := g[0].Due
		for i, d := range g {
			ids[i] = d.ID
			if d.Due.After(last) {
				last = d.Due
			}
		}
		rule := g[0].Rule
		if rule == "" {
			rule = fmt.Sprintf("rule %d", k.rule)
		}
		title := fmt.Sprintf("Digest: %s, %d %s", rule, len(g), plural(len(g), "event", "events"))
		var b strings.Builder
		for i, d := range g {
			if i == maxDigestLines {
				fmt.Fprintf(&b, "... and %d more\n", len(g)-maxDigestLines)
				break
			}
			fmt.Fprintf(&b, "%s %s %s: %s\n", d.Event.At.In(o.Zone()).Format("Mon 15:04"), engine.LocalRef(d.IssueID), d.Title, d.Event.Text)
		}
		nn := NewNotice{Channel: k.channel, Kind: KindDigest, Title: title, Body: strings.TrimRight(b.String(), "\n"),
			Ref: fmt.Sprintf("digest:%d:%d", k.rule, last.UnixMilli())}
		if err := o.store.FlushDigest(ids, nn, now); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// tellMuteEnds sends, for each rule whose mute has ended (or was lifted
// early), one notice per still-open issue of the rule to the paging
// channels: the issues that were not paged while the mute held. Issues
// that closed during the mute get nothing. The ref holds the rule, the time
// the mute was set and the issue, so a notice queued twice (after a
// restart) is stored once. It reports how many rules it handled.
func (o *Outbox) tellMuteEnds(rules []engine.Rule, now time.Time) (int, error) {
	n := 0
	for _, r := range rules {
		if r.MuteSet.IsZero() || r.MutedAt(now) {
			continue
		}
		ps, err := o.store.RuleIssues(r.ID)
		if err != nil {
			return n, err
		}
		for _, p := range ps {
			if err := o.noticeFor(KindMuteEnded, muteEndTitle(r, p), muteEndBody(r),
				fmt.Sprintf("mute:%d:%d:%d", r.ID, r.MuteSet.UnixMilli(), p.ID), p.ID); err != nil {
				return n, err
			}
		}
		if err := o.store.ClearMuteNotice(r.ID, now); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func muteEndTitle(r engine.Rule, p engine.Issue) string {
	t := fmt.Sprintf("Rule muted until now: %s, %s %s", r.Name, p.Ref, p.Title)
	if p.Node != "" {
		t += " (" + p.Node + ")"
	}
	return t
}

func muteEndBody(r engine.Rule) string {
	s := "This rule was muted, so this issue was not paged; it is still open."
	if r.MutedBy != "" {
		s += " Muted by " + r.MutedBy + "."
	}
	return s
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// deliverNotices sends the due notices of one channel.
func (o *Outbox) deliverNotices(ctx context.Context, s *Spec) (int, error) {
	sent := 0
	for {
		now := o.now()
		due, err := o.store.DueNotices(s.ID, now, dueBatch)
		if err != nil {
			return sent, err
		}
		if len(due) == 0 {
			return sent, nil
		}
		progressed := false
		for _, p := range due {
			if ctx.Err() != nil {
				return sent, ctx.Err()
			}
			if o.attemptNotice(ctx, s, p) {
				sent++
				progressed = true
			}
		}
		if !progressed {
			return sent, nil
		}
	}
}

// NoticeDelivery is the delivery a channel gets for a notice: no issue
// (id 0), the title as the issue title and the body as the event text.
func NoticeDelivery(p PendingNotice, now time.Time) Delivery {
	return noticeDelivery(p, engine.Issue{}, "", now)
}

// noticeDelivery is NoticeDelivery for a notice about an issue: the
// delivery carries the issue's id, node, severity and link, with the
// notice title as its title. prob is the zero value for a notice about none.
func noticeDelivery(p PendingNotice, about engine.Issue, link string, now time.Time) Delivery {
	prob := engine.Issue{ID: about.ID, Ref: about.Ref, Local: about.Local, Number: about.Number, Note: about.Note, Severity: about.Severity, State: about.State, Root: about.Root, Node: about.Node,
		ItemKey: about.ItemKey, Title: p.Title, Children: []string{}, Events: []engine.Event{}, Opened: p.Created}
	ev := engine.Event{At: p.Created, Kind: p.Kind, Who: "core", Text: p.Body}
	return Delivery{ID: p.ID, Channel: p.Channel, Kind: p.Kind, Attempt: p.Attempts + 1, Issue: prob,
		Event: Event{Event: ev}, Link: link, Now: now}
}

func (o *Outbox) attemptNotice(ctx context.Context, s *Spec, p PendingNotice) bool {
	now := o.now()
	n := p.Attempts + 1
	actx, cancel := context.WithTimeout(ctx, attemptTimeout)
	d := NoticeDelivery(p, now)
	if p.IssueID != 0 {
		if about, ok, perr := o.store.Issue(p.IssueID); perr == nil && ok {
			d = noticeDelivery(p, about, IssueLink(o.publicURL, about.Ref), now)
		}
	}
	err := s.Channel.Send(actx, d)
	cancel()
	if err == nil {
		if rerr := o.store.RecordNoticeAttempt(p.ID, now, "", StatusSent, time.Time{}); rerr != nil {
			o.log.Error("record notice", "id", p.ID, "err", rerr)
		}
		return true
	}
	msg := err.Error()
	if len(msg) > maxErrorLen {
		msg = msg[:maxErrorLen]
	}
	bo := *o.backoff.Load()
	status, next := StatusPending, now.Add(bo.Delay(n))
	if IsPermanent(err) || n >= bo.MaxAttempts {
		status, next = StatusFailed, time.Time{}
	}
	o.log.Warn("notice failed", "channel", s.ID, "notice", p.ID, "kind", p.Kind, "attempt", n, "status", status, "err", msg)
	if rerr := o.store.RecordNoticeAttempt(p.ID, now, msg, status, next); rerr != nil {
		o.log.Error("record notice", "id", p.ID, "err", rerr)
	}
	return false
}
