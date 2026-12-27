package checks

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/store"
)

func openStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func result(at time.Time, ok bool) store.CheckResult {
	return store.CheckResult{Node: "host1", Check: "web", At: at, OK: ok, LatencyMS: 10}
}

func TestUptimeNoDataIsNil(t *testing.T) {
	quiet := result(t0, true)
	quiet.Quiet = true
	for name, u := range map[string]Uptime{
		"no rows":   UptimeOf(nil, nil),
		"all quiet": UptimeOf([]store.CheckRollup{{Total: 3, Maint: 3}}, []store.CheckResult{quiet}),
	} {
		if u.Ratio != nil || u.Counted != 0 {
			t.Errorf("%s: %+v, want no data", name, u)
		}
	}
}

func TestUptimeLeavesOutQuiet(t *testing.T) {
	quiet := result(t0, false)
	quiet.Quiet = true
	u := UptimeOf([]store.CheckRollup{{Total: 10, OK: 8, Maint: 2}}, []store.CheckResult{quiet})
	if u.Ratio == nil || *u.Ratio != 1 || u.Counted != 8 {
		t.Errorf("%+v, want ratio 1 of 8", u)
	}
}

func TestUptimeAcrossHourBoundary(t *testing.T) {
	db := openStore(t)
	now := t0.Add(2*time.Hour + 30*time.Minute)
	if err := db.AppendCheckResults([]store.CheckResult{
		result(t0.Add(10*time.Minute), true), result(t0.Add(70*time.Minute), false),
		result(t0.Add(130*time.Minute), true), result(now, true),
	}, nil); err != nil {
		t.Fatal(err)
	}
	s := newService(t, db, check("host1", "web", "up"))
	rows := s.List("", now)
	for _, rng := range []string{"24h", "30d", "1y"} {
		u := rows[0].Uptime[rng]
		if u.Counted != 4 || u.Ratio == nil || *u.Ratio != 0.75 {
			t.Errorf("%s: %+v, want 0.75 of 4", rng, u)
		}
	}
}

func beatStates(bs []Beat) string {
	var out []string
	for _, b := range bs {
		out = append(out, b.S)
	}
	return strings.Join(out, ",")
}

func TestBeatsOfGapsPausesAndMaint(t *testing.T) {
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	quiet := result(at(300), true)
	quiet.Quiet = true
	rs := []store.CheckResult{result(at(0), true), result(at(60), true), quiet}
	cs := []store.CheckChange{{At: at(360), State: "paused"}} // newest first, as stored
	if got := beatStates(BeatsOf(rs, cs, time.Minute, 60)); got != "up,up,unknown,maint,paused" {
		t.Errorf("beats %s", got)
	}
	if got := beatStates(BeatsOf(rs, cs, time.Minute, 2)); got != "maint,paused" {
		t.Errorf("newest two %s", got)
	}

	// A pause explains the gap it spans, and counts once however often it
	// was renewed.
	rs = []store.CheckResult{result(at(0), true), result(at(600), false)}
	cs = []store.CheckChange{{At: at(400), State: "resumed"}, {At: at(100), State: "paused"}, {At: at(30), State: "paused"}}
	bs := BeatsOf(rs, cs, time.Minute, 60)
	if got := beatStates(bs); got != "up,paused,down" {
		t.Errorf("beats %s", got)
	}
	if !bs[1].T.Equal(at(30)) || bs[1].LatencyMS != nil {
		t.Errorf("paused beat %+v", bs[1])
	}
}
