package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
)

func TestOverridesStored(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "o.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	r, err := s.InsertRule(engine.Rule{Name: "Mem", Type: engine.TypeThreshold, Selector: engine.Selector{Node: "*", Key: "memory_used"},
		Raise: "[VALUE] > 90", RaiseFor: "10m", Clear: "[VALUE] < 80", ClearFor: "10m", Severity: "warning", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)
	if err := s.PutOverride(r.ID, engine.Override{Node: "ORION", Raise: "[VALUE] > 95", SetBy: "ann", SetAt: at, Source: "web"}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutOverride(r.ID, engine.Override{Node: "orion", Key: "memory_used", RaiseFor: "5m", SetBy: "ann", SetAt: at, Source: "mcp"}); err != nil {
		t.Fatal(err)
	}
	rs, lerr := s.ListRules()
	if lerr != nil {
		t.Fatal(lerr)
	}
	if len(rs) != 1 || len(rs[0].Overrides) != 2 {
		t.Fatalf("rules = %+v", rs)
	}
	o := rs[0].Overrides[0]
	if o.Node != "orion" || o.Key != "" || o.Raise != "[VALUE] > 95" || o.SetBy != "ann" || !o.SetAt.Equal(at) || o.Source != "web" {
		t.Errorf("first = %+v", o)
	}
	if rs[0].Overrides[1].Key != "memory_used" {
		t.Errorf("order: %+v", rs[0].Overrides)
	}
	if err := s.PutOverride(r.ID, engine.Override{Node: "orion", Raise: "[VALUE] > 96", SetBy: "bob", SetAt: at, Source: "web"}); err != nil {
		t.Fatal(err)
	}
	rs, _ = s.ListRules()
	if len(rs[0].Overrides) != 2 || rs[0].Overrides[0].Raise != "[VALUE] > 96" || rs[0].Overrides[0].SetBy != "bob" {
		t.Errorf("replace: %+v", rs[0].Overrides)
	}
	if err := s.DeleteOverride(r.ID, "ORION", "memory_used"); err != nil {
		t.Fatal(err)
	}
	rs, _ = s.ListRules()
	if len(rs[0].Overrides) != 1 {
		t.Errorf("delete: %+v", rs[0].Overrides)
	}
	if err := s.DeleteRule(r.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM rule_overrides`).Scan(&n); err != nil || n != 0 {
		t.Errorf("cascade: %d %v", n, err)
	}
}
