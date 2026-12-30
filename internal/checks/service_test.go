package checks

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/probe"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

type source []probe.CheckStatus

func (s source) Checks() []probe.CheckStatus { return s }
func (source) SetPaused(map[string]bool)     {}

func check(node, id, st string) probe.CheckStatus {
	return probe.CheckStatus{State: st, Paused: st == "paused", Spec: probe.Spec{
		Node: node, ID: id, Type: "tcp", Target: node + ".example.org:22", Interval: time.Minute,
		Timeout: time.Second, DownAfter: 2, BackAfter: 2, Affects: true}}
}

func defaults() config.ProbeDefaults {
	return config.ProbeDefaults{Interval: config.Duration{Duration: time.Minute},
		Timeout: config.Duration{Duration: 5 * time.Second}, DownAfter: 2, BackAfter: 2}
}

func newService(t *testing.T, st ResultStore, checks ...probe.CheckStatus) *Service {
	t.Helper()
	nodes := state.New(func() time.Time { return t0 }, time.Hour)
	nodes.PutNode(state.Node{ID: "host1", Name: "First host"})
	return &Service{Store: st, Source: source(checks), Writer: NewWriter(st, nil, testLog(), 0),
		State: nodes, Defaults: defaults, Now: func() time.Time { return t0 }}
}

func TestListSortsDownUnknownUpPaused(t *testing.T) {
	s := newService(t, openStore(t),
		check("host1", "a", "paused"), check("host1", "b", "up"), check("host2", "a", "down"),
		check("host1", "d", "down"), check("host1", "c", "down"), check("host1", "e", "unknown"))
	var got []string
	for _, r := range s.List("", t0) {
		got = append(got, r.Ref)
	}
	want := "host1/c host1/d host2/a host1/e host1/b host1/a"
	if strings.Join(got, " ") != want {
		t.Errorf("order %v, want %s", got, want)
	}
}

func TestListRow(t *testing.T) {
	db := openStore(t)
	if err := db.AppendCheckResults([]store.CheckResult{result(t0.Add(-time.Minute), true)}, nil); err != nil {
		t.Fatal(err)
	}
	if err := db.PutCheckPause(store.CheckPause{Node: "host1", Check: "web", Note: "swap", SetBy: "admin", SetAt: t0}); err != nil {
		t.Fatal(err)
	}
	s := newService(t, db, check("host1", "web", "paused"))
	s.Rules = func(node, key string, affects bool) (string, string) {
		if node != "host1" || key != "probe/web/up" || !affects {
			t.Errorf("rules asked for %s %s %v", node, key, affects)
		}
		return "item", "Check down"
	}
	r := s.List("", t0)[0]
	if r.Node != "host1" || r.NodeName != "First host" || r.ID != "web" || r.Type != "tcp" || r.Origin != "config" ||
		r.Target != "host1.example.org:22" || r.State != "paused" || !r.Affects || r.Rule != "item" || r.RuleName != "Check down" {
		t.Errorf("row %+v", r)
	}
	if r.Paused == nil || r.Paused.Note != "swap" {
		t.Errorf("pause %+v", r.Paused)
	}
	if r.Last == nil || r.Last.S != "up" || *r.Last.LatencyMS != 10 || len(r.Beats) != 1 {
		t.Errorf("last %+v, beats %+v", r.Last, r.Beats)
	}
}

func TestListMapChecksHaveOriginMap(t *testing.T) {
	c := check("host2", "tcp22", "up")
	c.Spec.FromMap = true
	r := newService(t, openStore(t), c).List("", t0)[0]
	if r.Origin != "map" || r.NodeName != "host2" || r.Rule != "none" || r.Beats == nil || r.Last != nil {
		t.Errorf("row %+v", r)
	}
}

// broken fails every read of the changes, and records the nodes it was asked for.
type broken struct {
	*store.Store
	asked *[]string
}

