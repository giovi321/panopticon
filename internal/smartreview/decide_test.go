package smartreview

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/store"
)

// attr is one ATA attribute of a test report.
type attr struct {
	id                 int
	name               string
	value, thresh, raw int
	whenFailed         string
}

func ataReport(passed bool, attrs ...attr) []byte {
	var table []map[string]any
	for _, a := range attrs {
		table = append(table, map[string]any{"id": a.id, "name": a.name, "value": a.value, "worst": a.value,
			"thresh": a.thresh, "when_failed": a.whenFailed, "raw": map[string]any{"value": a.raw}})
	}
	b, _ := json.Marshal(map[string]any{"smartctl": map[string]any{
		"smart_status":         map[string]any{"passed": passed},
		"ata_smart_attributes": map[string]any{"table": table},
	}})
	return b
}

func realloc(raw int) attr {
	return attr{id: 5, name: "Reallocated_Sector_Ct", value: 100, thresh: 10, raw: raw}
}

var t0 = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

// drive builds a review input whose triggering test is the last report;
// earlier reports are older tests, one day apart.
func drive(result string, payloads ...[]byte) BundleInput {
	in := BundleInput{Drive: Drive{Host: "host1", Component: "disk-ser0001", Serial: "SER0001"}}
	for i, p := range payloads {
		t := store.SmartTest{ID: int64(i + 1), Type: "long", Result: "passed", Payload: p,
			StartedAt: t0.AddDate(0, 0, i), EndedAt: t0.AddDate(0, 0, i).Add(8 * time.Hour)}
		in.Tests = append(in.Tests, t)
	}
	last := in.Tests[len(in.Tests)-1]
	last.Result = result
	in.Tests[len(in.Tests)-1] = last
	in.Test = &last
	return in
}

func wantDecision(t *testing.T, d Decision, base, verdict, risk string) {
	t.Helper()
	if d.Base != base || d.Verdict != verdict || d.ArrayRisk != risk {
		t.Fatalf("decision %s/%s/%s, want %s/%s/%s; why %q", d.Base, d.Verdict, d.ArrayRisk, base, verdict, risk, d.Why)
	}
}

func TestDecideClean(t *testing.T) {
	d := Decide(drive("passed", ataReport(true, realloc(0), attr{id: 197, name: "Current_Pending_Sector", value: 100, raw: 0})))
	wantDecision(t, d, "healthy", "healthy", "none")
	if len(d.Why) != 0 {
		t.Errorf("why %q, want none", d.Why)
	}
}

// An old drive with a past temperature crossing, vendor-encoded error rates,
// CRC errors and a high load cycle count is healthy: none of it is a failure
// counter.
func TestDecideAgeAndTemperatureHistoryAreHealthy(t *testing.T) {
	d := Decide(drive("passed", ataReport(true, realloc(0),
		attr{id: 1, name: "Raw_Read_Error_Rate", value: 81, thresh: 6, raw: 114895169},
		attr{id: 9, name: "Power_On_Hours", value: 62, thresh: 0, raw: 34084},
		attr{id: 190, name: "Airflow_Temperature_Cel", value: 57, thresh: 40, raw: 43, whenFailed: "past"},
		attr{id: 193, name: "Load_Cycle_Count", value: 90, thresh: 0, raw: 20754},
		attr{id: 199, name: "UDMA_CRC_Error_Count", value: 200, thresh: 0, raw: 3})))
	wantDecision(t, d, "healthy", "healthy", "none")
}

func TestDecidePastCrossingOnPredictiveAttributeIsWatch(t *testing.T) {
	a := realloc(0)
	a.whenFailed = "past"
	wantDecision(t, Decide(drive("passed", ataReport(true, a))), "watch", "watch", "none")
}

func TestDecideAttributeAtThresholdNowIsWatch(t *testing.T) {
	d := Decide(drive("passed", ataReport(true, attr{id: 3, name: "Spin_Up_Time", value: 21, thresh: 21, raw: 0})))
	wantDecision(t, d, "watch", "watch", "none")
}

func TestDecideReallocatedGrowth(t *testing.T) {
	cases := []struct {
		name string
		raws []int
		want string
	}{
		{"stable above 0", []int{1, 1}, "watch"},
		{"rose once", []int{0, 2}, "replace_soon"},
		{"rose twice", []int{0, 2, 5}, "replace_now"},
		{"rose then stable", []int{0, 2, 2}, "watch"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var ps [][]byte
			for _, r := range c.raws {
				ps = append(ps, ataReport(true, realloc(r)))
			}
			d := Decide(drive("passed", ps...))
			wantDecision(t, d, c.want, c.want, "none")
		})
	}
}

