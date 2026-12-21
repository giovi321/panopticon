package main

import (
	"context"
	"testing"
)

// The flood guard saved in Settings reaches the outbox without a restart,
// with the gate off.
func TestGateFloodFollowsSettings(t *testing.T) {
	live, _ := liveFrom(t, "")
	g := &gateRec{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	followGate(ctx, live, g)
	save(t, live, "ai-tasks", map[string]string{"gate.flood.max_per_hour": "25"})
	waitUntil(t, "the flood guard", func() bool { c, _ := g.get(); return c.FloodPerHour == 25 })
	if c, _ := g.get(); c.Enabled {
		t.Errorf("gate config %+v", c)
	}
	save(t, live, "ai-tasks", map[string]string{"gate.flood.max_per_hour": "0"})
	waitUntil(t, "the flood guard off", func() bool { c, _ := g.get(); return c.FloodPerHour == 0 })
}
