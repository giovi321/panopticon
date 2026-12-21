package gate

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

const (
	// MetaSummaryLast is the end of the period of the last summary sent
	// (Unix ms), written once the notice is queued.
	MetaSummaryLast = "gate_summary_last"
	// SummaryMaxChars bounds a summary's title and body together; Telegram
	// takes 4096 characters.
	SummaryMaxChars = 3500
	// summaryMissedLines bounds the "missed" feedback named in full.
	summaryMissedLines = 5
)

// monthSlot is day d of a month at h:m in loc; a day past the month's end is
// its last day.
func monthSlot(y int, m time.Month, d, h, min int, loc *time.Location) time.Time {
	last := time.Date(y, m+1, 0, 0, 0, 0, 0, loc).Day()
	if d > last {
		d = last
	}
	return time.Date(y, m, d, h, min, 0, 0, loc)
}

// summaryDue is the latest due time of the summary at or before now.
func summaryDue(now time.Time, day int, at string, loc *time.Location) time.Time {
	if day <= 0 {
		day = 15
	}
	h, m := clockOf(at, "09:00")
	n := now.In(loc)
	due := monthSlot(n.Year(), n.Month(), day, h, m, loc)
	if n.Before(due) {
		due = monthSlot(n.Year(), n.Month()-1, day, h, m, loc)
	}
	return due
}

// summary sends the monthly summary when it is due: on cfg.SummaryDay at
// cfg.SummaryAt in the zone, for the period since the last one (on the
// first start, the first period begins at the latest due time). A summary
// that could not be queued is tried at the next tick; one already sent for a
// period is never sent again, a restart included.
func (b *Backstops) summary(cfg Config, now time.Time) {
	loc := cfg.zone()
	end := summaryDue(now, cfg.SummaryDay, cfg.SummaryAt, loc)
	last, err := b.metaTime(MetaSummaryLast)
	if err != nil {
		b.log().Error("gate summary: last summary unreadable", "err", err)
		return
	}
	if !last.Before(end) {
		return
	}
	if last.IsZero() {
		// The first start: the first period begins at the latest due time,
		// so a new install sends nothing until the next one.
		b.log().Info("gate summary: first period starts now", "start", end,
			"next_due", summaryDue(end.AddDate(0, 1, 1), cfg.SummaryDay, cfg.SummaryAt, loc))
		b.doneSummary(end)
		return
	}
	start := last
	r, err := b.report(cfg, start, end, now)
	if err != nil {
		b.log().Error("gate summary not built", "err", err)
		return
	}
	if r.empty() && (!cfg.SummarySendEmpty || (!cfg.Enabled && r.decisions == 0)) {
		b.doneSummary(end)
		return
	}
	if b.Notices == nil {
		b.log().Error("gate summary: no channels to send it to")
		return
	}
	title, body, data := r.render()
	ref := fmt.Sprintf("gate:%d", end.UnixMilli())
	if err := b.Notices.GateNotice(cfg.SummaryChannels, channels.KindGateSummary, title, body, ref, data); err != nil {
		var sk *channels.SkippedChannelsError
		if !errors.As(err, &sk) {
			b.log().Error("gate summary not queued", "err", err)
			return
		}
		b.log().Warn("gate summary: gate.summary.channels names channels that do not exist or take no notices; the others got it", "skipped", sk.IDs)
	}
	b.doneSummary(end)
}

func (b *Backstops) doneSummary(end time.Time) {
	if err := b.setMetaTime(MetaSummaryLast, end); err != nil {
		b.log().Error("gate summary: period not marked", "err", err)
	}
}

// openLine is a still-open hold of the summary.
type openLine struct {
	hold  channels.GateNoticeHold
	title string
	since time.Duration
	why   string
}

type group struct {
	node, rule       string
	held, paged      int
	issues, resolved map[int64]bool
	reasons          map[string]int
}

// report is what one summary says.
type report struct {
	start, end time.Time
	loc        *time.Location
	link       string

	decisions, held, paged, failOpen int
	open                             []openLine
	groups                           []*group
	missed                           []string
	fb                               map[string]int
	latePages, lateNoise, confirmed  int
	notSent                          []string
	misses                           int
	ai                               int
	targets                          map[string]int
	sources                          map[string]int
	usd                              float64
}

func (r *report) empty() bool { return r.held == 0 && len(r.open) == 0 }

