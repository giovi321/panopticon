package ingest

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/store"
)

func smartSS(t *testing.T) (clockSS, *store.Store) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	c := newClockSS()
	c.Smart = db
	return c, db
}

const smartBase = "server-status/host1/panopticon/smart/"

func resultPayload(component, typ, started, result string, extra string) string {
	return fmt.Sprintf(`{"v":1,"run":"2026-12-15T01:00:00Z","component":%q,"device":"sda","serial":"ABC123","model":"Example HDD 12TB",
 "groups":["md0"],"type":%q,"started":%q,"ended":"2026-12-15T19:42:10Z","result":%q,"detail":"Completed without error",
 "lba_first_error":null,"power_on_hours":41230,"retries":0,
 "smartctl":{"model_name":"Example HDD 12TB"},"arrays":[{"name":"md0","level":"raid1","state":"clean"}],
 "at":"2026-12-15T19:42:11Z"%s}`, component, typ, started, result, extra)
}

func pendingReviews(t *testing.T, db *store.Store) []store.SmartReview {
	t.Helper()
	var out []store.SmartReview
	far := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
	for {
		r, ok, err := db.NextPendingReview(far)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			return out
		}
		out = append(out, r)
		if err := db.FinishReview(r.ID, store.ReviewOutcome{State: "done", FinishedAt: far}); err != nil {
			t.Fatal(err)
		}
	}
}

// A retained result replayed after a restart or reconnect is dropped by the
// key: one row, one review.
func TestResultInsertedOnce(t *testing.T) {
	c, db := smartSS(t)
	p := resultPayload("disk-abc123", "long", "2026-12-15T01:00:30Z", "passed", "")
	topic := smartBase + "result/disk-abc123"
	c.Handle(topic, []byte(p), true)
	c.Handle(topic, []byte(p), true) // reconnect replay
	// A restarted Panopticon: same database, new ingest.
	c2 := newClockSS()
	c2.Smart = db
	c2.Handle(topic, []byte(p), true)

	got, _ := db.SmartTests(store.SmartTestFilter{})
	if len(got) != 1 {
		t.Fatalf("%d tests stored, want 1", len(got))
	}
	g := got[0]
	if g.Node != "host1" || g.Component != "disk-abc123" || g.Serial != "ABC123" || g.Device != "sda" || g.Type != "long" ||
		g.Result != "passed" || g.RunID != "2026-12-15T01:00:00Z" || g.PowerOnHours != 41230 ||
		!g.EndedAt.Equal(time.Date(2026, 12, 15, 19, 42, 10, 0, time.UTC)) || !strings.Contains(string(g.Payload), `"arrays"`) ||
		!strings.Contains(string(g.Payload), `"smartctl"`) {
		t.Errorf("stored %+v payload %s", g, g.Payload)
	}
	if revs := pendingReviews(t, db); len(revs) != 1 || revs[0].Trigger != "test" || revs[0].Component != "disk-abc123" ||
		revs[0].Node != "host1" || revs[0].TestID == nil || *revs[0].TestID != g.ID {
		t.Errorf("reviews %+v", revs)
	}
}

func TestResultReviewRules(t *testing.T) {
	cases := []struct {
		typ, result string
		reviewed    bool
		extra       string
	}{
		{"long", "passed", true, ""},
		{"long", "failed", true, ""},
		{"short", "failed", true, ""},
		{"short", "passed", false, ""},
		{"long", "aborted", false, ""},
		{"long", "timeout", false, ""},
		{"long", "skipped", false, ""},
		{"long", "error", false, ""},
		{"short", "error", false, ""},
		// A result whose report the agent lost is stored, never reviewed.
		{"long", "passed", false, `,"report_lost":true`},
		{"long", "failed", false, `,"report_lost":true`},
	}
	for _, tc := range cases {
		name := tc.typ + "/" + tc.result + tc.extra
		t.Run(name, func(t *testing.T) {
			c, db := smartSS(t)
			c.Handle(smartBase+"result/disk-abc123", []byte(resultPayload("disk-abc123", tc.typ, "2026-12-15T01:00:30Z", tc.result, tc.extra)), true)
			if got, _ := db.SmartTests(store.SmartTestFilter{}); len(got) != 1 {
				t.Fatalf("not stored: %d", len(got))
			} else if got[0].ReportLost != strings.Contains(tc.extra, "report_lost") {
				t.Errorf("report_lost = %v", got[0].ReportLost)
			}
			if n := len(pendingReviews(t, db)); (n == 1) != tc.reviewed || n > 1 {
				t.Errorf("%d reviews queued, reviewed want %v", n, tc.reviewed)
			}
		})
	}
}

