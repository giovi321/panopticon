package demo

import (
	"context"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/disklayout"
	"github.com/giovi321/panopticon/internal/state"
)

func TestDemoLayouts(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	st := state.New(func() time.Time { return now }, 5*time.Minute)
	tr := &disklayout.Tracker{State: st, Now: func() time.Time { return now }}
	feedDisks(st, now)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	RunLayouts(ctx, st, tr, func() time.Time { return now })

	h, ok := tr.Host("orion")
	if !ok || !h.Reported {
		t.Fatalf("orion: %+v", h.Summary)
	}
	var pool *disklayout.Stack
	for i, s := range h.Stacks {
		if s.Kind == "zpool" && s.ID == tankPool {
			pool = &h.Stacks[i]
		}
	}
	if pool == nil {
		t.Fatalf("no tank stack: %+v", h.Stacks)
	}
	var cksum bool
	for _, r := range pool.Rows {
		if r.State == "ONLINE" && r.Errors == "cksum 23" {
			cksum = true
		}
	}
	if !cksum {
		t.Errorf("no ONLINE member with cksum 23: %+v", pool.Rows)
	}
	linked := map[string]bool{}
	for _, s := range h.Stacks {
		for _, r := range s.Rows {
			for _, l := range r.Links {
				linked[l.Node] = true
			}
		}
	}
	if !linked["pike"] || !linked["marlin"] {
		t.Errorf("links %v", linked)
	}
	if len(h.Guests) != 2 {
		t.Errorf("guests %+v", h.Guests)
	}
	if len(h.ServedTo) != 1 || h.ServedTo[0].Node != "nimbus" {
		t.Errorf("servedTo %+v", h.ServedTo)
	}
	if got := tr.Holds("orion", "disk-2204e5f0a1c7"); got == "" {
		t.Errorf("holds of the md member is empty")
	}
	if got := tr.Holds("marlin", "disk-s5y2nx0t123456a"); got == "" {
		t.Errorf("guest holds empty")
	}
	for _, id := range []string{"nimbus", "kestrel"} {
		if h, ok := tr.Host(id); !ok || !h.Reported || len(h.Stacks) == 0 {
			t.Errorf("%s layout: %+v", id, h.Summary)
		}
	}

	var wren *disklayout.Summary
	sums := tr.Summaries()
	for i := range sums {
		if sums[i].Node == "wren" {
			wren = &sums[i]
		}
	}
	if wren == nil || wren.Reported {
		t.Errorf("wren summary: %+v", wren)
	}
	if a, _ := st.Agent("wren"); len(a.Features) == 0 {
		t.Errorf("wren manifest has no features")
	}
}
