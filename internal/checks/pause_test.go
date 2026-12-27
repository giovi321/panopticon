package checks

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/probe"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

// pausable is a source that keeps the set of paused checks it was given.
type pausable struct {
	checks []probe.CheckStatus
	paused map[string]bool
}

func (p *pausable) Checks() []probe.CheckStatus { return p.checks }
func (p *pausable) SetPaused(m map[string]bool) { p.paused = m }

func (p *pausable) refs() string { return strings.Join(slices.Sorted(maps.Keys(p.paused)), " ") }

// pauseService is a service on a fresh store whose clock reads *now.
func pauseService(t *testing.T) (*Service, *pausable, *store.Store, *time.Time) {
	t.Helper()
	db := openStore(t)
	s := newService(t, db)
	src := &pausable{checks: []probe.CheckStatus{check("host1", "web", "up"), check("host2", "web", "up")}}
	now := t0
	s.Source, s.Now = src, func() time.Time { return now }
	return s, src, db, &now
}

func changeStates(t *testing.T, db *store.Store) string {
	t.Helper()
	cs, err := db.CheckChanges("host1", "web", time.Time{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, c := range cs {
		out = append(out, c.State)
	}
	return strings.Join(out, ",")
}

func TestPauseResolvesItemIssues(t *testing.T) {
	s, src, db, _ := pauseService(t)
	eng := engine.New(db, s.State, s.Now, time.Hour, testLog())
	if err := eng.Load(); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.CreateRule(engine.Rule{Name: "down", Enabled: true, Type: engine.TypeThreshold,
		Selector: engine.Selector{Key: "probe/*/up"}, Raise: "[VALUE] < 1", RaiseFor: "0s",
		Clear: "[VALUE] >= 1", ClearFor: "0s", Severity: engine.SevWarning}); err != nil {
		t.Fatal(err)
	}
	s.Issues = eng
	for _, k := range []string{"probe/web/up", "probe/web/latency_ms", "probe/web2/up"} {
		s.State.Observe(state.Observation{Node: "host1", Key: k, Source: state.SourceProbe, Raw: "0", At: t0})
	}
	eng.Evaluate()
	open, err := eng.Issues(false)
	if err != nil || len(open) != 2 {
		t.Fatalf("open issues %+v, %v", open, err)
	}
	if _, err := s.Pause("host1/web", time.Time{}, "swap", "admin", "web"); err != nil {
		t.Fatal(err)
	}
	for _, o := range open {
		p, _ := eng.Issue(o.ID)
		if o.ItemKey != "probe/web/up" {
			if p.State != engine.StateOpen {
				t.Errorf("other check's issue %s", p.State)
			}
			continue
		}
		if p.State != engine.StateResolved || len(p.Events) != 3 || p.Events[1].Text != "Check paused by admin" ||
			p.Events[1].Who != "admin" || p.Events[2].Text != "Recovered: check paused" {
			t.Errorf("issue %s %+v", p.State, p.Events)
		}
	}
	items := s.State.Items("host1")
	if len(items) != 1 || items[0].Key != "probe/web2/up" {
		t.Errorf("items %+v", items)
	}
	if src.refs() != "host1/web" {
		t.Errorf("paused %v", src.paused)
	}
}

// A scheduler tick under way at the pause writes the item again and an issue
// opens on it: the next Tick resolves it, and the one after does nothing.
func TestTickResolvesAnIssueRaisedAfterThePause(t *testing.T) {
	s, _, db, _ := pauseService(t)
	eng := engine.New(db, s.State, s.Now, time.Hour, testLog())
	if err := eng.Load(); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.CreateRule(engine.Rule{Name: "down", Enabled: true, Type: engine.TypeThreshold,
		Selector: engine.Selector{Key: "probe/*/up"}, Raise: "[VALUE] < 1", RaiseFor: "0s",
		Clear: "[VALUE] >= 1", ClearFor: "0s", Severity: engine.SevWarning}); err != nil {
		t.Fatal(err)
	}
	s.Issues = eng
	if _, err := s.Pause("host1/web", time.Time{}, "", "admin", "web"); err != nil {
		t.Fatal(err)
	}
	s.State.Observe(state.Observation{Node: "host1", Key: "probe/web/up", Source: state.SourceProbe, Raw: "0", At: t0})
	eng.Evaluate()
	open, err := eng.Issues(false)
	if err != nil || len(open) != 1 {
		t.Fatalf("open issues %+v, %v", open, err)
	}
	s.Tick(t0)
	p, _ := eng.Issue(open[0].ID)
	if p.State != engine.StateResolved || p.Events[len(p.Events)-1].Text != "Recovered: check paused" {
		t.Fatalf("issue %s %+v", p.State, p.Events)
	}
	if items := s.State.Items("host1"); len(items) != 0 {
		t.Errorf("items %+v", items)
	}

	changed, cancel := eng.Subscribe()
	defer cancel()
	s.State.TakeDirty()
	s.State.TakeGone()
	s.Tick(t0)
	select {
	case <-changed:
		t.Error("a tick with nothing to resolve notified the engine's subscribers")
	default:
	}
	if q, _ := eng.Issue(p.ID); len(q.Events) != len(p.Events) {
		t.Errorf("events %+v", q.Events)
	}
	if gone := s.State.TakeGone(); len(gone) != 0 {
		t.Errorf("forgot %v", gone)
	}
}

func TestPauseStoresTheRowAndReplacesIt(t *testing.T) {
	s, _, db, now := pauseService(t)
	if _, err := s.Pause("host1/web", time.Time{}, "first", "admin", "web"); err != nil {
		t.Fatal(err)
	}
	*now = t0.Add(time.Minute)
	until := t0.Add(time.Hour)
	got, err := s.Pause("host1/web", until, " second ", "other", "mcp")
	if err != nil {
		t.Fatal(err)
	}
	want := store.CheckPause{Node: "host1", Check: "web", Until: until, Note: "second", SetBy: "other", Source: "mcp", SetAt: *now}
	ps, err := db.CheckPauses()
	if err != nil || len(ps) != 1 || ps[0] != want || got != want {
		t.Errorf("stored %+v, returned %+v, %v", ps, got, err)
	}
	if states := changeStates(t, db); states != "paused,paused" {
		t.Errorf("changes %s", states)
	}
}

func TestPauseRejectsBadUntil(t *testing.T) {
	s, src, db, _ := pauseService(t)
	for _, c := range []struct {
		until time.Time
		note  string
	}{
		{t0.Add(-time.Minute), ""},
		{t0, ""},
		{t0.Add(367 * 24 * time.Hour), ""},
		{time.Time{}, strings.Repeat("é", 501)},
	} {
		if _, err := s.Pause("host1/web", c.until, c.note, "admin", "web"); !errors.Is(err, ErrInvalid) {
			t.Errorf("until %v, note of %d bytes: %v", c.until, len(c.note), err)
		}
	}
	if ps, _ := db.CheckPauses(); len(ps) != 0 || src.paused != nil {
		t.Errorf("stored %+v, paused %v", ps, src.paused)
	}
	if _, err := s.Pause("host1/web", t0.Add(366*24*time.Hour), strings.Repeat("é", 500), "admin", "web"); err != nil {
		t.Errorf("at the limits: %v", err)
	}
}

func TestPauseUnknownCheck(t *testing.T) {
	s, _, _, _ := pauseService(t)
	if _, err := s.Pause("host1/nope", time.Time{}, "", "admin", "web"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err %v, want ErrNotFound", err)
	}
	if err := s.Resume("host1/web", "admin", "web"); !errors.Is(err, ErrNotFound) {
		t.Errorf("resume of a running check: %v, want ErrNotFound", err)
	}
}

func TestResumeRecordsChange(t *testing.T) {
	s, src, db, now := pauseService(t)
	if _, err := s.Pause("host1/web", time.Time{}, "", "admin", "web"); err != nil {
		t.Fatal(err)
	}
	*now = t0.Add(time.Minute)
	if err := s.Resume("host1/web", "admin", "web"); err != nil {
		t.Fatal(err)
	}
	if states := changeStates(t, db); states != "resumed,paused" {
		t.Errorf("changes %s", states)
	}
	if ps, _ := db.CheckPauses(); len(ps) != 0 || len(src.paused) != 0 {
		t.Errorf("stored %+v, paused %v", ps, src.paused)
	}
}

func TestPauseExpiresAtUntil(t *testing.T) {
	s, src, db, now := pauseService(t)
	if _, err := s.Pause("host1/web", t0.Add(time.Hour), "", "admin", "web"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pause("host2/web", time.Time{}, "", "admin", "web"); err != nil {
		t.Fatal(err)
	}
	*now = t0.Add(time.Hour - time.Second)
	s.Tick(*now)
	if ps, _ := db.CheckPauses(); len(ps) != 2 {
		t.Fatalf("expired early: %+v", ps)
	}
	*now = t0.Add(time.Hour)
	s.Tick(*now)
	if ps, _ := db.CheckPauses(); len(ps) != 1 || ps[0].Node != "host2" {
		t.Errorf("stored %+v", ps)
	}
	if states := changeStates(t, db); states != "resumed,paused" {
		t.Errorf("changes %s", states)
	}
	if src.refs() != "host2/web" {
		t.Errorf("paused %v", src.paused)
	}
}

func TestPauseDroppedWhenCheckGone(t *testing.T) {
	s, src, db, _ := pauseService(t)
	if _, err := s.Pause("host1/web", time.Time{}, "", "admin", "web"); err != nil {
		t.Fatal(err)
	}
	// Before its first tick the scheduler lists nothing; that drops nothing.
	src.checks = nil
	s.Tick(t0)
	if ps, _ := db.CheckPauses(); len(ps) != 1 {
		t.Fatalf("dropped before the first tick: %+v", ps)
	}
	src.checks = []probe.CheckStatus{}
	s.Tick(t0)
	if ps, _ := db.CheckPauses(); len(ps) != 0 || len(src.paused) != 0 {
		t.Errorf("stored %+v, paused %v", ps, src.paused)
	}
	if states := changeStates(t, db); states != "paused" {
		t.Errorf("changes %s", states)
	}
}

func TestLoadPausesAtStart(t *testing.T) {
	s, src, db, _ := pauseService(t)
	for _, node := range []string{"host1", "host2"} {
		if err := db.PutCheckPause(store.CheckPause{Node: node, Check: "web", SetAt: t0}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.LoadPauses(); err != nil {
		t.Fatal(err)
	}
	if src.refs() != "host1/web host2/web" {
		t.Errorf("paused %v", src.paused)
	}
}

func TestPauseWritesAudit(t *testing.T) {
	s, _, db, now := pauseService(t)
	var got []string
	s.Audit = func(key, actor, via, note string) error {
		got = append(got, strings.Join([]string{key, actor, via, note}, "|"))
		return db.AddSettingsAudit(key, actor, via, note)
	}
	if _, err := s.Pause("host1/web", t0.Add(time.Hour), "swap", "admin", "web"); err != nil {
		t.Fatal(err)
	}
	*now = t0.Add(time.Minute)
	if _, err := s.Pause("host1/web", time.Time{}, "", "bot", "mcp"); err != nil {
		t.Fatal(err)
	}
	if err := s.Resume("host1/web", "admin", "triage"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"probes.checks/host1/web|admin|ui|paused until 2026-12-20T11:00:00Z: swap",
		"probes.checks/host1/web|bot|api|paused until resumed",
		"probes.checks/host1/web|admin|api|resumed",
	}
	if !slices.Equal(got, want) {
		t.Errorf("audit %q", got)
	}
}
