package smartreview

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/disklayout"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

type itemEnv struct {
	t        *testing.T
	now      time.Time
	st       *state.State
	db       *store.Store
	it       *Items
	eng      *engine.Engine
	grp      []RedundancyGroup
	noLayout bool
}

func newItemEnv(t *testing.T) *itemEnv {
	t.Helper()
	e := &itemEnv{t: t, now: time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)}
	e.st = state.New(func() time.Time { return e.now }, 10*time.Minute)
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	e.db = db
	e.st.EnsureNode("host1", "host", "server-status")
	e.st.SetNodeInfo("host1", "host1", "", "server-status")
	e.it = &Items{State: e.st, Store: db, Now: func() time.Time { return e.now },
		Groups: func(string) ([]RedundancyGroup, bool) { return e.grp, !e.noLayout }}
	e.eng = engine.New(db, e.st, func() time.Time { return e.now }, 10*time.Minute, nil)
	if err := e.eng.Load(); err != nil {
		t.Fatal(err)
	}
	return e
}

// feedDisk publishes the SMART items of one disk, as the agent does.
func (e *itemEnv) feedDisk(comp, pending string) {
	for leaf, v := range map[string]string{"disk_temperature": "35", "disk_pending_sectors": pending,
		"disk_model": "Example HDD", "disk_rotation": "7200 rpm"} {
		e.st.Observe(state.Observation{Node: "host1", Key: comp + "/" + leaf, Source: "server-status", Raw: v, At: e.now})
	}
}

func (e *itemEnv) item(key string) (state.Item, bool) {
	for _, it := range e.st.Items("host1") {
		if it.Key == key {
			return it, true
		}
	}
	return state.Item{}, false
}

func (e *itemEnv) review(comp, verdict string, st string) store.SmartReview {
	e.t.Helper()
	id, err := e.db.EnqueueReview(store.SmartReview{Node: "host1", Component: comp, Trigger: "manual", Target: "claudecode", CreatedAt: e.now})
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.db.FinishReview(id, store.ReviewOutcome{State: st, Verdict: verdict, Confidence: "high", Summary: "Pending sectors grew.",
		Reasons: json.RawMessage(`[]`), Actions: json.RawMessage(`[]`), FinishedAt: e.now}); err != nil {
		e.t.Fatal(err)
	}
	r, ok, err := e.db.LatestReview(comp)
	if err != nil || !ok {
		e.t.Fatal(err, ok)
	}
	return r
}

func (e *itemEnv) manifest(features ...string) {
	e.st.SetAgentManifest("host1", state.AgentManifest{Version: "v1.6.0", Features: features, Interval: time.Minute, At: e.now})
}

func (e *itemEnv) issues() []engine.Issue {
	e.t.Helper()
	ps, err := e.eng.Issues(true)
	if err != nil {
		e.t.Fatal(err)
	}
	return ps
}

func TestVerdictItemValues(t *testing.T) {
	for _, c := range []struct {
		verdict, state string
		want           string
	}{{"healthy", "done", "0"}, {"watch", "done", "1"}, {"replace_soon", "done", "2"}, {"replace_now", "done", "3"}, {"", "failed", "-1"}} {
		e := newItemEnv(t)
		e.feedDisk("disk-abc123", "0")
		r := e.review("disk-abc123", c.verdict, c.state)
		e.it.WriteVerdict(r)
		it, ok := e.item("disk-abc123/smart_verdict")
		if !ok || it.Value != c.want || it.Kind != state.KindNumber || it.Source != ItemSource {
			t.Fatalf("%s: item %+v", c.verdict, it)
		}
		var a struct {
			Verdict, Confidence, Summary string
			ReviewID                     int64 `json:"reviewId"`
		}
		if err := json.Unmarshal(it.Attributes, &a); err != nil || a.ReviewID != r.ID || a.Summary == "" || (c.state == "done" && a.Verdict != c.verdict) {
			t.Fatalf("%s: attributes %s: %v", c.verdict, it.Attributes, err)
		}
	}
	// A pending review writes nothing.
	e := newItemEnv(t)
	e.feedDisk("disk-abc123", "0")
	e.it.WriteVerdict(store.SmartReview{Node: "host1", Component: "disk-abc123", State: "pending"})
	if _, ok := e.item("disk-abc123/smart_verdict"); ok {
		t.Fatal("a pending review wrote an item")
	}
}

