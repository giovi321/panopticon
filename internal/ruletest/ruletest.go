// Package ruletest replays a rule over the history of the items it matches,
// with the real rule engine on a fake clock, and reports when issues
// would have opened and closed. A test is read-only: the engine it runs has
// its own state and an in-memory store, and the live engine is never
// touched.
package ruletest

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/history"
	"github.com/giovi321/panopticon/internal/state"
)

// Tick is the evaluation step of a test run, the live engine's tick.
const Tick = 15 * time.Second

// DefaultMaxItems caps how many matched items one test replays.
const DefaultMaxItems = 60

// buckets is how many min/max buckets each item's chart line has.
const buckets = 168

// ErrUnsupported marks a rule a test cannot replay.
var ErrUnsupported = errors.New("unsupported")

// Fetcher returns the history of items.
type Fetcher interface {
	Fetch(ctx context.Context, items []history.ItemRef, from, to time.Time, only string) ([]history.Series, []string)
	// Configured lists the source names in the order they are asked.
	Configured() []string
}

// Tester runs rule tests against the live state's nodes and items.
type Tester struct {
	State      *state.State
	Fetch      Fetcher
	StaleAfter time.Duration
	MaxItems   int
	Now        func() time.Time
}

// Available reports whether a history source is configured now. The sources
// can change at run time, so callers ask each time.
func (t *Tester) Available() bool {
	return t != nil && t.Fetch != nil && len(t.Fetch.Configured()) > 0
}

// Bucket is the lowest and highest value of an item in a slice of the span,
// for the chart. Buckets without a value are left out.
type Bucket struct {
	At  time.Time `json:"t"`
	Min float64   `json:"min"`
	Max float64   `json:"max"`
}

// Item is one replayed item and where its history came from.
type Item struct {
	ID     string `json:"item"`
	Node   string `json:"node"`
	Key    string `json:"key"`
	Name   string `json:"name"`
	Unit   string `json:"unit,omitempty"`
	Source string `json:"source"`
	// Ref is what the source read: a Home Assistant entity id or an
	// OpenObserve query.
	Ref  string `json:"ref,omitempty"`
	Note string `json:"note,omitempty"`
	// From and To are the span the history covers; zero when there is none.
	From    time.Time `json:"from,omitzero"`
	To      time.Time `json:"to,omitzero"`
	Samples int       `json:"samples"`
	Buckets []Bucket  `json:"buckets"`
}

// Issue is an issue the rule would have opened.
type Issue struct {
	Item        string    `json:"item"`
	Node        string    `json:"node"`
	Key         string    `json:"key"`
	Title       string    `json:"title"`
	Severity    string    `json:"severity"`
	Opened      time.Time `json:"opened"`
	OpenedValue *float64  `json:"openedValue"`
	// Worse is when it escalated to critical, if it did.
	Worse      time.Time `json:"worse,omitzero"`
	WorseValue *float64  `json:"worseValue,omitempty"`
	// Closed is zero when the issue was still open at the end of the span.
	Closed      time.Time `json:"closed,omitzero"`
	ClosedValue *float64  `json:"closedValue,omitempty"`
}

// Result is the answer of a test.
type Result struct {
	Rule engine.Rule `json:"rule"`
	From time.Time   `json:"from"`
	To   time.Time   `json:"to"`
	Tick string      `json:"tick"`
	// Requested is "auto" (the configured order) or the one source asked
	// for; Order is the configured order.
	Requested string         `json:"requested"`
	Order     []string       `json:"order"`
	Matched   int            `json:"matched"`
	Sources   map[string]int `json:"sources"`
	Items     []Item         `json:"items"`
	Issues    []Issue        `json:"issues"`
	Notes     []string       `json:"notes"`
}

