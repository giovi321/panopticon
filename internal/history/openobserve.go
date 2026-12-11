package history

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

// O2Map maps item keys to a PromQL query. Key is a glob over the item key
// (* matches any run, slashes included). In Query, {node} is the item's
// node id, {key} the item key, {match} the part of the key the first *
// matched and {stream} the configured stream.
type O2Map struct {
	Key   string
	Query string
}

// O2Config configures the OpenObserve source. Exactly one of Token (the
// value after "Basic " that OpenObserve shows for an API client) or User
// and Password is set; both are read from the environment.
type O2Config struct {
	URL      string
	Org      string
	Stream   string
	User     string
	Password string
	Token    string
	Step     time.Duration
	Timeout  time.Duration
	Map      []O2Map
}

// O2 reads metrics from OpenObserve through its PromQL-compatible
// query_range endpoint. OpenObserve holds the host metrics Fluent Bit ships
// (node_exporter names), not server-status keys, so an item is covered only
// when a map entry matches its key.
type O2 struct {
	c      O2Config
	base   *url.URL
	auth   string
	client *http.Client
}

func NewO2(c O2Config) (*O2, error) {
	u, err := url.Parse(strings.TrimRight(c.URL, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("history.openobserve.url %q: want http(s)://host:port", c.URL)
	}
	if c.Org == "" {
		c.Org = "default"
	}
	if c.Step <= 0 {
		c.Step = time.Minute
	}
	if c.Timeout <= 0 {
		c.Timeout = 15 * time.Second
	}
	o := &O2{c: c, base: u, client: &http.Client{Timeout: c.Timeout}}
	switch {
	case c.Token != "":
		o.auth = "Basic " + c.Token
	case c.User != "" && c.Password != "":
		o.auth = "Basic " + base64.StdEncoding.EncodeToString([]byte(c.User+":"+c.Password))
	default:
		return nil, errors.New("history.openobserve: set token_env, or user and password_env")
	}
	return o, nil
}

func (o *O2) Name() string { return SourceO2 }

// query returns the PromQL for an item, or "" when no map entry matches.
func (o *O2) query(it ItemRef) string {
	for _, m := range o.c.Map {
		match, ok := globMatch(m.Key, it.Key)
		if !ok {
			continue
		}
		return strings.NewReplacer("{node}", it.Node, "{key}", it.Key, "{match}", match, "{stream}", o.c.Stream).Replace(m.Query)
	}
	return ""
}

// redact removes the credentials from an error.
func (o *O2) redact(err error) error {
	msg := err.Error()
	for _, s := range []string{o.c.Token, o.c.Password, strings.TrimPrefix(o.auth, "Basic ")} {
		if s != "" {
			msg = strings.ReplaceAll(msg, s, "[secret]")
		}
	}
	return errors.New(msg)
}

func (o *O2) Fetch(ctx context.Context, items []ItemRef, from, to time.Time) (map[string]Series, map[string]string, error) {
	out := map[string]Series{}
	reasons := map[string]string{}
	step := o.c.Step
	// Stay under the 11 000 points a Prometheus range answer allows.
	if min := to.Sub(from) / 10000; step < min {
		step = min.Round(time.Second) + time.Second
	}
	for _, it := range items {
		q := o.query(it)
		if q == "" {
			reasons[it.ID] = "has no query mapped for this key"
			continue
		}
		pts, n, err := o.queryRange(ctx, q, from, to, step)
		if err != nil {
			return nil, nil, o.redact(err)
		}
		if len(pts) == 0 {
			reasons[it.ID] = "returned no data for its query"
			continue
		}
		s := Series{Ref: q, Points: pts, Hold: 2 * step}
		if n > 1 {
			s.Note = fmt.Sprintf("OpenObserve returned %d series; the first is used", n)
		}
		out[it.ID] = s
	}
	return out, reasons, nil
}

type promAnswer struct {
	Status string `json:"status"`
	Error  string `json:"error"`
	Data   struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Metric map[string]string `json:"metric"`
			Values [][2]any          `json:"values"`
		} `json:"result"`
	} `json:"data"`
}

func (o *O2) queryRange(ctx context.Context, q string, from, to time.Time, step time.Duration) ([]Point, int, error) {
	ctx, cancel := context.WithTimeout(ctx, o.c.Timeout)
	defer cancel()
	u := *o.base
	u.Path = path.Join(o.base.Path, "/api", o.c.Org, "/prometheus/api/v1/query_range")
	v := url.Values{}
	v.Set("query", q)
	v.Set("start", strconv.FormatInt(from.Unix(), 10))
	v.Set("end", strconv.FormatInt(to.Unix(), 10))
	v.Set("step", strconv.Itoa(int(step/time.Second))+"s")
	u.RawQuery = v.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", o.auth)
	req.Header.Set("Accept", "application/json")
	resp, err := o.client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("openobserve query_range: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		return nil, 0, fmt.Errorf("openobserve query_range answered %s: %s", resp.Status, strings.TrimSpace(string(b)))
	}
	var a promAnswer
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256<<20)).Decode(&a); err != nil {
		return nil, 0, fmt.Errorf("openobserve query_range: %w", err)
	}
	if a.Status != "success" {
		return nil, 0, fmt.Errorf("openobserve query_range: %s", a.Error)
	}
	if len(a.Data.Result) == 0 {
		return nil, 0, nil
	}
	sort.SliceStable(a.Data.Result, func(i, j int) bool {
		return fmt.Sprint(a.Data.Result[i].Metric) < fmt.Sprint(a.Data.Result[j].Metric)
	})
	var pts []Point
	for _, pair := range a.Data.Result[0].Values {
		ts, ok := pair[0].(float64)
		raw, ok2 := pair[1].(string)
		if !ok || !ok2 {
			continue
		}
		at := time.Unix(0, int64(ts*1e9)).UTC().Truncate(time.Second)
		_, num, _ := state.ParseValue(raw, state.KindNumber)
		if num != nil && (math.IsNaN(*num) || math.IsInf(*num, 0)) {
			num = nil
		}
		pts = append(pts, Point{At: at, Num: num})
	}
	return pts, len(a.Data.Result), nil
}

// globMatch matches s against a glob where * matches any run (slashes
// included) and ? one character. It returns what the first * matched.
func globMatch(pattern, s string) (string, bool) {
	var first string
	var rec func(p, s string, top bool) bool
	rec = func(p, s string, top bool) bool {
		for len(p) > 0 {
			switch p[0] {
			case '*':
				for i := len(s); i >= 0; i-- {
					if rec(p[1:], s[i:], false) {
						if top && first == "" {
							first = s[:i]
						}
						return true
					}
				}
				return false
			case '?':
				if s == "" {
					return false
				}
				p, s = p[1:], s[1:]
			default:
				if s == "" || p[0] != s[0] {
					return false
				}
				p, s = p[1:], s[1:]
			}
		}
		return s == ""
	}
	// Only the first * reports its match: walk literally up to it.
	i := strings.IndexByte(pattern, '*')
	if i < 0 {
		return "", rec(pattern, s, false)
	}
	if len(s) < i || !rec(pattern[:i], s[:i], false) {
		return "", false
	}
	return first, rec(pattern[i:], s[i:], true)
}