func (e *itemEnv) addTest(comp string, ended time.Time) {
	e.t.Helper()
	if _, _, err := e.db.InsertSmartTest(store.SmartTest{Node: "host1", Component: comp, Type: "long", RunID: "r1",
		StartedAt: ended.Add(-5 * time.Hour), EndedAt: ended, Result: "passed", ReceivedAt: ended}); err != nil {
		e.t.Fatal(err)
	}
}

func TestOverdueUsesConfigPeriod(t *testing.T) {
	e := newItemEnv(t)
	e.manifest("smart-tests")
	e.feedDisk("disk-abc123", "0")
	e.addTest("disk-abc123", e.now.Add(-20*24*time.Hour))
	cfg := func(every string) {
		p := `{"v":1,"config":{"smart_tests":{"enabled":true,"schedule":{"every":"` + every + `","day":15}}}}`
		if err := e.db.PutAgentConfig("host1", "v1.6.0", []byte(p), e.now); err != nil {
			t.Fatal(err)
		}
	}
	over := func() string {
		e.it.Update()
		it, ok := e.item("disk-abc123/smart_test_overdue")
		if !ok {
			t.Fatal("no overdue item")
		}
		return it.Value
	}
	cfg("weekly") // period 7 days plus 7: 20 days is overdue
	if got := over(); got != "true" {
		t.Fatalf("weekly, 20 days old: %s", got)
	}
	cfg("monthly") // 31 plus 7 days
	if got := over(); got != "false" {
		t.Fatalf("monthly, 20 days old: %s", got)
	}
	e.now = e.now.Add(19 * 24 * time.Hour) // test is 39 days old
	e.feedDisk("disk-abc123", "0")
	e.manifest("smart-tests")
	if got := over(); got != "true" {
		t.Fatalf("monthly, 39 days old: %s", got)
	}
	// Without the manifest feature nothing is written.
	e2 := newItemEnv(t)
	e2.manifest()
	e2.feedDisk("disk-abc123", "0")
	e2.it.Update()
	if _, ok := e2.item("disk-abc123/smart_test_overdue"); ok {
		t.Fatal("overdue item without the smart-tests feature")
	}
	if _, ok := e2.item("smart-tests/runner_failed"); ok {
		t.Fatal("runner_failed item without the smart-tests feature")
	}
}

func TestRunnerFailedFollowsLastError(t *testing.T) {
	e := newItemEnv(t)
	e.manifest("smart-tests")
	e.feedDisk("disk-abc123", "0")
	e.st.SetSmartState("host1", state.RunView{Enabled: true, LastError: "smartctl missing", At: e.now})
	e.it.Update()
	if it, ok := e.item("smart-tests/runner_failed"); !ok || it.Value != "true" {
		t.Fatalf("with last_error: %+v", it)
	}
	e.st.SetSmartState("host1", state.RunView{Enabled: true, At: e.now})
	e.it.Update()
	if it, _ := e.item("smart-tests/runner_failed"); it.Value != "false" {
		t.Fatalf("without last_error: %+v", it)
	}
}

