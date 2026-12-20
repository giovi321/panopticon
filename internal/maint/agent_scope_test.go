package maint_test

import (
	"errors"
	"github.com/giovi321/panopticon/internal/engine"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/demo"
	"github.com/giovi321/panopticon/internal/maint"
	"github.com/giovi321/panopticon/internal/state"
)

// An agent maintenance request is matched against its own node only, even
// when the node id holds glob characters.
func TestAgentMaintenanceMatchesOneNode(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	for _, id := range []string{"*", "node-*", "node-?", "[a-z]*"} {
		st := state.New(func() time.Time { return now }, 5*time.Minute)
		st.SetAgentMaintenance(id, &state.AgentMaintenance{On: true, Until: now.Add(time.Hour)})
		m := maint.New(demo.NewMaintRepo(now), st, func() time.Time { return now }, nil, time.UTC, 2*time.Hour, nil)
		if err := m.Load(); err != nil {
			t.Fatal(err)
		}
		if err := m.Tick(); err != nil {
			t.Fatal(err)
		}
		for _, other := range []string{"node-a", "node-b", "other"} {
			if m.Muted(other, now) {
				t.Errorf("request from node %q mutes %q", id, other)
			}
		}
	}
}

// A request from a plain node id still mutes that node.
func TestAgentMaintenanceMutesOwnNode(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	st := state.New(func() time.Time { return now }, 5*time.Minute)
	st.SetAgentMaintenance("node-a", &state.AgentMaintenance{On: true, Until: now.Add(time.Hour)})
	m := maint.New(demo.NewMaintRepo(now), st, func() time.Time { return now }, nil, time.UTC, 2*time.Hour, nil)
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	if err := m.Tick(); err != nil {
		t.Fatal(err)
	}
	if !m.Muted("node-a", now) || m.Muted("node-b", now) {
		t.Errorf("node-a muted %v, node-b muted %v", m.Muted("node-a", now), m.Muted("node-b", now))
	}
}

// A stored legacy agent window with a glob scope is read as one literal
// node, and an operator window keeps its glob.
func TestStoredWindowsScopeMatching(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	repo := demo.NewMaintRepo(now)
	for _, w := range []maint.Window{
		{Scope: "node:*", From: now.Add(-time.Minute), Until: now.Add(time.Hour), Source: maint.SourceAgent, CreatedBy: "agent:*", Created: now, Started: true},
		{Scope: "node:node-*", From: now.Add(-time.Minute), Until: now.Add(time.Hour), Source: maint.SourceAPI, CreatedBy: "alex", Created: now, Started: true},
	} {
		if _, err := repo.InsertWindow(w); err != nil {
			t.Fatal(err)
		}
	}
	m := maint.New(repo, nil, func() time.Time { return now }, nil, time.UTC, 2*time.Hour, nil)
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	if !m.Muted("node-a", now) {
		t.Error("operator window node:node-* does not mute node-a")
	}
	if m.Muted("other", now) {
		t.Error("legacy agent window node:* mutes other")
	}
}

// The scope of an agent window cannot be patched.
func TestPatchAgentWindowScopeRefused(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	repo := demo.NewMaintRepo(now)
	saved, err := repo.InsertWindow(maint.Window{Scope: "node:node-a", From: now.Add(-time.Minute), Until: now.Add(time.Hour), Source: maint.SourceAgent, CreatedBy: "agent:node-a", Created: now, Started: true})
	if err != nil {
		t.Fatal(err)
	}
	m := maint.New(repo, nil, func() time.Time { return now }, nil, time.UTC, 2*time.Hour, nil)
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	scope := "node:*"
	if _, err := m.Patch(saved.ID, maint.Input{Scope: &scope}); !errors.Is(err, engine.ErrInvalid) {
		t.Fatalf("err %v, want ErrInvalid", err)
	}
	reason := "x"
	if _, err := m.Patch(saved.ID, maint.Input{Reason: &reason}); err != nil {
		t.Fatalf("reason patch: %v", err)
	}
}