// Run tests the rule over the span from to to. source is "" or "auto" for
// the configured order, or the one source to read.
func (t *Tester) Run(ctx context.Context, r engine.Rule, from, to time.Time, source string) (Result, error) {
	order := t.Fetch.Configured()
	if source == "auto" {
		source = ""
	}
	if source != "" && !contains(order, source) {
		return Result{}, fmt.Errorf("%w: source %q is not configured; configured: %s", engine.ErrInvalid, source, strings.Join(order, ", "))
	}
	n, err := r.Normalize()
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", engine.ErrInvalid, err)
	}
	if n.Type == engine.TypeAvailability {
		return Result{}, fmt.Errorf("%w: a test replays item values; an availability rule watches node state, which has no history yet", ErrUnsupported)
	}
	if !to.After(from) {
		return Result{}, fmt.Errorf("%w: the span is empty", engine.ErrInvalid)
	}
	from, to = from.UTC().Truncate(time.Second), to.UTC().Truncate(time.Second)
	requested := source
	if requested == "" {
		requested = "auto"
	}
	res := Result{Rule: n, From: from, To: to, Tick: "15s", Requested: requested, Order: order, Sources: map[string]int{},
		Items: []Item{}, Issues: []Issue{}, Notes: []string{}}

	nodes := map[string]state.Node{}
	for _, nd := range t.State.Nodes() {
		nodes[nd.ID] = nd
	}
	var items []state.Item
	for _, it := range t.State.Items("") {
		nd, ok := nodes[it.Node]
		if ok && n.Selects(nd.ID, nd.Kind, nd.Tags, it.Key) {
			items = append(items, it)
		}
	}
	res.Matched = len(items)
	limit := t.MaxItems
	if limit <= 0 {
		limit = DefaultMaxItems
	}
	if len(items) > limit {
		res.Notes = append(res.Notes, fmt.Sprintf("The rule matches %d items; the test replays the first %d by id. Narrow the selector to test the rest", len(items), limit))
		items = items[:limit]
	}
	if len(items) == 0 {
		res.Notes = append(res.Notes, "The rule matches no items now, so there is nothing to replay")
		return res, nil
	}

	refs := make([]history.ItemRef, len(items))
	for i, it := range items {
		refs[i] = history.ItemRef{ID: it.ID, Node: it.Node, Key: it.Key}
	}
	series, notes := t.Fetch.Fetch(ctx, refs, from, to, source)
	res.Notes = append(res.Notes, notes...)
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}

	probs, err := replay(ctx, n, items, nodes, series, from, to, t.StaleAfter)
	if err != nil {
		return Result{}, err
	}
	for i, it := range items {
		s := series[i]
		res.Sources[s.Source]++
		res.Items = append(res.Items, describe(it, s, from, to))
	}
	byItem := map[string]history.Series{}
	for _, s := range series {
		byItem[s.Item] = s
	}
	for _, p := range probs {
		id := state.ItemID(p.Node, p.ItemKey)
		s := byItem[id]
		out := Issue{Item: id, Node: p.Node, Key: p.ItemKey, Title: p.Title, Severity: p.Severity,
			Opened: p.Opened, OpenedValue: valueAt(s, p.Opened)}
		for _, ev := range p.Events {
			switch ev.Kind {
			case engine.EvWorse:
				if out.Worse.IsZero() {
					out.Worse, out.WorseValue = ev.At, valueAt(s, ev.At)
				}
			case engine.EvRecovered:
				out.Closed, out.ClosedValue = ev.At, valueAt(s, ev.At)
			}
		}
		res.Issues = append(res.Issues, out)
	}
	sort.SliceStable(res.Issues, func(i, j int) bool { return res.Issues[i].Opened.Before(res.Issues[j].Opened) })
	return res, nil
}

