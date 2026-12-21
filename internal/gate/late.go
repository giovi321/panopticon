package gate

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

// Late review: the AI looks again at what the gate held and answers, per
// hold decision, late_page (send it now) or hold_ok.
const (
	LatePage   = "late_page"
	LateHoldOK = "hold_ok"

	// MetaLateLast and MetaLateCriticalLast are the due times (Unix ms) of
	// the last finished daily and critical runs; MetaLateMissed lists the
	// due times of runs that never got an answer.
	MetaLateLast         = "gate_late_review_last"
	MetaLateCriticalLast = "gate_late_review_critical_last"
	MetaLateMissed       = "gate_late_review_missed"
	// The first failed try of a run still due, per kind.
	metaLateFailing         = "gate_late_review_failing"
	metaLateCriticalFailing = "gate_late_review_critical_failing"

	// LateRetryEvery spaces the tries of a run whose targets failed;
	// LateRetryFor is how long after the first failed try it is retried
	// before the run counts as missed.
	LateRetryEvery = 10 * time.Minute
	LateRetryFor   = 6 * time.Hour
	// lateMaxItems bounds the holds of one request; a larger run is split.
	lateMaxItems = 40
	// lateKeepMisses bounds the misses kept in meta.
	lateKeepMisses = 100
	lateHeader     = "Every id below is the id of a hold decision to answer."
)

// Late review kinds.
const (
	lateDaily = iota
	lateCritical
)

//go:embed late_prompt.md
var latePrompt string

// LateInstructions is the instructions field of a late review: the built-in
// late review prompt and the owner's own words after it.
func LateInstructions(owner string) string {
	p := strings.TrimSpace(latePrompt)
	if owner = strings.TrimSpace(owner); owner != "" {
		p += "\n\nOwner instructions:\n" + owner
	}
	return p
}

// LateAnswer is the late review's answer on one hold decision; Err is set
// when the reply held no usable answer for it.
type LateAnswer struct {
	Verdict string // LatePage or LateHoldOK
	Reason  string
	Err     error
}

// ParseLate reads a late review's reply: one JSON array with an object per
// decision id (in the "event" field), tolerating a code fence and text
// around it. Every id in want gets an entry; a missing, repeated or unknown
// answer is an error for that id only. An id outside want is ignored.
func ParseLate(text string, want []int64) (map[int64]LateAnswer, error) {
	body := stripFence(text)
	if strings.TrimSpace(body) == "" {
		return nil, fmt.Errorf("the reply is empty")
	}
	items, err := arrayIn(body)
	if err != nil && body != text {
		items, err = arrayIn(text)
	}
	if err != nil {
		return nil, err
	}
	wanted := map[int64]bool{}
	for _, id := range want {
		wanted[id] = true
	}
	seen := map[int64]int{}
	for _, it := range items {
		if it.id != nil {
			seen[*it.id]++
		}
	}
	out := make(map[int64]LateAnswer, len(want))
	for _, it := range items {
		if it.id == nil || !wanted[*it.id] || seen[*it.id] != 1 {
			continue
		}
		if it.err != nil {
			out[*it.id] = LateAnswer{Err: fmt.Errorf("the answer is malformed: %v", it.err)}
			continue
		}
		a := LateAnswer{Reason: clipReason(it.raw.Reason)}
		switch v := strings.ToLower(strings.TrimSpace(it.raw.Decision)); v {
		case LatePage, LateHoldOK:
			a.Verdict = v
		default:
			a = LateAnswer{Err: fmt.Errorf("unknown late review answer %q", it.raw.Decision)}
		}
		out[*it.id] = a
	}
	for _, id := range want {
		if _, ok := out[id]; !ok {
			out[id] = LateAnswer{Err: fmt.Errorf("the reply has no single answer for decision %d", id)}
		}
	}
	return out, nil
}

