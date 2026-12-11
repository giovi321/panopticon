package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
)

func TestNodeHoldsRoundTrip(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	t0 := time.Date(2026, 12, 10, 9, 0, 0, 0, time.FixedZone("x", 3600))
	h := engine.Hold{Node: "spareswitch2", Until: t0.Add(72 * time.Hour), Note: "unplugged", SetBy: "me", SetAt: t0, Source: "web"}
	if err := s.PutHold(h); err != nil {
		t.Fatal(err)
	}
	got, err := s.Holds()
	if err != nil || len(got) != 1 {
		t.Fatalf("Holds = %v, %v", got, err)
	}
	g := got[0]
	if g.Node != h.Node || g.Note != h.Note || g.SetBy != h.SetBy || g.Source != h.Source || !g.Until.Equal(h.Until) || !g.SetAt.Equal(h.SetAt) {
		t.Fatalf("got %+v want %+v", g, h)
	}
	if g.Until.Location() != time.UTC || g.SetAt.Location() != time.UTC {
		t.Fatalf("times not UTC: %v %v", g.Until.Location(), g.SetAt.Location())
	}
	h.Until = h.Until.Add(24 * time.Hour)
	h.Note = "moved"
	if err := s.PutHold(h); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Holds()
	if len(got) != 1 || got[0].Note != "moved" || !got[0].Until.Equal(h.Until) {
		t.Fatalf("after replace: %+v", got)
	}
	if err := s.DeleteHold("spareswitch2"); err != nil {
		t.Fatal(err)
	}
	got, err = s.Holds()
	if err != nil || len(got) != 0 {
		t.Fatalf("after delete: %v, %v", got, err)
	}
	if err := s.DeleteHold("spareswitch2"); !errors.Is(err, engine.ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

func TestNodeHoldsSourceChecked(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	t0 := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	if err := s.PutHold(engine.Hold{Node: "n", Until: t0.Add(time.Hour), SetAt: t0, Source: "x"}); err == nil {
		t.Fatal("want error for source x")
	}
}
