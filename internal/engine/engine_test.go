package engine_test

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

const stale = 5 * time.Minute

type env struct {
	t    *testing.T
	path string
	now  time.Time
	st   *state.State
	db   *store.Store
	eng  *engine.Engine
}

func (e *env) clock() time.Time { return e.now }

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{t: t, path: filepath.Join(t.TempDir(), "p.db"), now: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)}
	e.st = state.New(e.clock, stale)
	e.open()
	e.st.SetNodeInfo("orion", "orion", "", "test")
	e.st.EnsureNode("orion", "host", "test")
	e.st.SetItemMeta("orion", "fs_usage/root", "test", state.Meta{Name: "disk /", Unit: "%", Kind: state.KindNumber})
	return e
}

// open (re)opens the store and builds an engine on it.
func (e *env) open() {
	e.t.Helper()
	db, err := store.Open(e.path)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { db.Close() })
	e.db = db
	e.eng = engine.New(db, e.st, e.clock, stale, nil)
	e.eng.SetOverrideRepo(db)
	if err := e.eng.Load(); err != nil {
		e.t.Fatal(err)
	}
}

// restart simulates a process restart: store closed and reopened, new engine,
// state kept (it is reloaded from the store in the real binary).
func (e *env) restart() {
	e.t.Helper()
	nodes, items := e.st.TakeDirty()
	if err := e.db.Save(nodes, items); err != nil {
		e.t.Fatal(err)
	}
	e.db.Close()
	e.open()
}

func (e *env) clearRules() {
	e.t.Helper()
	rs, _ := e.eng.Rules()
	for _, r := range rs {
		if err := e.eng.DeleteRule(r.ID); err != nil {
			e.t.Fatal(err)
		}
	}
}

func (e *env) rule(r engine.Rule) engine.Rule {
	e.t.Helper()
	r.Enabled = true
	saved, err := e.eng.CreateRule(r)
	if err != nil {
		e.t.Fatal(err)
	}
	return saved
}

func (e *env) diskRule() engine.Rule {
	return e.rule(engine.Rule{
		Name: "disk", Selector: engine.Selector{Key: "fs_usage/*"},
		Raise: "[VALUE] > 90", RaiseFor: "5m", Clear: "[VALUE] < 85", ClearFor: "5m",
		Worse: "[VALUE] > 95", Severity: engine.SevWarning,
	})
}

func (e *env) feed(node, key string, v string) {
	e.st.Observe(state.Observation{Node: node, Key: key, Source: "test", Raw: v, At: e.now})
}

// run advances the clock by d in steps, feeding the value before each
// evaluation, like a host publishing every step.
func (e *env) run(d, step time.Duration, v string) {
	e.t.Helper()
	if v != "" {
		e.feed("orion", "fs_usage/root", v)
	}
	e.eng.Evaluate() // the sample at the start of the window
	for end := e.now.Add(d); e.now.Before(end); {
		e.now = e.now.Add(step)
		if v != "" {
			e.feed("orion", "fs_usage/root", v)
		}
		e.eng.Evaluate()
	}
}

// silence advances the clock without any new value.
func (e *env) silence(d, step time.Duration) { e.run(d, step, "") }

func (e *env) issues(all bool) []engine.Issue {
	e.t.Helper()
	ps, err := e.eng.Issues(all)
	if err != nil {
		e.t.Fatal(err)
	}
	return ps
}

func kinds(p engine.Issue) string {
	var k []string
	for _, ev := range p.Events {
		k = append(k, ev.Kind)
	}
	return strings.Join(k, ",")
}

const step = 15 * time.Second

func TestRaisesOnlyAfterRaiseFor(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	e.diskRule()
	e.feed("orion", "fs_usage/root", "95.2")
	e.eng.Evaluate()
	e.run(4*time.Minute+45*time.Second, step, "95.2")
	if n := len(e.issues(true)); n != 0 {
		t.Fatalf("raised after 4m45s of 5m: %d issues", n)
	}
	e.run(step, step, "95.2")
	ps := e.issues(false)
	if len(ps) != 1 {
		t.Fatalf("after 5m: %d issues, want 1", len(ps))
	}
	p := ps[0]
	if p.Title != "orion disk / at 95.2 %" || p.Root != "orion" || p.State != "open" || p.Severity != "warning" {
		t.Errorf("issue = %+v", p)
	}
	if p.Triage != "idle" || p.Ref != "L1" || p.Children == nil || len(p.Events) != 1 || p.Events[0].Kind != "raised" || p.Events[0].Who != "core" {
		t.Errorf("shape = %+v", p)
	}
}