func (b broken) CheckChanges(node, _ string, _ time.Time, _ int) ([]store.CheckChange, error) {
	*b.asked = append(*b.asked, node)
	return nil, errors.New("disk I/O error")
}

func TestListRowOnReadErrorHasEveryUptime(t *testing.T) {
	var asked []string
	r := newService(t, broken{openStore(t), &asked}, check("host1", "web", "up")).List("", t0)[0]
	for _, k := range []string{"24h", "30d", "1y"} {
		if u, ok := r.Uptime[k]; !ok || u.Ratio != nil || u.Counted != 0 {
			t.Errorf("uptime %s = %+v, present %v", k, u, ok)
		}
	}
	if r.Beats == nil {
		t.Error("beats are nil")
	}
}

func TestListOfANodeReadsOnlyItsChecks(t *testing.T) {
	var asked []string
	s := newService(t, broken{openStore(t), &asked}, check("host1", "web", "up"), check("host2", "web", "up"))
	rows := s.List("host2", t0)
	if len(rows) != 1 || rows[0].Ref != "host2/web" || strings.Join(asked, " ") != "host2" {
		t.Errorf("rows %+v, read %v", rows, asked)
	}
}

func TestListRuleOnAnotherItemOfTheCheck(t *testing.T) {
	for _, typ := range []string{"tls", "tcp"} {
		want := map[string]string{"tls": "item", "tcp": "none"}[typ]
		c := check("host1", "web", "up")
		if typ == "tls" {
			c.Spec.Type = "tls"
		}
		s := newService(t, openStore(t), c)
		s.Rules = func(_, key string, _ bool) (string, string) {
			if key == "probe/web/cert_days" {
				return "item", "Certificate expires"
			}
			return "none", ""
		}
		if r := s.List("", t0)[0]; r.Rule != want {
			t.Errorf("%s: rule %q %q, want %q", typ, r.Rule, r.RuleName, want)
		}
	}
}

func TestListRuleOnTheJSONValue(t *testing.T) {
	for _, path := range []string{"queue.length", ""} {
		want := map[string]string{"queue.length": "item", "": "none"}[path]
		c := check("host1", "web", "up")
		c.Spec.Type, c.Spec.JSONPath = "http", path
		s := newService(t, openStore(t), c)
		s.Rules = func(_, key string, _ bool) (string, string) {
			if key == "probe/web/json_value" {
				return "item", "Queue too long"
			}
			return "none", ""
		}
		if r := s.List("", t0)[0]; r.Rule != want {
			t.Errorf("path %q: rule %q %q, want %q", path, r.Rule, r.RuleName, want)
		}
	}
}

func TestDetailRejectsUnknownRange(t *testing.T) {
	s := newService(t, openStore(t), check("host1", "web", "up"))
	if _, err := s.Detail("host1/web", "2d", t0); !errors.Is(err, ErrInvalid) {
		t.Errorf("err %v, want ErrInvalid", err)
	}
	if _, err := s.Detail("host1/nope", "24h", t0); !errors.Is(err, ErrNotFound) {
		t.Errorf("err %v, want ErrNotFound", err)
	}
}

func TestDetailBucketsAtMost168(t *testing.T) {
	db := openStore(t)
	rs := []store.CheckResult{result(t0.Add(-300*24*time.Hour), false), result(t0.Add(-time.Second), true), result(t0, true)}
	rs[2].LatencyMS = 30
	if err := db.AppendCheckResults(rs, nil); err != nil {
		t.Fatal(err)
	}
	s := newService(t, db, check("host1", "web", "up"))
	now := t0.Add(17 * time.Second)
	for rng, counted := range map[string]int{"24h": 2, "7d": 2, "30d": 2, "1y": 3} {
		d, err := s.Detail("host1/web", rng, now)
		if err != nil {
			t.Fatal(err)
		}
		if d.Range != rng || len(d.Buckets) > 168 || len(d.Buckets) < 100 {
			t.Fatalf("%s: %d buckets", rng, len(d.Buckets))
		}
		sum := 0
		var min, max float64 = 1000, 0
		for _, b := range d.Buckets {
			sum += b.Uptime.Counted
			if (b.Avg == nil) != (b.Uptime.Counted == 0) {
				t.Errorf("%s: bucket %+v", rng, b)
			}
			if b.Avg != nil {
				if *b.Min < min {
					min = *b.Min
				}
				if *b.Max > max {
					max = *b.Max
				}
			}
		}
		if sum != counted || min != 10 || max != 30 {
			t.Errorf("%s: counted %d (want %d), latency %v to %v", rng, sum, counted, min, max)
		}
	}
}