// lateItem is one hold the late review reads: the newest hold the gate
// itself decided on the issue (not a follow or rule hold). open: the issue
// is unresolved and still held, so a late page releases it.
type lateItem struct {
	hold      channels.GateDecision
	open      bool
	firstHold int64
	verdict   bool
	critical  bool
}

// lateReviews runs the daily review when due, then the critical one.
func (b *Backstops) lateReviews(ctx context.Context, cfg Config) {
	b.lateDue(ctx, cfg, lateDaily)
	if cfg.LateCriticalEvery > 0 && ctx.Err() == nil {
		b.lateDue(ctx, cfg, lateCritical)
	}
}

// lateDue runs one kind of late review when it is due. The daily run is due
// at cfg.LateAt each day; the critical run cfg.LateCriticalEvery after the
// last one. The due time is written to meta once the run finished. A run
// whose request failed is tried again every LateRetryEvery; LateRetryFor
// after its first failed try it is recorded as missed and given up. It runs
// while the gate is paused too: it only adds pages, and holds made before the
// pause still need it.
func (b *Backstops) lateDue(ctx context.Context, cfg Config, k int) {
	now := b.now()
	lastKey, failKey := MetaLateLast, metaLateFailing
	if k == lateCritical {
		lastKey, failKey = MetaLateCriticalLast, metaLateCriticalFailing
	}
	last, err := b.metaTime(lastKey)
	if err != nil {
		b.log().Error("gate late review: last run unreadable", "key", lastKey, "err", err)
		return
	}
	var slot time.Time
	if k == lateDaily {
		slot = dailySlot(now, cfg.LateAt, "07:30", cfg.zone())
		if !last.Before(slot) {
			return
		}
	} else {
		every := cfg.LateCriticalEvery
		if !last.IsZero() && now.Before(last.Add(every)) {
			return
		}
		slot = last.Add(every)
		if last.IsZero() || now.Sub(slot) >= every {
			slot = now // behind by a whole period: start the cadence again
		}
	}
	failing, err := b.metaTime(failKey)
	if err != nil {
		b.log().Error("gate late review: failure state unreadable", "err", err)
		return
	}
	if !failing.IsZero() && now.Sub(failing) >= LateRetryFor {
		b.log().Error("gate late review missed: every try failed", "since", failing, "kind", k)
		if err := b.recordLateMiss(failing); err != nil {
			b.log().Error("gate late review: miss not recorded", "err", err)
		}
		b.finishLate(lastKey, failKey, k, slot)
		return
	}
	if now.Before(b.nextTry[k]) {
		return
	}
	since := last
	if since.IsZero() {
		since = slot.Add(-24 * time.Hour)
	}
	err = b.lateRun(ctx, cfg, k, since, slot, now)
	if ctx.Err() != nil {
		return // stopping: the run is due again after a restart
	}
	if err == nil {
		b.finishLate(lastKey, failKey, k, slot)
		return
	}
	if errors.Is(err, errLateMore) {
		return
	}
	b.log().Warn("gate late review failed, trying again", "kind", k, "err", err)
	if failing.IsZero() {
		if err := b.setMetaTime(failKey, now); err != nil {
			b.log().Error("gate late review: meta not written", "err", err)
		}
	}
	b.nextTry[k] = now.Add(LateRetryEvery)
}

func (b *Backstops) finishLate(lastKey, failKey string, k int, slot time.Time) {
	if err := b.setMetaTime(lastKey, slot); err != nil {
		b.log().Error("gate late review: last run not written", "err", err)
	}
	if err := b.setMetaTime(failKey, time.Time{}); err != nil {
		b.log().Error("gate late review: meta not written", "err", err)
	}
	b.nextTry[k] = time.Time{}
}

// lateMisses lists the due times of the missed late review runs.
func (b *Backstops) lateMisses() ([]time.Time, error) {
	v, _, err := b.Store.Meta(MetaLateMissed)
	if err != nil {
		return nil, err
	}
	var out []time.Time
	for _, f := range strings.Split(v, ",") {
		if n, err := strconv.ParseInt(strings.TrimSpace(f), 10, 64); err == nil {
			out = append(out, time.UnixMilli(n).UTC())
		}
	}
	return out, nil
}