func TestDipInterruptsRaiseClock(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	e.diskRule()
	e.run(4*time.Minute, step, "92")
	e.run(step, step, "80") // dip: the clock starts over
	e.run(4*time.Minute, step, "92")
	if n := len(e.issues(true)); n != 0 {
		t.Fatalf("raised although the value dipped: %d", n)
	}
	e.run(time.Minute, step, "92")
	if n := len(e.issues(false)); n != 1 {
		t.Fatalf("after a full 5m run again: %d issues, want 1", n)
	}
}

func TestHysteresisKeepsOneIssueOpen(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	e.diskRule()
	e.run(5*time.Minute, step, "92")
	id := e.issues(false)[0].ID
	// Hovering between the levels (85 to 90) for hours: no clear, no reopen.
	for i := 0; i < 6; i++ {
		e.run(30*time.Minute, time.Minute, "87")
		e.run(30*time.Minute, time.Minute, "91")
	}
	ps := e.issues(true)
	if len(ps) != 1 || ps[0].ID != id || ps[0].State != "open" {
		t.Fatalf("issues after hovering: %+v", ps)
	}
	if k := kinds(ps[0]); k != "raised" {
		t.Errorf("events = %s", k)
	}
}

func TestClearForAndRecovery(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	e.diskRule()
	e.run(5*time.Minute, step, "92")
	e.run(4*time.Minute, step, "80")
	e.run(step, step, "88") // interrupts the clear clock
	e.run(4*time.Minute+45*time.Second, step, "80")
	if got := e.issues(false); len(got) != 1 {
		t.Fatalf("cleared early: %+v", got)
	}
	e.run(step, step, "80")
	if got := e.issues(false); len(got) != 0 {
		t.Fatalf("still listed after clear_for: %+v", got)
	}
	all := e.issues(true)
	if len(all) != 1 || all[0].State != "resolved" || all[0].Resolved.IsZero() || kinds(all[0]) != "raised,recovered" {
		t.Fatalf("resolved issue = %+v", all)
	}
	// A new breach opens a new issue with a new id.
	e.run(5*time.Minute, step, "93")
	ps := e.issues(false)
	if len(ps) != 1 || ps[0].ID == all[0].ID {
		t.Fatalf("second breach: %+v", ps)
	}
}

func TestWorseEscalates(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	e.diskRule()
	e.run(5*time.Minute, step, "92")
	e.run(4*time.Minute, step, "96.4")
	if p := e.issues(false)[0]; p.Severity != "warning" {
		t.Fatalf("escalated before worse_for: %s", p.Severity)
	}
	e.run(time.Minute, step, "96.4")
	p := e.issues(false)[0]
	if p.Severity != "critical" || p.Title != "orion disk / at 96.4 %" || kinds(p) != "raised,worse" {
		t.Fatalf("after worse: %+v", p)
	}
	if len(e.issues(true)) != 1 {
		t.Fatal("escalation must not open a second issue")
	}
}

func TestStaleItemCountsAsNeither(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	e.rule(engine.Rule{Name: "disk", Selector: engine.Selector{Key: "fs_usage/*"},
		Raise: "[VALUE] > 90", RaiseFor: "5m", Clear: "[VALUE] < 85", ClearFor: "5m", StaleAfter: "2m"})
	// One value, then silence: the value is stale after 2m, before raise_for.
	e.feed("orion", "fs_usage/root", "95")
	e.silence(20*time.Minute, step)
	if n := len(e.issues(true)); n != 0 {
		t.Fatalf("a stale value raised an issue: %d", n)
	}
	// Open an issue, then let the last (clear) value go stale: it stays open.
	e.run(5*time.Minute, step, "95")
	if n := len(e.issues(false)); n != 1 {
		t.Fatalf("setup: %d issues", n)
	}
	e.run(step, step, "60")
	e.silence(30*time.Minute, step)
	if ps := e.issues(false); len(ps) != 1 {
		t.Fatalf("a stale value cleared the issue: %+v", ps)
	}
	// Fresh values below the clear level now clear it after clear_for.
	e.run(5*time.Minute, step, "60")
	if ps := e.issues(false); len(ps) != 0 {
		t.Fatalf("fresh low values did not clear: %+v", ps)
	}
}

