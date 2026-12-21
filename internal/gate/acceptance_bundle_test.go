package gate_test

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/topo"
)

// The bundle cap (addendum, spec 2): 40 open issues on a node and its parent
// and one raise to judge. The request the fixture receives has a related
// section under gate.bundle.related_max_bytes, a whole bundle under
// ai.tasks.notify-gate.max_bundle_bytes, and says how many related issues
// were left out.
func TestAcceptanceBundleCap(t *testing.T) {
	start := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	r := newReplay(t, start)
	r.svc.Links = func() []topo.Link {
		return []topo.Link{{ID: 1, From: "node-a", To: "node-p", Type: topo.RunsOn}}
	}
	// The default of the whole-bundle limit is 40000 (decision 370); the
	// related section gets a smaller cap of its own so that it bites.
	if got := r.cfg.AI.Tasks.NotifyGate.MaxBundleBytes; got != 40000 {
		t.Fatalf("max_bundle_bytes default %d, want 40000", got)
	}
	const relatedBytes = 8192
	*r.cfg.Gate.Bundle.RelatedMax = 100
	r.cfg.Gate.Bundle.RelatedMaxBytes = relatedBytes

	// 40 open issues of a rule the gate never judges: 20 on node-a, 20 on its
	// parent node-p.
	if _, err := r.eng.CreateRule(engine.Rule{Name: "Load high", Type: engine.TypeThreshold,
		Selector: engine.Selector{Node: "*", Key: "load/*", Kinds: []string{"host"}},
		Raise:    "[VALUE] > 90", RaiseFor: "1m", Clear: "[VALUE] < 80", ClearFor: "1m",
		Severity: "warning", Track: "lasting", Gate: engine.GateNever, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.eng.CreateRule(engine.Rule{Name: "Host temperature high", Type: engine.TypeThreshold,
		Selector: engine.Selector{Node: "*", Key: "temperature/*", Kinds: []string{"host"}},
		Raise:    "[VALUE] > 85", RaiseFor: "1m", Clear: "[VALUE] < 80", ClearFor: "1m",
		Severity: "warning", Track: "lasting", Gate: engine.GateAI, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 20; i++ {
		r.observe("node-a", fmt.Sprintf("load/core_%02d", i), fmt.Sprintf("Core %02d load", i), "%", "95", nil)
	}
	for i := 1; i <= 20; i++ {
		r.observe("node-p", fmt.Sprintf("load/core_%02d", i), fmt.Sprintf("Core %02d load", i), "%", "95", nil)
	}
	r.work()
	r.runTo(start.Add(2 * time.Minute))
	r.settle()
	if n := len(r.issues(false)); n != 40 {
		t.Fatalf("%d open issues before the raise, want 40", n)
	}
	if n := len(r.fix.requests()); n != 0 {
		t.Fatalf("%d AI requests before the judged raise", n)
	}

	// The 41st issue, the one the gate judges; the 40 others are related.
	r.observe("node-a", "temperature/cpu_1", "CPU 1 temperature", "C", "91", nil)
	r.work()
	raisedAt := r.now.Add(time.Minute)
	r.runTo(raisedAt)
	r.settle()
	reqs := r.fix.requests()
	if len(reqs) != 1 {
		t.Fatalf("%d AI requests, want 1", len(reqs))
	}
	if n := len(r.issues(false)); n != 41 {
		t.Fatalf("%d open issues, want 41", n)
	}
	bundle := reqs[0].bundle

	max := r.cfg.AI.Tasks.NotifyGate.MaxBundleBytes
	if len(bundle) > max {
		t.Errorf("bundle is %d bytes, limit %d", len(bundle), max)
	}
	i := strings.Index(bundle, "## Related issues")
	if i < 0 {
		t.Fatalf("no related section:\n%s", bundle)
	}
	rel := bundle[i:]
	if j := strings.Index(rel[2:], "\n## "); j >= 0 {
		rel = rel[:j+2]
	}
	if len(rel) > relatedBytes {
		t.Errorf("related section is %d bytes, cap %d", len(rel), relatedBytes)
	}
	shown := len(regexp.MustCompile(`(?m)^- L\d+ `).FindAllString(rel, -1))
	m := regexp.MustCompile(`- \.\.\. and (\d+) more related issues left out \(cap\)`).FindStringSubmatch(rel)
	if m == nil {
		t.Fatalf("the section does not say how many were left out:\n%s", rel)
	}
	left, _ := strconv.Atoi(m[1])
	if shown == 0 || left == 0 || shown+left != 40 {
		t.Errorf("%d shown and %d left out, want them to add up to the 40 related issues", shown, left)
	}
	// The nearest first: the cap cuts node-p's issues before node-a's.
	if lastA, firstP := strings.LastIndex(rel, " node node-a,"), strings.Index(rel, " node node-p,"); firstP >= 0 && lastA > firstP {
		t.Errorf("a node-a issue is listed after one of node-p:\n%s", rel)
	}
	for _, want := range []string{"rule Load high", "item load/core_", "= 95%", `raise "[VALUE] > 90"`, "severity warning"} {
		if !strings.Contains(rel, want) {
			t.Errorf("related section lacks %q", want)
		}
	}
	if p := r.fix.problems; len(p) != 0 {
		t.Errorf("fixture problems: %v", p)
	}
}