// groupEnv sets up members' verdicts and scores for a group.
func (e *itemEnv) groupEnv(level string, members []string, bad map[string]bool) {
	e.t.Helper()
	e.manifest("smart-tests")
	var comps []string
	for _, m := range members {
		comps = append(comps, "disk-"+m)
		e.feedDisk("disk-"+m, "0")
		v := "0"
		if bad[m] {
			v = "2"
		}
		e.st.SetItemMeta("host1", "disk-"+m+"/smart_verdict", ItemSource, state.Meta{Name: m, Kind: state.KindNumber})
		e.st.Observe(state.Observation{Node: "host1", Key: "disk-" + m + "/smart_verdict", Source: ItemSource, Raw: v, At: e.now})
	}
	e.grp = []RedundancyGroup{{Component: "raid-md0", Name: "md0", Level: level, Members: comps}}
	e.it.Update()
}

func (e *itemEnv) atRisk() string {
	it, ok := e.item("raid-md0/smart_group_at_risk")
	if !ok {
		e.t.Fatal("no group item")
	}
	return it.Value
}

func TestGroupAtRiskMirror(t *testing.T) {
	e := newItemEnv(t)
	e.groupEnv("raid1", []string{"abc123", "def456"}, map[string]bool{"abc123": true})
	if got := e.atRisk(); got != "false" {
		t.Fatalf("one bad member of a mirror: %s", got)
	}
	e.groupEnv("raid1", []string{"abc123", "def456"}, map[string]bool{"abc123": true, "def456": true})
	if got := e.atRisk(); got != "true" {
		t.Fatalf("both bad: %s", got)
	}
	// A failing health score counts like a verdict.
	e2 := newItemEnv(t)
	e2.groupEnv("raid1", []string{"abc123", "def456"}, map[string]bool{"abc123": true})
	e2.feedDisk("disk-def456", "20") // pending sectors: score 100 - 20 - 2*19 = 42, under 60
	e2.it.Update()
	if got := e2.atRisk(); got != "true" {
		t.Fatalf("one bad verdict plus a failing score: %s", got)
	}
}

func TestGroupAtRiskRaidz2(t *testing.T) {
	m := []string{"a1", "b2", "c3", "d4", "e5", "f6"}
	e := newItemEnv(t)
	e.groupEnv("raidz2", m, map[string]bool{"a1": true})
	if got := e.atRisk(); got != "false" {
		t.Fatalf("one bad of six: %s", got)
	}
	e.groupEnv("raidz2", m, map[string]bool{"a1": true, "b2": true})
	if got := e.atRisk(); got != "true" {
		t.Fatalf("two bad of six: %s", got)
	}
}

func TestRedundancy(t *testing.T) {
	for _, c := range []struct {
		level string
		n     int
		want  int
	}{{"raid1", 2, 2}, {"mirror", 2, 2}, {"raid5", 4, 1}, {"raid6", 6, 2}, {"raidz1", 3, 1}, {"raidz2", 6, 2}, {"raidz3", 8, 3}, {"raid0", 2, 0}, {"", 2, 0}} {
		if got := Redundancy(c.level, c.n); got != c.want {
			t.Errorf("%s/%d: %d, want %d", c.level, c.n, got, c.want)
		}
	}
}

func TestGroupsFromPayload(t *testing.T) {
	p := disklayout.Payload{V: 1, Complete: true, Devices: []disklayout.Device{
		{ID: "sda", Type: "disk", Component: "disk-abc123"}, {ID: "sdb", Type: "disk", Component: "disk-def456"},
		{ID: "sda1", Type: "part", Parents: []string{"sda"}},
		{ID: "md0", Type: "raid1", MD: &disklayout.MD{Level: "raid1", Members: []disklayout.MDMember{{ID: "sda1"}, {ID: "sdb"}}}},
		{ID: "sdc", Type: "disk", Component: "disk-ghi789"}, {ID: "sdd", Type: "disk", Component: "disk-jkl012"},
		{ID: "zfs:tank", Type: "zpool", ZFS: &disklayout.ZFSState{State: "ONLINE"}},
	}, ZFSDevices: []disklayout.ZFSDevice{
		{Vdev: "zfs:tank/mirror-0", ID: "sdc", Role: "data"}, {Vdev: "zfs:tank/mirror-0", ID: "sdd", Role: "data"},
	}}
	got := map[string]RedundancyGroup{}
	for _, g := range GroupsFromPayload(p) {
		got[g.Component] = g
	}
	md := got["raid-md0"]
	if md.Level != "raid1" || len(md.Members) != 2 || md.Members[0] != "disk-abc123" || md.Members[1] != "disk-def456" {
		t.Fatalf("md group %+v", md)
	}
	z := got["pool-tank/mirror-0"]
	if z.Level != "mirror" || len(z.Members) != 2 || z.Members[1] != "disk-jkl012" {
		t.Fatalf("pool group %+v", z)
	}
}