func TestGlobalStaleTimeApplies(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	e.rule(engine.Rule{Name: "disk", Selector: engine.Selector{Key: "fs_usage/*"},
		Raise: "[VALUE] > 90", RaiseFor: "10m", Clear: "[VALUE] < 85", ClearFor: "5m"})
	e.feed("orion", "fs_usage/root", "95")
	e.silence(30*time.Minute, step) // stale after the global 5m, raise_for is 10m
	if n := len(e.issues(true)); n != 0 {
		t.Fatalf("raised from a value older than the global stale time: %d", n)
	}
}

func TestReminderEvery24Hours(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	e.diskRule()
	e.run(5*time.Minute, step, "92")
	e.run(23*time.Hour+30*time.Minute, time.Minute, "92")
	if k := kinds(e.issues(false)[0]); k != "raised" {
		t.Fatalf("reminder came early: %s", k)
	}
	e.run(30*time.Minute, time.Minute, "92")
	p := e.issues(false)[0]
	if kinds(p) != "raised,reminder" || !strings.Contains(p.Events[1].Text, "age 24 h") {
		t.Fatalf("at 24h: %s %q", kinds(p), p.Events[1].Text)
	}
	e.run(24*time.Hour, time.Minute, "92")
	p = e.issues(false)[0]
	if kinds(p) != "raised,reminder,reminder" || !strings.Contains(p.Events[2].Text, "age 2 days") {
		t.Fatalf("at 48h: %s %q", kinds(p), p.Events[2].Text)
	}
}

func hostEnv(t *testing.T) *env {
	e := newEnv(t)
	e.clearRules()
	e.rule(engine.Rule{Name: "up", Type: engine.TypeAvailability})
	e.feed("orion", "cpu_usage", "5")
	e.st.Heartbeat("orion", e.now)
	return e
}

func TestAvailabilityDownRaisesAfterTwoMinutes(t *testing.T) {
	e := hostEnv(t)
	e.eng.Evaluate()
	e.st.SetAvailability("orion", "test", false)
	e.silence(time.Minute+45*time.Second, step)
	if n := len(e.issues(true)); n != 0 {
		t.Fatalf("raised after 1m45s: %d", n)
	}
	e.silence(step, step)
	ps := e.issues(false)
	if len(ps) != 1 || ps[0].Title != "orion unreachable" || ps[0].Severity != "critical" {
		t.Fatalf("issues = %+v", ps)
	}
	// Back online: cleared only after a minute of up.
	e.st.SetAvailability("orion", "test", true)
	e.run(45*time.Second, step, "5")
	e.st.Heartbeat("orion", e.now)
	if n := len(e.issues(false)); n != 1 {
		t.Fatalf("cleared before clear_for: %d", n)
	}
	e.run(30*time.Second, step, "5")
	e.st.Heartbeat("orion", e.now)
	e.eng.Evaluate()
	if n := len(e.issues(false)); n != 0 {
		t.Fatalf("not cleared after a minute up: %d", n)
	}
}

func TestAvailabilityBriefDownDoesNotRaise(t *testing.T) {
	e := hostEnv(t)
	e.st.SetAvailability("orion", "test", false)
	e.silence(time.Minute+30*time.Second, step)
	e.st.SetAvailability("orion", "test", true)
	e.run(10*time.Minute, step, "5")
	if n := len(e.issues(true)); n != 0 {
		t.Fatalf("a 90 s outage raised: %d", n)
	}
}

func TestAvailabilityStaleHostRaises(t *testing.T) {
	e := hostEnv(t)
	// No more data: the node becomes stale after 5m, then 2m more to raise.
	e.silence(stale+time.Minute+45*time.Second, step)
	if n := len(e.issues(true)); n != 0 {
		t.Fatalf("raised too early: %d", n)
	}
	e.silence(time.Minute, step)
	if ps := e.issues(false); len(ps) != 1 || ps[0].Title != "orion unreachable" {
		t.Fatalf("issues = %+v", ps)
	}
}

func TestRestartDoesNotDuplicate(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	e.diskRule()
	e.run(5*time.Minute, step, "92")
	first := e.issues(false)[0]
	e.restart()
	e.run(30*time.Minute, step, "92")
	ps := e.issues(true)
	if len(ps) != 1 || ps[0].ID != first.ID || ps[0].Opened != first.Opened {
		t.Fatalf("after restart: %+v", ps)
	}
	// The reloaded issue still recovers.
	e.run(5*time.Minute, step, "70")
	if ps := e.issues(false); len(ps) != 0 {
		t.Fatalf("reloaded issue did not clear: %+v", ps)
	}
	// A reminder timer survives a restart: it counts from the raise.
	e.run(5*time.Minute, step, "92")
	e.run(23*time.Hour, time.Minute, "92")
	e.restart()
	e.run(time.Hour+time.Minute, time.Minute, "92")
	if k := kinds(e.issues(false)[0]); k != "raised,reminder" {
		t.Fatalf("reminder after restart: %s", k)
	}
}

