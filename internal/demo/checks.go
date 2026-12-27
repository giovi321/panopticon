package demo

import (
	"errors"
	"maps"
	"math"
	"net"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/checks"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/probe"
	"github.com/giovi321/panopticon/internal/store"
)

// CheckSource stands in for the probe scheduler in -demo, which runs no
// probes: a fixed set of checks on demo map nodes. Their results come from
// SeedChecks.
type CheckSource struct {
	mu     sync.Mutex
	paused map[string]bool
}

// NewCheckSource returns the source with nothing paused.
func NewCheckSource() *CheckSource { return &CheckSource{} }

// Checks lists the demo checks by node and id.
func (s *CheckSource) Checks() []probe.CheckStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []probe.CheckStatus
	for _, c := range demoChecks() {
		st := probe.CheckStatus{Spec: c.spec, State: "up"}
		if c.down() {
			st.State = "down"
		}
		if s.paused[c.spec.Ref()] {
			st.State, st.Paused = "paused", true
		}
		out = append(out, st)
	}
	return out
}

// SetPaused replaces the set of paused checks, keyed node/id.
func (s *CheckSource) SetPaused(refs map[string]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paused = maps.Clone(refs)
}

// demoOutage is a time a check failed: it starts ago before now and lasts
// length, or until now when length is 0.
type demoOutage struct {
	ago, length time.Duration
}

type demoCheck struct {
	spec    probe.Spec
	latency float64 // ms
	err     string  // of a failed result
	outages []demoOutage
}

func (c demoCheck) down() bool {
	for _, o := range c.outages {
		if o.length == 0 {
			return true
		}
	}
	return false
}

const demoDay = 24 * time.Hour

func demoChecks() []demoCheck {
	spec := func(node, id, target string) probe.Spec {
		return probe.Spec{Node: node, ID: id, Target: target, Interval: time.Minute, Timeout: 5 * time.Second, DownAfter: 2, BackAfter: 2}
	}
	heron := spec("heron", "tcp22", "10.0.0.50:22")
	heron.Type, heron.Affects, heron.FromMap = "tcp", true, true
	finch := spec("finch", "tcp22", "10.0.0.41:22")
	finch.Type, finch.Affects, finch.FromMap = "tcp", true, true
	cert := spec("orion", "cert-web", "photos.example.org:443")
	cert.Type = "tls"
	web := spec("orion", "web", "https://photos.example.org/")
	web.Type, web.ExpectStatus = "http", 200
	db := spec("pike", "db", "10.0.0.11:5432")
	db.Type, db.Affects = "tcp", true
	dns := spec("gw", "dns-photos", "photos.example.org")
	dns.Type, dns.Record, dns.Expect = "dns", "A", []string{"10.0.0.10"}
	telnet := spec("orion", "telnet", "10.0.0.10:23")
	telnet.Type, telnet.ExpectFailure = "tcp", true
	const refused = "connect: connection refused"
	return []demoCheck{
		{spec: heron, latency: 0.8, err: refused, outages: []demoOutage{{60 * demoDay, time.Hour}}},
		{spec: finch, latency: 0.6, err: refused, outages: []demoOutage{
			{19 * time.Minute, 0}, {15 * demoDay, time.Hour}, {300 * demoDay, 2 * time.Hour}}},
		{spec: cert, latency: 38, err: "certificate has expired", outages: []demoOutage{{120 * demoDay, time.Hour}}},
		{spec: web, latency: 84, err: "status 502, expected 200", outages: []demoOutage{
			{23 * time.Minute, time.Minute}, {40 * demoDay, 2 * time.Hour}, {200 * demoDay, time.Hour}}},
		{spec: db, latency: 1.4, err: refused, outages: []demoOutage{
			{3 * demoDay, 10 * time.Minute}, {90 * demoDay, 3 * time.Hour}}},
		{spec: dns, latency: 3.2, err: "no such name", outages: []demoOutage{{30 * demoDay, time.Hour}}},
		{spec: telnet, latency: 0.7, err: "answered: connection opened", outages: []demoOutage{{70 * demoDay, time.Hour}}},
	}
}

// checkSeeder is what SeedChecks needs beyond checks.ResultStore: it removes
// the rows of an earlier start and writes the old hours without raw results.
type checkSeeder interface {
	DeleteCheck(node, check string) error
	PutCheckRollups([]store.CheckRollup) error
}