// A passed test with a healthy or watch verdict raises nothing (decision 163):
// no issue from any seeded rule, the verdict is only recorded.
func TestPassedHealthyNoIssue(t *testing.T) {
	for _, v := range []string{"healthy", "watch"} {
		e := newItemEnv(t)
		e.manifest("smart-tests")
		e.feedDisk("disk-abc123", "0")
		e.addTest("disk-abc123", e.now.Add(-time.Hour))
		e.it.WriteVerdict(e.review("disk-abc123", v, "done"))
		for i := 0; i < 5; i++ {
			e.now = e.now.Add(time.Minute)
			e.feedDisk("disk-abc123", "0")
			e.it.Update()
			e.eng.Evaluate()
		}
		if ps := e.issues(); len(ps) != 0 {
			t.Fatalf("%s: issues %+v", v, ps)
		}
		if it, ok := e.item("disk-abc123/smart_verdict"); !ok || it.Value == "" {
			t.Fatalf("%s: verdict not recorded", v)
		}
	}
}

func TestReplaceVerdictRaisesAndClears(t *testing.T) {
	e := newItemEnv(t)
	e.feedDisk("disk-abc123", "0")
	e.it.WriteVerdict(e.review("disk-abc123", "replace_soon", "done"))
	e.eng.Evaluate()
	ps := e.issues()
	if len(ps) != 1 || ps[0].Severity != engine.SevWarning {
		t.Fatalf("replace_soon: %+v", ps)
	}
	e.now = e.now.Add(time.Minute)
	e.feedDisk("disk-abc123", "0")
	e.it.WriteVerdict(e.review("disk-abc123", "replace_now", "done"))
	e.eng.Evaluate()
	if ps := e.issues(); len(ps) != 1 || ps[0].Severity != engine.SevCritical {
		t.Fatalf("replace_now: %+v", ps)
	}
	e.now = e.now.Add(time.Minute)
	e.feedDisk("disk-abc123", "0")
	e.it.WriteVerdict(e.review("disk-abc123", "healthy", "done"))
	e.eng.Evaluate()
	if ps := e.issues(); len(ps) != 1 || ps[0].State != engine.StateResolved {
		t.Fatalf("healthy after: %+v", ps)
	}
}

// A replaced drive: a new serial appears and the old component is gone. The
// old verdict item is retired (cleared once, then removed) so its issue
// closes; the new drive has none.
func TestReplacedDriveCloses(t *testing.T) {
	e := newItemEnv(t)
	e.manifest("smart-tests")
	e.feedDisk("disk-abc123", "0")
	e.it.WriteVerdict(e.review("disk-abc123", "replace_now", "done"))
	e.eng.Evaluate()
	if ps := e.issues(); len(ps) != 1 || ps[0].State == engine.StateResolved {
		t.Fatalf("before the swap: %+v", ps)
	}
	// The drive is pulled; the host keeps reporting, with a new drive.
	for i := 0; i < 50; i++ {
		e.now = e.now.Add(time.Hour)
		e.feedDisk("disk-def456", "0")
		e.st.Observe(state.Observation{Node: "host1", Key: "cpu_usage", Source: "server-status", Raw: "5", At: e.now})
		e.it.Update()
		e.eng.Evaluate()
	}
	ps := e.issues()
	if len(ps) != 1 || ps[0].State != engine.StateResolved {
		t.Fatalf("after the swap the issue stays open: %+v", ps)
	}
	if _, ok := e.item("disk-abc123/smart_verdict"); ok {
		t.Fatal("the old verdict item was not removed")
	}
	if _, ok := e.item("disk-def456/smart_verdict"); ok {
		t.Fatal("the new drive has a verdict without a review")
	}
}

