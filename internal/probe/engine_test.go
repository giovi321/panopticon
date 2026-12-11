package probe_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/store"
)

// TestAvailabilityRuleRaisesAndClearsThroughProbes runs the probes and the
// engine on one fake clock. A host whose TCP check stops answering is marked
// offline after down_after failures, the seeded "Machine unreachable" rule
// raises 2 minutes later, and after back_after successes and the 1 minute
// clear time the issue resolves. A group node does the same with min_down.
func TestAvailabilityRuleRaisesAndClearsThroughProbes(t *testing.T) {
	f := newFx(t, groupCfg)
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	eng := engine.New(db, f.st, f.clock, 5*time.Minute, nil)
	if err := eng.Load(); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.CreateRule(engine.Rule{Name: "network unreachable", Type: engine.TypeAvailability,
		Selector: engine.Selector{Node: "*", Kinds: []string{"network"}}, RaiseFor: "2m", ClearFor: "1m", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	f.groupFixture()

	run := func(d time.Duration) {
		for end := f.now.Add(d); f.now.Before(end); {
			f.now = f.now.Add(15 * time.Second)
			f.s.Tick(context.Background())
			eng.Evaluate()
		}
	}
	open := func() map[string]bool {
		ps, err := eng.Issues(false)
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]bool{}
		for _, p := range ps {
			m[p.Root] = true
		}
		return m
	}

	run(5 * time.Minute)
	if got := open(); len(got) != 0 {
		t.Fatalf("issues while everything answers: %v", got)
	}
	// The host stops answering. Probes run every 60 s: failure 1 at +60 s,
	// failure 2 at +120 s (down), then the rule waits 2 m.
	f.dial.set("192.0.2.4:22", true)
	run(2 * time.Minute)
	if f.avail("kestrel") != "offline" {
		t.Fatalf("kestrel %q after two failures", f.avail("kestrel"))
	}
	if got := open(); len(got) != 0 {
		t.Fatalf("raised before the rule's 2 minutes: %v", got)
	}
	run(2*time.Minute + 30*time.Second)
	if got := open(); !got["kestrel"] || len(got) != 1 {
		t.Fatalf("want exactly kestrel open, got %v", got)
	}

	// Second member down: the group node goes down too.
	f.dial.set("192.0.2.5:22", true)
	run(6 * time.Minute)
	if got := open(); !got["Edge uplink"] || !got["kestrel"] || !got["heron"] {
		t.Fatalf("want group and both members open, got %v", got)
	}

	// Everything comes back: back_after 2 successes, then ClearFor 1 m.
	f.dial.set("192.0.2.4:22", false)
	f.dial.set("192.0.2.5:22", false)
	run(2*time.Minute + 30*time.Second)
	if f.avail("kestrel") != "online" || f.avail("edge-group") != "online" {
		t.Fatalf("not back online: %q %q", f.avail("kestrel"), f.avail("edge-group"))
	}
	run(2 * time.Minute)
	if got := open(); len(got) != 0 {
		t.Fatalf("still open after recovery: %v", got)
	}
	n, _ := f.st.Node("edge-group")
	if got := f.st.NodeState(n); got != "up" {
		t.Errorf("group node state %s", got)
	}
}
