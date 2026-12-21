package channels

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/engine"
)

// KindBurstSummary is the notice that lists, at the end of a burst window,
// the pages of one rule on one node the burst cap kept back.
const KindBurstSummary = "burst_summary"

// Limits of the burst cap's messages. A page names at most burstNamed
// siblings and its burst line is cut at maxBurstLine characters; a follow-up
// lists at most maxBurstLines issues in at most maxNoticeBody bytes, the
// Telegram cut of a notice body.
const (
	burstNamed     = 10
	burstSiblings  = 1000
	maxBurstLine   = 600
	maxBurstLines  = 50
	maxNoticeBody  = 3500
	burstMoreFmt   = "... and %d more"
	burstLineIssue = "%s %s (%s)"
)

// BurstLine is one delivery the burst cap lists: in the page that covers it
// or in the window's follow-up.
type BurstLine struct {
	DeliveryID int64
	IssueID    int64
	Ref        string
	Title      string
	// State is the issue's state now.
	State string
}

// BurstNote is what a page that covers its siblings says about them: More
// counts the issues it stands for, Lines are the deliveries it covers (an
// issue can have more than one), and the first ten issues are named.
type BurstNote struct {
	More  int
	Lines []BurstLine
}

// BurstGroup is the capped deliveries of one rule on one node on one
// channel, oldest first.
type BurstGroup struct {
	Channel string
	RuleID  int64
	Rule    string
	Node    string
	Rows    []BurstLine
}

// BurstStore is what the burst cap needs from the database. Counts read the
// deliveries table, so they survive a restart.
type BurstStore interface {
	// BurstSent counts the issues of a rule on a node with a delivery of a
	// judged kind sent on a channel after since, leaving out the owner's
	// releases; oldest is the earliest of those send times.
	BurstSent(channel string, ruleID int64, node string, kinds []string, since time.Time) (n int, oldest time.Time, err error)
	// BurstSiblings lists, oldest first, at most limit pending deliveries of
	// the judged kinds of a rule on a node on a channel, other than exclude
	// and its issue, leaving out the owner's releases; total counts them all.
	BurstSiblings(channel string, ruleID int64, node string, kinds []string, exclude int64, limit int) ([]BurstLine, int, error)
	// SetDeliveryStatus moves a delivery from one status to another,
	// recording coveredBy; false when it was not in from any more. A final
	// status sets the done time.
	SetDeliveryStatus(id int64, from, to string, coveredBy int64, now time.Time) (bool, error)
	// CoverDeliveries marks the listed deliveries still pending as covered by
	// the delivery by.
	CoverDeliveries(ids []int64, by int64, now time.Time) error
	// IssuePagedOn says whether an issue had a delivery of a judged kind sent
	// on a channel, and whether one was covered or capped there.
	IssuePagedOn(channel string, issueID int64, kinds []string) (paged, covered bool, err error)
	// DueBursts lists the capped deliveries grouped by channel, rule and
	// node.
	DueBursts() ([]BurstGroup, error)
	// FlushBurst stores the notice and marks the listed capped deliveries as
	// covered by it, in one transaction.
	FlushBurst(ids []int64, n NewNotice, now time.Time) error
}

// burstKinds are the judged kinds the cap counts and holds.
func (c GateConfig) burstKinds() []string {
	if len(c.Kinds) == 0 {
		return config.GateKinds
	}
	return c.Kinds
}