func TestSnoozeIgnoreAndUnsnooze(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	e.diskRule()
	e.run(5*time.Minute, step, "92")
	id := e.issues(false)[0].ID

	until := e.now.Add(2 * time.Hour)
	p, err := e.eng.Decide(id, "snooze", until, "me")
	if err != nil || p.State != "snoozed" || !p.SnoozedUntil.Equal(until) || p.Events[len(p.Events)-1].Who != "me" {
		t.Fatalf("snooze: %+v %v", p, err)
	}
	if n := len(e.issues(false)); n != 1 {
		t.Fatal("a snoozed issue must stay in the default list")
	}
	e.run(time.Hour, time.Minute, "92")
	if p, _ := e.eng.Issue(id); p.State != "snoozed" {
		t.Fatalf("snooze ended early: %s", p.State)
	}
	e.run(61*time.Minute, time.Minute, "92")
	p, _ = e.eng.Issue(id)
	if p.State != "open" || !p.SnoozedUntil.IsZero() || p.Events[len(p.Events)-1].Text != "Snooze ended" {
		t.Fatalf("after until: %+v", p)
	}

	if _, err := e.eng.Decide(id, "snooze", e.now.Add(-time.Minute), "me"); err == nil || !strings.Contains(err.Error(), "future") {
		t.Errorf("past until: %v", err)
	}
	if _, err := e.eng.Decide(id, "snooze", time.Time{}, "me"); err == nil {
		t.Error("snooze without until accepted")
	}
	if _, err := e.eng.Decide(id, "explode", time.Time{}, "me"); err == nil {
		t.Error("unknown kind accepted")
	}
	if _, err := e.eng.Decide(id, "unsnooze", time.Time{}, "me"); err == nil {
		t.Error("unsnooze of an open issue accepted")
	}

	if p, err = e.eng.Decide(id, "ignore", time.Time{}, "me"); err != nil || p.State != "ignored" {
		t.Fatalf("ignore: %+v %v", p, err)
	}
	// Ignored and still breaching for hours: no new issue.
	e.run(6*time.Hour, 5*time.Minute, "95")
	all := e.issues(true)
	if len(all) != 1 || all[0].State != "ignored" {
		t.Fatalf("ignored issue reopened or duplicated: %+v", all)
	}
	if n := len(e.issues(false)); n != 0 {
		t.Fatalf("ignored issue in the default list: %d", n)
	}
	if kinds(all[0]) != "raised,decision,decision,decision" {
		t.Errorf("events = %s", kinds(all[0]))
	}
	// Un-ignore, then clear.
	if p, err = e.eng.Decide(id, "unsnooze", time.Time{}, "me"); err != nil || p.State != "open" {
		t.Fatalf("unignore: %+v %v", p, err)
	}
	e.run(5*time.Minute, step, "60")
	if _, err := e.eng.Decide(id, "ignore", time.Time{}, "me"); err == nil || !strings.Contains(err.Error(), "resolved") {
		t.Errorf("decision on a resolved issue: %v", err)
	}
	if _, err := e.eng.Decide(9999, "ignore", time.Time{}, "me"); err == nil {
		t.Error("decision on an unknown issue accepted")
	}
}

func TestSnoozeSurvivesRestart(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	e.diskRule()
	e.run(5*time.Minute, step, "92")
	id := e.issues(false)[0].ID
	until := e.now.Add(time.Hour)
	if _, err := e.eng.Decide(id, "snooze", until, "me"); err != nil {
		t.Fatal(err)
	}
	e.restart()
	e.run(30*time.Minute, step, "92")
	if p, _ := e.eng.Issue(id); p.State != "snoozed" || !p.SnoozedUntil.Equal(until) {
		t.Fatalf("after restart: %+v", p)
	}
	e.run(31*time.Minute, step, "92")
	if p, _ := e.eng.Issue(id); p.State != "open" {
		t.Fatalf("snooze did not end after restart: %s", p.State)
	}
}

