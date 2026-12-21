package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/config"
)

func smartTest(component, typ string, started time.Time, result string) SmartTest {
	return SmartTest{
		Node: "host1", Component: component, Serial: "ABC123", Device: "sda", Groups: []string{"md0"},
		Type: typ, RunID: "run-1", StartedAt: started, EndedAt: started.Add(8 * time.Hour),
		Result: result, Detail: "Completed without error", PowerOnHours: 41230,
		Payload: []byte(`{"smartctl":{"model_name":"Example HDD"},"arrays":[]}`),
	}
}

func TestResultInsertedOnce(t *testing.T) {
	s := openTemp(t)
	start := time.Date(2026, 12, 15, 1, 0, 30, 0, time.UTC)
	tt := smartTest("disk-abc123", "long", start, "passed")

	id, inserted, err := s.InsertSmartTest(tt)
	if err != nil || !inserted || id == 0 {
		t.Fatalf("first insert: id %d inserted %v err %v", id, inserted, err)
	}
	// The same result replayed by the broker after a reconnect.
	id2, inserted, err := s.InsertSmartTest(tt)
	if err != nil || inserted || id2 != id {
		t.Fatalf("replay: id %d (want %d) inserted %v err %v", id2, id, inserted, err)
	}
	got, err := s.SmartTests(SmartTestFilter{})
	if err != nil || len(got) != 1 {
		t.Fatalf("stored %d tests, err %v", len(got), err)
	}
	g := got[0]
	if g.Node != "host1" || g.Component != "disk-abc123" || g.Type != "long" || g.Result != "passed" ||
		!g.StartedAt.Equal(start) || len(g.Groups) != 1 || g.Groups[0] != "md0" || g.PowerOnHours != 41230 || g.ReportLost {
		t.Errorf("test %+v", g)
	}
	// A second test of the same disk, a later start, is a new row.
	if _, inserted, _ := s.InsertSmartTest(smartTest("disk-abc123", "long", start.Add(30*24*time.Hour), "passed")); !inserted {
		t.Error("a later test was not stored")
	}
	// The same start on another type is another test.
	if _, inserted, _ := s.InsertSmartTest(smartTest("disk-abc123", "short", start, "passed")); !inserted {
		t.Error("a short test with the same start was not stored")
	}
}

func TestReviewEnqueuedOncePerTest(t *testing.T) {
	s := openTemp(t)
	id, _, _ := s.InsertSmartTest(smartTest("disk-abc123", "long", time.Date(2026, 12, 15, 1, 0, 0, 0, time.UTC), "passed"))
	now := time.Date(2026, 12, 15, 20, 0, 0, 0, time.UTC)
	r1, err := s.EnqueueReview(SmartReview{TestID: &id, Node: "host1", Component: "disk-abc123", Trigger: "test", CreatedAt: now})
	if err != nil || r1 == 0 {
		t.Fatalf("enqueue: %d %v", r1, err)
	}
	r2, err := s.EnqueueReview(SmartReview{TestID: &id, Node: "host1", Component: "disk-abc123", Trigger: "test", CreatedAt: now})
	if err != nil || r2 != r1 {
		t.Fatalf("second enqueue returned %d (%v), want the first review %d", r2, err, r1)
	}
	// Manual reviews have no test and may repeat.
	a, _ := s.EnqueueReview(SmartReview{Node: "host1", Component: "disk-abc123", Trigger: "manual", CreatedAt: now})
	b, _ := s.EnqueueReview(SmartReview{Node: "host1", Component: "disk-abc123", Trigger: "manual", CreatedAt: now})
	if a == 0 || b == 0 || a == b {
		t.Errorf("manual reviews %d %d", a, b)
	}
}

