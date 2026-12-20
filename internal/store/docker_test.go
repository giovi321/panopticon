package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
)

func ruleNames(t *testing.T, s *Store) map[string]engine.Rule {
	t.Helper()
	rs, err := s.ListRules()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]engine.Rule{}
	for _, r := range rs {
		out[r.Name] = r
	}
	return out
}

func TestDockerRulesSeedFreshAndExisting(t *testing.T) {
	// Fresh: base rules first, then the Docker set.
	s, err := Open(filepath.Join(t.TempDir(), "fresh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SeedRules(engine.DefaultRules()); err != nil {
		t.Fatal(err)
	}
	if err := s.SeedRuleSet(engine.DockerRulesKey, engine.DockerRules()); err != nil {
		t.Fatal(err)
	}
	rs := ruleNames(t, s)
	if _, ok := rs["Machine unreachable"]; !ok {
		t.Fatalf("base rules missing: %v", rs)
	}
	want := map[string]bool{"Container unhealthy": true, "Container restarting": true, "Container down": false,
		"Container image update available": true, "Stack down": true}
	for name, on := range want {
		r, ok := rs[name]
		if !ok || r.Enabled != on {
			t.Errorf("%s: present %v enabled %v, want %v", name, ok, r.Enabled, on)
		}
	}
	if d := rs["Container image update available"]; d.Digest != "daily 08:00" || d.Track != engine.TrackNever {
		t.Errorf("update rule digest %q track %q", d.Digest, d.Track)
	}

	// Existing: an older database with its own rules gets the set once, and
	// a deleted Docker rule is not recreated.
	path := filepath.Join(t.TempDir(), "old.db")
	oldDB(t, path)
	o, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	if err := o.SeedRules(engine.DefaultRules()); err != nil {
		t.Fatal(err)
	}
	if err := o.SeedRuleSet(engine.DockerRulesKey, engine.DockerRules()); err != nil {
		t.Fatal(err)
	}
	rs = ruleNames(t, o)
	if len(rs) != 3+len(engine.DockerRules()) {
		t.Fatalf("existing database has %d rules: %v", len(rs), rs)
	}
	if err := o.DeleteRule(rs["Container restarting"].ID); err != nil {
		t.Fatal(err)
	}
	if err := o.SeedRuleSet(engine.DockerRulesKey, engine.DockerRules()); err != nil {
		t.Fatal(err)
	}
	if _, ok := ruleNames(t, o)["Container restarting"]; ok {
		t.Fatalf("deleted rule seeded again")
	}
}

func TestGoneSinceRoundTrip(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	if err := s.SaveNodes([]state.Node{{ID: "h.web", Kind: "container", Source: "docker", GoneSince: at}}); err != nil {
		t.Fatal(err)
	}
	nodes, _, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 || !nodes[0].GoneSince.Equal(at) {
		t.Fatalf("loaded %+v", nodes)
	}
	if err := s.MarkImported([]string{"docker:h.web:runs_on=h", "docker:h.web2:runs_on=h", "agent:h:kind=vm"}, at); err != nil {
		t.Fatal(err)
	}
	if err := s.ForgetImportKeys("docker:h.web:"); err != nil {
		t.Fatal(err)
	}
	keys, _ := s.ImportKeys()
	if keys["docker:h.web:runs_on=h"] || !keys["docker:h.web2:runs_on=h"] || !keys["agent:h:kind=vm"] {
		t.Fatalf("keys %v", keys)
	}
}

func TestInformationalFlagSeededAndOnIssues(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "i.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SeedRuleSet(engine.DockerRulesKey, engine.DockerRules()); err != nil {
		t.Fatal(err)
	}
	rs := ruleNames(t, s)
	for name, r := range rs {
		if r.Informational != (name == "Container image update available") {
			t.Errorf("%s: informational = %v", name, r.Informational)
		}
	}
	upd := rs["Container image update available"]
	p, err := s.InsertIssue(engine.Issue{Fingerprint: "f1", RuleID: upd.ID, Node: "c", Root: "c", Title: "x", State: engine.StateOpen, Severity: "warning", Opened: time.Now().UTC()},
		engine.Event{At: time.Now().UTC(), Kind: engine.EvRaised, Who: "core", Text: "r"})
	if err != nil {
		t.Fatal(err)
	}
	ps, err := s.Issues(false)
	if err != nil || len(ps) != 1 || ps[0].ID != p.ID || !ps[0].Informational {
		t.Fatalf("issues = %+v, %v", ps, err)
	}
	act, err := s.ActiveIssues()
	if err != nil || len(act) != 1 || !act[0].Informational {
		t.Fatalf("active = %+v, %v", act, err)
	}
}

