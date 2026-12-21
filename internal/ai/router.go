package ai

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// TaskOptions says what a task needs from its targets.
type TaskOptions struct {
	// NeedsAnswerInCall skips a target that answers later (a webhook or an
	// MQTT target), because the caller waits for the text.
	NeedsAnswerInCall bool
	// CapShareKey names the setting that holds the share of a target's daily
	// cap this task may spend (a fraction above 0 and up to 1); empty means
	// the task may spend the whole cap.
	CapShareKey string
}

var (
	taskMu  sync.RWMutex
	taskOpt = map[string]TaskOptions{}
)

// RegisterTask declares a task and its options; a later call for the same
// name replaces the options.
func RegisterTask(name string, opts TaskOptions) {
	taskMu.Lock()
	defer taskMu.Unlock()
	taskOpt[name] = opts
}

func optionsOf(task string) TaskOptions {
	taskMu.RLock()
	defer taskMu.RUnlock()
	return taskOpt[task]
}

func init() {
	RegisterTask(TaskTriage, TaskOptions{})
	RegisterTask(TaskSmartReview, TaskOptions{NeedsAnswerInCall: true, CapShareKey: "ai.tasks.smart-review.cap_share"})
	RegisterTask(TaskNotifyGate, TaskOptions{NeedsAnswerInCall: true, CapShareKey: "ai.tasks.notify-gate.cap_share"})
}

// ErrDeferred is returned by a target that accepted the request and will
// answer later; the run counts as handed over.
var ErrDeferred = errors.New("accepted; the answer comes later")

// ErrNoTargets is returned when a task has no target that can run.
var ErrNoTargets = errors.New("no target is configured for this task")

// RunError is returned when every target of a task failed or was skipped.
// Why holds one entry per target, in order, each starting with the target id.
// Capped is true when every target was passed over because a daily cap or a
// task's share of it was reached, with no target having failed.
type RunError struct {
	Why    []string
	Capped bool
}

func (e *RunError) Error() string { return strings.Join(e.Why, "; ") }

// SpendStore is the spend history the caps are checked against.
type SpendStore interface {
	AddSpend(day, targetID, task string, usd float64, tokensIn, tokensOut int64) error
	// SpendDay is the spend of a target on a UTC day: the total over all
	// tasks and the part of each task.
	SpendDay(day, targetID string) (total float64, byTask map[string]float64, err error)
}

// Entry is a target with its settings.
type Entry struct {
	Target Target
	Cfg    TargetConfig
}

// Routing is the targets that can run and the ordered list of target ids of
// each task. It replaces the router's routing as a whole.
type Routing struct {
	Targets []Entry
	Tasks   map[string][]string
}

// Router runs a task on its targets in order until one answers, and keeps
// every target within its daily cap across all tasks.
type Router struct {
	Store SpendStore
	Now   func() time.Time
	Log   *slog.Logger
	// CapShare reads the setting a task's CapShareKey names; nil or 0 means
	// no share limit.
	CapShare func(key string) float64
	// Estimate is the most a run on the target is expected to cost; a run
	// that would carry the day's spend past the cap is not started. Default
	// EstimateRunUSD.
	Estimate func(TargetConfig) float64

	live     atomic.Pointer[routing]
	mu       sync.Mutex
	outcome  map[string]bool
	reserved map[string]float64
}

type routing struct {
	byID  map[string]Entry
	tasks map[string][]string
}

// NewRouter returns a router with no routing; call Set.
func NewRouter(store SpendStore) *Router { return &Router{Store: store} }

// Set replaces the routing. A run in progress keeps the one it started with.
func (r *Router) Set(rt Routing) {
	n := &routing{byID: map[string]Entry{}, tasks: map[string][]string{}}
	for _, e := range rt.Targets {
		n.byID[e.Target.ID()] = e
	}
	for task, ids := range rt.Tasks {
		n.tasks[task] = append([]string(nil), ids...)
	}
	r.live.Store(n)
}

// TaskTargets lists the ids of the targets a task would try, in order: the
// ones that exist and can serve the task.
func (r *Router) TaskTargets(task string) []string {
	n := r.live.Load()
	out := []string{}
	if n == nil {
		return out
	}
	opts := optionsOf(task)
	for _, id := range n.tasks[task] {
		e, ok := n.byID[id]
		if !ok || (opts.NeedsAnswerInCall && !e.Target.AnswersInCall()) {
			continue
		}
		out = append(out, id)
	}
	return out
}

// EstimateRunUSD is the most one run of an API target with prices can cost:
// its token bound at the dearer of the two prices, the same prices the cost
// of a run is counted with (the target's own, else the built-in default).
// 0 when there is no bound or no price.
func EstimateRunUSD(t TargetConfig) float64 {
	a := t.API
	if a == nil || a.TokensPerRun <= 0 {
		return 0
	}
	in, out, _ := a.prices(t.Type)
	return float64(a.TokensPerRun) * max(in, out) / 1e6
}

func (r *Router) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *Router) log() *slog.Logger {
	if r.Log != nil {
		return r.Log
	}
	return slog.Default()
}

const spendUnreadable = "spend could not be read"