func (e *itemEnv) minutes(n int, feed bool) {
	for i := 0; i < n; i++ {
		e.now = e.now.Add(time.Minute)
		if feed {
			e.feedDisk("disk-abc123", "0")
		}
		e.it.Update()
		e.eng.Evaluate()
	}
}

// Derived items never move a host's last-seen time: a host that goes silent
// reads stale and its runner item reads stale with it.
func TestSilentHostStaysStale(t *testing.T) {
	e := newItemEnv(t)
	e.manifest("smart-tests")
	e.feedDisk("disk-abc123", "0")
	e.grp = []RedundancyGroup{{Component: "raid-md0", Name: "md0", Level: "raid1", Members: []string{"disk-abc123", "disk-def456"}}}
	e.it.Update()
	e.minutes(30, false)
	n, _ := e.st.Node("host1")
	if got := e.st.NodeState(n); got != "stale" {
		t.Fatalf("node state %s, want stale (last seen %s)", got, n.LastSeen)
	}
	for _, k := range []string{"smart-tests/runner_failed", "raid-md0/smart_group_at_risk"} {
		it, ok := e.item(k)
		if !ok || !it.Seen.Before(e.now.Add(-25*time.Minute)) {
			t.Fatalf("%s: %+v", k, it)
		}
	}
	// No retirement after two days of silence: the host is not up.
	e.it.WriteVerdict(e.review("disk-abc123", "replace_now", "done"))
	e.now = e.now.Add(72 * time.Hour)
	e.it.Update()
	e.it.Update()
	if _, ok := e.item("disk-abc123/smart_verdict"); !ok {
		t.Fatal("a silent host lost its verdict item")
	}
}

// No other disk reports: silence is not evidence the disk was removed.
func TestNoRetireWithoutEvidence(t *testing.T) {
	e := newItemEnv(t)
	e.feedDisk("disk-abc123", "0")
	e.it.WriteVerdict(e.review("disk-abc123", "replace_now", "done"))
	e.eng.Evaluate()
	for i := 0; i < 60; i++ {
		e.now = e.now.Add(time.Hour)
		e.st.Observe(state.Observation{Node: "host1", Key: "cpu_usage", Source: "server-status", Raw: "5", At: e.now})
		e.it.Update()
		e.eng.Evaluate()
	}
	if it, ok := e.item("disk-abc123/smart_verdict"); !ok || it.Value != "3" {
		t.Fatalf("item %+v", it)
	}
	if ps := e.issues(); len(ps) != 1 || ps[0].State == engine.StateResolved {
		t.Fatalf("issues %+v", ps)
	}
}

// An unknown or incomplete layout keeps the group item and its issue.
func TestGroupKeptWithoutLayout(t *testing.T) {
	e := newItemEnv(t)
	e.groupEnv("raid1", []string{"abc123", "def456"}, map[string]bool{"abc123": true, "def456": true})
	e.eng.Evaluate()
	groupOpen := func() bool {
		for _, p := range e.issues() {
			if p.ItemKey == "raid-md0/smart_group_at_risk" && p.State != engine.StateResolved && p.Severity == engine.SevCritical {
				return true
			}
		}
		return false
	}
	if !groupOpen() {
		t.Fatal("no group issue")
	}
	e.noLayout, e.grp = true, nil
	for i := 0; i < 3; i++ {
		e.now = e.now.Add(time.Minute)
		e.feedDisk("disk-abc123", "0")
		e.feedDisk("disk-def456", "0")
		e.it.Update()
		e.it.Update()
		e.eng.Evaluate()
	}
	if got := e.atRisk(); got != "true" {
		t.Fatalf("without a layout: %s", got)
	}
	if !groupOpen() {
		t.Fatal("the group issue closed without a layout")
	}
}