func TestIntegrationRulesSeedOnceFreshAndExisting(t *testing.T) {
	count := func(s *Store) int {
		n := 0
		for name := range ruleNames(t, s) {
			if name == "Integration failing" {
				n++
			}
		}
		return n
	}
	// Fresh database, then a second start: one rule.
	s, err := Open(filepath.Join(t.TempDir(), "fresh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SeedRules(engine.DefaultRules()); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := s.SeedRuleSet(engine.IntegrationRulesKey, engine.IntegrationRules()); err != nil {
			t.Fatal(err)
		}
	}
	if count(s) != 1 {
		t.Fatalf("fresh database has %d Integration failing rules", count(s))
	}

	// An existing database with its own rules gets the rule once and keeps
	// the others; a deleted one is not recreated.
	path := filepath.Join(t.TempDir(), "old.db")
	oldDB(t, path)
	o, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	before := len(ruleNames(t, o))
	if err := o.SeedRuleSet(engine.IntegrationRulesKey, engine.IntegrationRules()); err != nil {
		t.Fatal(err)
	}
	if len(ruleNames(t, o)) != before+1 || count(o) != 1 {
		t.Fatalf("existing database: %d rules, was %d", len(ruleNames(t, o)), before)
	}
	if err := o.DeleteRule(ruleNames(t, o)["Integration failing"].ID); err != nil {
		t.Fatal(err)
	}
	if err := o.SeedRuleSet(engine.IntegrationRulesKey, engine.IntegrationRules()); err != nil {
		t.Fatal(err)
	}
	if count(o) != 0 {
		t.Fatal("deleted rule seeded again")
	}
}

func TestUnifiRulesSeedOnceAndKeepOthers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	oldDB(t, path)
	o, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	before := len(ruleNames(t, o))
	for i := 0; i < 2; i++ {
		if err := o.SeedRuleSet(engine.UnifiRulesKey, engine.UnifiRules()); err != nil {
			t.Fatal(err)
		}
	}
	rs := ruleNames(t, o)
	if len(rs) != before+2 {
		t.Fatalf("existing database: %d rules, was %d", len(rs), before)
	}
	fw := rs["Network device firmware update available"]
	if !fw.Informational || fw.Track != engine.TrackNever {
		t.Fatalf("firmware rule %+v", fw)
	}
	if err := o.DeleteRule(fw.ID); err != nil {
		t.Fatal(err)
	}
	if err := o.SeedRuleSet(engine.UnifiRulesKey, engine.UnifiRules()); err != nil {
		t.Fatal(err)
	}
	if _, ok := ruleNames(t, o)["Network device firmware update available"]; ok {
		t.Fatal("deleted rule seeded again")
	}
}

