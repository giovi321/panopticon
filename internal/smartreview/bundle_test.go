package smartreview

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/disks"
	"github.com/giovi321/panopticon/internal/store"
)

func sampleInput(t *testing.T) BundleInput {
	t.Helper()
	payload, err := os.ReadFile("testdata/payload.json")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 15, 20, 0, 0, 0, time.UTC)
	score := 62
	partner := 91
	var tests []store.SmartTest
	for i := 0; i < 15; i++ {
		tests = append(tests, store.SmartTest{Type: "long", Result: "passed",
			EndedAt: now.AddDate(0, -i, 0)})
	}
	var reviews []store.SmartReview
	for i := 0; i < 9; i++ {
		reviews = append(reviews, store.SmartReview{Verdict: "watch", Confidence: "medium", Summary: "stable",
			State: "done", CreatedAt: now.AddDate(0, -i, 0)})
	}
	var pts []HistoryPoint
	for d := 0; d < 300; d++ {
		pts = append(pts, HistoryPoint{At: now.AddDate(0, 0, -300+d), V: float64(d / 20)})
	}
	return BundleInput{
		Now: now, Trigger: "test",
		Drive: Drive{Host: "host1", Component: "disk-abc123", Name: "sda", Model: "Example HDD 12TB", Serial: "ABC123",
			Firmware: "FW01", Capacity: "12 TB", Rotation: "7200 rpm", PowerOnHours: 41230},
		Test: &store.SmartTest{Type: "long", Result: "failed", Detail: "read failure", StartedAt: now.Add(-18 * time.Hour),
			EndedAt: now, Payload: payload},
		Series: []Series{
			{Item: "disk_pending_sectors", Points: pts},
			{Item: "disk_reallocated", Points: []HistoryPoint{{At: now.AddDate(0, -6, 0), V: 0}, {At: now.AddDate(0, -3, 0), V: 0}, {At: now, V: 0}}},
		},
		Tests: tests, Reviews: reviews,
		Groups: []Group{{Name: "md0", Level: "raid1", State: "clean", SyncAction: "idle", Members: []Member{
			{Device: "sda", Serial: "ABC123", Score: &score, LatestTest: "failed", LatestVerdict: "watch"},
			{Device: "sdb", Serial: "DEF456", Score: &partner, LatestTest: "passed", LatestVerdict: "healthy"},
		}}},
		Score: &score, ScoreReasons: []disks.Reason{{Label: "pending sectors", Points: -30}},
	}
}

func TestBundleSectionsOrder(t *testing.T) {
	out, err := BuildBundle(sampleInput(t))
	if err != nil {
		t.Fatal(err)
	}
	last := -1
	for _, h := range []string{"## Drive", "## This test", "## SMART report", "## History", "## Array", "## Health score", "## Instructions"} {
		i := strings.Index(out, h+"\n")
		if i < 0 {
			t.Fatalf("section %q missing", h)
		}
		if i < last {
			t.Fatalf("section %q is out of order", h)
		}
		last = i
	}
	for _, want := range []string{"Current_Pending_Sector", "pending sectors", "DEF456", "replace_now"} {
		if !strings.Contains(out, want) {
			t.Errorf("bundle lacks %q", want)
		}
	}
	if n := strings.Count(out, "| long |"); n != 12 {
		t.Errorf("recent tests: got %d rows, want 12", n)
	}
	if n := strings.Count(out, "| watch | medium |"); n != 6 {
		t.Errorf("recent reviews: got %d rows, want 6", n)
	}
}

func TestBundleCapped(t *testing.T) {
	in := sampleInput(t)
	in.MaxBytes = 6000
	big := make([]byte, 0, 200000)
	big = append(big, `{"smartctl":{"log":"`...)
	for len(big) < 150000 {
		big = append(big, "abcdefghij"...)
	}
	big = append(big, `"}}`...)
	in.Test.Payload = big
	out, err := BuildBundle(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) > 6000 {
		t.Fatalf("bundle is %d bytes, cap 6000", len(out))
	}
	if !strings.Contains(out, "## Instructions") || !strings.Contains(out, "## Array") {
		t.Error("cap must cut the report, not the other sections")
	}
	if !strings.Contains(out, "truncated") {
		t.Error("a cut must be marked")
	}
}

func TestBundleNameDriveBySerial(t *testing.T) {
	out, err := BuildBundle(sampleInput(t))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "serial ABC123") {
		t.Error("drive is not named by serial")
	}
	if !strings.Contains(out, "serial DEF456") {
		t.Error("array member is not named by serial")
	}
	if !strings.Contains(out, "letters change between boots") {
		t.Error("the bundle must say device letters are not identity")
	}
}

func TestBundleHistoryReduced(t *testing.T) {
	out, err := BuildBundle(sampleInput(t))
	if err != nil {
		t.Fatal(err)
	}
	// 300 daily points of a changing counter reduce to at most ~44 weekly ones.
	if n := strings.Count(out, "disk_pending_sectors"); n > 1 {
		t.Errorf("series named %d times", n)
	}
	i := strings.Index(out, "disk_reallocated")
	if i < 0 {
		t.Fatal("unchanged series missing")
	}
	line := out[i:]
	line = line[:strings.Index(line, "\n")]
	if strings.Count(line, "=") != 2 {
		t.Errorf("unchanged counter should show first and last only: %q", line)
	}
}