func TestDetailNewestChanges(t *testing.T) {
	db := openStore(t)
	var cs []store.CheckChange
	for i := range 25 {
		cs = append(cs, store.CheckChange{Node: "host1", Check: "web", At: t0.Add(time.Duration(i-30) * time.Minute), State: "down"})
	}
	if err := db.AppendCheckResults(nil, cs); err != nil {
		t.Fatal(err)
	}
	d, err := newService(t, db, check("host1", "web", "up")).Detail("host1/web", "24h", t0)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Changes) != 20 || !d.Changes[0].At.Equal(cs[24].At) {
		t.Errorf("%d changes", len(d.Changes))
	}
}

// A page ends on a whole second, so that paging by time skips nothing.
func TestChangesKeepsASecondTogether(t *testing.T) {
	db := openStore(t)
	c := func(sec int, st string) store.CheckChange {
		return store.CheckChange{Node: "host1", Check: "web", At: t0.Add(time.Duration(sec) * time.Second), State: st}
	}
	all := []store.CheckChange{c(1, "up"), c(2, "down"), c(2, "paused"), c(2, "resumed"), c(3, "up")}
	if err := db.AppendCheckResults(nil, all); err != nil {
		t.Fatal(err)
	}
	s := newService(t, db, check("host1", "web", "up"))
	page, err := s.Changes("host1/web", time.Time{}, 2)
	if err != nil || len(page) != 4 {
		t.Fatalf("first page %+v, %v", page, err)
	}
	rest, err := s.Changes("host1/web", page[len(page)-1].At, 2)
	if err != nil || len(rest) != 1 || !rest[0].At.Equal(all[0].At) {
		t.Errorf("second page %+v, %v", rest, err)
	}
}

func TestChangesLimitCappedAt50(t *testing.T) {
	db := openStore(t)
	var cs []store.CheckChange
	for i := range 60 {
		cs = append(cs, store.CheckChange{Node: "host1", Check: "web", At: t0.Add(time.Duration(i) * time.Second), State: "up"})
	}
	if err := db.AppendCheckResults(nil, cs); err != nil {
		t.Fatal(err)
	}
	s := newService(t, db, check("host1", "web", "up"))
	for _, limit := range []int{0, 500} {
		got, err := s.Changes("host1/web", time.Time{}, limit)
		if err != nil || len(got) != 50 {
			t.Errorf("limit %d: %d changes, %v", limit, len(got), err)
		}
	}
}

func TestBeatsSpanAndCap(t *testing.T) {
	db := openStore(t)
	var rs []store.CheckResult
	for i := range 2100 {
		rs = append(rs, result(t0.Add(time.Duration(i)*time.Minute), true))
	}
	if err := db.AppendCheckResults(rs, []store.CheckChange{{Node: "host1", Check: "web", At: t0, State: "paused"}}); err != nil {
		t.Fatal(err)
	}
	s := newService(t, db, check("host1", "web", "up"))
	got, err := s.Beats("host1/web", time.Time{}, time.Time{})
	if err != nil || len(got) != 2000 || !got[1999].T.Equal(rs[2099].At) {
		t.Errorf("%d beats, %v", len(got), err)
	}
	got, err = s.Beats("host1/web", rs[10].At, rs[12].At)
	if err != nil || beatStates(got) != "up,up" {
		t.Errorf("span %s, %v", beatStates(got), err)
	}
}