func TestDiskRulesSeedOnceAndKeepOthers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	oldDB(t, path)
	o, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	before := len(ruleNames(t, o))
	for i := 0; i < 2; i++ {
		if err := o.SeedRuleSet(engine.DiskRulesKey, engine.DiskRules()); err != nil {
			t.Fatal(err)
		}
	}
	rs := ruleNames(t, o)
	if len(rs) != before+1 {
		t.Fatalf("existing database: %d rules, was %d", len(rs), before)
	}
	r := rs["Disk health low"]
	if !r.Enabled || r.Severity != engine.SevWarning || r.Raise != "[VALUE] < 60" || r.Worse != "[VALUE] < 30" || r.Selector.Key != "disk-*/disk_health_score" {
		t.Fatalf("disk rule %+v", r)
	}
	if engine.DiskRulesKey != "rules_seeded_disks" {
		t.Fatalf("key %q", engine.DiskRulesKey)
	}
	if err := o.DeleteRule(r.ID); err != nil {
		t.Fatal(err)
	}
	if err := o.SeedRuleSet(engine.DiskRulesKey, engine.DiskRules()); err != nil {
		t.Fatal(err)
	}
	if _, ok := ruleNames(t, o)["Disk health low"]; ok {
		t.Fatal("deleted rule seeded again")
	}
}

func TestStorageRulesSeedOnceAndKeepOthers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	oldDB(t, path)
	o, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	before := len(ruleNames(t, o))
	for i := 0; i < 2; i++ {
		if err := o.SeedRuleSet(engine.StorageRulesKey, engine.StorageRules()); err != nil {
			t.Fatal(err)
		}
	}
	rs := ruleNames(t, o)
	if len(rs) != before+3 {
		t.Fatalf("existing database: %d rules, was %d", len(rs), before)
	}
	want := map[string][3]string{
		"ZFS device errors": {"disk-*/zfs_device_errors", "[VALUE] > 0", "[VALUE] == 0"},
		"md member faulty":  {"disk-*/md_member_faulty", "[VALUE] == 1", "[VALUE] == 0"},
		"Array member left": {"*/array_member_left", "[VALUE] == 1", "[VALUE] == 0"},
	}
	for name, w := range want {
		r, ok := rs[name]
		if !ok {
			t.Fatalf("rule %q missing", name)
		}
		if !r.Enabled || r.Severity != engine.SevWarning || r.Selector.Key != w[0] || r.Raise != w[1] || r.Clear != w[2] ||
			r.RaiseFor != "0s" || r.ClearFor != "0s" || len(r.Selector.Kinds) != 0 {
			t.Fatalf("rule %q: %+v", name, r)
		}
	}
	if engine.StorageRulesKey != "rules_seeded_storage" {
		t.Fatalf("key %q", engine.StorageRulesKey)
	}
	if err := o.DeleteRule(rs["md member faulty"].ID); err != nil {
		t.Fatal(err)
	}
	if err := o.SeedRuleSet(engine.StorageRulesKey, engine.StorageRules()); err != nil {
		t.Fatal(err)
	}
	if _, ok := ruleNames(t, o)["md member faulty"]; ok {
		t.Fatal("deleted rule seeded again")
	}
}

func TestKernelRulesSeedOnceAndKeepOthers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	oldDB(t, path)
	o, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	before := len(ruleNames(t, o))
	for i := 0; i < 2; i++ {
		if err := o.SeedRuleSet(engine.KernelRulesKey, engine.KernelRules()); err != nil {
			t.Fatal(err)
		}
	}
	rs := ruleNames(t, o)
	if len(rs) != before+3 {
		t.Fatalf("existing database: %d rules, was %d", len(rs), before)
	}
	for _, name := range []string{"Disk link errors", "Disk dropped by kernel", "Kernel log unreadable"} {
		r, ok := rs[name]
		if !ok || !r.Enabled || len(r.Routes) != 0 {
			t.Fatalf("rule %q: %+v", name, r)
		}
	}
	if err := o.DeleteRule(rs["Disk dropped by kernel"].ID); err != nil {
		t.Fatal(err)
	}
	if err := o.SeedRuleSet(engine.KernelRulesKey, engine.KernelRules()); err != nil {
		t.Fatal(err)
	}
	if _, ok := ruleNames(t, o)["Disk dropped by kernel"]; ok {
		t.Fatal("deleted rule seeded again")
	}
}