func TestReviewQueueSurvivesReopenAndFinishes(t *testing.T) {
	path := t.TempDir() + "/p.db"
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 15, 20, 0, 0, 0, time.UTC)
	id1, _, _ := s.InsertSmartTest(smartTest("disk-abc123", "long", now.Add(-10*time.Hour), "passed"))
	id2, _, _ := s.InsertSmartTest(smartTest("disk-def456", "long", now.Add(-9*time.Hour), "failed"))
	first, _ := s.EnqueueReview(SmartReview{TestID: &id1, Node: "host1", Component: "disk-abc123", Trigger: "test", CreatedAt: now})
	s.EnqueueReview(SmartReview{TestID: &id2, Node: "host1", Component: "disk-def456", Trigger: "test", CreatedAt: now.Add(time.Minute)})
	s.Close()

	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	r, ok, err := s.NextPendingReview(now.Add(time.Hour))
	if err != nil || !ok || r.ID != first || r.State != "pending" || r.TestID == nil || *r.TestID != id1 {
		t.Fatalf("next: %+v ok %v err %v", r, ok, err)
	}
	if err := s.FinishReview(first, ReviewOutcome{State: "done", Target: "claudecode", Verdict: "watch", BaseVerdict: "healthy", Confidence: "medium",
		Summary: "s", Reasons: []byte(`[{"signal":"x"}]`), ArrayRisk: "none", Actions: []byte(`["a"]`), RawText: "{}", CostUSD: 0.02, Tokens: 900,
		FinishedAt: now.Add(2 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	next, ok, _ := s.NextPendingReview(now.Add(time.Hour))
	if !ok || next.ID == first {
		t.Fatalf("finished review still pending: %+v", next)
	}
	l, ok, err := s.LatestReview("disk-abc123")
	if err != nil || !ok || l.Verdict != "watch" || l.BaseVerdict != "healthy" || l.State != "done" || l.Target != "claudecode" || l.Tokens != 900 ||
		string(l.Actions) != `["a"]` || !l.FinishedAt.Equal(now.Add(2*time.Hour)) {
		t.Fatalf("latest %+v ok %v err %v", l, ok, err)
	}
	if _, ok, _ := s.LatestReview("disk-none"); ok {
		t.Error("review for an unknown component")
	}
}

// A review whose not_before is in the future is not offered yet.
func TestNextPendingReviewWaitsForNotBefore(t *testing.T) {
	s := openTemp(t)
	now := time.Date(2026, 12, 15, 20, 0, 0, 0, time.UTC)
	id, _, _ := s.InsertSmartTest(smartTest("disk-abc123", "long", now.Add(-time.Hour), "passed"))
	s.EnqueueReview(SmartReview{TestID: &id, Node: "host1", Component: "disk-abc123", Trigger: "test", CreatedAt: now, NotBefore: now.Add(time.Hour)})
	if _, ok, _ := s.NextPendingReview(now); ok {
		t.Error("offered before not_before")
	}
	if _, ok, _ := s.NextPendingReview(now.Add(time.Hour)); !ok {
		t.Error("not offered at not_before")
	}
}

func TestReportLostIsKept(t *testing.T) {
	s := openTemp(t)
	tt := smartTest("disk-abc123", "long", time.Date(2026, 12, 15, 1, 0, 0, 0, time.UTC), "passed")
	tt.ReportLost, tt.Payload = true, nil
	s.InsertSmartTest(tt)
	got, _ := s.SmartTests(SmartTestFilter{Component: "disk-abc123"})
	if len(got) != 1 || !got[0].ReportLost || len(got[0].Payload) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestPayloadRetentionKeepsNewestThree(t *testing.T) {
	s := openTemp(t)
	base := time.Date(2024, 1, 10, 1, 0, 0, 0, time.UTC)
	// Disk A: 5 monthly tests from Jan 2024; disk B: 2 tests. All older than the cutoff.
	for i := 0; i < 5; i++ {
		s.InsertSmartTest(smartTest("disk-a", "long", base.AddDate(0, i, 0), "passed"))
	}
	for i := 0; i < 2; i++ {
		s.InsertSmartTest(smartTest("disk-b", "long", base.AddDate(0, i, 0), "passed"))
	}
	// A recent test of disk A is inside the window, so it keeps its payload and is newer than the 3.
	s.InsertSmartTest(smartTest("disk-a", "long", time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC), "passed"))

	cutoff := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	n, err := s.PruneStore("smart", cutoff)
	if err != nil {
		t.Fatal(err)
	}
	// Disk A: 6 tests, 3 newest keep (the recent one and the two latest of 2024), so 3 of the old five are cleared; disk B keeps both.
	if n != 3 {
		t.Errorf("cleared %d payloads, want 3", n)
	}
	all, _ := s.SmartTests(SmartTestFilter{})
	if len(all) != 8 {
		t.Fatalf("rows deleted: %d left, want 8", len(all))
	}
	withPayload := map[string]int{}
	for _, tt := range all {
		if len(tt.Payload) > 0 {
			withPayload[tt.Component]++
		}
	}
	if withPayload["disk-a"] != 3 || withPayload["disk-b"] != 2 {
		t.Errorf("payloads kept: %v", withPayload)
	}
	// Running again changes nothing.
	if n, _ := s.PruneStore("smart", cutoff); n != 0 {
		t.Errorf("second run cleared %d", n)
	}
}

func TestSmartRetentionDefaultsToTwoYears(t *testing.T) {
	var cfg config.Config
	d := 730
	cfg.Storage.Retention.SmartPayloadDays = &d
	if got := RetentionPolicy(cfg)["smart"]; got != 730*24*time.Hour {
		t.Errorf("policy %v", got)
	}
}

func TestSmartReviewListsAndRelease(t *testing.T) {
	s := openTemp(t)
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	id, _, _ := s.InsertSmartTest(smartTest("disk-abc123", "long", now.Add(-10*time.Hour), "passed"))
	if got, ok, err := s.SmartTestByID(id); err != nil || !ok || got.Component != "disk-abc123" {
		t.Fatalf("SmartTestByID = %+v %v %v", got, ok, err)
	}
	if _, ok, _ := s.SmartTestByID(id + 99); ok {
		t.Fatal("unknown test id found")
	}
	r1, _ := s.EnqueueReview(SmartReview{TestID: &id, Node: "host1", Component: "disk-abc123", Trigger: "test", CreatedAt: now.Add(-time.Hour)})
	r2, _ := s.EnqueueReview(SmartReview{Node: "host1", Component: "disk-abc123", Trigger: "manual", CreatedAt: now})
	list, err := s.SmartReviews("disk-abc123", 0)
	if err != nil || len(list) != 2 || list[0].ID != r2 {
		t.Fatalf("SmartReviews = %+v %v", list, err)
	}
	if err := s.FinishReview(r1, ReviewOutcome{State: "deferred", NotBefore: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.ReleaseDeferredReviews(now); n != 0 {
		t.Fatalf("released %d before its time", n)
	}
	if n, _ := s.ReleaseDeferredReviews(now.Add(2 * time.Hour)); n != 1 {
		t.Fatalf("released %d, want 1", n)
	}
}

// Migration 0039 adds the base verdict; reviews stored before it have none.
func TestMigration0039(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.db")
	s := openAt(t, path, 38)
	t.Cleanup(func() { s.db.Close() })
	mustExec(t, s.db, `INSERT INTO smart_reviews (node, component, trigger, state, verdict, created_at) VALUES ('host1', 'disk-ser0001', 'manual', 'done', 'replace_soon', '2026-12-20T04:00:00Z')`)
	if err := s.migrateTo(0); err != nil {
		t.Fatal(err)
	}
	r, ok, err := s.LatestReview("disk-ser0001")
	if err != nil || !ok || r.Verdict != "replace_soon" || r.BaseVerdict != "" {
		t.Fatalf("old review after migration: %+v ok %v err %v", r, ok, err)
	}
}
