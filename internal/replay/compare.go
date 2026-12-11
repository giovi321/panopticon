package replay

import (
	"encoding/csv"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
)

// Alert is one message n8n sent, from a CSV export: time, host, text.
type Alert struct {
	Line int       `json:"line"`
	Time time.Time `json:"time"`
	Host string    `json:"host"`
	Text string    `json:"text"`
}

// Recovery reports whether the alert announces a recovery rather than a
// issue.
func (a Alert) Recovery() bool { return strings.Contains(strings.ToLower(a.Text), "recovered") }

var timeLayouts = []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02 15:04"}

func parseAlertTime(s string, loc *time.Location) (time.Time, error) {
	s = strings.TrimSpace(s)
	for _, l := range timeLayouts {
		if l == time.RFC3339 {
			if t, err := time.Parse(l, s); err == nil {
				return t.UTC(), nil
			}
			continue
		}
		if t, err := time.ParseInLocation(l, s, loc); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("time %q: use RFC 3339 or YYYY-MM-DD HH:MM:SS", s)
}

// ReadAlerts reads a CSV of n8n alerts with the columns time, host, text. A
// header row is optional. Times without a zone are read in loc (UTC if nil).
func ReadAlerts(r io.Reader, loc *time.Location) ([]Alert, error) {
	if loc == nil {
		loc = time.UTC
	}
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true
	rows, err := cr.ReadAll()
	if err != nil {
		return nil, err
	}
	var out []Alert
	for i, row := range rows {
		if len(row) == 0 || (len(row) == 1 && strings.TrimSpace(row[0]) == "") {
			continue
		}
		if i == 0 && strings.EqualFold(strings.TrimSpace(row[0]), "time") {
			continue
		}
		if len(row) < 3 {
			return nil, fmt.Errorf("line %d: want time, host, text", i+1)
		}
		t, err := parseAlertTime(row[0], loc)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		out = append(out, Alert{Line: i + 1, Time: t, Host: strings.ToLower(strings.TrimSpace(row[1])),
			Text: strings.TrimSpace(strings.Join(row[2:], ","))})
	}
	return out, nil
}

// Match pairs an n8n alert with the replay issue that explains it.
type Match struct {
	Alert Alert         `json:"alert"`
	Issue int64         `json:"issue"`
	How   string        `json:"how"` // opened, folded, recovered
	Delta time.Duration `json:"deltaNs"`
}

// Comparison is the outcome: every n8n alert matched or missed, and the
// replay issues no alert matched.
type Comparison struct {
	Tolerance time.Duration `json:"toleranceNs"`
	Matches   []Match       `json:"matches"`
	Misses    []Alert       `json:"misses"`
	Extras    []Issue       `json:"extras"`
}

func abs(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// Compare matches each n8n alert to a replay issue on the same host
// within the tolerance: an alert to the issue's opening (or the time the
// host was folded into it), a recovery alert to the issue's close. The
// nearest in time wins.
func Compare(ps []Issue, alerts []Alert, tol time.Duration) Comparison {
	c := Comparison{Tolerance: tol, Matches: []Match{}, Misses: []Alert{}, Extras: []Issue{}}
	used := map[int64]bool{}
	for _, a := range alerts {
		var best Match
		found := false
		consider := func(p Issue, at time.Time, how string) {
			if at.IsZero() {
				return
			}
			d := at.Sub(a.Time)
			if abs(d) > tol {
				return
			}
			if !found || abs(d) < abs(best.Delta) {
				best, found = Match{Alert: a, Issue: p.ID, How: how, Delta: d}, true
			}
		}
		for _, p := range ps {
			if a.Recovery() {
				if hostIs(a.Host, p.Node) || folded(a.Host, p) {
					consider(p, p.Resolved, "recovered")
				}
				continue
			}
			if hostIs(a.Host, p.Node) {
				consider(p, p.Opened, "opened")
			}
			for _, f := range p.Folds {
				if hostIs(a.Host, f.Node) || hostIs(a.Host, f.Name) {
					consider(p, f.At, "folded")
				}
			}
		}
		if !found {
			c.Misses = append(c.Misses, a)
			continue
		}
		used[best.Issue] = true
		c.Matches = append(c.Matches, best)
	}
	for _, p := range ps {
		if !used[p.ID] {
			c.Extras = append(c.Extras, p)
		}
	}
	sort.SliceStable(c.Matches, func(i, j int) bool { return c.Matches[i].Alert.Time.Before(c.Matches[j].Alert.Time) })
	return c
}

func hostIs(host, node string) bool { return host != "" && strings.EqualFold(host, node) }

func folded(host string, p Issue) bool {
	for _, f := range p.Folds {
		if hostIs(host, f.Node) || hostIs(host, f.Name) {
			return true
		}
	}
	return false
}

// Text writes the comparison for a person.
func (c Comparison) Text(w io.Writer, loc *time.Location) {
	if loc == nil {
		loc = time.UTC
	}
	f := func(t time.Time) string { return t.In(loc).Format("2006-01-02 15:04:05") }
	fmt.Fprintf(w, "%d matched, %d missed by Panopticon, %d Panopticon issues without an n8n alert (tolerance %s)\n",
		len(c.Matches), len(c.Misses), len(c.Extras), c.Tolerance)
	if len(c.Matches) > 0 {
		fmt.Fprintln(w, "\nMatched:")
		for _, m := range c.Matches {
			fmt.Fprintf(w, "  %s %s %q -> %s %s, %+ds\n", f(m.Alert.Time), m.Alert.Host, m.Alert.Text, engine.LocalRef(m.Issue), m.How, int(m.Delta.Seconds()))
		}
	}
	if len(c.Misses) > 0 {
		fmt.Fprintln(w, "\nMissed (n8n alert, no Panopticon issue):")
		for _, a := range c.Misses {
			fmt.Fprintf(w, "  %s %s %q (line %d)\n", f(a.Time), a.Host, a.Text, a.Line)
		}
	}
	if len(c.Extras) > 0 {
		fmt.Fprintln(w, "\nPanopticon only (explain each):")
		for _, p := range c.Extras {
			fmt.Fprintf(w, "  %s %s %s: %s\n", engine.LocalRef(p.ID), f(p.Opened), p.Node, p.Title)
		}
	}
}