func (b *Backstops) recordLateMiss(t time.Time) error {
	ms, err := b.lateMisses()
	if err != nil {
		return err
	}
	ms = append(ms, t)
	if len(ms) > lateKeepMisses {
		ms = ms[len(ms)-lateKeepMisses:]
	}
	parts := make([]string, len(ms))
	for i, m := range ms {
		parts[i] = strconv.FormatInt(m.UnixMilli(), 10)
	}
	return b.Store.SetMeta(MetaLateMissed, strings.Join(parts, ","))
}

// lateItems lists what a run reads, holds without a verdict first, then
// critical ones, then the newest. Both kinds read the open held issues (the
// newest hold the gate decided itself); the critical kind only those
// critical now with no verdict yet. The daily kind also reads the holds made
// since the last run on issues that have resolved since, newest per issue,
// so the feedback learns from them, and leaves out holds that already got a
// verdict in this run (a retry after a failed request). Issues of a rule
// whose gate mode is never (the owner's choice) and snoozed or ignored
// issues are left out.
func (b *Backstops) lateItems(k int, since, slot, now time.Time) ([]lateItem, error) {
	never, err := b.neverRules()
	if err != nil {
		return nil, err
	}
	held, err := b.Store.HeldOpen(now)
	if err != nil {
		return nil, err
	}
	var items []lateItem
	seen := map[int64]bool{}
	// verdicts reads a hold's verdicts: any at all, and one from this run.
	verdicts := func(id int64) (any, thisRun bool, err error) {
		fs, err := b.Store.GateFeedbackOf(id)
		if err != nil {
			return false, false, err
		}
		for _, f := range fs {
			thisRun = thisRun || (f.Origin == channels.FeedbackAIReview && !f.Created.Before(slot))
		}
		return len(fs) > 0, thisRun, nil
	}
	for _, h := range held {
		seen[h.IssueID] = true
		if never[h.RuleID] || quietState(h.State) {
			continue
		}
		_, judged, ok, err := b.stretchOf(h)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		any, thisRun, err := verdicts(judged.ID)
		if err != nil {
			return nil, err
		}
		critical := h.Severity == engine.SevCritical
		if (k == lateCritical && (!critical || any)) || (k == lateDaily && thisRun) {
			continue
		}
		items = append(items, lateItem{hold: judged, open: true, firstHold: h.FirstHold, verdict: any, critical: critical})
	}
	if k == lateDaily {
		superseded := map[int64]bool{}
		var holds []channels.GateDecision
		for before := int64(0); ; {
			ds, err := b.Store.GateDecisions(channels.GateFilter{Since: since, BeforeID: before, Limit: 500})
			if err != nil {
				return nil, err
			}
			for _, d := range ds {
				if d.Supersedes != 0 {
					superseded[d.Supersedes] = true
				}
				if d.Applied && (d.Decision == channels.GateHold || d.Decision == channels.GateAttach) && gateJudged(d) {
					holds = append(holds, d)
				}
			}
			if len(ds) < 500 {
				break
			}
			before = ds[len(ds)-1].ID
		}
		for _, d := range holds { // newest first
			if superseded[d.ID] || seen[d.IssueID] || never[d.RuleID] {
				continue
			}
			seen[d.IssueID] = true
			is, ok, err := b.Store.Issue(d.IssueID)
			if err != nil {
				return nil, err
			}
			if !ok || is.State != engine.StateResolved {
				continue
			}
			any, thisRun, err := verdicts(d.ID)
			if err != nil {
				return nil, err
			}
			if !thisRun {
				items = append(items, lateItem{hold: d, verdict: any, critical: is.Severity == engine.SevCritical})
			}
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, c := items[i], items[j]
		if a.verdict != c.verdict {
			return !a.verdict
		}
		if a.critical != c.critical {
			return a.critical
		}
		return a.hold.ID > c.hold.ID
	})
	return items, nil
}

