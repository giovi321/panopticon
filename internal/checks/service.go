package checks

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/probe"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

// Source is the probe scheduler as the service sees it.
type Source interface {
	Checks() []probe.CheckStatus
	SetPaused(map[string]bool)
}

// Row is one check in the list.
type Row struct {
	Ref      string `json:"ref"` // node/id
	Node     string `json:"node"`
	NodeName string `json:"nodeName"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Target   string `json:"target"`
	Origin   string `json:"origin"` // "config" or "map"
	State    string `json:"state"`
	// Since is when the check entered State; nil when no recorded change says.
	Since   *time.Time `json:"since,omitempty"`
	Affects bool       `json:"affectsNode"`
	// ExpectFailure: healthy only while the target does not answer.
	ExpectFailure bool              `json:"expectFailure"`
	Paused        *store.CheckPause `json:"paused,omitempty"`
	Last          *Beat             `json:"last,omitempty"`
	Beats         []Beat            `json:"beats"`
	Uptime        map[string]Uptime `json:"uptime"`             // "24h", "30d", "1y"
	Rule          string            `json:"rule"`               // "none", "availability", "item"
	RuleName      string            `json:"ruleName,omitempty"` // the first enabled rule that covers it
}

// Bucket is the response time and uptime of one slice of a range.
type Bucket struct {
	At     time.Time `json:"at"`
	Min    *float64  `json:"minMs"`
	Avg    *float64  `json:"avgMs"`
	Max    *float64  `json:"maxMs"`
	Uptime Uptime    `json:"uptime"`
}

// Detail is one check over a range.
type Detail struct {
	Row
	Range   string              `json:"range"`
	Buckets []Bucket            `json:"buckets"` // at most 168
	Changes []store.CheckChange `json:"changes"` // newest 20
}

// TestResult is the outcome of one run of a check that stores nothing.
type TestResult struct {
	OK        bool          `json:"ok"`
	Err       string        `json:"err,omitempty"`
	LatencyMS float64       `json:"latencyMs"`
	CertDays  *float64      `json:"certDays,omitempty"`
	Detail    *probe.Detail `json:"detail,omitempty"`
	// Raw is the run itself, for a check with expect_failure; OK and Err are
	// then what the check makes of it.
	Raw *RawResult `json:"raw,omitempty"`
}

// RawResult is what a run saw before expect_failure turned it round.
type RawResult struct {
	OK    bool   `json:"ok"`
	Err   string `json:"err,omitempty"`
	Class string `json:"class"` // "no_answer", "answered" or "cannot_tell"
}

var (
	ErrNotFound    = errors.New("no such check")
	ErrBusy        = errors.New("a test is already running")
	ErrRateLimited = errors.New("too many tests, wait a minute")
	ErrInvalid     = errors.New("invalid request")
)

const (
	day            = 24 * time.Hour
	maxBuckets     = 168
	maxBeats       = 2000
	maxChanges     = 50
	detailChanges  = 20
	testsPerMinute = 10
	// sameSecond is how many changes one check can have in one second: one
	// per state.
	sameSecond = 5
)

// Service answers for the checks.
type Service struct {
	Store  ResultStore
	Source Source
	Writer *Writer
	State  *state.State // node names
	// Rules says which enabled rule covers an item of a node; nil means none.
	Rules func(node, key string, affects bool) (kind, name string)
	// Run runs a check once; default probe.RunOnce.
	Run      func(ctx context.Context, c config.ProbeCheck) probe.Result
	Defaults func() config.ProbeDefaults
	Now      func() time.Time
	// Issues resolves the issues of a paused check; nil means none.
	Issues Issues
	// Audit writes a settings-audit row for a pause or resume; nil means none.
	Audit func(key, actor, via, note string) error

	pauseMu sync.Mutex // one change of the pauses at a time

	mu      sync.Mutex
	running map[string]bool        // by who
	tests   map[string][]time.Time // starts in the last minute, by who
}

// List returns the checks of node, every check when it is empty: down first,
// then unknown, up and paused, and by node and id within a state.
func (s *Service) List(node string, now time.Time) []Row {
	pauses := s.pauses()
	out := []Row{}
	for _, c := range s.Source.Checks() {
		if node != "" && c.Spec.Node != node {
			continue
		}
		r, err := s.row(c, pauses, now)
		if err != nil {
			slog.Error("read check", "check", c.Spec.Ref(), "err", err)
		}
		out = append(out, r)
	}
	rank := map[string]int{"down": 0, "unknown": 1, "up": 2, "paused": 3}
	slices.SortFunc(out, func(a, b Row) int {
		return cmp.Or(cmp.Compare(rank[a.State], rank[b.State]), cmp.Compare(a.Node, b.Node), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// Detail returns one check with buckets over rng: "24h", "7d", "30d" or "1y".
func (s *Service) Detail(ref, rng string, now time.Time) (Detail, error) {
	// Short ranges come from the raw results, long ones from the rollups;
	// unit is what a bucket is a multiple of.
	var span, unit time.Duration
	switch rng {
	case "24h":
		span, unit = day, time.Minute
	case "7d":
		span, unit = 7*day, time.Minute
	case "30d":
		span, unit = 30*day, time.Hour
	case "1y":
		span, unit = 365*day, time.Hour
	default:
		return Detail{}, fmt.Errorf("%w: range %q, use 24h, 7d, 30d or 1y", ErrInvalid, rng)
	}
	c, err := s.find(ref)
	if err != nil {
		return Detail{}, err
	}
	row, err := s.row(c, s.pauses(), now)
	if err != nil {
		return Detail{}, err
	}
	changes, err := s.Store.CheckChanges(c.Spec.Node, c.Spec.ID, time.Time{}, detailChanges)
	if err != nil {
		return Detail{}, err
	}
	buckets, err := s.buckets(c.Spec.Node, c.Spec.ID, span, unit, now)
	if err != nil {
		return Detail{}, err
	}
	return Detail{Row: row, Range: rng, Buckets: buckets, Changes: append([]store.CheckChange{}, changes...)}, nil
}

// Changes returns the state changes of a check before before (zero: all),
// newest first. A page holds limit changes, at most 50, and then the rest of
// its last second, so that the next page starts before that second.
func (s *Service) Changes(ref string, before time.Time, limit int) ([]store.CheckChange, error) {
	c, err := s.find(ref)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > maxChanges {
		limit = maxChanges
	}
	out, err := s.Store.CheckChanges(c.Spec.Node, c.Spec.ID, before, limit)
	if err != nil || len(out) < limit {
		return append([]store.CheckChange{}, out...), err
	}
	last := out[len(out)-1].At
	// Newest first and nothing newer than last: that second comes first.
	same, err := s.Store.CheckChanges(c.Spec.Node, c.Spec.ID, last.Add(time.Second), sameSecond)
	if err != nil {
		return nil, err
	}
	out = out[:slices.IndexFunc(out, func(x store.CheckChange) bool { return x.At.Equal(last) })]
	for _, x := range same {
		if x.At.Equal(last) {
			out = append(out, x)
		}
	}
	return out, nil
}

// Beats returns the beats of a check from from (included) to to (not
// included), at most the newest 2000. A zero time leaves that side open.
func (s *Service) Beats(ref string, from, to time.Time) ([]Beat, error) {
	c, err := s.find(ref)
	if err != nil {
		return nil, err
	}
	results, err := s.Store.CheckResults(c.Spec.Node, c.Spec.ID, from, to, maxBeats)
	if err != nil {
		return nil, err
	}
	changes, err := s.Store.CheckChanges(c.Spec.Node, c.Spec.ID, to, maxBeats)
	if err != nil {
		return nil, err
	}
	changes = slices.DeleteFunc(changes, func(x store.CheckChange) bool { return x.At.Before(from) })
	return BeatsOf(results, changes, c.Spec.Interval, maxBeats), nil
}

// Test runs a draft check once for who and stores nothing. One test at a time
// and 10 a minute for each who.
func (s *Service) Test(ctx context.Context, who string, draft config.ProbeCheck) (TestResult, error) {
	if err := config.ValidateProbeCheck(&draft, s.Defaults()); err != nil {
		return TestResult{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if err := s.startTest(who); err != nil {
		return TestResult{}, err
	}
	defer func() {
		s.mu.Lock()
		delete(s.running, who)
		s.mu.Unlock()
	}()
	run := s.Run
	if run == nil {
		run = func(ctx context.Context, c config.ProbeCheck) probe.Result {
			return probe.RunOnce(ctx, c, probe.Deps{Now: s.Now})
		}
	}
	r := probe.Healthy(run(ctx, draft), draft.ExpectFailure)
	out := TestResult{OK: r.OK, Err: r.Err, LatencyMS: millis(r.Latency), CertDays: r.CertDays, Detail: r.Detail}
	if r.Raw != nil {
		out.Raw = &RawResult{OK: r.Raw.OK, Err: r.Raw.Err, Class: string(r.Raw.Class)}
	}
	return out, nil
}

// TestRef runs an existing check once, under the limits of Test.
func (s *Service) TestRef(ctx context.Context, who, ref string) (TestResult, error) {
	c, err := s.find(ref)
	if err != nil {
		return TestResult{}, err
	}
	sp := c.Spec
	return s.Test(ctx, who, config.ProbeCheck{
		ID: sp.ID, Node: sp.Node, Type: probe.TypeOf(sp), Target: sp.Target,
		Interval: config.Duration{Duration: sp.Interval}, Timeout: config.Duration{Duration: sp.Timeout},
		DownAfter: sp.DownAfter, BackAfter: sp.BackAfter,
		ExpectStatus: sp.ExpectStatus, Keyword: sp.Keyword, Insecure: sp.Insecure, AffectsNode: &sp.Affects,
		Record: sp.Record, Resolver: sp.Resolver, Expect: sp.Expect,
		JSONPath: sp.JSONPath, JSONExpect: sp.JSONExpect, ExpectFailure: sp.ExpectFailure,
	})
}

func (s *Service) startTest(who string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running[who] {
		return ErrBusy
	}
	now := s.Now()
	recent := slices.DeleteFunc(s.tests[who], func(t time.Time) bool { return now.Sub(t) >= time.Minute })
	if s.tests == nil {
		s.running, s.tests = map[string]bool{}, map[string][]time.Time{}
	}
	if len(recent) >= testsPerMinute {
		s.tests[who] = recent
		return ErrRateLimited
	}
	s.tests[who] = append(recent, now)
	s.running[who] = true
	return nil
}

func (s *Service) find(ref string) (probe.CheckStatus, error) {
	for _, c := range s.Source.Checks() {
		if c.Spec.Ref() == ref {
			return c, nil
		}
	}
	return probe.CheckStatus{}, ErrNotFound
}

// pauses are the stored pauses by ref.
func (s *Service) pauses() map[string]*store.CheckPause {
	ps, err := s.Store.CheckPauses()
	if err != nil {
		slog.Error("read check pauses", "err", err)
	}
	out := map[string]*store.CheckPause{}
	for _, p := range ps {
		out[p.Node+"/"+p.Check] = &p
	}
	return out
}

// row describes one check. On an error it returns what it could read.
func (s *Service) row(c probe.CheckStatus, pauses map[string]*store.CheckPause, now time.Time) (Row, error) {
	sp := c.Spec
	r := Row{
		Ref: sp.Ref(), Node: sp.Node, NodeName: sp.Node, ID: sp.ID, Type: probe.TypeOf(sp), Target: sp.Target,
		Origin: "config", State: c.State, Affects: sp.Affects, ExpectFailure: sp.ExpectFailure, Paused: pauses[sp.Ref()],
		Beats: []Beat{}, Rule: "none",
		// All three from the start: a row cut short by a read error has them.
		Uptime: map[string]Uptime{"24h": {}, "30d": {}, "1y": {}},
	}
	if sp.FromMap {
		r.Origin = "map"
	}
	if n, ok := s.State.Node(sp.Node); ok && n.Name != "" {
		r.NodeName = n.Name
	}
	if s.Rules != nil {
		// Every item the check writes, up first; the first rule found wins.
		items := []string{"up", "latency_ms"}
		if r.Type == "tls" {
			items = append(items, "cert_days")
		}
		if r.Type == "http" && sp.JSONPath != "" {
			items = append(items, "json_value")
		}
		for _, item := range items {
			if kind, name := s.Rules(sp.Node, "probe/"+sp.ID+"/"+item, sp.Affects); kind != "" && kind != "none" {
				r.Rule, r.RuleName = kind, name
				break
			}
		}
	}
	recent := s.Writer.Recent(r.Ref)
	if len(recent) > 0 {
		last := beatOf(recent[len(recent)-1])
		r.Last = &last
	}
	// Twice the strip: its pauses, and the resumes that end them.
	changes, err := s.Store.CheckChanges(sp.Node, sp.ID, time.Time{}, 2*stripBeats)
	if err != nil {
		return r, err
	}
	r.Beats = BeatsOf(recent, changes, sp.Interval, stripBeats)
	r.Since = sinceOf(changes, r.State)

	// 24 h comes from the raw results; the longer ranges from the rollups of
	// the full hours and the raw results of the current one.
	end := now.Add(time.Second)
	hour := now.Truncate(time.Hour)
	raw, err := s.Store.CheckResults(sp.Node, sp.ID, now.Add(-day), end, 0)
	if err != nil {
		return r, err
	}
	rollups, err := s.Store.CheckRollups(sp.Node, sp.ID, now.Add(-365*day).Truncate(time.Hour), hour)
	if err != nil {
		return r, err
	}
	current := raw[firstFrom(raw, hour, func(x store.CheckResult) time.Time { return x.At }):]
	month := rollups[firstFrom(rollups, now.Add(-30*day).Truncate(time.Hour), func(x store.CheckRollup) time.Time { return x.Hour }):]
	r.Uptime["24h"] = UptimeOf(nil, raw)
	r.Uptime["30d"] = UptimeOf(month, current)
	r.Uptime["1y"] = UptimeOf(rollups, current)
	return r, nil
}

// sinceOf is the time of the newest change into state, changes newest first;
// a resume also counts for "up". A resumed check comes back as unknown with no
// change recorded, so for "unknown" a resume counts when it is the newest
// change. It is nil when there is none.
func sinceOf(changes []store.CheckChange, state string) *time.Time {
	if state == "unknown" && len(changes) > 0 && changes[0].State == "resumed" {
		return &changes[0].At
	}
	for _, c := range changes {
		if c.State == state || state == "up" && c.State == "resumed" {
			return &c.At
		}
	}
	return nil
}

// firstFrom is the index of the first element of s, sorted by time, that is
// not before from.
func firstFrom[T any](s []T, from time.Time, at func(T) time.Time) int {
	i, _ := slices.BinarySearchFunc(s, from, func(x T, t time.Time) int { return at(x).Compare(t) })
	return i
}

// buckets cuts the span that ends with the current unit into at most 168
// equal slices, empty ones included. With hours as the unit it reads rollups
// and the raw results of the current hour.
func (s *Service) buckets(node, id string, span, unit time.Duration, now time.Time) ([]Bucket, error) {
	end := now.Truncate(unit).Add(unit)
	start := end.Add(-span)
	width := (span/maxBuckets + unit - 1).Truncate(unit)
	type sum struct {
		rollups  []store.CheckRollup
		raw      []store.CheckResult
		min, max float64
		total    float64
		n        int
	}
	sums := make([]sum, (span+width-1)/width)
	// add returns the slice of at, or nil for a time at end or later.
	add := func(at time.Time, n int, lo, total, hi float64) *sum {
		if !at.Before(end) {
			return nil
		}
		b := &sums[at.Sub(start)/width]
		if b.n == 0 || lo < b.min {
			b.min = lo
		}
		b.max = max(b.max, hi)
		b.total += total
		b.n += n
		return b
	}
	rawFrom := start
	if unit == time.Hour {
		rawFrom = now.Truncate(time.Hour)
		rollups, err := s.Store.CheckRollups(node, id, start, rawFrom)
		if err != nil {
			return nil, err
		}
		for _, r := range rollups {
			if b := add(r.Hour, r.Total, r.LatMin, r.LatSum, r.LatMax); b != nil {
				b.rollups = append(b.rollups, r)
			}
		}
	}
	to := now.Add(time.Second)
	if to.After(end) {
		to = end
	}
	raw, err := s.Store.CheckResults(node, id, rawFrom, to, 0)
	if err != nil {
		return nil, err
	}
	for _, r := range raw {
		if b := add(r.At, 1, r.LatencyMS, r.LatencyMS, r.LatencyMS); b != nil {
			b.raw = append(b.raw, r)
		}
	}
	out := make([]Bucket, len(sums))
	for i, b := range sums {
		out[i] = Bucket{At: start.Add(time.Duration(i) * width).UTC(), Uptime: UptimeOf(b.rollups, b.raw)}
		if b.n > 0 {
			avg := b.total / float64(b.n)
			out[i].Min, out[i].Avg, out[i].Max = &b.min, &avg, &b.max
		}
	}
	return out, nil
}