// burstCheck applies the burst cap to a delivery about to be sent on s. It
// returns hold true when the delivery was moved (capped or covered) or was
// moved by someone else in the meantime: it is not sent. A note is returned
// when the page goes out as the last one the window allows and has pending
// siblings to list; the caller covers them after a successful send. Only
// paging channels and judged or follow kinds of an issue with a rule are
// concerned. The cap counts issues: a judged kind of an issue already paged on
// the channel (a worse, a reminder) is not held. The owner's releases are
// never held. A read that fails sends the page (fail-open).
func (o *Outbox) burstCheck(s *Spec, p Pending, now time.Time) (hold bool, note *BurstNote) {
	cfg := o.Gate()
	if cfg.BurstMax <= 0 || cfg.BurstWindow <= 0 || p.RuleID == 0 || !o.cur.Load().paging[s.ID] {
		return false, nil
	}
	if p.GateSource == GateSourceReleased {
		return false, nil
	}
	kinds := cfg.burstKinds()
	if followKind(p.Kind) {
		// A recovery never meets the cap; the recovery of an issue that was
		// only listed (covered or capped) stays silent, as the recovery of a
		// held issue does. An issue listed in a flood summary counts as paged.
		paged, covered, err := o.store.IssuePagedOn(s.ID, p.IssueID, kinds)
		if err != nil {
			o.log.Error("burst cap: issue pages not read; the delivery goes out", "channel", s.ID, "delivery", p.ID, "err", err)
			return false, nil
		}
		if paged || !covered {
			return false, nil
		}
		if _, err := o.store.SetDeliveryStatus(p.ID, StatusPending, StatusCovered, 0, now); err != nil {
			o.log.Error("burst cap: delivery not marked covered; it goes out", "channel", s.ID, "delivery", p.ID, "err", err)
			return false, nil
		}
		return true, nil
	}
	if !slices.Contains(kinds, p.Kind) {
		return false, nil
	}
	// The cap counts issues: a worse, reminder or unfold of an issue already
	// paged on the channel goes out as before.
	paged, _, err := o.store.IssuePagedOn(s.ID, p.IssueID, kinds)
	if err != nil {
		o.log.Error("burst cap: issue pages not read; the page goes out", "channel", s.ID, "delivery", p.ID, "err", err)
		return false, nil
	}
	if paged {
		return false, nil
	}
	n, _, err := o.store.BurstSent(s.ID, p.RuleID, p.Node, kinds, now.Add(-cfg.BurstWindow))
	if err != nil {
		o.log.Error("burst cap: sent pages not counted; the page goes out", "channel", s.ID, "delivery", p.ID, "err", err)
		return false, nil
	}
	if n >= cfg.BurstMax {
		// Not moved means another page covered it since the batch was read:
		// it is not sent either way.
		if _, err := o.store.SetDeliveryStatus(p.ID, StatusPending, StatusCapped, 0, now); err != nil {
			o.log.Error("burst cap: delivery not capped; it goes out", "channel", s.ID, "delivery", p.ID, "err", err)
			return false, nil
		}
		return true, nil
	}
	if n < cfg.BurstMax-1 {
		return false, nil
	}
	lines, total, err := o.store.BurstSiblings(s.ID, p.RuleID, p.Node, kinds, p.ID, burstSiblings)
	if err != nil {
		o.log.Error("burst cap: siblings not read; the page goes out alone", "channel", s.ID, "delivery", p.ID, "err", err)
		return false, nil
	}
	if total == 0 {
		return false, nil
	}
	// More counts the issues listed and covered: no claim beyond what the
	// page covers.
	return false, &BurstNote{More: len(issuesOf(lines)), Lines: lines}
}

// issuesOf is one line per issue, the first of each, in order.
func issuesOf(lines []BurstLine) []BurstLine {
	var out []BurstLine
	seen := map[int64]bool{}
	for _, l := range lines {
		if !seen[l.IssueID] {
			seen[l.IssueID] = true
			out = append(out, l)
		}
	}
	return out
}

// cover marks the siblings a sent page listed as covered by it. A failure
// leaves them pending: they meet the cap on their own.
func (o *Outbox) cover(p Pending, note *BurstNote, now time.Time) {
	ids := make([]int64, len(note.Lines))
	for i, l := range note.Lines {
		ids[i] = l.DeliveryID
	}
	if err := o.store.CoverDeliveries(ids, p.ID, now); err != nil {
		o.log.Error("burst cap: listed deliveries not marked covered; they meet the cap on their own", "channel", p.Channel, "delivery", p.ID, "err", err)
	}
}

// named is the part of a note a page shows by name.
func (n *BurstNote) named() []BurstLine {
	is := issuesOf(n.Lines)
	if len(is) > burstNamed {
		return is[:burstNamed]
	}
	return is
}

// BurstText is the line a page that covers its siblings carries: "and 4 more
// from the same rule on this node: <title>; <title>", cut at 600 characters.
// Empty for nil.
func BurstText(n *BurstNote) string {
	if n == nil || n.More == 0 {
		return ""
	}
	var titles []string
	for _, l := range n.named() {
		titles = append(titles, l.Title)
	}
	s := fmt.Sprintf("and %d more from the same rule on this node", n.More)
	if len(titles) > 0 {
		s += ": " + strings.Join(titles, "; ")
		if n.More > len(titles) {
			s += "; ..."
		}
	}
	if r := []rune(s); len(r) > maxBurstLine {
		s = string(r[:maxBurstLine-3]) + "..."
	}
	return s
}