// errLateMore says a run sent one request and has holds left: it goes on at
// the next tick, so the other backstops run between its requests.
var errLateMore = errors.New("late review run goes on at the next tick")

// lateRun asks the AI about the run's next lateMaxItems holds and applies
// the answers. It returns errLateMore when holds are left (the next tick
// asks about them: holds answered in the run are skipped), and another
// error when the run must be tried again: the request failed, the budget is
// spent, or the reply had no usable answer.
func (b *Backstops) lateRun(ctx context.Context, cfg Config, k int, since, slot, now time.Time) error {
	items, err := b.lateItems(k, since, slot, now)
	if err != nil {
		return err
	}
	if len(items) == 0 {
		return nil
	}
	n := min(len(items), lateMaxItems)
	if err := b.lateAsk(ctx, cfg, items[:n]); err != nil {
		return err
	}
	if n < len(items) {
		return errLateMore
	}
	return nil
}

// lateAsk is one late review request.
func (b *Backstops) lateAsk(ctx context.Context, cfg Config, items []lateItem) error {
	now := b.now()
	exceeded, err := b.Svc.reserveRun(cfg, now)
	if err != nil {
		return err
	}
	if exceeded {
		return fmt.Errorf("gate budget of %d requests a day reached", cfg.MaxRunsPerDay)
	}
	defer b.Svc.unreserveRun()
	pend := make([]Pending, 0, len(items))
	for _, it := range items {
		pend = append(pend, Pending{EventID: it.hold.EventID, IssueID: it.hold.IssueID, RuleID: it.hold.RuleID,
			Channels: it.hold.Channels, AnswerID: it.hold.ID})
	}
	bundle, ids, err := BuildWith(b.Svc.Reader(), pend, cfg, now, BuildOpts{Header: lateHeader, Noun: "Decision"})
	if err != nil {
		return err
	}
	after, err := b.sinceSection(items)
	if err != nil {
		return err
	}
	bundle += after
	runner := cfg.RunnerDeadline
	if runner < MinRunner {
		runner = 90 * time.Second
	}
	rctx, cancel := context.WithTimeout(ctx, 2*runner+RunnerMargin)
	defer cancel()
	req := Request(cfg, LateInstructions(cfg.Instructions), bundle, ids, runner)
	req.Fields["mode"] = "late_review"
	// Every late review counts against the day's budget here, so its
	// decisions carry no run id.
	text, res, err := b.Svc.Call(rctx, req, true)
	if err != nil {
		return err
	}
	answers, err := ParseLate(text, ids)
	if err != nil {
		return err
	}
	now = b.now()
	share := res.Cost / float64(len(items))
	usable := 0
	for _, it := range items {
		a := answers[it.hold.ID]
		if a.Err != nil {
			b.log().Warn("gate late review: no usable answer", "decision", it.hold.ID, "err", a.Err)
			continue
		}
		if b.lateApply(cfg, it, a, res, share, now) {
			usable++
		}
	}
	if usable == 0 {
		return fmt.Errorf("the late review's reply had no usable answer")
	}
	return nil
}