func TestCheckTestWritesNothing(t *testing.T) {
	spy := &spyStore{}
	s := newService(t, spy)
	s.State.TakeDirty()
	days := 12.0
	var ran config.ProbeCheck
	s.Run = func(_ context.Context, c config.ProbeCheck) probe.Result {
		ran = c
		return probe.Result{OK: true, Latency: 2500 * time.Microsecond, CertDays: &days, Detail: &probe.Detail{Status: 200}}
	}
	got, err := s.Test(context.Background(), "admin", config.ProbeCheck{ID: "web", Node: "host1", Type: "tcp", Target: "files.example.org"})
	if err != nil {
		t.Fatal(err)
	}
	if !got.OK || got.LatencyMS != 2.5 || *got.CertDays != 12 || got.Detail.Status != 200 {
		t.Errorf("result %+v", got)
	}
	if ran.Target != "files.example.org:22" || ran.Timeout.Duration != 5*time.Second {
		t.Errorf("ran %+v, want the defaults applied", ran)
	}
	s.Writer.flush()
	if spy.appends != 0 || len(s.Writer.Recent("host1/web")) != 0 {
		t.Error("a test run was stored")
	}
	if _, items := s.State.TakeDirty(); len(items) != 0 || len(s.State.Items("")) != 0 {
		t.Error("a test run left an item")
	}
}

func TestCheckTestRateLimit(t *testing.T) {
	s := newService(t, &spyStore{})
	now := t0
	s.Now = func() time.Time { return now }
	s.Run = func(context.Context, config.ProbeCheck) probe.Result { return probe.Result{OK: true} }
	draft := config.ProbeCheck{ID: "web", Node: "host1", Type: "tcp", Target: "files.example.org"}
	run := func(who string) error {
		_, err := s.Test(context.Background(), who, draft)
		return err
	}
	for i := range 10 {
		if err := run("admin"); err != nil {
			t.Fatalf("test %d: %v", i, err)
		}
		now = now.Add(time.Second)
	}
	if err := run("admin"); !errors.Is(err, ErrRateLimited) {
		t.Errorf("11th: %v, want ErrRateLimited", err)
	}
	if err := run("other"); err != nil {
		t.Errorf("another user: %v", err)
	}
	now = t0.Add(time.Minute)
	if err := run("admin"); err != nil {
		t.Errorf("a minute after the first: %v", err)
	}

	now = t0.Add(time.Hour)
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan error)
	s.Run = func(context.Context, config.ProbeCheck) probe.Result {
		close(entered)
		<-release
		return probe.Result{OK: true}
	}
	go func() { done <- run("admin") }()
	<-entered
	if err := run("admin"); !errors.Is(err, ErrBusy) {
		t.Errorf("concurrent: %v, want ErrBusy", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Error(err)
	}
}

func TestCheckTestInvalidDraft(t *testing.T) {
	s := newService(t, &spyStore{})
	_, err := s.Test(context.Background(), "admin", config.ProbeCheck{ID: "web", Node: "host1", Type: "ftp", Target: "files.example.org"})
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), `type "ftp" is not valid`) {
		t.Errorf("err %v", err)
	}
}

func TestCheckTestRef(t *testing.T) {
	c := check("host1", "web", "up")
	c.Spec.Type, c.Spec.Target = "http", "https://files.example.org/status"
	c.Spec.ExpectStatus, c.Spec.Keyword, c.Spec.Insecure, c.Spec.Affects = 204, "ok", true, false
	s := newService(t, &spyStore{}, c)
	var ran config.ProbeCheck
	s.Run = func(_ context.Context, c config.ProbeCheck) probe.Result {
		ran = c
		return probe.Result{Err: "timeout"}
	}
	got, err := s.TestRef(context.Background(), "admin", "host1/web")
	if err != nil || got.OK || got.Err != "timeout" {
		t.Fatalf("result %+v, %v", got, err)
	}
	if ran.Type != "http" || ran.Target != c.Spec.Target || ran.ExpectStatus != 204 || ran.Keyword != "ok" ||
		!ran.Insecure || ran.Timeout.Duration != time.Second || *ran.AffectsNode {
		t.Errorf("ran %+v", ran)
	}
	if _, err := s.TestRef(context.Background(), "admin", "host1/nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err %v, want ErrNotFound", err)
	}
}