func TestResultOutsideTheContractIsIgnored(t *testing.T) {
	c, db := smartSS(t)
	topic := smartBase + "result/disk-abc123"
	c.Handle(topic, []byte(`{"v":2,"component":"disk-abc123"}`), true)
	c.Handle(topic, []byte(`not json`), true)
	c.Handle(topic, []byte(``), true) // a cleared retained topic
	// no component, no start, no result
	c.Handle(topic, []byte(`{"v":1,"type":"long","result":"passed"}`), true)
	c.Handle(topic, []byte(resultPayload("disk-abc123", "long", "2026-12-15T01:00:30Z", "bogus", "")), true)
	if got, _ := db.SmartTests(store.SmartTestFilter{}); len(got) != 0 {
		t.Fatalf("stored %+v", got)
	}
}

func TestStateHeldInMemory(t *testing.T) {
	c, db := smartSS(t)
	const st = `{"v":1,"enabled":true,"next_run":"2027-01-15T01:00:00+01:00",
 "run":{"id":"2026-12-15T01:00:00Z","state":"running","disks":[{"component":"disk-abc123","state":"testing","progress":40},
 {"component":"disk-def456","state":"waiting","reason":"group md0 busy"}]},"last_error":null,"at":"2026-12-15T09:10:00Z"}`
	c.Handle(smartBase+"state", []byte(st), true)
	v, ok := c.st.SmartRun("host1")
	if !ok || !v.Enabled || v.RunID != "2026-12-15T01:00:00Z" || v.RunState != "running" || len(v.Disks) != 2 ||
		v.Disks[0].Component != "disk-abc123" || v.Disks[0].State != "testing" || v.Disks[0].Progress != 40 ||
		v.Disks[1].Reason != "group md0 busy" || v.NextRun != "2027-01-15T01:00:00+01:00" || v.LastError != "" {
		t.Fatalf("run view %+v ok %v", v, ok)
	}
	// The next retained copy replaces the view.
	c.Handle(smartBase+"state", []byte(`{"v":1,"enabled":true,"run":null,"last_error":"smartctl missing","at":"2026-12-15T10:00:00Z"}`), false)
	v, _ = c.st.SmartRun("host1")
	if v.RunID != "" || len(v.Disks) != 0 || v.LastError != "smartctl missing" {
		t.Errorf("replaced view %+v", v)
	}
	if _, ok := c.st.SmartRun("host2"); ok {
		t.Error("view for a node that sent none")
	}
	// Nothing reached the database.
	if n, _ := db.SmartTests(store.SmartTestFilter{}); len(n) != 0 {
		t.Errorf("state stored tests: %+v", n)
	}
	if _, ok, _ := db.NextPendingReview(time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)); ok {
		t.Error("state queued a review")
	}
}