// reserve checks the daily cap for a run of task on the target and, when the
// run may start, reserves its estimate until release is called, so runs that
// start together cannot all pass a cap that has room for one. The check is
// against the stored spend of every task plus the reservations of the runs
// in flight. reason is "" when the run may start.
func (r *Router) reserve(e Entry, task, day string, opts TaskOptions) (release func(), reason string) {
	none := func() {}
	cap := e.Cfg.DailyCapUSD
	if cap <= 0 || r.Store == nil {
		return none, ""
	}
	// The spend is read under the lock on purpose: a run that finishes writes
	// its spend before it releases its reservation, so a read outside the
	// lock could see neither and let a run past the cap. Readers of the
	// router state wait for one small query.
	r.mu.Lock()
	defer r.mu.Unlock()
	total, byTask, err := r.Store.SpendDay(day, e.Cfg.ID)
	if err != nil {
		r.log().Error("ai spend unreadable; target skipped", "target", e.Cfg.ID, "err", err)
		return none, spendUnreadable
	}
	est := EstimateRunUSD(e.Cfg)
	if r.Estimate != nil {
		est = r.Estimate(e.Cfg)
	}
	taskKey := e.Cfg.ID + "|" + task
	total += r.reserved[e.Cfg.ID]
	if total >= cap || total+est > cap {
		return none, fmt.Sprintf("daily cap of USD %.2f reached", cap)
	}
	if opts.CapShareKey != "" && r.CapShare != nil {
		if share := r.CapShare(opts.CapShareKey); share > 0 && share < 1 {
			limit := share * cap
			spent := byTask[task] + r.reserved[taskKey]
			if spent >= limit || spent+est > limit {
				return none, fmt.Sprintf("the %s share of the daily cap (USD %.2f) reached", task, limit)
			}
		}
	}
	if est <= 0 {
		return none, ""
	}
	if r.reserved == nil {
		r.reserved = map[string]float64{}
	}
	r.reserved[e.Cfg.ID] += est
	r.reserved[taskKey] += est
	return func() {
		r.mu.Lock()
		r.reserved[e.Cfg.ID] -= est
		r.reserved[taskKey] -= est
		r.mu.Unlock()
	}, ""
}

// runTarget runs one target and records its spend. The reservation is
// released on every path out, after the spend is written, so the run is never
// missing from both.
func (r *Router) runTarget(ctx context.Context, e Entry, id, task, day string, req Request, release func()) (ans Answer, err error, timedOut bool) {
	defer release()
	tctx, cancel := ctx, context.CancelFunc(func() {})
	if e.Cfg.Timeout > 0 {
		tctx, cancel = context.WithTimeout(ctx, e.Cfg.Timeout)
	}
	defer cancel()
	if req.Deadline == 0 {
		req.Deadline = e.Cfg.Timeout
	}
	ans, err = e.Target.Run(tctx, req)
	timedOut = errors.Is(context.Cause(tctx), context.DeadlineExceeded)
	if r.Store != nil {
		usd := 0.0
		if ans.CostUSD != nil {
			usd = *ans.CostUSD
		}
		if serr := r.Store.AddSpend(day, id, task, usd, ans.TokensIn, ans.TokensOut); serr != nil {
			r.log().Error("ai spend not recorded", "target", id, "task", task, "err", serr)
		}
	}
	return ans, err, timedOut
}

// Run tries the targets of the task in order. A target that is refused,
// busy or fails moves the run to the next one; a target whose cap the run
// would pass is not started. The first answer is returned with the id of the
// target that gave it. A target that accepts the request and answers later
// returns ErrDeferred with its id. The cost of every run that started is
// recorded, error or not, under the task. When no target answers the error
// is a *RunError that says why for each.
func (r *Router) Run(ctx context.Context, task string, req Request) (Answer, string, error) {
	n := r.live.Load()
	if n == nil || len(n.tasks[task]) == 0 {
		return Answer{}, "", ErrNoTargets
	}
	opts := optionsOf(task)
	day := r.now().UTC().Format("2006-01-02")
	var why []string
	capped := 0
	for _, id := range n.tasks[task] {
		// A target that is switched off or could not be built, or that
		// answers later when the task needs the answer now, is passed over
		// without a word: the list is the same every run.
		e, ok := n.byID[id]
		if !ok || (opts.NeedsAnswerInCall && !e.Target.AnswersInCall()) {
			continue
		}
		release, reason := r.reserve(e, task, day, opts)
		if reason != "" {
			why = append(why, id+": "+reason)
			if reason != spendUnreadable {
				capped++
			}
			continue
		}
		ans, err, timedOut := r.runTarget(ctx, e, id, task, day, req, release)
		r.setOutcome(id, err == nil || errors.Is(err, ErrDeferred))
		if errors.Is(err, ErrDeferred) {
			return ans, id, err
		}
		if err == nil && ans.Status != "" && ans.Status != StatusOK {
			err = &StatusError{Status: ans.Status}
		}
		if err == nil {
			return ans, id, nil
		}
		if timedOut {
			err = fmt.Errorf("timed out after %s (%v)", e.Cfg.Timeout, err)
		}
		r.log().Warn("ai target failed", "task", task, "target", id, "err", err)
		why = append(why, id+": "+err.Error())
		if ctx.Err() != nil {
			why = append(why, "Panopticon is stopping")
			break
		}
	}
	if len(why) == 0 {
		return Answer{}, "", ErrNoTargets
	}
	return Answer{}, "", &RunError{Why: why, Capped: capped == len(why)}
}

func (r *Router) setOutcome(id string, ok bool) {
	r.mu.Lock()
	if r.outcome == nil {
		r.outcome = map[string]bool{}
	}
	r.outcome[id] = ok
	r.mu.Unlock()
}

// Outcome reports how the last run of a target ended: ok is true when it
// answered or accepted the request; ran is false when it never ran.
func (r *Router) Outcome(id string) (ok, ran bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ok, ran = r.outcome[id]
	return ok, ran
}