// openEnd returns every result from from on, whatever to says.
type openEnd struct{ *store.Store }

func (s openEnd) CheckResults(node, check string, from, _ time.Time, limit int) ([]store.CheckResult, error) {
	return s.Store.CheckResults(node, check, from, time.Time{}, limit)
}

// A probe can finish after the request took now, in the next unit.
func TestDetailLeavesOutResultsAfterTheLastBucket(t *testing.T) {
	db := openStore(t)
	now := t0.Add(59*time.Minute + 59*time.Second + 400*time.Millisecond)
	late := t0.Add(time.Hour)
	if err := db.AppendCheckResults([]store.CheckResult{result(t0, true), result(late, true)}, nil); err != nil {
		t.Fatal(err)
	}
	for name, st := range map[string]ResultStore{"store": db, "open end": openEnd{db}} {
		s := newService(t, st, check("host1", "web", "up"))
		for _, rng := range []string{"24h", "7d", "30d", "1y"} {
			d, err := s.Detail("host1/web", rng, now)
			if err != nil {
				t.Fatal(err)
			}
			sum := 0
			for _, b := range d.Buckets {
				sum += b.Uptime.Counted
			}
			if sum != 1 {
				t.Errorf("%s %s: counted %d in the buckets, want 1", name, rng, sum)
			}
		}
	}
}

func TestCheckTestReturnsRawAndHealthy(t *testing.T) {
	s := newService(t, &spyStore{})
	s.Run = func(context.Context, config.ProbeCheck) probe.Result {
		return probe.Result{OK: true, Class: probe.Answered}
	}
	draft := config.ProbeCheck{ID: "closed", Node: "host1", Type: "tcp", Target: "files.example.org", ExpectFailure: true}
	got, err := s.Test(context.Background(), "admin", draft)
	if err != nil {
		t.Fatal(err)
	}
	if got.OK || got.Err != "answered" || got.Raw == nil || !got.Raw.OK || got.Raw.Err != "" || got.Raw.Class != "answered" {
		t.Errorf("result %+v, raw %+v", got, got.Raw)
	}
	draft.ExpectFailure = false
	if got, err = s.Test(context.Background(), "admin", draft); err != nil || !got.OK || got.Raw != nil {
		t.Errorf("without the flag: %+v, %v", got, err)
	}
}

func TestRowCarriesExpectFailure(t *testing.T) {
	c := check("host1", "closed", "up")
	c.Spec.ExpectFailure = true
	rows := newService(t, openStore(t), c, check("host1", "web", "up")).List("", t0)
	if len(rows) != 2 || !rows[0].ExpectFailure || rows[1].ExpectFailure {
		t.Errorf("rows %+v", rows)
	}
}

