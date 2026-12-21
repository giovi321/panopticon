package main

import (
	"context"
	"testing"
	"time"
)

// The burst cap saved in Settings reaches the outbox without a restart, with
// the gate off.
func TestGateBurstFollowsSettings(t *testing.T) {
	live, _ := liveFrom(t, "")
	g := &gateRec{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	followGate(ctx, live, g)
	save(t, live, "ai-tasks", map[string]string{"gate.burst.max_pages": "3", "gate.burst.window": `"30m"`})
	waitUntil(t, "the burst cap", func() bool { c, _ := g.get(); return c.BurstMax == 3 })
	c, _ := g.get()
	if c.BurstWindow != 30*time.Minute || c.Enabled {
		t.Errorf("gate config %+v", c)
	}
	save(t, live, "ai-tasks", map[string]string{"gate.burst.max_pages": "0"})
	waitUntil(t, "the burst cap off", func() bool { c, _ := g.get(); return c.BurstMax == 0 })
}
