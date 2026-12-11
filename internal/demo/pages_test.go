package demo

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/dashboard"
	"github.com/giovi321/panopticon/internal/store"
)

func TestSeedPagesOnce(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 12, 10, 10, 30, 15, 0, time.UTC)
	for i := 0; i < 2; i++ {
		if err := SeedPages(db, now); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := db.Dashboards()
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	if len(ids) != 3 || ids[0] != "home" || ids[1] != "storage" || ids[2] != "network" {
		t.Fatalf("ids = %v, want [home storage network]", ids)
	}
	row, ok, err := db.Dashboard("storage")
	if err != nil || !ok {
		t.Fatalf("storage: ok=%v err=%v", ok, err)
	}
	l, err := dashboard.Parse(row.Layout)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Cards) != 4 {
		t.Fatalf("cards = %d, want 4", len(l.Cards))
	}
	vs, err := db.DashboardVersions("storage", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(vs) != 1 || vs[0].Actor != "alex" || vs[0].Source != store.SourceWeb {
		t.Fatalf("versions = %+v", vs)
	}
	nrow, ok, err := db.Dashboard("network")
	if err != nil || !ok {
		t.Fatalf("network: ok=%v err=%v", ok, err)
	}
	if nl, err := dashboard.Parse(nrow.Layout); err != nil || len(nl.Cards) != 5 {
		t.Fatalf("network layout: %v %+v", err, nl)
	}
}
