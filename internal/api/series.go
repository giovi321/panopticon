package api

import (
	"context"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/history"
	"github.com/giovi321/panopticon/internal/state"
)

// Limits of GET /api/history/series.
const (
	seriesMaxItems     = 32
	seriesMaxPoints    = 500
	seriesDefault      = 240
	seriesMaxSpan      = 14 * 24 * time.Hour
	seriesDefaultRange = 24 * time.Hour
)

type seriesPoint struct {
	T   time.Time `json:"t"`
	V   *float64  `json:"v"`
	Min *float64  `json:"min,omitempty"`
	Max *float64  `json:"max,omitempty"`
}

type seriesOut struct {
	Item   string        `json:"item"`
	Node   string        `json:"node"`
	Key    string        `json:"key"`
	Name   string        `json:"name,omitempty"`
	Unit   string        `json:"unit,omitempty"`
	Source string        `json:"source"`
	Ref    string        `json:"ref,omitempty"`
	Note   string        `json:"note,omitempty"`
	Points []seriesPoint `json:"points"`
}

// SeriesAnswer is the answer of GET /api/history/series.
type SeriesAnswer struct {
	From      time.Time `json:"from"`
	To        time.Time `json:"to"`
	Step      int64     `json:"stepSeconds"`
	Requested string    `json:"requested"`
	Order     []string  `json:"order"`
	// Labels maps the source names of the answer to their names for
	// people.
	Labels map[string]string `json:"labels"`
	Series []seriesOut       `json:"series"`
	Notes  []string          `json:"notes"`
}

// parseRange reads a range: a Go duration ("90m", "24h") or whole days
// ("7d").
func parseRange(s string) (time.Duration, bool) {
	if d, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.Atoi(d)
		if err != nil || n < 1 {
			return 0, false
		}
		return time.Duration(n) * 24 * time.Hour, true
	}
	d, err := time.ParseDuration(s)
	return d, err == nil && d > 0
}

// SeriesQuery is the request of GET /api/history/series, as the query
// string carries it: the MCP tool get_history builds the same value.
type SeriesQuery struct {
	Nodes, Keys []string
	// From and To are RFC 3339 times; Range is a span such as 7d used when
	// From is empty; Points is a number as text; Source is auto, own or an
	// integration id.
	From, To, Range, Points, Source string
}

// historySeries answers GET /api/history/series: the values of node x key
// over a span, downsampled to at most points buckets per item, for the
// dashboard charts, gauges and sparklines.
func (s *Server) historySeries(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	ans, err := s.Series(r.Context(), SeriesQuery{Nodes: uniq(q["node"]), Keys: uniq(q["key"]),
		From: q.Get("from"), To: q.Get("to"), Range: q.Get("range"), Points: q.Get("points"), Source: q.Get("source")})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, ans)
}

// Series answers a history series query; the HTTP handler and the MCP tool
// get_history share it, limits included. An invalid query answers
// engine.ErrInvalid, no source Unavailable.
func (s *Server) Series(ctx context.Context, sq SeriesQuery) (SeriesAnswer, error) {
	if s.History == nil || len(s.History.Configured()) == 0 {
		return SeriesAnswer{}, unavailable("no history source is configured")
	}
	nodes, keys := sq.Nodes, sq.Keys
	if len(nodes) == 0 || len(keys) == 0 {
		return SeriesAnswer{}, invalid("node and key: give at least one of each")
	}
	for _, v := range append(append([]string{}, nodes...), keys...) {
		if v == "" || len(v) > 200 {
			return SeriesAnswer{}, invalid("node and key: 1 to 200 characters each")
		}
	}
	if len(nodes)*len(keys) > seriesMaxItems {
		return SeriesAnswer{}, invalid("at most " + strconv.Itoa(seriesMaxItems) + " items (nodes times keys) in one request")
	}
	now := time.Now().UTC()
	if s.Now != nil {
		now = s.Now().UTC()
	}
	now = now.Truncate(time.Second)
	to, from := now, time.Time{}
	if v := sq.To; v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return SeriesAnswer{}, invalid("to: an RFC 3339 time")
		}
		to = t.UTC()
	}
	switch {
	case sq.From != "":
		t, err := time.Parse(time.RFC3339, sq.From)
		if err != nil {
			return SeriesAnswer{}, invalid("from: an RFC 3339 time")
		}
		from = t.UTC()
	case sq.Range != "":
		d, ok := parseRange(sq.Range)
		if !ok {
			return SeriesAnswer{}, invalid("range: a duration such as 1h, 24h or 7d")
		}
		from = to.Add(-d)
	default:
		from = to.Add(-seriesDefaultRange)
	}
	if !to.After(from) {
		return SeriesAnswer{}, invalid("from must be before to")
	}
	if to.Sub(from) > seriesMaxSpan {
		return SeriesAnswer{}, invalid("the span is at most 14 days")
	}
	points := seriesDefault
	if v := sq.Points; v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 2 || n > seriesMaxPoints {
			return SeriesAnswer{}, invalid("points: 2 to " + strconv.Itoa(seriesMaxPoints))
		}
		points = n
	}
	src := sq.Source
	if src == "" {
		src = "auto"
	}
	only := ""
	if src != "auto" {
		if !sourceName.MatchString(src) {
			return SeriesAnswer{}, invalid("source: auto, own or the id of an integration that serves history")
		}
		if !s.History.Has(src) {
			return SeriesAnswer{}, invalid("source: " + s.History.Label(src) + " is not configured; configured: " + strings.Join(s.History.Configured(), ", "))
		}
		only = src
	}

	refs := make([]history.ItemRef, 0, len(nodes)*len(keys))
	for _, n := range nodes {
		for _, k := range keys {
			refs = append(refs, history.ItemRef{ID: state.ItemID(n, k), Node: n, Key: k})
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	got, notes := s.History.Fetch(ctx, refs, from, to, only)

	meta := map[string]state.Item{}
	for _, n := range nodes {
		for _, it := range s.State.Items(n) {
			meta[it.ID] = it
		}
	}
	ans := SeriesAnswer{From: from, To: to, Step: int64(to.Sub(from) / time.Duration(points) / time.Second),
		Requested: src, Order: s.History.Configured(), Labels: s.History.Labels(), Series: make([]seriesOut, len(refs)), Notes: notes}
	if ans.Notes == nil {
		ans.Notes = []string{}
	}
	for i, ref := range refs {
		ser := got[i]
		o := seriesOut{Item: ref.ID, Node: ref.Node, Key: ref.Key, Source: ser.Source, Ref: ser.Ref, Note: ser.Note, Points: []seriesPoint{}}
		if m, ok := meta[ref.ID]; ok {
			o.Name, o.Unit = m.Name, m.Unit
		}
		if ser.Source != history.SourceNone {
			for _, b := range history.Downsample(ser, from, to, points) {
				o.Points = append(o.Points, seriesPoint{T: b.At, V: b.V, Min: b.Min, Max: b.Max})
			}
		}
		ans.Series[i] = o
	}
	return ans, nil
}

// sourceName is the shape of a source name: an integration instance id, a
// type name or own.
var sourceName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

func uniq(in []string) []string {
	var out []string
	for _, v := range in {
		v = strings.TrimSpace(v)
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}