func TestEventNotStored(t *testing.T) {
	c, db := smartSS(t)
	ev := func(s string) { c.Handle(smartBase+"event", []byte(s), false) }
	ev(`{"v":1,"event":"run_started","at":"2026-12-15T01:00:00Z","run":"r1","disks":["disk-abc123","disk-def456"]}`)
	v, ok := c.st.SmartRun("host1")
	if !ok || v.RunID != "r1" || v.RunState != "running" || len(v.Disks) != 2 || v.Disks[0].State != "waiting" {
		t.Fatalf("after run_started %+v", v)
	}
	ev(`{"v":1,"event":"test_started","at":"2026-12-15T01:00:30Z","run":"r1","component":"disk-abc123","device":"sda","type":"long","estimate":28800}`)
	ev(`{"v":1,"event":"test_deferred","at":"2026-12-15T01:00:31Z","run":"r1","component":"disk-def456","reason":"group md0 busy"}`)
	v, _ = c.st.SmartRun("host1")
	if v.Disks[0].State != "testing" || v.Disks[1].State != "waiting" || v.Disks[1].Reason != "group md0 busy" {
		t.Fatalf("after start and defer %+v", v)
	}
	ev(`{"v":1,"event":"test_finished","at":"2026-12-15T19:42:10Z","run":"r1","component":"disk-abc123","result":"passed"}`)
	ev(`{"v":1,"event":"runner_error","at":"2026-12-15T19:43:00Z","run":"r1","stage":"start","component":"disk-abc123","command":"smartctl -t long /dev/sda","exit":2,"stderr":"smartctl failed"}`)
	ev(`{"v":1,"event":"run_finished","at":"2026-12-15T20:00:00Z","run":"r1","counts":{"passed":1,"failed":0}}`)
	v, _ = c.st.SmartRun("host1")
	if v.Disks[0].State != "finished" || v.Disks[0].Result != "passed" || v.RunState != "finished" || v.LastError != "start: smartctl failed" {
		t.Errorf("end view %+v", v)
	}
	if n, _ := db.SmartTests(store.SmartTestFilter{}); len(n) != 0 {
		t.Errorf("events stored tests: %+v", n)
	}
	if _, ok, _ := db.NextPendingReview(time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)); ok {
		t.Error("events queued a review")
	}
	// A retained event is a misconfigured publisher replaying the past.
	c.Handle(smartBase+"event", []byte(`{"v":1,"event":"run_started","run":"old","disks":["disk-x"]}`), true)
	if v, _ := c.st.SmartRun("host1"); v.RunID != "r1" {
		t.Errorf("retained event applied: %+v", v)
	}
}

func TestManifestKeepsSmartTests(t *testing.T) {
	c, _ := smartSS(t)
	c.Handle("server-status/host1/panopticon/manifest", []byte(`{"v":1,"agent":"server-status","version":"v1.6.0","node":"host1",
 "features":["config","smart-tests"],"at":"2026-12-15T00:00:00Z",
 "smart_tests":{"type":"long","schedule":"monthly","disks":"all","arrays":[],"exclude":[]}}`), true)
	a, ok := c.st.Agent("host1")
	if !ok || !a.HasSmartTests() || !strings.Contains(string(a.SmartTests), `"schedule":"monthly"`) {
		t.Fatalf("agent %+v", a)
	}
	// An agent without the feature has none.
	c.Handle("server-status/host2/panopticon/manifest", []byte(`{"v":1,"version":"v1.5.0","features":["config"],"at":"2026-12-15T00:00:00Z"}`), true)
	if b, _ := c.st.Agent("host2"); b.HasSmartTests() || len(b.SmartTests) != 0 {
		t.Errorf("agent %+v", b)
	}
	// A later manifest without the block clears it.
	c.Handle("server-status/host1/panopticon/manifest", []byte(`{"v":1,"version":"v1.6.0","features":["smart-tests"],"at":"2026-12-16T00:00:00Z"}`), true)
	if a, _ := c.st.Agent("host1"); len(a.SmartTests) != 0 || !a.HasSmartTests() {
		t.Errorf("agent %+v", a)
	}
}

// A runner_error without text leaves the error the state topic set.
func TestRunnerErrorWithoutTextKeepsLastError(t *testing.T) {
	c, _ := smartSS(t)
	c.Handle(smartBase+"state", []byte(`{"v":1,"enabled":true,"last_error":"boom","at":"2026-12-15T10:00:00Z"}`), true)
	c.Handle(smartBase+"event", []byte(`{"v":1,"event":"runner_error","run":"r1"}`), false)
	if v, _ := c.st.SmartRun("host1"); v.LastError != "boom" {
		t.Errorf("last error %q", v.LastError)
	}
}

func TestEmptyStateClearsTheView(t *testing.T) {
	c, _ := smartSS(t)
	c.Handle(smartBase+"state", []byte(`{"v":1,"enabled":true,"run":{"id":"r","state":"running","disks":[{"component":"disk-abc123","state":"finished","result":"passed"}]},"at":"2026-12-15T10:00:00Z"}`), true)
	if v, _ := c.st.SmartRun("host1"); len(v.Disks) != 1 || v.Disks[0].Result != "passed" {
		t.Fatalf("view %+v", v)
	}
	c.Handle(smartBase+"state", nil, true)
	if _, ok := c.st.SmartRun("host1"); ok {
		t.Error("view kept after the topic was cleared")
	}
}