// SeedChecks gives the demo checks 7 days of results at their interval, 400
// days of hourly rollups and the state changes that go with them, replaced at
// each start. orion/cert-web is paused until tomorrow, and the results of
// heron since SeedHolds put it on hold are quiet. Call it before the check
// results writer is built.
func SeedChecks(db checks.ResultStore, now time.Time) error {
	seeder, ok := db.(checkSeeder)
	if !ok {
		return errors.New("the store cannot take demo checks")
	}
	end := now.UTC().Truncate(time.Minute)
	rawFrom := end.Add(-7 * demoDay).Truncate(time.Hour)
	first := end.Add(-400 * demoDay).Truncate(time.Hour)
	const batch = 10000
	var results []store.CheckResult
	var rollups []store.CheckRollup
	var changes []store.CheckChange
	flush := func() error {
		err := db.AppendCheckResults(results, changes)
		results, changes = results[:0], changes[:0]
		return err
	}
	for i, c := range demoChecks() {
		node, id := c.spec.Node, c.spec.ID
		if err := seeder.DeleteCheck(node, id); err != nil {
			return err
		}
		if _, err := db.DeleteCheckPause(node, id); err != nil {
			return err
		}
		stop := end // the last result
		var quietFrom time.Time
		switch {
		case id == "cert-web":
			pausedAt := end.Add(-time.Hour)
			stop = pausedAt.Add(-time.Minute)
			if err := db.PutCheckPause(store.CheckPause{Node: node, Check: id, Until: end.Add(demoDay).Truncate(time.Hour),
				Note: "New certificate is due tomorrow", SetBy: "alex", Source: "web", SetAt: pausedAt}); err != nil {
				return err
			}
			changes = append(changes, store.CheckChange{Node: node, Check: id, At: pausedAt, State: "paused"})
		case node == "heron":
			quietFrom = end.Add(-2 * time.Hour) // the start of the hold
		}

		change := func(at time.Time, st, err string) {
			changes = append(changes, store.CheckChange{Node: node, Check: id, At: at, State: st, Err: err})
		}
		change(first, "up", "")
		for _, o := range c.outages {
			// Down at the second failed result; one failure changes nothing.
			if o.length == time.Minute {
				continue
			}
			from := end.Add(-o.ago)
			change(from.Add(time.Minute), "down", c.err)
			if o.length != 0 {
				change(from.Add(o.length+time.Minute), "up", "")
			}
		}
		// failed is how long an outage covers [from, to).
		failed := func(from, to time.Time) time.Duration {
			var d time.Duration
			for _, o := range c.outages {
				a, b := end.Add(-o.ago), to
				if o.length != 0 {
					b = a.Add(o.length)
				}
				if a.Before(from) {
					a = from
				}
				if b.After(to) {
					b = to
				}
				d += max(0, b.Sub(a))
			}
			return d
		}
		latency := func(at time.Time) float64 {
			v := c.latency * (1 + 0.15*wobble(at, float64(i*7+1)) + 0.1*dayCurve(at))
			return math.Round(v*100) / 100
		}

		for at := rawFrom; !at.After(stop); at = at.Add(time.Minute) {
			r := store.CheckResult{Node: node, Check: id, At: at, OK: true, LatencyMS: latency(at),
				Quiet: !quietFrom.IsZero() && !at.Before(quietFrom)}
			if failed(at, at.Add(time.Minute)) > 0 {
				r.OK, r.Err = false, c.err
			}
			results = append(results, r)
			if len(results) >= batch {
				if err := flush(); err != nil {
					return err
				}
			}
		}
		for hour := first; hour.Before(rawFrom); hour = hour.Add(time.Hour) {
			avg := latency(hour)
			rollups = append(rollups, store.CheckRollup{Node: node, Check: id, Hour: hour, Total: 60,
				OK: 60 - int(failed(hour, hour.Add(time.Hour))/time.Minute), LatMin: avg * 0.8, LatSum: avg * 60, LatMax: avg * 1.6})
		}
	}
	if err := flush(); err != nil {
		return err
	}
	return seeder.PutCheckRollups(rollups)
}

// TestCheck is one run of a check in -demo, which dials nothing: the target of
// a seeded check that is not down answers, and so does one under example.org
// that no seeded check has; every other one refuses the connection. A seeded
// check that must not answer has a target that refuses while it is up.
func TestCheck(c config.ProbeCheck) probe.Result {
	host, _, err := net.SplitHostPort(c.Target)
	if c.Type == "dns" {
		host = c.Target
	}
	if c.Type == "http" {
		var u *url.URL
		if u, err = url.Parse(c.Target); err == nil {
			host = u.Hostname()
		}
	}
	answers := host == "example.org" || strings.HasSuffix(host, ".example.org")
	for _, d := range demoChecks() {
		if d.spec.Target == c.Target {
			answers = d.down() == d.spec.ExpectFailure
		}
	}
	// A dns target is a name or an address, with no port to split off.
	if c.Type == "dns" {
		err = nil
	}
	if err != nil || host == "" {
		return probe.Result{Err: "invalid target", Class: probe.CannotTell, Latency: 2 * time.Millisecond, Detail: &probe.Detail{}}
	}
	if !answers {
		msg := "connection refused"
		if c.Type == "dns" {
			msg = "no such name"
		}
		return probe.Result{Err: msg, Class: probe.NoAnswer, Latency: 2 * time.Millisecond, Detail: &probe.Detail{}}
	}
	r := probe.Result{OK: true, Class: probe.Answered, Latency: 42 * time.Millisecond, Detail: &probe.Detail{}}
	switch c.Type {
	case "dns":
		r.Detail.Answers = []string{"10.0.0.10"}
		if len(c.Expect) > 0 {
			r.Detail.Answers = slices.Clone(c.Expect)
		}
	case "http":
		r.Detail.Status = c.ExpectStatus
		if r.Detail.Status == 0 {
			r.Detail.Status = 200
		}
		r.Detail.Body = "<!doctype html><title>Sample page</title>"
	case "tls":
		days := 61.0
		r.CertDays = &days
		r.Detail.Subject, r.Detail.Issuer = "CN="+host, "CN=Sample CA"
		r.Detail.NotAfter = time.Now().UTC().Add(61 * demoDay).Truncate(time.Second)
	}
	return r
}
