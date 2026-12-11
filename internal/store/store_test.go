package store

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

func TestRoundTripAndReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	seen := time.Date(2026, 12, 7, 10, 0, 0, 123, time.UTC)
	v := 61.2
	x, y := 120.5, -40.0
	nodes := []state.Node{{ID: "orion", Name: "ORION", Kind: "host", Source: "server-status", Availability: "online", AvailabilityAt: seen, LastSeen: seen,
		Origin: state.OriginReported, Doc: "ops-notes/ORION.md", Tags: []string{"path:lan", "probe:local"}, Address: "198.51.100.10", X: &x, Y: &y}}
	items := []state.Item{
		{ID: "orion/fs_usage/root", Node: "orion", Key: "fs_usage/root", Name: "Filesystem / usage", Unit: "%", Kind: state.KindNumber, Source: "server-status", Value: "61.2", Num: &v, Seen: seen},
		{ID: "orion/fs_type/root", Node: "orion", Key: "fs_type/root", Kind: state.KindText, Value: "ext4"},
	}
	if err := s.Save(nodes, items); err != nil {
		t.Fatal(err)
	}
	v2 := 62.0
	items[0].Num, items[0].Value = &v2, "62"
	if err := s.Save(nil, items[:1]); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s, err = Open(path) // migrations must not run twice
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	n, it, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(n) != 1 || !reflect.DeepEqual(n[0], nodes[0]) {
		t.Fatalf("nodes %+v", n)
	}
	byID := map[string]state.Item{}
	for _, x := range it {
		byID[x.ID] = x
	}
	if x := byID["orion/fs_usage/root"]; *x.Num != 62 || x.Value != "62" || !x.Seen.Equal(seen) || x.Unit != "%" {
		t.Fatalf("number item %+v", x)
	}
	if x := byID["orion/fs_type/root"]; x.Num != nil || x.Value != "ext4" || !x.Seen.IsZero() {
		t.Fatalf("text item %+v", x)
	}
}

func TestStoreSetsRef(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "r.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	id := addIssue(t, s, "ref1", "open", time.Now())
	p, _, err := s.Issue(id)
	if err != nil {
		t.Fatal(err)
	}
	// addIssue gives the issue a note whose number is its id.
	if want := fmt.Sprintf("#%d", id); p.Ref != want || p.Number != int(id) || p.Note != "ref1.md" || p.Local != fmt.Sprintf("L%d", id) {
		t.Errorf("Ref = %q, number %d, note %q, local %q, want %q", p.Ref, p.Number, p.Note, p.Local, want)
	}
	if _, err := s.db.Exec(`DELETE FROM vault_notes`); err != nil {
		t.Fatal(err)
	}
	p, _, err = s.Issue(id)
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("L%d", id); p.Ref != want || p.Number != 0 || p.Note != "" || p.Local != want {
		t.Errorf("without a note: Ref = %q, number %d, note %q, local %q", p.Ref, p.Number, p.Note, p.Local)
	}
	b, _ := json.Marshal(p)
	if !strings.Contains(string(b), `"ref"`) || strings.Contains(string(b), `"thread"`) {
		t.Errorf("json %s", b)
	}
}
