package demo

import (
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/checks"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/probe"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

var checksNow = time.Date(2026, 12, 10, 10, 30, 15, 0, time.UTC)

// seededChecks is a service over a database seeded twice, as after a restart.
func seededChecks(t *testing.T) (*checks.Service, *store.Store) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, at := range []time.Time{checksNow.Add(-2 * time.Hour), checksNow} {
		start := time.Now()
		if err := SeedChecks(db, at); err != nil {
			t.Fatal(err)
		}
		t.Logf("seeded in %v", time.Since(start))
	}
	now := func() time.Time { return checksNow }
	svc := &checks.Service{Store: db, Source: NewCheckSource(), Now: now,
		Writer: checks.NewWriter(db, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), 0),
		State:  state.New(now, time.Hour)}
	if err := svc.LoadPauses(); err != nil {
		t.Fatal(err)
	}
	return svc, db
}

func TestSeedChecksStates(t *testing.T) {
	svc, db := seededChecks(t)
	got := map[string]string{}
	for _, r := range svc.List("", checksNow) {
		got[r.Ref] = r.State
		if len(r.Beats) != 60 {
			t.Errorf("%s: %d beats, want 60", r.Ref, len(r.Beats))
		}
	}
	want := map[string]string{"orion/web": "up", "pike/db": "up", "finch/tcp22": "down",
		"orion/cert-web": "paused", "heron/tcp22": "up",
		"gw/dns-photos": "up", "orion/telnet": "up"}
	if len(got) != len(want) {
		t.Fatalf("checks = %v, want %v", got, want)
	}
	for ref, st := range want {
		if got[ref] != st {
			t.Errorf("%s: state %q, want %q", ref, got[ref], st)
		}
	}

	failed := func(node, id string, since time.Duration) (n, total int) {
		rs, err := db.CheckResults(node, id, checksNow.Add(-since), time.Time{}, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rs {
			if !r.OK {
				n++
			}
		}
		return n, len(rs)
	}
	if n, _ := failed("orion", "web", time.Hour); n != 1 {
		t.Errorf("web: %d failed beats in the last hour, want 1", n)
	}
	if n, total := failed("finch", "tcp22", 20*time.Minute); n != total || total < 19 {
		t.Errorf("finch: %d of %d failed in the last 20 minutes, want all", n, total)
	}
	if _, total := failed("finch", "tcp22", 7*24*time.Hour); total < 7*24*60 {
		t.Errorf("finch: %d raw results over 7 days", total)
	}
	old, err := db.CheckResults("pike", "db", time.Time{}, checksNow.Add(-8*24*time.Hour), 0)
	if err != nil || len(old) != 0 {
		t.Errorf("raw results older than 8 days: %d, %v", len(old), err)
	}
	rollups, err := db.CheckRollups("pike", "db", time.Time{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rollups) == 0 || checksNow.Sub(rollups[0].Hour) < 399*24*time.Hour {
		t.Errorf("rollups do not reach back 400 days: %d", len(rollups))
	}

	pauses, err := db.CheckPauses()
	if err != nil {
		t.Fatal(err)
	}
	if len(pauses) != 1 || pauses[0].Check != "cert-web" || pauses[0].Note == "" || !pauses[0].Until.After(checksNow) {
		t.Errorf("pauses = %+v", pauses)
	}
}

func TestSeedChecksNewTypes(t *testing.T) {
	svc, _ := seededChecks(t)
	got := map[string]checks.Row{}
	for _, r := range svc.List("", checksNow) {
		got[r.Ref] = r
	}
	dns, ok := got["gw/dns-photos"]
	if !ok || dns.Type != "dns" || dns.Target != "photos.example.org" || dns.ExpectFailure || dns.State != "up" {
		t.Errorf("dns row = %+v, listed %v", dns, ok)
	}
	closed, ok := got["orion/telnet"]
	if !ok || closed.Type != "tcp" || closed.Target != "10.0.0.10:23" || !closed.ExpectFailure || closed.State != "up" || closed.Affects {
		t.Errorf("expect_failure row = %+v, listed %v", closed, ok)
	}
}

func TestSeedChecksQuietOnHeldNode(t *testing.T) {
	svc, _ := seededChecks(t)
	for _, r := range svc.List("", checksNow) {
		for _, b := range r.Beats {
			if r.Node == "heron" && b.S != "maint" {
				t.Fatalf("heron beat = %+v, want maint", b)
			}
			if r.Node != "heron" && b.S == "maint" {
				t.Fatalf("%s beat = %+v, not held", r.Ref, b)
			}
		}
	}
}

func TestSeedChecksRangesHaveData(t *testing.T) {
	svc, _ := seededChecks(t)
	for _, row := range svc.List("", checksNow) {
		for _, rng := range []string{"24h", "7d", "30d", "1y"} {
			d, err := svc.Detail(row.Ref, rng, checksNow)
			if err != nil {
				t.Fatal(err)
			}
			withData := 0
			for _, b := range d.Buckets {
				if b.Uptime.Ratio != nil && b.Avg != nil {
					withData++
				}
			}
			// A check paused three hours ago has no data in the newest buckets.
			if withData < len(d.Buckets)*9/10 {
				t.Errorf("%s %s: %d of %d buckets have data", row.Ref, rng, withData, len(d.Buckets))
			}
			if len(d.Changes) == 0 {
				t.Errorf("%s: no changes", row.Ref)
			}
		}
		if u := row.Uptime["1y"].Ratio; u == nil || *u >= 1 || *u < 0.99 {
			t.Errorf("%s: 1y uptime = %v, want a few down hours", row.Ref, u)
		}
	}
}

func TestDemoNamesOnlyInChecks(t *testing.T) {
	var m struct {
		Hosts map[string]struct {
			Address *string `json:"address"`
		} `json:"hosts"`
	}
	if err := json.Unmarshal(MapJSON, &m); err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	for name, h := range m.Hosts {
		known[name] = true
		if h.Address != nil {
			known[*h.Address] = true
		}
	}
	for _, c := range NewCheckSource().Checks() {
		host, _, err := net.SplitHostPort(c.Spec.Target)
		if u, uerr := url.Parse(c.Spec.Target); uerr == nil && u.Host != "" {
			host, err = u.Hostname(), nil
		}
		if c.Spec.Type == "dns" {
			host, err = c.Spec.Target, nil
		}
		if err != nil {
			t.Fatalf("%s: target %q: %v", c.Spec.Ref(), c.Spec.Target, err)
		}
		if !known[host] && host != "example.org" && !strings.HasSuffix(host, ".example.org") {
			t.Errorf("%s: target host %q is not an invented name", c.Spec.Ref(), host)
		}
		if _, ok := m.Hosts[c.Spec.Node]; !ok {
			t.Errorf("%s: node is not on the demo map", c.Spec.Ref())
		}
	}
}

func TestDemoCheckRun(t *testing.T) {
	ok := TestCheck(config.ProbeCheck{Type: "http", Target: "https://photos.example.org/"})
	if !ok.OK || ok.Detail == nil || ok.Detail.Status != 200 {
		t.Errorf("http = %+v", ok)
	}
	cert := TestCheck(config.ProbeCheck{Type: "tls", Target: "photos.example.org:443"})
	if !cert.OK || cert.CertDays == nil || cert.Detail == nil || cert.Detail.Subject == "" {
		t.Errorf("tls = %+v", cert)
	}
	// A seeded check that is not down answers, as the list shows it.
	for _, target := range []string{"10.0.0.11:5432", "10.0.0.50:22"} {
		if got := TestCheck(config.ProbeCheck{Type: "tcp", Target: target}); !got.OK || got.Err != "" {
			t.Errorf("%s = %+v, want ok", target, got)
		}
	}
	dns := TestCheck(config.ProbeCheck{Type: "dns", Target: "photos.example.org", Expect: []string{"10.0.0.10"}})
	if !dns.OK || dns.Detail == nil || len(dns.Detail.Answers) != 1 || dns.Detail.Answers[0] != "10.0.0.10" {
		t.Errorf("dns = %+v", dns)
	}
	// The check that must not answer reads healthy: its target refuses.
	closed := probe.Healthy(TestCheck(config.ProbeCheck{Type: "tcp", Target: "10.0.0.10:23"}), true)
	if !closed.OK || closed.Err != "" || closed.Raw == nil || closed.Raw.OK {
		t.Errorf("must not answer = %+v", closed)
	}
	// A target that cannot be read says nothing about the far end.
	for _, c := range []config.ProbeCheck{{Type: "tcp", Target: "no-port"}, {Type: "http", Target: "no-url"}, {Type: "dns"}} {
		if got := TestCheck(c); got.OK || got.Class != probe.CannotTell {
			t.Errorf("%s %q = %+v, want cannot tell", c.Type, c.Target, got)
		}
	}
	// The down check and targets nobody knows refuse.
	for _, target := range []string{"10.0.0.41:22", "10.0.0.99:22", "example.org.invalid:22"} {
		bad := TestCheck(config.ProbeCheck{Type: "tcp", Target: target})
		if bad.OK || bad.Err != "connection refused" || bad.Detail == nil {
			t.Errorf("%s = %+v", target, bad)
		}
	}
}