// Skipped results do not reset the overdue clock.
func TestOverdueIgnoresSkipped(t *testing.T) {
	e := newItemEnv(t)
	e.manifest("smart-tests")
	e.feedDisk("disk-abc123", "0")
	e.addTest("disk-abc123", e.now.Add(-40*24*time.Hour))
	if _, _, err := e.db.InsertSmartTest(store.SmartTest{Node: "host1", Component: "disk-abc123", Type: "long", RunID: "r2",
		StartedAt: e.now.Add(-25 * time.Hour), EndedAt: e.now.Add(-24 * time.Hour), Result: "skipped", ReceivedAt: e.now}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.db.InsertSmartTest(store.SmartTest{Node: "host1", Component: "disk-abc123", Type: "short", RunID: "r3",
		StartedAt: e.now.Add(-2 * time.Hour), EndedAt: e.now.Add(-time.Hour), Result: "passed", ReceivedAt: e.now}); err != nil {
		t.Fatal(err)
	}
	e.it.Update()
	if it, _ := e.item("disk-abc123/smart_test_overdue"); it.Value != "true" {
		t.Fatalf("overdue %+v", it)
	}
}

// With disks: arrays only the members of the named arrays are measured.
func TestOverdueOnlyInScope(t *testing.T) {
	e := newItemEnv(t)
	e.manifest("smart-tests")
	p := `{"v":1,"config":{"smart_tests":{"type":"long","schedule":{"every":"monthly"},"disks":"arrays","arrays":["md0"],"exclude":[]}}}`
	if err := e.db.PutAgentConfig("host1", "v1.6.0", []byte(p), e.now); err != nil {
		t.Fatal(err)
	}
	e.feedDisk("disk-abc123", "0")
	e.feedDisk("disk-os0001", "0")
	e.grp = []RedundancyGroup{{Component: "raid-md0", Name: "md0", Level: "raid1", Members: []string{"disk-abc123", "disk-def456"}}}
	e.now = e.now.Add(45 * 24 * time.Hour)
	e.feedDisk("disk-abc123", "0")
	e.feedDisk("disk-os0001", "0")
	e.it.Update()
	if it, ok := e.item("disk-abc123/smart_test_overdue"); !ok || it.Value != "true" {
		t.Fatalf("member: %+v", it)
	}
	if _, ok := e.item("disk-os0001/smart_test_overdue"); ok {
		t.Fatal("overdue item for a disk outside the schedule")
	}
}

// A failed review over replace_now keeps the verdict and its open issue.
func TestFailedReviewKeepsReplaceIssue(t *testing.T) {
	e := newItemEnv(t)
	e.feedDisk("disk-abc123", "0")
	e.it.WriteVerdict(e.review("disk-abc123", "replace_now", "done"))
	e.eng.Evaluate()
	e.now = e.now.Add(time.Minute)
	e.feedDisk("disk-abc123", "0")
	e.it.WriteVerdict(e.review("disk-abc123", "", "failed"))
	e.it.Update()
	e.eng.Evaluate()
	it, _ := e.item("disk-abc123/smart_verdict")
	var a struct {
		Verdict      string
		ReviewFailed bool `json:"reviewFailed"`
	}
	if err := json.Unmarshal(it.Attributes, &a); err != nil || it.Value != "3" || !a.ReviewFailed || a.Verdict != "replace_now" {
		t.Fatalf("item %+v attrs %s", it, it.Attributes)
	}
	if ps := e.issues(); len(ps) != 1 || ps[0].State == engine.StateResolved || ps[0].Severity != engine.SevCritical {
		t.Fatalf("issues %+v", ps)
	}
}