func TestForgetNode(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	e.diskRule()
	e.st.EnsureNode("other", "host", "test")
	e.feed("other", "fs_usage/root", "10")
	e.run(5*time.Minute, step, "92")
	id := e.issues(false)[0].ID
	if err := e.eng.ForgetNode("nope", e.db.DeleteNode); err == nil {
		t.Error("forgetting an unknown node succeeded")
	}
	e.restartKeepingState()
	if err := e.eng.ForgetNode("orion", e.db.DeleteNode); err != nil {
		t.Fatal(err)
	}
	p, err := e.eng.Issue(id)
	if err != nil || p.State != "resolved" || kinds(p) != "raised,closed" || p.Events[1].Text != "node forgotten" {
		t.Fatalf("issue after forget: %+v %v", p, err)
	}
	for _, n := range e.st.Nodes() {
		if n.ID == "orion" {
			t.Error("node still in state")
		}
	}
	if len(e.st.Items("orion")) != 0 || len(e.st.Items("other")) != 1 {
		t.Error("items not removed with the node, or too many removed")
	}
	nodes, items, err := e.db.Load()
	if err != nil || len(nodes) != 1 || len(items) != 1 {
		t.Fatalf("store after forget: %d nodes %d items %v", len(nodes), len(items), err)
	}
	e.run(10*time.Minute, step, "") // evaluating again must not resurrect it
	if n := len(e.issues(false)); n != 0 {
		t.Fatalf("issues after forget: %d", n)
	}
}

// restartKeepingState flushes the state so the store holds the nodes.
func (e *env) restartKeepingState() {
	n, i := e.st.TakeDirty()
	if err := e.db.Save(n, i); err != nil {
		e.t.Fatal(err)
	}
}

func TestDefaultRulesSeededOnce(t *testing.T) {
	e := newEnv(t)
	all, _ := e.eng.Rules()
	nd := len(engine.DockerRules()) + len(engine.IntegrationRules()) + len(engine.WebhookRules()) + len(engine.UnifiRules()) + len(engine.DiskRules()) + len(engine.StorageRules()) + len(engine.SmartRules()) + len(engine.KernelRules())
	if len(all) != 6+nd {
		t.Fatalf("seeded %d rules, want 6 and the %d Docker rules: %+v", len(all), nd, all)
	}
	rs := all[:6]
	want := map[string]string{"Disk usage": "fs_usage/*", "Memory usage": "memory_used", "Failed systemd units": "systemd_failed_units", "RAID failed devices": "*/raid_failed_devices", "Check down": "probe/*/up"}
	var avail bool
	for _, r := range rs {
		if r.Type == engine.TypeAvailability {
			avail = r.Severity == engine.SevCritical && r.RaiseFor == "2m" && r.ClearFor == "1m"
		} else if want[r.Name] != r.Selector.Key {
			t.Errorf("rule %s key %s", r.Name, r.Selector.Key)
		}
	}
	if !avail {
		t.Error("availability rule missing or wrong")
	}
	if err := e.eng.DeleteRule(rs[0].ID); err != nil {
		t.Fatal(err)
	}
	e.restart()
	if rs2, _ := e.eng.Rules(); len(rs2) != 5+nd {
		t.Fatalf("a deleted default came back: %d rules", len(rs2))
	}
	// Even with every rule deleted, seeding does not run again.
	e.clearRules()
	e.restart()
	if rs3, _ := e.eng.Rules(); len(rs3) != 0 {
		t.Fatalf("seeded again into an empty table: %d", len(rs3))
	}
}