// report reads the period [start, end) from the store.
func (b *Backstops) report(cfg Config, start, end, now time.Time) (*report, error) {
	r := &report{start: start, end: end, loc: cfg.zone(), fb: map[string]int{}, targets: map[string]int{}, sources: map[string]int{}}
	if cfg.PublicURL != "" {
		r.link = fmt.Sprintf("%s/#/gate?since=%s", strings.TrimRight(cfg.PublicURL, "/"), start.In(r.loc).Format("2006-01-02"))
	}
	rules := map[int64]string{}
	rs, err := b.Store.ListRules()
	if err != nil {
		return nil, err
	}
	for _, x := range rs {
		rules[x.ID] = x.Name
	}
	issues := map[int64]engine.Issue{}
	issue := func(id int64) (engine.Issue, error) {
		if is, ok := issues[id]; ok {
			return is, nil
		}
		is, _, err := b.Store.Issue(id)
		if err != nil {
			return is, err
		}
		issues[id] = is
		return is, nil
	}
	ruleName := func(id int64) string {
		if n, ok := rules[id]; ok {
			return n
		}
		return fmt.Sprintf("rule %d", id)
	}

	// Decisions of the period.
	groups := map[string]*group{}
	groupOf := func(d channels.GateDecision) (*group, error) {
		is, err := issue(d.IssueID)
		if err != nil {
			return nil, err
		}
		k := is.Node + "\x00" + fmt.Sprint(d.RuleID)
		g := groups[k]
		if g == nil {
			g = &group{node: is.Node, rule: ruleName(d.RuleID), issues: map[int64]bool{}, resolved: map[int64]bool{}, reasons: map[string]int{}}
			groups[k] = g
		}
		return g, nil
	}
	var notifies []channels.GateDecision
	releases := map[string]bool{}
	for before := int64(0); ; {
		ds, err := b.Store.GateDecisions(channels.GateFilter{Since: start, BeforeID: before, Limit: 500})
		if err != nil {
			return nil, err
		}
		for _, d := range ds {
			if !d.Created.Before(end) {
				continue
			}
			// One release call stores a decision per hold it ends but
			// sends one page per channel: count it once, by issue, source
			// and time.
			again := false
			if releaseSources[d.Source] {
				k := fmt.Sprintf("%d\x00%s\x00%d", d.IssueID, d.Source, d.Created.UnixMilli())
				again = releases[k]
				releases[k] = true
			}
			r.decisions++
			if !again {
				r.sources[d.Source]++
			}
			if d.Source == channels.GateSourceAI {
				r.ai++
				if d.Target != "" {
					r.targets[d.Target]++
				}
			}
			if d.Source == channels.GateSourceFailOpen {
				r.failOpen++
			}
			if !d.Applied {
				continue
			}
			switch d.Decision {
			case channels.GateHold, channels.GateAttach:
				r.held++
				g, err := groupOf(d)
				if err != nil {
					return nil, err
				}
				g.held++
				g.issues[d.IssueID] = true
				if is := issues[d.IssueID]; is.State == engine.StateResolved {
					g.resolved[d.IssueID] = true
				}
				if d.Reason != "" {
					g.reasons[clean(d.Reason, 120)]++
				}
			case channels.GateNotify:
				if again {
					continue
				}
				r.paged++
				notifies = append(notifies, d)
				if d.Source == channels.GateSourceLateReview {
					r.latePages++
				}
			}
		}
		if len(ds) < 500 {
			break
		}
		before = ds[len(ds)-1].ID
	}
	// Pages of the held groups count beside their holds.
	for _, d := range notifies {
		is, err := issue(d.IssueID)
		if err != nil {
			return nil, err
		}
		if g := groups[is.Node+"\x00"+fmt.Sprint(d.RuleID)]; g != nil {
			g.paged++
		}
	}
	for _, g := range groups {
		r.groups = append(r.groups, g)
	}
	sort.Slice(r.groups, func(i, j int) bool {
		a, c := r.groups[i], r.groups[j]
		if a.held != c.held {
			return a.held > c.held
		}
		if a.node != c.node {
			return a.node < c.node
		}
		return a.rule < c.rule
	})

	// Still open now.
	held, err := b.Store.HeldOpen(now)
	if err != nil {
		return nil, err
	}
	for _, h := range held {
		is, err := issue(h.IssueID)
		if err != nil {
			return nil, err
		}
		r.open = append(r.open, openLine{hold: channels.GateNoticeHold{Decision: h.Last.ID, Issue: h.IssueID, Ref: engine.LocalRef(h.IssueID)},
			title: clean(is.Title, 80), since: now.Sub(h.FirstHoldAt), why: clean(h.Last.Reason, 120)})
	}
	sort.SliceStable(r.open, func(i, j int) bool { return r.open[i].since > r.open[j].since })

	// Feedback given in the period.
	fs, err := b.Store.GateFeedbackSince(start)
	if err != nil {
		return nil, err
	}
	confirmed, notSent := map[int64]bool{}, map[int64]bool{}
	for _, f := range fs {
		if !f.Created.Before(end) {
			continue
		}
		if f.Origin == channels.FeedbackAIReview {
			switch {
			case f.Verdict == channels.VerdictOKHold && !confirmed[f.DecisionID]:
				confirmed[f.DecisionID] = true
				r.confirmed++
			case f.Verdict == channels.VerdictMissed && !notSent[f.DecisionID]:
				// A late page that sent nothing: the issue had resolved.
				sent, ref, err := b.latePageSent(f.DecisionID)
				if err != nil {
					return nil, err
				}
				if !sent {
					notSent[f.DecisionID] = true
					r.notSent = append(r.notSent, ref)
				}
			}
			continue
		}
		r.fb[f.Verdict]++
		d, ok, err := b.Store.GateDecision(f.DecisionID)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		if f.Verdict == channels.VerdictNoise && d.Source == channels.GateSourceLateReview {
			r.lateNoise++
		}
		if f.Verdict == channels.VerdictMissed {
			is, err := issue(d.IssueID)
			if err != nil {
				return nil, err
			}
			r.missed = append(r.missed, fmt.Sprintf("%s, %s", clean(ruleName(d.RuleID), 60), is.Node))
		}
	}
	ms, err := b.lateMisses()
	if err != nil {
		return nil, err
	}
	for _, m := range ms {
		if !m.Before(start) && m.Before(end) {
			r.misses++
		}
	}
	if r.usd, err = b.Store.TaskSpend(ai.TaskNotifyGate, UTCDay(start), UTCDay(end)); err != nil {
		return nil, err
	}
	return r, nil
}

