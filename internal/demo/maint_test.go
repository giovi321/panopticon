package demo

import (
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/maint"
)

func TestMaintRepoSeedsEveryState(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	clock := now
	m := maint.New(NewMaintRepo(now), nil, func() time.Time { return clock }, nil, nil, 0, nil)
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, w := range m.List(false) {
		got[w.State]++
	}
	if got[maint.StateActive] != 1 || got[maint.StateScheduled] != 1 || got[maint.StateEnded] != 1 {
		t.Fatalf("states = %v, want one of each", got)
	}
}

func TestMaintRepoCreateAndEnd(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	clock := now
	m := maint.New(NewMaintRepo(now), nil, func() time.Time { return clock }, nil, nil, 0, nil)
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	scope, d := "node:orion", "30m"
	w, err := m.Create(maint.Input{Scope: &scope, Duration: &d}, "alex")
	if err != nil {
		t.Fatal(err)
	}
	if w.State != maint.StateActive || w.ID != 4 {
		t.Fatalf("created %+v", w)
	}
	clock = clock.Add(10 * time.Minute)
	ended, err := m.End(w.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ended.State != maint.StateEnded || !ended.EndedAt.Equal(clock) {
		t.Fatalf("ended %+v", ended)
	}
	if _, err := m.End(w.ID); err == nil {
		t.Fatal("ending twice: want a conflict")
	}
}