// flushBursts queues, for each group of capped deliveries whose rule and node
// have no page left in the window on the channel, one follow-up notice that
// lists them, and marks them covered by it. With the cap off every group is
// flushed. A count that fails flushes the group (fail-open). It reports how
// many notices it queued.
func (o *Outbox) flushBursts(now time.Time) (int, error) {
	groups, err := o.store.DueBursts()
	if err != nil || len(groups) == 0 {
		return 0, err
	}
	cfg := o.Gate()
	n := 0
	for _, g := range groups {
		if cfg.BurstMax > 0 && cfg.BurstWindow > 0 {
			sent, _, err := o.store.BurstSent(g.Channel, g.RuleID, g.Node, cfg.burstKinds(), now.Add(-cfg.BurstWindow))
			if err != nil {
				o.log.Error("burst cap: sent pages not counted; the follow-up goes now", "channel", g.Channel, "rule", g.RuleID, "node", g.Node, "err", err)
			} else if sent > 0 {
				continue
			}
		}
		queued, err := o.flushBurst(g, now)
		if err != nil {
			return n, err
		}
		if queued {
			n++
		}
	}
	return n, nil
}

// flushBurst queues the follow-up of one group, or moves its rows into the
// hour's flood summary when the channel is over the flood ceiling. With the
// flood guard on it runs under the channel's flood lock, so the count and the
// follow-up cannot interleave with a send of the channel's worker; when the
// worker holds the lock the group waits for the next pass (queued false).
func (o *Outbox) flushBurst(g BurstGroup, now time.Time) (queued bool, err error) {
	if o.floodOn(g.Channel) {
		mu := o.floodLock(g.Channel)
		if !mu.TryLock() {
			return false, nil
		}
		defer mu.Unlock()
	}
	// Over the flood ceiling the capped rows go into the hour's flood
	// summary instead; rows a failed move left capped get the follow-up.
	flooded, rest := o.floodBurst(g, now)
	if flooded {
		return true, nil
	}
	g.Rows = rest
	if len(g.Rows) == 0 {
		return false, nil
	}
	nn, ids := burstSummary(g)
	if err := o.store.FlushBurst(ids, nn, now); err != nil {
		return false, err
	}
	return true, nil
}

// burstSummary is the follow-up notice of a group and the deliveries it
// covers: title "<rule>: <N> more on <node>", one line per issue "<ref>
// <title> (<state now>)", at most 50 and within the Telegram cut, then "...
// and N more".
func burstSummary(g BurstGroup) (NewNotice, []int64) {
	ids := make([]int64, len(g.Rows))
	var issues []BurstLine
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
	sort.SliceStable(issues, func(i, j int) bool { return issues[i].DeliveryID < issues[j].DeliveryID })
	rule := g.Rule
	if rule == "" {
		rule = fmt.Sprintf("rule %d", g.RuleID)
	}
	node := g.Node
	if node == "" {
		node = "no node"
	}
	title := fmt.Sprintf("%s: %d more on %s", rule, len(issues), node)
	lines := make([]string, len(issues))
	for i, l := range issues {
		lines[i] = fmt.Sprintf(burstLineIssue, l.Ref, l.Title, stateWord(l.State))
	}
	body := fitLines(lines, maxBurstLines, maxNoticeBody)
	return NewNotice{Channel: g.Channel, Kind: KindBurstSummary, Title: title, Body: body,
		Ref: fmt.Sprintf("burst:%s:%d:%s:%d", g.Channel, g.RuleID, g.Node, newest)}, ids
}

// stateWord is an issue state as a summary line shows it.
func stateWord(st string) string {
	if st == engine.StateResolved {
		return "resolved"
	}
	if st == "" {
		return "unknown"
	}
	return st
}

// fitLines joins at most maxLines lines within maxBytes bytes. When lines are
// left out, the last line says exactly how many: "... and N more".
func fitLines(lines []string, maxLines, maxBytes int) string {
	var b strings.Builder
	sep := func() {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
	}
	for i, l := range lines {
		// A line goes in when it fits with room left for the "and N more"
		// line the lines after it may need.
		need := b.Len() + len(l)
		if b.Len() > 0 {
			need++
		}
		if rest := len(lines) - i - 1; rest > 0 {
			need += 1 + len(fmt.Sprintf(burstMoreFmt, rest))
		}
		if i == maxLines || need > maxBytes {
			sep()
			fmt.Fprintf(&b, burstMoreFmt, len(lines)-i)
			return b.String()
		}
		sep()
		b.WriteString(l)
	}
	return b.String()
}
