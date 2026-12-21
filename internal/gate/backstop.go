package gate

import (
	"context"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

// BackstopPoll is how often the backstops look at the held events.
const BackstopPoll = 30 * time.Second

// BackstopStore is what the backstops read and write: the gate's store and
// the meta keys that remember when each backstop last ran. *store.Store
// implements it.
type BackstopStore interface {
	Store
	Meta(key string) (string, bool, error)
	SetMeta(key, value string) error
	// GateFeedbackSince and TaskSpend feed the summary.
	GateFeedbackSince(t time.Time) ([]channels.GateFeedback, error)
	TaskSpend(task, from, to string) (float64, error)
}

// Noticer queues a notice to channels (none: the paging channels) with its
// JSON data; *channels.Outbox implements it. ref keeps a notice from being
// queued twice on a channel.
type Noticer interface {
	GateNotice(to []string, kind, title, body, ref, data string) error
}

// Backstops are what catch a wrong hold: the late review (the AI looks again
// at what the gate held), the maximum hold (a held issue still open pages
// anyway), the hold-rate alarm and the monthly summary. They run on their own
// tick, beside the decision worker, and only ever add pages: none of them
// holds anything. Every meta key is written after its run finished, so a
// restart repeats an unfinished run and never a finished one.
type Backstops struct {
	// Svc is the decision worker: its router, budget and bundle reader.
	Svc     *Service
	Store   BackstopStore
	Notices Noticer
	// Config is read at every tick.
	Config func() Config
	Now    func() time.Time
	Log    *slog.Logger
	// Poll is how often Run ticks; default BackstopPoll.
	Poll time.Duration

	mu sync.Mutex
	// nextTry spaces the retries of a failed late review, per kind.
	nextTry [2]time.Time
	// stuck remembers max-hold releases that moved nothing, so the log says
	// it once.
	stuck map[int64]bool
}

func (b *Backstops) now() time.Time {
	if b.Now != nil {
		return b.Now()
	}
	return time.Now()
}

func (b *Backstops) log() *slog.Logger {
	if b.Log != nil {
		return b.Log
	}
	return slog.Default()
}

func (b *Backstops) cfg() Config {
	if b.Config == nil {
		return Config{}
	}
	return b.Config()
}

// Run ticks until ctx ends.
func (b *Backstops) Run(ctx context.Context) {
	poll := b.Poll
	if poll <= 0 {
		poll = BackstopPoll
	}
	tick := time.NewTicker(poll)
	defer tick.Stop()
	for {
		b.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// Tick runs every backstop that is due: the maximum hold first (it needs no
// AI), then the late reviews, the alarm and the summary. An error in one is
// logged and does not stop the others.
func (b *Backstops) Tick(ctx context.Context) {
	b.mu.Lock()
	defer b.mu.Unlock()
	cfg := b.cfg()
	b.maxHold(cfg, b.now())
	if ctx.Err() != nil {
		return
	}
	b.lateReviews(ctx, cfg)
	if ctx.Err() != nil {
		return
	}
	b.alarm(cfg, b.now())
	b.summary(cfg, b.now())
}

// metaTime reads a meta key holding Unix milliseconds; unset or empty is
// the zero time.
func (b *Backstops) metaTime(key string) (time.Time, error) {
	v, ok, err := b.Store.Meta(key)
	if err != nil || !ok || v == "" {
		return time.Time{}, err
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return time.Time{}, nil
	}
	return time.UnixMilli(n).UTC(), nil
}

func (b *Backstops) setMetaTime(key string, t time.Time) error {
	if t.IsZero() {
		return b.Store.SetMeta(key, "")
	}
	return b.Store.SetMeta(key, strconv.FormatInt(t.UnixMilli(), 10))
}

// clockOf parses "HH:MM"; a bad value gives def.
func clockOf(hhmm, def string) (h, m int) {
	t, err := time.Parse("15:04", hhmm)
	if err != nil || len(hhmm) != 5 {
		t, _ = time.Parse("15:04", def)
	}
	return t.Hour(), t.Minute()
}

// dailySlot is the latest moment at or before now that the clock in loc
// read hhmm.
func dailySlot(now time.Time, hhmm, def string, loc *time.Location) time.Time {
	h, m := clockOf(hhmm, def)
	n := now.In(loc)
	s := time.Date(n.Year(), n.Month(), n.Day(), h, m, 0, 0, loc)
	if n.Before(s) {
		s = time.Date(n.Year(), n.Month(), n.Day()-1, h, m, 0, 0, loc)
	}
	return s
}

// neverRules lists the rules whose gate mode is never: their holds are the
// owner's choice, summary only, and no backstop pages or reviews them.
func (b *Backstops) neverRules() (map[int64]bool, error) {
	rs, err := b.Store.ListRules()
	if err != nil {
		return nil, err
	}
	out := map[int64]bool{}
	for _, r := range rs {
		if r.Gate == engine.GateNever {
			out[r.ID] = true
		}
	}
	return out, nil
}

// quietState: a snoozed or ignored issue does not page, so no backstop pages
// it either; once the snooze ends it is open again.
func quietState(state string) bool {
	return state == engine.StateSnoozed || state == engine.StateIgnored
}

// gateJudged: a hold the gate decided itself, not one that followed an
// earlier decision or a rule's gate mode.
func gateJudged(d channels.GateDecision) bool {
	return d.Source != channels.GateSourceFollow && d.Source != channels.GateSourceRule
}

// stretchOf reads the holds of a held issue's current stretch (still held,
// from its first hold on) and the newest of them the gate decided itself.
func (b *Backstops) stretchOf(h channels.HeldIssue) (ids []int64, judged channels.GateDecision, ok bool, err error) {
	ds, err := b.Store.GateDecisions(channels.GateFilter{IssueID: h.IssueID, Open: true, Limit: 500})
	if err != nil {
		return nil, judged, false, err
	}
	for _, d := range ds { // newest first
		if d.ID < h.FirstHold {
			continue
		}
		ids = append(ids, d.ID)
		if !ok && gateJudged(d) {
			judged, ok = d, true
		}
	}
	return ids, judged, ok, nil
}
