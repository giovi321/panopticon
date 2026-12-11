package demo

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/store"
)

func TestDemoIssuesNumbers(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SeedRules(engine.DefaultRules()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 10, 10, 30, 15, 0, time.UTC)
	if err := SeedIssues(db, now); err != nil {
		t.Fatal(err)
	}
	ps, err := db.Issues(true)
	if err != nil {
		t.Fatal(err)
	}
	byNumber := map[int]int{}
	unnumbered := 0
	for _, p := range ps {
		if p.Number == 0 {
			unnumbered++
			if p.Ref != p.Local {
				t.Errorf("issue %d without a number has ref %q, local %q", p.ID, p.Ref, p.Local)
			}
			continue
		}
		byNumber[p.Number]++
	}
	if unnumbered == 0 {
		t.Error("no sample issue without a number")
	}
	shared := false
	for _, c := range byNumber {
		if c >= 2 {
			shared = true
		}
	}
	if !shared {
		t.Errorf("no number shared by two issues: %v", byNumber)
	}
}

func TestDemoOverride(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SeedRules(engine.DefaultRules()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 10, 10, 30, 15, 0, time.UTC)
	for i := 0; i < 2; i++ {
		if err := SeedOverrides(db, now); err != nil {
			t.Fatal(err)
		}
	}
	rules, err := db.ListRules()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range rules {
		if r.Name != "Memory usage" {
			if len(r.Overrides) != 0 {
				t.Fatalf("%s has overrides", r.Name)
			}
			continue
		}
		found = true
		if len(r.Overrides) != 1 {
			t.Fatalf("overrides = %d, want 1", len(r.Overrides))
		}
		o := r.Overrides[0]
		if o.Node != "orion" || o.Raise != "[VALUE] > 95" || o.SetBy != "alex" || o.Source != "web" || o.Key != "" {
			t.Fatalf("override = %+v", o)
		}
		if _, own, err := r.LimitsFor("orion", "memory_used"); err != nil || own == nil {
			t.Fatalf("override not in force: %v", err)
		}
	}
	if !found {
		t.Fatal("no Memory usage rule")
	}
}

func TestDemoMemoryIssueUnderOverride(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SeedRules(engine.DefaultRules()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 10, 10, 30, 15, 0, time.UTC)
	for i := 0; i < 2; i++ { // a restart replaces it, never duplicates
		if err := SeedIssues(db, now); err != nil {
			t.Fatal(err)
		}
		if err := SeedOverrides(db, now); err != nil {
			t.Fatal(err)
		}
	}
	ps, err := db.Issues(true)
	if err != nil {
		t.Fatal(err)
	}
	rules, err := db.ListRules()
	if err != nil {
		t.Fatal(err)
	}
	var rule engine.Rule
	for _, r := range rules {
		if r.Name == "Memory usage" {
			rule = r
		}
	}
	var found []engine.Issue
	for _, p := range ps {
		if IsOverrideSample(p) {
			found = append(found, p)
		}
	}
	if len(found) != 1 {
		t.Fatalf("memory issues = %d, want 1", len(found))
	}
	p := found[0]
	if p.State != engine.StateOpen || p.RuleID != rule.ID || p.Fingerprint != fmt.Sprintf("%d|orion|memory_used", rule.ID) {
		t.Fatalf("issue = %+v", p)
	}
	evs := p.Events
	if len(evs) != 2 || evs[0].Text != "Raised: [VALUE] > 90 held for 10m (now 93 %)" || evs[0].Kind != engine.EvRaised || evs[1].Kind != engine.EvRuleChanged || evs[1].Who != "alex" ||
		evs[1].Text != "Limit for orion changed: raise > 95 for 10m (was > 90), clear < 80 for 10m" {
		t.Fatalf("events = %+v", evs)
	}
	limits, own, err := rule.LimitsFor(p.Node, p.ItemKey)
	if err != nil || own == nil || limits.Raise != "[VALUE] > 95" || rule.Raise != "[VALUE] > 90" {
		t.Fatalf("limits = %+v own = %+v err = %v", limits, own, err)
	}
}