func TestDefaultRulesHaveCheckDownOff(t *testing.T) {
	for _, r := range engine.DefaultRules() {
		if r.Name != "Check down" {
			continue
		}
		want := engine.Rule{Name: "Check down", Type: engine.TypeThreshold,
			Selector: engine.Selector{Node: "*", Key: "probe/*/up"},
			Raise:    "[VALUE] == false", RaiseFor: "0s", Clear: "[VALUE] == true", ClearFor: "0s",
			Severity: engine.SevWarning, Enabled: false}
		if !reflect.DeepEqual(r, want) {
			t.Fatalf("Check down = %+v", r)
		}
		if _, err := r.Normalize(); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Fatal("no Check down default rule")
}

func TestDefaultsEndToEnd(t *testing.T) {
	e := newEnv(t)
	e.st.SetItemMeta("orion", "md0/raid_failed_devices", "test", state.Meta{Name: "RAID md0 failed devices", Kind: state.KindNumber})
	e.feed("orion", "md0/raid_failed_devices", "1")
	e.run(time.Minute, step, "20")
	ps := e.issues(false)
	if len(ps) != 1 || ps[0].Severity != "critical" || ps[0].Title != "orion RAID md0 failed devices at 1" {
		t.Fatalf("raid issue: %+v", ps)
	}
}

func TestRuleDisableAndDeleteCloseIssues(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	r := e.diskRule()
	e.run(5*time.Minute, step, "92")
	off := false
	if _, err := e.eng.PatchRule(r.ID, func(x *engine.Rule) error { x.Enabled = off; return nil }); err != nil {
		t.Fatal(err)
	}
	all := e.issues(true)
	if len(all) != 1 || all[0].State != "resolved" || !strings.Contains(all[0].Events[1].Text, "rule disabled") {
		t.Fatalf("after disable: %+v", all)
	}
	e.run(10*time.Minute, step, "99") // disabled: nothing opens
	if len(e.issues(true)) != 1 {
		t.Fatal("a disabled rule raised")
	}
	if _, err := e.eng.PatchRule(r.ID, func(x *engine.Rule) error { x.Enabled = true; return nil }); err != nil {
		t.Fatal(err)
	}
	e.run(5*time.Minute, step, "92")
	if err := e.eng.DeleteRule(r.ID); err != nil {
		t.Fatal(err)
	}
	all = e.issues(true)
	if len(all) != 2 || all[0].State != "resolved" || !strings.Contains(all[0].Events[1].Text, "rule deleted") {
		t.Fatalf("after delete: %+v", all)
	}
	if err := e.eng.DeleteRule(r.ID); err == nil {
		t.Error("deleting twice succeeded")
	}
}

func TestPatchRuleValidates(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	r := e.diskRule()
	_, err := e.eng.PatchRule(r.ID, func(x *engine.Rule) error { x.Raise = "[VALUE] >> 1"; return nil })
	if err == nil || !strings.Contains(err.Error(), "raise: condition") {
		t.Fatalf("error = %v", err)
	}
	got, _ := e.eng.Rules()
	if got[0].Raise != "[VALUE] > 90" {
		t.Errorf("invalid patch was stored: %s", got[0].Raise)
	}
	if _, err := e.eng.PatchRule(424242, func(*engine.Rule) error { return nil }); err == nil {
		t.Error("patching an unknown rule succeeded")
	}
}

func TestBoolItem(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	e.st.SetItemMeta("orion", "reboot_required", "test", state.Meta{Name: "reboot required", Kind: state.KindBool})
	e.rule(engine.Rule{Name: "reboot", Selector: engine.Selector{Key: "reboot_required"},
		Raise: "[VALUE] == true", RaiseFor: "1m", Clear: "[VALUE] == false", ClearFor: "1m"})
	for i := 0; i < 8; i++ {
		e.now = e.now.Add(step)
		e.feed("orion", "reboot_required", "ON")
		e.eng.Evaluate()
	}
	ps := e.issues(false)
	if len(ps) != 1 || ps[0].Title != "orion reboot required" {
		t.Fatalf("bool issue: %+v", ps)
	}
	for i := 0; i < 8; i++ {
		e.now = e.now.Add(step)
		e.feed("orion", "reboot_required", "OFF")
		e.eng.Evaluate()
	}
	if n := len(e.issues(false)); n != 0 {
		t.Fatalf("bool issue did not clear: %d", n)
	}
}

func TestOneIssuePerFingerprint(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	e.diskRule()
	e.st.SetItemMeta("orion", "fs_usage/var", "test", state.Meta{Name: "disk /var", Unit: "%", Kind: state.KindNumber})
	for i := 0; i < 40; i++ {
		e.now = e.now.Add(step * 2)
		e.feed("orion", "fs_usage/root", "92")
		e.feed("orion", "fs_usage/var", "93")
		e.eng.Evaluate()
	}
	if ps := e.issues(false); len(ps) != 2 {
		t.Fatalf("want one issue per item, got %d", len(ps))
	}
}

func TestRunEvaluatesOnObservation(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	e.rule(engine.Rule{Name: "instant", Selector: engine.Selector{Key: "fs_usage/*"},
		Raise: "[VALUE] > 90", RaiseFor: "0s", Clear: "[VALUE] < 85", ClearFor: "5m"})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go e.eng.Run(ctx)
	sig, stop := e.eng.Subscribe()
	defer stop()
	time.Sleep(50 * time.Millisecond)
	e.feed("orion", "fs_usage/root", "95")
	select {
	case <-sig:
	case <-time.After(5 * time.Second):
		t.Fatal("no issue change after an observation")
	}
	if n := len(e.issues(false)); n != 1 {
		t.Fatalf("issues = %d", n)
	}
}