func TestDecideImminentSigns(t *testing.T) {
	cases := map[string][]byte{
		"pending":         ataReport(true, attr{id: 197, name: "Current_Pending_Sector", value: 100, raw: 8}),
		"offline uncor":   ataReport(true, attr{id: 198, name: "Offline_Uncorrectable", value: 100, raw: 1}),
		"status failed":   ataReport(false),
		"nvme critical":   []byte(`{"smartctl":{"smart_status":{"passed":true},"nvme_smart_health_information_log":{"critical_warning":4,"media_errors":0}}}`),
		"fixture pending": nil,
	}
	for name, p := range cases {
		t.Run(name, func(t *testing.T) {
			if p == nil {
				var err error
				if p, err = readFixture(); err != nil {
					t.Fatal(err)
				}
			}
			wantDecision(t, Decide(drive("passed", p)), "replace_now", "replace_now", "none")
		})
	}
}

func TestDecideNVMeWear(t *testing.T) {
	p := []byte(`{"smartctl":{"smart_status":{"passed":true},"nvme_smart_health_information_log":{"critical_warning":0,"media_errors":0,"available_spare":100,"available_spare_threshold":10,"percentage_used":100}}}`)
	wantDecision(t, Decide(drive("passed", p)), "replace_soon", "replace_soon", "none")
}

// The newest test that passed or failed counts; a later timeout says nothing
// about the media, and a later pass supersedes an old failure.
func TestDecideTestResults(t *testing.T) {
	clean := ataReport(true, realloc(0))
	in := drive("timeout", clean, clean)
	in.Tests[0].Result = "failed"
	wantDecision(t, Decide(in), "replace_now", "replace_now", "none")

	in = drive("passed", clean, clean)
	in.Tests[0].Result = "failed"
	wantDecision(t, Decide(in), "healthy", "healthy", "none")

	in = drive("timeout", clean, clean)
	wantDecision(t, Decide(in), "healthy", "healthy", "none")
}

func TestDecideNoReportIsWatch(t *testing.T) {
	d := Decide(drive("passed", []byte(`{"smartctl":{"model_name":"Example HDD"}}`)))
	wantDecision(t, d, "watch", "watch", "none")
}

func TestDecideArray(t *testing.T) {
	clean := ataReport(true, realloc(0))
	self := Member{Component: "disk-ser0001", Serial: "SER0001"}
	cases := []struct {
		name          string
		state, sync   string
		partner       Member
		verdict, risk string
	}{
		{"healthy partner", "clean", "idle", Member{Serial: "SER0002", LatestTest: "passed", Pending: f(0), Reallocated: f(0), OfflineUncor: f(0)}, "healthy", "none"},
		{"partner timed out", "clean", "idle", Member{Serial: "SER0002", LatestTest: "timeout", Pending: f(0), Reallocated: f(0), OfflineUncor: f(0)}, "healthy", "none"},
		{"partner base watch", "clean", "idle", Member{Serial: "SER0002", LatestTest: "passed", BaseVerdict: "watch"}, "healthy", "reduced"},
		{"partner stable reallocated", "clean", "idle", Member{Serial: "SER0002", LatestTest: "passed", Pending: f(0), Reallocated: f(1), OfflineUncor: f(0)}, "healthy", "reduced"},
		{"partner pending", "clean", "idle", Member{Serial: "SER0002", LatestTest: "passed", Pending: f(3)}, "watch", "at_risk"},
		{"partner base replace_soon", "clean", "idle", Member{Serial: "SER0002", BaseVerdict: "replace_soon"}, "watch", "at_risk"},
		{"degraded", "clean, degraded", "idle", Member{Serial: "SER0002"}, "watch", "at_risk"},
		{"rebuilding", "active", "recover", Member{Serial: "SER0002"}, "watch", "at_risk"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := drive("passed", clean)
			in.Groups = []Group{{Name: "md0", Level: "raid1", State: c.state, SyncAction: c.sync, Members: []Member{self, c.partner}}}
			wantDecision(t, Decide(in), "healthy", c.verdict, c.risk)
		})
	}
	// The raise is one step and stops at replace_now.
	in := drive("failed", clean)
	in.Groups = []Group{{Name: "md0", State: "degraded"}}
	wantDecision(t, Decide(in), "replace_now", "replace_now", "at_risk")
}

