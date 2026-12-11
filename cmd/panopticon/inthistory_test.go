package main

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/history"
	"github.com/giovi321/panopticon/internal/integrations"
)

type fakeHist struct{ seen []integrations.ItemRef }

func (f *fakeHist) History(ctx context.Context, ref integrations.ItemRef, from, to time.Time) ([]integrations.Point, error) {
	f.seen = append(f.seen, ref)
	switch ref.Key {
	case "ha/sensor.x":
		return []integrations.Point{{At: from, Value: 3}, {At: to, Text: "unavailable"}}, nil
	case "down":
		return nil, errors.New("connection refused")
	}
	return nil, fmt.Errorf("%w: has no entity for this item", integrations.ErrNoHistory)
}

func (f *fakeHist) HistoryRef(ref integrations.ItemRef) string { return "sensor.x" }

func TestIntHistoryAdapter(t *testing.T) {
	disc := &history.Discovery{}
	disc.Discovered("h", "fs_usage/root", "server-status-h-fs_usage-root", "")
	f := &fakeHist{}
	s := intHistory{h: f, disc: disc}
	now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	items := []history.ItemRef{{ID: "n/ha/sensor.x", Node: "n", Key: "ha/sensor.x"}, {ID: "h/fs_usage/root", Node: "h", Key: "fs_usage/root"}}
	got, why, err := s.Fetch(context.Background(), items, now.Add(-time.Hour), now)
	if err != nil {
		t.Fatal(err)
	}
	ser := got["n/ha/sensor.x"]
	if ser.Ref != "sensor.x" || len(ser.Points) != 2 || *ser.Points[0].Num != 3 || ser.Points[1].Num != nil {
		t.Fatalf("series %+v", ser)
	}
	if why["h/fs_usage/root"] != "has no entity for this item" || f.seen[1].UniqueID != "server-status-h-fs_usage-root" {
		t.Fatalf("reason %q, ref %+v", why["h/fs_usage/root"], f.seen[1])
	}
	if _, _, err := s.Fetch(context.Background(), []history.ItemRef{{ID: "x/down", Node: "x", Key: "down"}}, now, now); err == nil {
		t.Fatal("every item failing is a source error")
	}
}