// lateApply stores the verdict on the hold as feedback from ai_review and,
// for a late page of an issue still held and unresolved, first releases
// every hold of the issue's current held stretch with a late_review notify.
// A late page whose release failed or moved nothing stores no verdict, so
// the hold is read again. It reports whether the verdict was stored.
func (b *Backstops) lateApply(cfg Config, it lateItem, a LateAnswer, res Result, share float64, now time.Time) bool {
	fb := channels.NewGateFeedback{DecisionID: it.hold.ID, Origin: channels.FeedbackAIReview, Actor: "late review", Via: "late_review", Note: a.Reason}
	switch a.Verdict {
	case LatePage:
		fb.Verdict = channels.VerdictMissed
		open := it.open
		if open {
			// The issue may have resolved while the request ran.
			is, ok, err := b.Store.Issue(it.hold.IssueID)
			if err != nil {
				b.log().Error("gate late review: issue unreadable", "issue", it.hold.IssueID, "err", err)
				return false
			}
			open = ok && is.State != engine.StateResolved
		}
		if open {
			holds, err := b.stretchHolds(it)
			if err != nil {
				b.log().Error("gate late review: holds of the issue unreadable", "issue", it.hold.IssueID, "err", err)
				return false
			}
			d := channels.NewGateDecision{Decision: channels.GateNotify, Source: channels.GateSourceLateReview,
				Reason: lateReason(it.hold, a.Reason, cfg.zone(), now), Target: res.Target, Model: res.Model,
				CostUSD: share, LatencyMS: res.Latency.Milliseconds()}
			n, err := b.Store.ReleaseHeldOf(holds, d, now)
			if err != nil {
				b.log().Error("gate late page not released", "issue", it.hold.IssueID, "err", err)
				return false
			}
			if n == 0 {
				b.log().Warn("gate late page moved no row", "issue", it.hold.IssueID, "hold", it.hold.ID)
				return false
			}
		}
	default:
		fb.Verdict = channels.VerdictOKHold
	}
	if _, err := b.Store.AddGateFeedback(fb, now); err != nil {
		b.log().Error("gate late review verdict not stored", "decision", it.hold.ID, "err", err)
		return false
	}
	return true
}

// stretchHolds are the holds of the issue still held, from the first hold of
// the current stretch on.
func (b *Backstops) stretchHolds(it lateItem) ([]int64, error) {
	ds, err := b.Store.GateDecisions(channels.GateFilter{IssueID: it.hold.IssueID, Open: true, Limit: 500})
	if err != nil {
		return nil, err
	}
	ids := []int64{}
	has := false
	for _, d := range ds {
		if d.ID >= it.firstHold {
			ids = append(ids, d.ID)
			has = has || d.ID == it.hold.ID
		}
	}
	if !has {
		ids = append(ids, it.hold.ID)
	}
	return ids, nil
}

// lateReason is the reason of a late page; the page shows it after "Late
// page: ".
func lateReason(hold channels.GateDecision, late string, loc *time.Location, at time.Time) string {
	when := hold.Created.In(loc)
	stamp := when.Format("15:04")
	if y, m, d := at.In(loc).Date(); when.Year() != y || when.Month() != m || when.Day() != d {
		stamp = when.Format("2 Jan 15:04")
	}
	if late == "" {
		late = "the late review pages it"
	}
	return fmt.Sprintf("held at %s because %s; now: %s", stamp, clean(hold.Reason, 120), late)
}

// sinceSection tells, per hold, what happened to the issue after the held
// event.
func (b *Backstops) sinceSection(items []lateItem) (string, error) {
	var sb strings.Builder
	sb.WriteString("\n## Since the hold\n")
	for _, it := range items {
		fmt.Fprintf(&sb, "\n### Decision %d\n", it.hold.ID)
		if is, ok, err := b.Store.Issue(it.hold.IssueID); err != nil {
			return "", err
		} else if ok {
			fmt.Fprintf(&sb, "- issue %s now %s, severity %s, held since %s\n", engine.LocalRef(is.ID), is.State, is.Severity, stamp(it.hold.Created))
		}
		evs, err := b.Store.EventsOf(it.hold.IssueID, math.MaxInt64)
		if err != nil {
			return "", err
		}
		var after []channels.Event
		for _, e := range evs {
			if e.ID > it.hold.EventID {
				after = append(after, e)
			}
		}
		if len(after) == 0 {
			sb.WriteString("- no event since the held one\n")
			continue
		}
		if len(after) > 10 {
			fmt.Fprintf(&sb, "- ... and %d older events since the hold\n", len(after)-10)
			after = after[len(after)-10:]
		}
		for _, e := range after {
			fmt.Fprintf(&sb, "- %s %s %s: %s\n", stamp(e.At), e.Kind, e.Who, clean(e.Text, 200))
		}
	}
	return sb.String(), nil
}
