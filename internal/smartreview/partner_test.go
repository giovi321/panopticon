package smartreview

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/store"
)

func f(v float64) *float64 { return &v }

// mirror is a two-disk mirror: the reviewed drive SER0001 and its partner
// SER0002, given as the partner member.
func mirror(partner Member) BundleInput {
	a, b := 88, 90
	partner.Score = &b
	return BundleInput{
		Now:   time.Date(2026, 12, 21, 4, 0, 0, 0, time.UTC),
		Drive: Drive{Host: "host1", Component: "disk-ser0001", Name: "sda", Serial: "SER0001"},
		Groups: []Group{{Name: "md0", Level: "raid1", State: "clean", SyncAction: "idle", Members: []Member{
			{Component: "disk-ser0001", Device: "sda", Serial: "SER0001", Score: &a},
			partner,
		}}},
	}
}

func arrayPart(t *testing.T, in BundleInput) string {
	t.Helper()
	out, err := BuildBundle(in)
	if err != nil {
		t.Fatal(err)
	}
	i := strings.Index(out, "## Array\n")
	j := strings.Index(out, "## Health score\n")
	if i < 0 || j < i {
		t.Fatalf("no array section in\n%s", out)
	}
	return out[i:j]
}

func memberLine(t *testing.T, section, serial string) string {
	t.Helper()
	for _, l := range strings.Split(section, "\n") {
		if strings.HasPrefix(l, "- serial "+serial) {
			return l
		}
	}
	t.Fatalf("no line for %s in\n%s", serial, section)
	return ""
}

// The partner's final verdict was raised only because of the reviewed drive.
// The bundle shows the partner's base verdict and its own clean counters, and
// no degradation sign, so the prompt's rule gives no raise.
func TestBundlePartnerBaseNotRaisedVerdict(t *testing.T) {
	sec := arrayPart(t, mirror(Member{Component: "disk-ser0002", Device: "sdb", Serial: "SER0002",
		LatestTest: "passed", LatestTestType: "long", Pending: f(0), Reallocated: f(0), OfflineUncor: f(0),
		BaseVerdict: "watch"}))
	want := "- serial SER0002, device now sdb: partner's own condition: health score 90 of 100, latest test passed (long), " +
		"pending sectors 0, reallocated sectors 0, offline uncorrectable sectors 0, base verdict watch; degradation signs: none"
	if got := memberLine(t, sec, "SER0002"); got != want {
		t.Errorf("partner line\n got %q\nwant %q", got, want)
	}
	if strings.Contains(sec, "replace_soon") {
		t.Errorf("the array section carries a raised verdict:\n%s", sec)
	}
	if got := memberLine(t, sec, "SER0001"); got != "- serial SER0001 (the reviewed drive), device now sda: health score 88 of 100" {
		t.Errorf("reviewed drive line %q", got)
	}
	if !strings.Contains(sec, "final verdict is not shown") {
		t.Errorf("the section does not say why the final verdict is left out:\n%s", sec)
	}
}

// A partner with a failed test, pending or offline uncorrectable
// sectors, or a base verdict of replace_soon or worse, is degrading.
func TestBundlePartnerDegradationSigns(t *testing.T) {
	cases := []struct {
		m    Member
		want string
	}{
		{Member{LatestTest: "failed", LatestTestType: "long", Pending: f(0), Reallocated: f(0), OfflineUncor: f(0), BaseVerdict: "watch"},
			"degradation signs: latest test failed"},
		{Member{LatestTest: "passed", LatestTestType: "long", Pending: f(8), Reallocated: f(0), OfflineUncor: f(0)},
			"degradation signs: pending sectors 8"},
		{Member{LatestTest: "passed", Pending: f(0), Reallocated: f(3), OfflineUncor: f(1)},
			"degradation signs: offline uncorrectable sectors 1"},
		// Stable reallocated sectors alone are not a degradation sign.
		{Member{LatestTest: "passed", Pending: f(0), Reallocated: f(3), OfflineUncor: f(0)},
			"degradation signs: none"},
		{Member{LatestTest: "passed", Pending: f(0), Reallocated: f(0), OfflineUncor: f(0), BaseVerdict: "replace_soon"},
			"degradation signs: base verdict replace_soon"},
	}
	for _, c := range cases {
		c.m.Component, c.m.Device, c.m.Serial = "disk-ser0002", "sdb", "SER0002"
		line := memberLine(t, arrayPart(t, mirror(c.m)), "SER0002")
		if !strings.HasSuffix(line, c.want) {
			t.Errorf("line %q does not end with %q", line, c.want)
		}
	}
}

