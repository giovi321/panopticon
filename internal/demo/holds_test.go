package demo

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/store"
)

func TestSeedHoldsHoldsASampleNode(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 12, 10, 10, 30, 15, 0, time.UTC)
	for i := 0; i < 2; i++ {
		if err := SeedHolds(db, now); err != nil {
			t.Fatal(err)
		}
	}
	holds, err := db.Holds()
	if err != nil {
		t.Fatal(err)
	}
	if len(holds) != 1 {
		t.Fatalf("holds = %d, want 1", len(holds))
	}
	h := holds[0]
	if h.Node != "heron" || !h.Until.After(now) || h.Source != engine.HoldSourceWeb || h.SetBy != "alex" {
		t.Fatalf("hold = %+v", h)
	}
	if want := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC); !h.Until.Equal(want) {
		t.Fatalf("until = %v, want %v", h.Until, want)
	}
	found := false
	for _, s := range samples {
		if s.node == "heron" && s.state == engine.StateOpen {
			found = true
		}
	}
	if !found {
		t.Fatal("no open sample on heron")
	}
}