// failingEnqueue fails its first EnqueueReview.
type failingEnqueue struct {
	*store.Store
	failed bool
}

func (f *failingEnqueue) EnqueueReview(r store.SmartReview) (int64, error) {
	if !f.failed {
		f.failed = true
		return 0, fmt.Errorf("database is busy")
	}
	return f.Store.EnqueueReview(r)
}

// A review lost between the insert and the enqueue is queued by the replay,
// and only once.
func TestReviewQueuedByReplayAfterFailedEnqueue(t *testing.T) {
	c, db := smartSS(t)
	c.Smart = &failingEnqueue{Store: db}
	p := []byte(resultPayload("disk-abc123", "long", "2026-12-15T01:00:30Z", "failed", ""))
	topic := smartBase + "result/disk-abc123"
	c.Handle(topic, p, true)
	if _, ok, _ := db.NextPendingReview(time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)); ok {
		t.Fatal("review queued although the enqueue failed")
	}
	c.Handle(topic, p, true)
	c.Handle(topic, p, true)
	if n := len(pendingReviews(t, db)); n != 1 {
		t.Errorf("%d reviews after the replay, want 1", n)
	}
	if got, _ := db.SmartTests(store.SmartTestFilter{}); len(got) != 1 {
		t.Errorf("%d tests", len(got))
	}
}

// The agent's smartctl exit bits are kept in the stored payload; a result
// without them stores none.
func TestResultKeepsExitBits(t *testing.T) {
	c, db := smartSS(t)
	c.Handle(smartBase+"result/disk-abc123", []byte(resultPayload("disk-abc123", "long", "2026-12-15T01:00:30Z", "failed", `,"smartctl_exit_bits":24`)), true)
	c.Handle(smartBase+"result/disk-def456", []byte(resultPayload("disk-def456", "long", "2026-12-15T01:00:30Z", "passed", "")), true)
	var withBits, without int
	for _, comp := range []string{"disk-abc123", "disk-def456"} {
		ts, err := db.SmartTests(store.SmartTestFilter{Component: comp, Limit: 5})
		if err != nil || len(ts) != 1 {
			t.Fatalf("%s: %v %d", comp, err, len(ts))
		}
		var m map[string]any
		if err := json.Unmarshal(ts[0].Payload, &m); err != nil {
			t.Fatal(err)
		}
		if v, ok := m["smartctl_exit_bits"]; ok {
			if v != float64(24) {
				t.Errorf("exit bits %v", v)
			}
			withBits++
		} else {
			without++
		}
	}
	if withBits != 1 || without != 1 {
		t.Errorf("with %d without %d", withBits, without)
	}
}

// A disk whose test never started (skipped, or an error before the start)
// comes with no start time. It is kept with its end time as the start, once
// across replays. Any other result still needs a start time.
func TestNeverStartedResultKeptWithEndTime(t *testing.T) {
	for _, res := range []string{"skipped", "error"} {
		t.Run(res, func(t *testing.T) {
			c, db := smartSS(t)
			topic := smartBase + "result/disk-abc123"
			p := []byte(resultPayload("disk-abc123", "long", "", res, ""))
			c.Handle(topic, p, true)
			c.Handle(topic, p, true) // reconnect replay
			got, _ := db.SmartTests(store.SmartTestFilter{})
			if len(got) != 1 {
				t.Fatalf("%d tests stored, want 1", len(got))
			}
			end := time.Date(2026, 12, 15, 19, 42, 10, 0, time.UTC)
			if !got[0].StartedAt.Equal(end) || !got[0].EndedAt.Equal(end) || got[0].Result != res {
				t.Errorf("stored %+v", got[0])
			}
		})
	}
	c, db := smartSS(t)
	c.Handle(smartBase+"result/disk-abc123", []byte(resultPayload("disk-abc123", "long", "", "passed", "")), true)
	if got, _ := db.SmartTests(store.SmartTestFilter{}); len(got) != 0 {
		t.Fatalf("a passed result without a start was stored: %+v", got)
	}
}