// A partner whose newest review predates base verdicts, and with no stored
// evidence, is unknown rather than healthy or degrading.
func TestBundlePartnerUnknown(t *testing.T) {
	line := memberLine(t, arrayPart(t, mirror(Member{Component: "disk-ser0002", Device: "sdb", Serial: "SER0002"})), "SER0002")
	for _, want := range []string{"latest test unknown", "pending sectors unknown", "base verdict unknown", "degradation signs: unknown"} {
		if !strings.Contains(line, want) {
			t.Errorf("line %q lacks %q", line, want)
		}
	}
}

// A degraded array is shown with its state, whatever the partner looks like.
func TestBundleDegradedArray(t *testing.T) {
	in := mirror(Member{Component: "disk-ser0002", Device: "sdb", Serial: "SER0002", LatestTest: "passed",
		Pending: f(0), Reallocated: f(0), OfflineUncor: f(0), BaseVerdict: "healthy"})
	in.Groups[0].State = "degraded"
	if sec := arrayPart(t, in); !strings.Contains(sec, "### md0 (level raid1, state degraded") {
		t.Errorf("degraded state missing:\n%s", sec)
	}
}

// The prompt raises on the partner's own condition and a degraded array only,
// never on the partner's verdict, and asks for the base verdict.
func TestPromptPartnerRule(t *testing.T) {
	p := Instructions()
	for _, want := range []string{
		"base_verdict",
		"a failed self-test",
		"Current_Pending_Sector or offline uncorrectable sectors above 0",
		"a partner's stable reallocated sectors are not signs",
		"a base verdict of replace_soon or replace_now",
		"when it is degraded or rebuilding",
		"A partner's final verdict, a partner's timed-out test and a partner's stable reallocated sectors are not signs",
		"Copy those three values into your reply unchanged",
		"A past verdict that was raised because of a partner is not evidence about this drive. Compare base verdicts.",
		"judge from the counters and tests instead of its verdict",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
}

// End to end: the partner's newest review was raised (base watch, final
// replace_soon). The review of the drive sees the base, not the final verdict,
// and stores its own base verdict.
func TestServicePartnerGetsBaseVerdict(t *testing.T) {
	raised := `{"base_verdict":"watch","verdict":"replace_soon","confidence":"high","summary":"s.","reasons":[],"array_risk":"at_risk","actions":[]}`
	tgt := &script{id: "a", steps: []step{{text: raised}}}
	e := newEnv(t, 0, 0, tgt)
	e.svc.Gather = func(node, component string) Inputs {
		a, b := 88, 90
		return Inputs{Drive: Drive{Host: node, Component: component, Serial: "SER0001", Name: "sda"}, Score: &a,
			Groups: []Group{{Name: "md0", Level: "raid1", State: "clean", Members: []Member{
				{Component: "disk-ser0001", Device: "sda", Serial: "SER0001", Score: &a},
				{Component: "disk-ser0002", Device: "sdb", Serial: "SER0002", Score: &b, Pending: f(0), Reallocated: f(0), OfflineUncor: f(0)},
			}}}}
	}
	// The partner's newest done review: raised because of SER0001.
	pid, err := e.db.EnqueueReview(store.SmartReview{Node: "host1", Component: "disk-ser0002", Trigger: "manual", CreatedAt: e.clk.Now().Add(-time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.db.FinishReview(pid, store.ReviewOutcome{State: "done", Verdict: "replace_soon", BaseVerdict: "watch", ArrayRisk: "at_risk",
		Confidence: "high", Summary: "raised", FinishedAt: e.clk.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.db.InsertSmartTest(store.SmartTest{Node: "host1", Component: "disk-ser0002", Serial: "SER0002", Type: "long",
		StartedAt: e.clk.Now().Add(-10 * time.Hour), EndedAt: e.clk.Now().Add(-2 * time.Hour), Result: "passed"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.EnqueueReview(store.SmartReview{Node: "host1", Component: "disk-ser0001", Trigger: "manual", CreatedAt: e.clk.Now()}); err != nil {
		t.Fatal(err)
	}
	if !e.svc.Step(context.Background()) {
		t.Fatal("no review ran")
	}
	b := tgt.lastReq.Fields["bundle"].(string)
	i := strings.Index(b, "## Array\n")
	sec := b[i:strings.Index(b, "## Health score\n")]
	line := memberLine(t, sec, "SER0002")
	for _, want := range []string{"latest test passed (long)", "base verdict watch", "degradation signs: none"} {
		if !strings.Contains(line, want) {
			t.Errorf("partner line %q lacks %q", line, want)
		}
	}
	if strings.Contains(sec, "replace_soon") {
		t.Errorf("the partner's raised verdict reached the bundle:\n%s", sec)
	}
	// The stored verdict is the computed one: SER0001 has no report (watch)
	// and its partner's base watch reduces the array, so there is no raise.
	r, _, _ := e.db.LatestReview("disk-ser0001")
	if r.State != "done" || r.Verdict != "watch" || r.BaseVerdict != "watch" || r.ArrayRisk != "reduced" {
		t.Fatalf("stored review %+v", r)
	}
}

// A partner whose newest review was stored before base verdicts existed is
// shown with an unknown base verdict, never with its final verdict.
func TestServicePartnerOldReviewUnknownBase(t *testing.T) {
	tgt := &script{id: "a", steps: []step{{text: goodReply}}}
	e := newEnv(t, 0, 0, tgt)
	e.svc.Gather = func(node, component string) Inputs {
		return Inputs{Drive: Drive{Host: node, Component: component, Serial: "SER0001"},
			Groups: []Group{{Name: "md0", Members: []Member{
				{Component: "disk-ser0001", Serial: "SER0001"},
				{Component: "disk-ser0002", Serial: "SER0002", Pending: f(0), Reallocated: f(0), OfflineUncor: f(0)},
			}}}}
	}
	pid, _ := e.db.EnqueueReview(store.SmartReview{Node: "host1", Component: "disk-ser0002", Trigger: "manual", CreatedAt: e.clk.Now().Add(-time.Hour)})
	if err := e.db.FinishReview(pid, store.ReviewOutcome{State: "done", Verdict: "replace_now", Confidence: "high", Summary: "old", FinishedAt: e.clk.Now()}); err != nil {
		t.Fatal(err)
	}
	e.db.EnqueueReview(store.SmartReview{Node: "host1", Component: "disk-ser0001", Trigger: "manual", CreatedAt: e.clk.Now()})
	e.svc.Step(context.Background())
	b := tgt.lastReq.Fields["bundle"].(string)
	sec := b[strings.Index(b, "## Array\n"):strings.Index(b, "## Health score\n")]
	line := memberLine(t, sec, "SER0002")
	if !strings.Contains(line, "base verdict unknown") || strings.Contains(sec, "replace_now") {
		t.Errorf("old partner review leaked or base not unknown: %q", line)
	}
}

// The drive's own review history shows the base verdict next to the final
// one, and unknown for a review stored before base verdicts were kept.
func TestBundleHistoryShowsBaseVerdict(t *testing.T) {
	in := mirror(Member{Component: "disk-ser0002", Serial: "SER0002"})
	in.Reviews = []store.SmartReview{
		{State: "done", Verdict: "replace_soon", BaseVerdict: "watch", Confidence: "high", Summary: "raised for partner", CreatedAt: in.Now.AddDate(0, 0, -1)},
		{State: "done", Verdict: "replace_soon", Confidence: "high", Summary: "old", CreatedAt: in.Now.AddDate(0, 0, -2)},
	}
	out, err := BuildBundle(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"| date | verdict | confidence | base verdict | summary |",
		"| 2026-12-20 | replace_soon | high | watch | raised for partner |",
		"| 2026-12-19 | replace_soon | high | unknown | old |",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("history lacks %q", want)
		}
	}
}