func TestCheckTestRefDNSAndExpectFailure(t *testing.T) {
	d := check("host1", "name", "up")
	d.Spec.Type, d.Spec.Target, d.Spec.Affects = "dns", "files.example.org", false
	d.Spec.Record, d.Spec.Resolver, d.Spec.Expect = "A", "192.0.2.53:53", []string{"192.0.2.10"}
	h := check("host1", "web", "up")
	h.Spec.Type, h.Spec.Target, h.Spec.Affects = "http", "https://files.example.org/status", false
	h.Spec.ExpectStatus, h.Spec.JSONPath, h.Spec.JSONExpect, h.Spec.ExpectFailure = 200, "status", "ok", true
	s := newService(t, &spyStore{}, d, h)
	var ran config.ProbeCheck
	s.Run = func(_ context.Context, c config.ProbeCheck) probe.Result {
		ran = c
		return probe.Result{Err: "refused", Class: probe.NoAnswer}
	}
	got, err := s.TestRef(context.Background(), "admin", "host1/name")
	if err != nil {
		t.Fatal(err)
	}
	if ran.Record != "A" || ran.Resolver != "192.0.2.53:53" || !slices.Equal(ran.Expect, d.Spec.Expect) || ran.ExpectFailure {
		t.Errorf("ran %+v", ran)
	}
	if got.OK || got.Raw != nil {
		t.Errorf("result %+v", got)
	}
	got, err = s.TestRef(context.Background(), "admin", "host1/web")
	if err != nil {
		t.Fatal(err)
	}
	if ran.JSONPath != "status" || ran.JSONExpect != "ok" || !ran.ExpectFailure {
		t.Errorf("ran %+v", ran)
	}
	if !got.OK || got.Err != "" || got.Raw == nil || got.Raw.OK || got.Raw.Err != "refused" || got.Raw.Class != "no_answer" {
		t.Errorf("result %+v, raw %+v", got, got.Raw)
	}
}

func TestSinceOf(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 1, 2, h, m, 0, 0, time.UTC) }
	ch := func(st string, h, m int) store.CheckChange { return store.CheckChange{State: st, At: at(h, m)} }
	flips := []store.CheckChange{ch("down", 10, 5), ch("up", 9, 0), ch("down", 8, 0)}
	for _, tc := range []struct {
		name    string
		changes []store.CheckChange
		state   string
		want    time.Time // zero: nil
	}{
		{"newest down", flips, "down", at(10, 5)},
		{"older up", flips, "up", at(9, 0)},
		{"resumed counts for up", []store.CheckChange{ch("resumed", 10, 0), ch("paused", 9, 0)}, "up", at(10, 0)},
		{"paused", []store.CheckChange{ch("paused", 9, 0)}, "paused", at(9, 0)},
		{"no changes", nil, "up", time.Time{}},
		{"no change of the state", flips, "unknown", time.Time{}},
		{"resumed does not count for down", []store.CheckChange{ch("resumed", 10, 0)}, "down", time.Time{}},
		{"unknown after a resume", []store.CheckChange{ch("resumed", 10, 0), ch("paused", 9, 0)}, "unknown", at(10, 0)},
		{"unknown with a newer change than the resume", []store.CheckChange{ch("down", 10, 0), ch("resumed", 9, 0)}, "unknown", time.Time{}},
	} {
		got := sinceOf(tc.changes, tc.state)
		switch {
		case tc.want.IsZero():
			if got != nil {
				t.Errorf("%s: %v, want nil", tc.name, got)
			}
		case got == nil || !got.Equal(tc.want):
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestListRowsCarrySince(t *testing.T) {
	db := openStore(t)
	at := t0.Add(-time.Hour).UTC().Truncate(time.Second)
	if err := db.AppendCheckResults(nil, []store.CheckChange{{Node: "host1", Check: "web", At: at, State: "down"}}); err != nil {
		t.Fatal(err)
	}
	rows := newService(t, db, check("host1", "web", "down"), check("host2", "web", "up")).List("", t0)
	if rows[0].Since == nil || !rows[0].Since.Equal(at) {
		t.Errorf("since %v, want %v", rows[0].Since, at)
	}
	for i, want := range []string{`"since":"` + at.Format(time.RFC3339) + `"`, ""} {
		b, err := json.Marshal(rows[i])
		if err != nil {
			t.Fatal(err)
		}
		if want == "" && strings.Contains(string(b), `"since"`) || !strings.Contains(string(b), want) {
			t.Errorf("row %s: %s", rows[i].Ref, b)
		}
	}
}
