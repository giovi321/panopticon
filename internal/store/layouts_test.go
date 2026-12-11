package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/disklayout"
)

func openLayoutStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestLayoutsRoundTrip(t *testing.T) {
	s := openLayoutStore(t)
	zone := time.FixedZone("x", 3600)
	t0 := time.Date(2026, 12, 10, 9, 0, 0, 0, zone)
	rec := disklayout.Record{
		Node:           "host1",
		Payload:        []byte(`{"v":1,"complete":true}`),
		ReceivedAt:     t0,
		Complete:       true,
		LastComplete:   []byte(`{"v":1,"complete":true,"old":1}`),
		LastCompleteAt: t0.Add(-time.Hour),
		Left:           []disklayout.Left{{Array: "raid-md0", Member: "disk-a/p1", Label: "sdb1", Since: t0.Add(-time.Minute)}},
	}
	if err := s.PutLayout(rec); err != nil {
		t.Fatal(err)
	}
	got, err := s.Layouts()
	if err != nil || len(got) != 1 {
		t.Fatalf("Layouts = %v, %v", got, err)
	}
	g := got[0]
	if g.Node != rec.Node || string(g.Payload) != string(rec.Payload) || !g.Complete || string(g.LastComplete) != string(rec.LastComplete) {
		t.Fatalf("got %+v want %+v", g, rec)
	}
	if !g.ReceivedAt.Equal(rec.ReceivedAt) || !g.LastCompleteAt.Equal(rec.LastCompleteAt) {
		t.Fatalf("times: %+v", g)
	}
	if g.ReceivedAt.Location() != time.UTC || g.LastCompleteAt.Location() != time.UTC {
		t.Fatalf("times not UTC")
	}
	if len(g.Left) != 1 || g.Left[0].Array != "raid-md0" || g.Left[0].Member != "disk-a/p1" || g.Left[0].Label != "sdb1" || !g.Left[0].Since.Equal(rec.Left[0].Since) {
		t.Fatalf("left = %+v", g.Left)
	}
	if g.Left[0].Since.Location() != time.UTC {
		t.Fatalf("left since not UTC")
	}
	rec.Payload = []byte(`{"v":1,"complete":false}`)
	rec.Complete = false
	if err := s.PutLayout(rec); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Layouts()
	if len(got) != 1 || string(got[0].Payload) != string(rec.Payload) || got[0].Complete {
		t.Fatalf("after replace: %+v", got)
	}
}

func TestLayoutsDeleteNode(t *testing.T) {
	s := openLayoutStore(t)
	if err := s.PutLayout(disklayout.Record{Node: "host1", Payload: []byte(`{}`), ReceivedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteNode("host1"); err != nil {
		t.Fatal(err)
	}
	got, err := s.Layouts()
	if err != nil || len(got) != 0 {
		t.Fatalf("Layouts = %v, %v", got, err)
	}
}

func TestLayoutsEmptyLastComplete(t *testing.T) {
	s := openLayoutStore(t)
	if err := s.PutLayout(disklayout.Record{Node: "host1", Payload: []byte(`{}`), ReceivedAt: time.Now(), Complete: true}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Layouts()
	if err != nil || len(got) != 1 {
		t.Fatalf("Layouts = %v, %v", got, err)
	}
	if got[0].LastComplete != nil || !got[0].LastCompleteAt.IsZero() || len(got[0].Left) != 0 {
		t.Fatalf("got %+v", got[0])
	}
}

func TestLayoutsSkipsBadRow(t *testing.T) {
	s := openLayoutStore(t)
	t0 := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	for _, n := range []string{"a", "b", "c"} {
		if err := s.PutLayout(disklayout.Record{Node: n, Payload: []byte(`{"v":1}`), ReceivedAt: t0}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`UPDATE storage_layouts SET received_at='not a time' WHERE node='a'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE storage_layouts SET members_left='{' WHERE node='b'`); err != nil {
		t.Fatal(err)
	}
	got, err := s.Layouts()
	if err != nil || len(got) != 1 || got[0].Node != "c" {
		t.Fatalf("Layouts = %+v, %v", got, err)
	}
}