func readFixture() ([]byte, error) {
	b, err := os.ReadFile("testdata/payload.json")
	if err != nil {
		return nil, fmt.Errorf("fixture: %w", err)
	}
	return b, nil
}

// The model's reply cannot change the verdict: the service stores the
// computed one, and the bundle states it.
func TestServiceKeepsComputedVerdict(t *testing.T) {
	reply := `{"base_verdict":"replace_soon","verdict":"replace_soon","confidence":"high","summary":"Looks bad.","reasons":[],"array_risk":"none","actions":[]}`
	tgt := &script{id: "a", steps: []step{{text: reply}}}
	e := newEnv(t, 0, 0, tgt)
	id, _, err := e.db.InsertSmartTest(store.SmartTest{Node: "host1", Component: "disk-abc123", Serial: "ABC123", Type: "long", RunID: "r",
		StartedAt: t0, EndedAt: t0.Add(8 * time.Hour), Result: "passed", Payload: ataReport(true, realloc(0))})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.EnqueueReview(store.SmartReview{TestID: &id, Node: "host1", Component: "disk-abc123", Trigger: "test", CreatedAt: e.clk.Now()}); err != nil {
		t.Fatal(err)
	}
	if !e.svc.Step(context.Background()) {
		t.Fatal("Step found no review")
	}
	rs := e.reviews(t, "disk-abc123")
	if len(rs) != 1 || rs[0].State != "done" {
		t.Fatalf("reviews %+v", rs)
	}
	if rs[0].Verdict != "healthy" || rs[0].BaseVerdict != "healthy" || rs[0].ArrayRisk != "none" {
		t.Errorf("stored %s/%s/%s, want healthy/healthy/none", rs[0].BaseVerdict, rs[0].Verdict, rs[0].ArrayRisk)
	}
	if rs[0].Summary != "Looks bad." {
		t.Errorf("summary %q, want the model's", rs[0].Summary)
	}
	b := tgt.lastReq.Fields["bundle"].(string)
	if !strings.Contains(b, "## Verdict\n") || !strings.Contains(b, "- base_verdict: healthy\n- verdict: healthy\n- array_risk: none\n") {
		t.Errorf("bundle does not state the computed verdict:\n%s", b)
	}
}

// A manual review reads the newest test's report for the firmware only: its
// arrays may be out of date (here a member swapped out since), so the
// members come from the storage layout.
func TestManualReviewIgnoresOldReportArrays(t *testing.T) {
	tgt := &script{id: "a", steps: []step{{text: goodReply}}}
	e := newEnv(t, 0, 0, tgt)
	e.svc.Gather = func(node, component string) Inputs {
		return Inputs{Drive: Drive{Host: node, Component: component, Serial: "ABC123", Name: "sda"},
			Groups: []Group{{Name: "md0", Level: "raid1", Members: []Member{
				{Component: component, Device: "sda", Serial: "ABC123"},
				{Component: "disk-new0002", Device: "sdb", Serial: "NEW0002"},
			}}}}
	}
	payload := `{"smartctl":{"firmware_version":"FW12"},"arrays":[{"name":"md0","level":"raid1","state":"clean, degraded","sync_action":"recover","members":[{"device":"sda","serial":"ABC123"},{"device":"sdb","serial":"OLD0002"}]}]}`
	if _, _, err := e.db.InsertSmartTest(store.SmartTest{Node: "host1", Component: "disk-abc123", Serial: "ABC123", Type: "long",
		StartedAt: t0, EndedAt: t0.Add(8 * time.Hour), Result: "passed", Payload: []byte(payload)}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.EnqueueReview(store.SmartReview{Node: "host1", Component: "disk-abc123", Trigger: "manual", CreatedAt: e.clk.Now()}); err != nil {
		t.Fatal(err)
	}
	if !e.svc.Step(context.Background()) {
		t.Fatal("no review ran")
	}
	b := tgt.lastReq.Fields["bundle"].(string)
	if !strings.Contains(b, "FW12") || !strings.Contains(b, "NEW0002") {
		t.Errorf("bundle lacks the firmware or the current partner:\n%s", b)
	}
	for _, stale := range []string{"OLD0002", "degraded", "recover"} {
		if strings.Contains(b, stale) {
			t.Errorf("bundle carries %q from the old report:\n%s", stale, b)
		}
	}
	if r := e.reviews(t, "disk-abc123")[0]; r.ArrayRisk == "at_risk" {
		t.Errorf("array risk %q from an old report", r.ArrayRisk)
	}
}