// latePageSent reports whether a hold the late review judged missed was
// released by a late_review decision, and the ref of its issue.
func (b *Backstops) latePageSent(holdID int64) (bool, string, error) {
	d, ok, err := b.Store.GateDecision(holdID)
	if err != nil || !ok {
		return false, "", err
	}
	ds, err := b.Store.GateDecisions(channels.GateFilter{IssueID: d.IssueID, Source: channels.GateSourceLateReview, Limit: 500})
	if err != nil {
		return false, "", err
	}
	for _, x := range ds {
		if x.Supersedes == holdID {
			return true, engine.LocalRef(d.IssueID), nil
		}
	}
	return false, engine.LocalRef(d.IssueID), nil
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// heldFor writes how long an issue has been held: "6 d", "5 h", "12 min".
func heldFor(d time.Duration) string {
	switch {
	case d >= 48*time.Hour:
		return fmt.Sprintf("%d d", int(d.Hours()/24))
	case d >= time.Hour:
		return fmt.Sprintf("%d h", int(d.Hours()))
	}
	return fmt.Sprintf("%d min", int(d.Minutes()))
}

// render writes the summary, cut per section to SummaryMaxChars with "...
// and N more": the still-open holds keep their lines first, then the named
// misses, then the groups by host and rule. data lists the still-open holds
// the message shows.
func (r *report) render() (title, body, data string) {
	day := func(t time.Time) string { return t.In(r.loc).Format("2 Jan") }
	if r.empty() {
		title = "Gate: nothing held since " + day(r.start)
	} else {
		title = fmt.Sprintf("Gate summary, %s to %s: %d held, %d still open, %d paged, %d fail-open",
			day(r.start), day(r.end), r.held, len(r.open), r.paged, r.failOpen)
	}
	fits := func(o, g, m int) bool { return len(title)+1+len(r.body(o, g, m)) <= SummaryMaxChars }
	// The largest n up to max that ok accepts; ok holds for every n below an
	// accepted one.
	largest := func(max int, ok func(int) bool) int {
		lo, hi := 0, max
		for lo < hi {
			mid := (lo + hi + 1) / 2
			if ok(mid) {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		return lo
	}
	nOpen := largest(len(r.open), func(n int) bool { return fits(n, 0, 0) })
	nMissed := largest(min(len(r.missed), summaryMissedLines), func(n int) bool { return fits(nOpen, 0, n) })
	nGroups := largest(len(r.groups), func(n int) bool { return fits(nOpen, n, nMissed) })
	body = r.body(nOpen, nGroups, nMissed)
	if !fits(nOpen, nGroups, nMissed) {
		body = clipRunes(body, SummaryMaxChars-len(title)-4)
	}
	d := channels.GateNoticeData{Holds: []channels.GateNoticeHold{}}
	for _, o := range r.open[:nOpen] {
		d.Holds = append(d.Holds, o.hold)
	}
	raw, _ := json.Marshal(d)
	return title, body, string(raw)
}

func (r *report) body(nOpen, nGroups, nMissed int) string {
	var lines []string
	if len(r.open) > 0 {
		lines = append(lines, "Still open (held):")
		for _, o := range r.open[:nOpen] {
			lines = append(lines, fmt.Sprintf("- %s %s (held %s): \"%s\"", o.hold.Ref, o.title, heldFor(o.since), o.why))
		}
		if nOpen < len(r.open) {
			lines = append(lines, fmt.Sprintf("- ... and %d more", len(r.open)-nOpen))
		}
	}
	if len(r.groups) > 0 {
		lines = append(lines, "By host and rule:")
		for _, g := range r.groups[:nGroups] {
			line := fmt.Sprintf("- %s / %s: %d held, %d paged", g.node, clean(g.rule, 60), g.held, g.paged)
			switch n := len(g.issues) - len(g.resolved); {
			case n == 0:
				line += ", all resolved"
			default:
				line += fmt.Sprintf(", %d unresolved", n)
			}
			if why := commonReason(g.reasons); why != "" {
				line += fmt.Sprintf(". \"%s\"", why)
			}
			lines = append(lines, line)
		}
		if nGroups < len(r.groups) {
			lines = append(lines, fmt.Sprintf("- ... and %d more", len(r.groups)-nGroups))
		}
	}
	if !r.empty() {
		var fb []string
		if n := r.fb[channels.VerdictMissed]; n > 0 {
			s := fmt.Sprintf("%d missed", n)
			if nMissed > 0 {
				s += " (" + strings.Join(r.missed[:nMissed], "; ")
				if nMissed < len(r.missed) {
					s += fmt.Sprintf("; and %d more", len(r.missed)-nMissed)
				}
				s += ")"
			}
			fb = append(fb, s)
		}
		for _, v := range []struct{ key, label string }{{channels.VerdictOKHold, "fine to hold"}, {channels.VerdictNoise, "noise"}, {channels.VerdictUseful, "useful"}} {
			if n := r.fb[v.key]; n > 0 {
				fb = append(fb, fmt.Sprintf("%d %s", n, v.label))
			}
		}
		if len(fb) == 0 {
			fb = []string{"none"}
		}
		lines = append(lines, "Feedback: "+strings.Join(fb, ", "))
	}
	late := "Late review: " + plural(r.latePages, "late page", "late pages")
	if r.lateNoise > 0 {
		late += fmt.Sprintf(" (%d marked noise)", r.lateNoise)
	}
	if n := len(r.notSent); n > 0 {
		refs := r.notSent[:min(n, summaryMissedLines)]
		late += fmt.Sprintf(", %s (resolved first): %s", plural(n, "late page not sent", "late pages not sent"), strings.Join(refs, ", "))
		if n > len(refs) {
			late += fmt.Sprintf(" and %d more", n-len(refs))
		}
	}
	late += ", " + plural(r.confirmed, "hold confirmed", "holds confirmed") + ", " + plural(r.misses, "missed run", "missed runs")
	lines = append(lines, late, r.health())
	if r.link != "" {
		lines = append(lines, "Full list: "+r.link)
	}
	return strings.Join(lines, "\n")
}

// health is the gate health line: decisions by source, AI decisions by
// target, and the spend.
func (r *report) health() string {
	ai := plural(r.ai, "AI decision", "AI decisions")
	if len(r.targets) > 0 {
		ids := make([]string, 0, len(r.targets))
		for id := range r.targets {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		var parts []string
		for _, id := range ids {
			parts = append(parts, fmt.Sprintf("%d on %s", r.targets[id], id))
		}
		ai += " (" + strings.Join(parts, ", ") + ")"
	}
	parts := []string{ai}
	for _, s := range []struct{ key, label string }{
		{channels.GateSourceFailOpen, "fail-open"},
		{channels.GateSourceCap, "over budget"},
		{channels.GateSourcePaused, "paused"},
		{channels.GateSourceFollow, "followed"},
		{channels.GateSourceRule, "by rule"},
		{channels.GateSourceLateReview, "late review"},
		{channels.GateSourceMaxHold, "max hold"},
		{channels.GateSourceReleased, "released by you"},
	} {
		if n := r.sources[s.key]; n > 0 || s.key == channels.GateSourceFailOpen {
			parts = append(parts, fmt.Sprintf("%d %s", n, s.label))
		}
	}
	parts = append(parts, fmt.Sprintf("USD %.2f", r.usd))
	return "Gate health: " + strings.Join(parts, ", ")
}

// commonReason is the reason given most often, the first in order on a tie.
func commonReason(reasons map[string]int) string {
	best, n := "", 0
	for why, c := range reasons {
		if c > n || (c == n && why < best) {
			best, n = why, c
		}
	}
	return best
}

// releaseSources are the sources of a release: one call may store several
// decisions (one per hold) for one page per channel.
var releaseSources = map[string]bool{channels.GateSourceLateReview: true, channels.GateSourceMaxHold: true, channels.GateSourceReleased: true}
