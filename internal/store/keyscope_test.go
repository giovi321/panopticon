package store

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/giovi321/panopticon/internal/engine"
)

// openAt opens a database migrated up to version max only, as a database
// written by an older Panopticon.
func openAt(t *testing.T, path string, max int) *Store {
	t.Helper()
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db, path: path}
	if err := s.migrateTo(max); err != nil {
		t.Fatal(err)
	}
	return s
}

func mustExec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

const fixtureLayout = `{"version":1,"cards":[
 {"id":"g","type":"gauge","x":0,"y":0,"w":3,"h":3,"settings":{"node":"ups","gauges":[{"key":"ha/sensor.ups_load","label":"Load"},{"key":"ha/sensor.humid"}]}},
 {"id":"s1","type":"timeseries","x":3,"y":0,"w":3,"h":3,"settings":{"key":"ha/sensor.ups_load","nodes":["ups"],"range":"24h"}},
 {"id":"s2","type":"timeseries","x":6,"y":0,"w":3,"h":3,"settings":{"key":"ha/sensor.temp","nodes":["ups","rack"]}},
 {"id":"d","type":"timeseries","x":9,"y":0,"w":3,"h":3,"settings":{"key":"fs_usage/root","nodes":["alpha"]}}]}`

// TestMigrationScopesIntegrationKeys builds a database at version 18 with
// two Home Assistant instances, one Proxmox instance and agent items, then
// opens it with the current code.
func TestMigrationScopesIntegrationKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.db")
	old := openAt(t, path, 18)
	db := old.db
	for _, in := range [][3]string{
		{"ha-a", "home_assistant", "2026-12-01T10:00:00Z"},
		{"ha-b", "home_assistant", "2026-12-05T10:00:00.5Z"},
		{"pve1", "proxmox", "2026-12-06T10:00:00Z"},
	} {
		mustExec(t, db, `INSERT INTO integrations (id, type, name, config, schema_ver, created_at, updated_at) VALUES (?, ?, ?, '{}', 1, ?, ?)`,
			in[0], in[1], in[0], in[2], in[2])
	}
	for _, it := range [][3]string{
		{"ups", "ha/sensor.ups_load", "integration:ha-b"},
		{"ups", "ha/sensor.temp", "integration:ha-b"},
		{"rack", "ha/sensor.temp", "integration:ha-a"},
		{"rack", "ha/sensor.humid", "integration:ha-a"},
		{"ups", "ha/ha-b/sensor.already", "integration:ha-b"},
		{"pve1", "pve/cpu_pct", "integration:pve1"},
		{"alpha", "fs_usage/root", "server-status"},
		{"old", "ha/sensor.gone", "integration:deleted"},
	} {
		mustExec(t, db, `INSERT INTO items (id, node, key, source, value) VALUES (?, ?, ?, ?, '1')`, it[0]+"/"+it[1], it[0], it[1], it[2])
	}
	mustExec(t, db, `INSERT INTO history_series (item) VALUES ('ups/ha/sensor.ups_load'), ('alpha/fs_usage/root')`)
	mustExec(t, db, `INSERT INTO node_bindings (node_id, ref, created_at) VALUES ('ups', 'item:ups/ha/sensor.ups_load', 'x'), ('alpha', 'item:alpha/fs_usage/root', 'x')`)
	for _, r := range [][3]string{
		{"UPS load", "threshold", "ha/sensor.ups_load"},
		{"Temperature", "threshold", "ha/sensor.temp"},
		{"Disk usage", "threshold", "fs_usage/*"},
		{"Any Home Assistant", "threshold", "ha/*"},
		{"Down", "availability", ""},
	} {
		mustExec(t, db, `INSERT INTO rules (name, type, sel_key) VALUES (?, ?, ?)`, r[0], r[1], r[2])
	}
	mustExec(t, db, `INSERT INTO problems (id, fingerprint, rule_id, node, item_key, title, state, severity, opened) VALUES
		(1, '1|ups|ha/sensor.ups_load', 1, 'ups', 'ha/sensor.ups_load', 't', 'open', 'warning', 'x'),
		(2, '2|ups|ha/sensor.temp', 2, 'ups', 'ha/sensor.temp', 't', 'open', 'warning', 'x'),
		(3, '1|ups|ha/sensor.ups_load', 1, 'ups', 'ha/sensor.ups_load', 't', 'resolved', 'warning', 'x'),
		(4, '2|rack|ha/sensor.temp', 2, 'rack', 'ha/sensor.temp', 't', 'open', 'warning', 'x')`)
	mustExec(t, db, `INSERT INTO tracked (problem_id, fingerprint, at, reason) VALUES (1, '1|ups|ha/sensor.ups_load', 'x', 'r')`)
	mustExec(t, db, `INSERT INTO folds (problem_id, fingerprint, rule_id, node, item_key, name, title, at) VALUES (4, '2|ups|ha/sensor.temp', 2, 'ups', 'ha/sensor.temp', 'n', 't', 'x')`)
	mustExec(t, db, `INSERT INTO dashboards (id, name, layout, created_at, updated_at) VALUES ('home', 'Home', ?, 'x', 'x')`, fixtureLayout)
	old.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	recs, err := s.Integrations()
	if err != nil {
		t.Fatal(err)
	}
	flags := map[string]bool{}
	for _, r := range recs {
		flags[r.ID] = r.ScopedKeys
	}
	if flags["ha-a"] || !flags["ha-b"] || flags["pve1"] {
		t.Fatalf("scoped flags %v", flags)
	}

	items := map[string]string{}
	rows, _ := s.db.Query(`SELECT id, key FROM items`)
	for rows.Next() {
		var id, key string
		rows.Scan(&id, &key)
		items[id] = key
	}
	rows.Close()
	want := map[string]string{
		"ups/ha/ha-b/sensor.ups_load": "ha/ha-b/sensor.ups_load",
		"ups/ha/ha-b/sensor.temp":     "ha/ha-b/sensor.temp",
		"rack/ha/sensor.temp":         "ha/sensor.temp",
		"rack/ha/sensor.humid":        "ha/sensor.humid",
		"ups/ha/ha-b/sensor.already":  "ha/ha-b/sensor.already",
		"pve1/pve/cpu_pct":            "pve/cpu_pct",
		"alpha/fs_usage/root":          "fs_usage/root",
		"old/ha/sensor.gone":          "ha/sensor.gone",
	}
	if len(items) != len(want) {
		t.Fatalf("items %v", items)
	}
	for id, key := range want {
		if items[id] != key {
			t.Fatalf("item %s: key %q, want %q (all %v)", id, items[id], key, items)
		}
	}

	col := func(q string, args ...any) []string {
		t.Helper()
		rows, err := s.db.Query(q, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var v string
			rows.Scan(&v)
			out = append(out, v)
		}
		return out
	}
	if got := col(`SELECT item FROM history_series ORDER BY item`); len(got) != 2 || got[0] != "alpha/fs_usage/root" || got[1] != "ups/ha/ha-b/sensor.ups_load" {
		t.Fatalf("history series %v", got)
	}
	if got := col(`SELECT ref FROM node_bindings ORDER BY ref`); len(got) != 2 || got[0] != "item:alpha/fs_usage/root" || got[1] != "item:ups/ha/ha-b/sensor.ups_load" {
		t.Fatalf("node bindings %v", got)
	}

	// Rules: the one only ha-b matched follows it, the shared one gets a
	// copy for ha-b, the others are unchanged.
	type rule struct {
		id        int64
		name, key string
		typ       string
	}
	var rules []rule
	rows, _ = s.db.Query(`SELECT id, name, sel_key, type FROM rules ORDER BY id`)
	for rows.Next() {
		var r rule
		rows.Scan(&r.id, &r.name, &r.key, &r.typ)
		rules = append(rules, r)
	}
	rows.Close()
	if len(rules) != 6 || rules[0].key != "ha/ha-b/sensor.ups_load" || rules[1].key != "ha/sensor.temp" ||
		rules[2].key != "fs_usage/*" || rules[3].key != "ha/*" || rules[5].name != "Temperature (ha-b)" || rules[5].key != "ha/ha-b/sensor.temp" {
		t.Fatalf("rules %+v", rules)
	}
	copyID := rules[5].id
	// Every rule that matched an item before still has a rule matching it.
	for _, k := range []string{"ha/ha-b/sensor.ups_load", "ha/ha-b/sensor.temp", "ha/sensor.temp", "fs_usage/root"} {
		found := false
		for _, r := range rules {
			if r.typ != engine.TypeAvailability && r.key != "ha/*" && engine.Glob(r.key, k) {
				found = true
			}
		}
		if !found {
			t.Fatalf("no specific rule matches %s", k)
		}
	}

	type prob struct {
		rule    int64
		key, fp string
	}
	probs := map[int]prob{}
	rows, _ = s.db.Query(`SELECT id, rule_id, item_key, fingerprint FROM issues`)
	for rows.Next() {
		var id int
		var p prob
		rows.Scan(&id, &p.rule, &p.key, &p.fp)
		probs[id] = p
	}
	rows.Close()
	if p := probs[1]; p.rule != 1 || p.key != "ha/ha-b/sensor.ups_load" || p.fp != "1|ups|ha/ha-b/sensor.ups_load" {
		t.Fatalf("issue 1 %+v", p)
	}
	if p := probs[2]; p.rule != copyID || p.key != "ha/ha-b/sensor.temp" || p.fp != fingerprintOf(copyID, "ups", "ha/ha-b/sensor.temp") {
		t.Fatalf("issue 2 %+v", p)
	}
	if p := probs[3]; p.key != "ha/sensor.ups_load" || p.fp != "1|ups|ha/sensor.ups_load" {
		t.Fatalf("resolved issue 3 changed: %+v", p)
	}
	if p := probs[4]; p.rule != 2 || p.key != "ha/sensor.temp" {
		t.Fatalf("issue 4 of the plain instance changed: %+v", p)
	}
	if got := col(`SELECT fingerprint FROM tracked WHERE issue_id = 1`); len(got) != 1 || got[0] != "1|ups|ha/ha-b/sensor.ups_load" {
		t.Fatalf("tracked %v", got)
	}
	if got := col(`SELECT fingerprint FROM folds`); len(got) != 1 || got[0] != fingerprintOf(copyID, "ups", "ha/ha-b/sensor.temp") {
		t.Fatalf("folds %v", got)
	}

	// Dashboard cards follow their node's item; the chart over two nodes of
	// two instances cannot and is left.
	var layout string
	s.db.QueryRow(`SELECT layout FROM dashboards WHERE id = 'home'`).Scan(&layout)
	var doc struct {
		Cards []struct {
			ID       string `json:"id"`
			Settings struct {
				Key    string `json:"key"`
				Gauges []struct {
					Key   string `json:"key"`
					Label string `json:"label"`
				} `json:"gauges"`
				Range string `json:"range"`
			} `json:"settings"`
		} `json:"cards"`
	}
	if err := json.Unmarshal([]byte(layout), &doc); err != nil {
		t.Fatal(err)
	}
	g := doc.Cards[0].Settings.Gauges
	if g[0].Key != "ha/ha-b/sensor.ups_load" || g[0].Label != "Load" || g[1].Key != "ha/sensor.humid" {
		t.Fatalf("gauge %+v", g)
	}
	if c := doc.Cards[1].Settings; c.Key != "ha/ha-b/sensor.ups_load" || c.Range != "24h" {
		t.Fatalf("series %+v", c)
	}
	if doc.Cards[2].Settings.Key != "ha/sensor.temp" || doc.Cards[3].Settings.Key != "fs_usage/root" {
		t.Fatalf("cards %+v", doc.Cards)
	}

	// Running the step again changes nothing.
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	rep, err := scopeKeys(tx)
	tx.Rollback()
	if err != nil {
		t.Fatal(err)
	}
	if rep.Items != 0 || rep.RulesRewritten != 0 || rep.RulesCopied != 0 || rep.Issues != 0 || rep.Cards != 0 {
		t.Fatalf("second run %+v", rep)
	}
}

// TestMigrationWithoutIntegrations leaves a database without instances
// alone.
func TestMigrationWithoutIntegrations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.db")
	old := openAt(t, path, 18)
	mustExec(t, old.db, `INSERT INTO items (id, node, key, source) VALUES ('h/ha/x', 'h', 'ha/x', 'server-status')`)
	old.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var key string
	s.db.QueryRow(`SELECT key FROM items`).Scan(&key)
	if key != "ha/x" {
		t.Fatalf("key %q", key)
	}
}