// replay runs a fresh engine with only rule r over the series, on a fake
// clock that steps by Tick from from to to.
func replay(ctx context.Context, r engine.Rule, items []state.Item, nodes map[string]state.Node,
	series []history.Series, from, to time.Time, staleAfter time.Duration) ([]engine.Issue, error) {
	now := from
	clock := func() time.Time { return now }
	if staleAfter <= 0 {
		staleAfter = 5 * time.Minute
	}
	st := state.New(clock, staleAfter)
	var ns []state.Node
	seenNode := map[string]bool{}
	empty := make([]state.Item, len(items))
	for i, it := range items {
		if !seenNode[it.Node] {
			seenNode[it.Node] = true
			nd := nodes[it.Node]
			nd.Availability, nd.AvailabilityAt, nd.LastSeen = "", time.Time{}, time.Time{}
			ns = append(ns, nd)
		}
		c := it
		c.Value, c.Num, c.Seen, c.Attributes = "", nil, time.Time{}, nil
		empty[i] = c
	}
	st.Load(ns, empty)

	r.Enabled = true // a switched-off rule is tested as if it were on
	if r.ID == 0 {
		r.ID = 1
	}
	repo := &memRepo{rules: []engine.Rule{r}}
	eng := engine.New(repo, st, clock, staleAfter, slog.New(slog.DiscardHandler))
	eng.SetBootGrace(0) // reboots are not replayed
	if err := eng.Load(); err != nil {
		return nil, err
	}

	type cursor struct {
		next    int // next point to apply
		cur     *history.Point
		applied time.Time // Seen last written to the state
		num     *float64  // value last written to the state
		started bool
	}
	cs := make([]cursor, len(series))
	steps := 0
	for ; !now.After(to); now = now.Add(Tick) {
		if steps++; steps%2000 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		for i := range series {
			s, c, it := &series[i], &cs[i], items[i]
			for c.next < len(s.Points) && !s.Points[c.next].At.After(now) {
				c.cur = &s.Points[c.next]
				c.next++
			}
			if c.cur == nil {
				continue
			}
			seen := now
			if s.Hold > 0 {
				if lim := c.cur.At.Add(s.Hold); lim.Before(seen) {
					seen = lim
				}
			}
			if c.cur.At.After(seen) {
				seen = c.cur.At
			}
			if c.started && seen.Equal(c.applied) && sameNum(c.num, c.cur.Num) {
				continue
			}
			st.Observe(state.Observation{Node: it.Node, Key: it.Key, Source: it.Source,
				Raw: raw(c.cur.Num, it.Kind), Kind: it.Kind, At: seen})
			c.started, c.applied, c.num = true, seen, c.cur.Num
		}
		eng.Evaluate()
	}
	return repo.Issues(true)
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func raw(v *float64, k state.Kind) string {
	if v == nil {
		return "unavailable"
	}
	if k == state.KindBool {
		if *v != 0 {
			return "on"
		}
		return "off"
	}
	return strconv.FormatFloat(*v, 'f', -1, 64)
}

func sameNum(a, b *float64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// valueAt is the value the series held at t.
func valueAt(s history.Series, t time.Time) *float64 {
	var v *float64
	for i := range s.Points {
		if s.Points[i].At.After(t) {
			break
		}
		v = s.Points[i].Num
	}
	if v == nil {
		return nil
	}
	x := math.Round(*v*100) / 100
	return &x
}

func describe(it state.Item, s history.Series, from, to time.Time) Item {
	out := Item{ID: it.ID, Node: it.Node, Key: it.Key, Name: it.Name, Unit: it.Unit,
		Source: s.Source, Ref: s.Ref, Note: s.Note, Buckets: []Bucket{}}
	for _, p := range s.Points {
		if !p.At.Before(from) && !p.At.After(to) {
			out.Samples++
		}
	}
	if len(s.Points) == 0 {
		return out
	}
	out.From = s.Points[0].At
	if out.From.Before(from) {
		out.From = from
	}
	out.To = to
	if s.Hold > 0 {
		if end := s.Points[len(s.Points)-1].At.Add(s.Hold); end.Before(to) {
			out.To = end
		}
	}
	width := to.Sub(from) / buckets
	if width <= 0 {
		return out
	}
	bs := make([]*Bucket, buckets)
	// Each point holds until the next one (or its hold ends), so a bucket
	// spanned by a held value gets that value too.
	for i, p := range s.Points {
		if p.Num == nil {
			continue
		}
		start := p.At
		end := to
		if i+1 < len(s.Points) {
			end = s.Points[i+1].At
		}
		if s.Hold > 0 && p.At.Add(s.Hold).Before(end) {
			end = p.At.Add(s.Hold)
		}
		if start.Before(from) {
			start = from
		}
		if end.After(to) {
			end = to
		}
		if end.Before(start) {
			continue
		}
		b0 := int(start.Sub(from) / width)
		b1 := int(end.Sub(from) / width)
		if b1 >= buckets {
			b1 = buckets - 1
		}
		for b := max(b0, 0); b <= b1; b++ {
			v := *p.Num
			if bs[b] == nil {
				bs[b] = &Bucket{At: from.Add(time.Duration(b) * width), Min: v, Max: v}
				continue
			}
			bs[b].Min = math.Min(bs[b].Min, v)
			bs[b].Max = math.Max(bs[b].Max, v)
		}
	}
	for _, b := range bs {
		if b != nil {
			b.Min, b.Max = math.Round(b.Min*100)/100, math.Round(b.Max*100)/100
			out.Buckets = append(out.Buckets, *b)
		}
	}
	return out
}
