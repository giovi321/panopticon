package settings

import (
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/store"
)

const legacyTriage = `triage:
  order: [claudecode, claudeapi]
  claudecode:
    enabled: true
    host: host1
    key_file: /secrets/triage_key
    known_hosts: "host1 ssh-ed25519 AAAA"
  claudeapi:
    enabled: true
    api_key_env: LEGACY_KEY
    tokens_per_issue: 20000
    daily_cap_usd: 3
`

func targetIDs(e Effective) string {
	var ids []string
	for _, t := range e.Config.AI.Targets {
		ids = append(ids, t.ID)
	}
	return strings.Join(ids, ",")
}

// The old triage block of a base config (a config file not imported yet) is
// on the base side: its targets keep their ids and are not listed, and a
// saved target with the same id is hidden.
func TestLegacyTargetsOnBaseSide(t *testing.T) {
	env := map[string]string{"LEGACY_KEY": "x", "PANOPTICON_INT_A": "a"}
	e := mustStart(t, legacyTriage, env, nil, nil)
	if got := targetIDs(e); got != "claudecode,claudeapi" {
		t.Fatalf("targets = %s", got)
	}
	if n := len(e.Lists["ai.targets"]); n != 0 {
		t.Errorf("base targets listed: %+v", e.Lists["ai.targets"])
	}
	const dupFixed = `{"id":"claudeapi","type":"anthropic","enabled":true,"daily_cap_usd":1,"api":{"model":"m","tokens_per_run":10000,"key_env":"env:PANOPTICON_INT_A","in_usd_per_mtok":3,"out_usd_per_mtok":15}}`
	e = mustStart(t, legacyTriage, env, map[string][]store.ListRow{"ai.targets": {lrowOf("claudeapi", dupFixed)}}, nil)
	if got := targetIDs(e); got != "claudecode,claudeapi" {
		t.Fatalf("with a saved claudeapi: %s", got)
	}
	var hidden int
	for _, it := range e.Lists["ai.targets"] {
		if it.ID == "claudeapi" && it.Source == "db" && it.Hidden {
			hidden++
		}
	}
	if hidden != 1 || len(e.Lists["ai.targets"]) != 1 {
		t.Errorf("hidden %d: %+v", hidden, e.Lists["ai.targets"])
	}
	if e.Config.AI.Targets[1].API == nil || e.Config.AI.Targets[1].API.KeyEnv != "env:LEGACY_KEY" {
		t.Errorf("the old block's target did not win: %+v", e.Config.AI.Targets[1])
	}
}

// A target the file declares under ai.targets wins over the old block's.
func TestFileTargetBeatsLegacyBlock(t *testing.T) {
	body := legacyTriage + "ai:\n  targets:\n    - id: claudeapi\n      type: anthropic\n      enabled: true\n      daily_cap_usd: 2\n      api:\n        model: m2\n        tokens_per_run: 10000\n        key_env: env:LEGACY_KEY\n        in_usd_per_mtok: 3\n        out_usd_per_mtok: 15\n"
	e := mustStart(t, body, map[string]string{"LEGACY_KEY": "x"}, nil, nil)
	if got := targetIDs(e); got != "claudeapi,claudecode" {
		t.Fatalf("targets = %s", got)
	}
	if e.Config.AI.Targets[0].API.Model != "m2" {
		t.Errorf("file target = %+v", e.Config.AI.Targets[0])
	}
}

// A base-side target that fails validation is left out; the start goes on.
func TestBadFileTargetLeftOut(t *testing.T) {
	body := "ai:\n  targets:\n    - id: p1\n      type: anthropic\n      enabled: true\n      api:\n        model: m1\n        key_env: env:PANOPTICON_INT_A\n        in_usd_per_mtok: 3\n        out_usd_per_mtok: 15\n" +
		"    - id: a1\n      type: ssh-agent\n      enabled: true\n      ssh:\n        host: host1\n        key_env: env:PANOPTICON_INT_K\n        pinned_host: host1 ssh-ed25519 AAAA\n"
	e := mustStart(t, body, aiEnv, nil, nil)
	if got := targetIDs(e); got != "a1" {
		t.Fatalf("targets = %s", got)
	}
}

// Every row carries who manages it: the base's rows and the old block's are
// ai.ManagedBase, saved ones "ui". The key rules of the built targets follow it.
func TestManagedByStamping(t *testing.T) {
	env := map[string]string{"LEGACY_KEY": "x", "PANOPTICON_INT_K": "k"}
	body := legacyTriage + "ai:\n  targets:\n    - id: f1\n      type: ssh-agent\n      enabled: true\n      ssh:\n        host: host2\n        key_env: env:PANOPTICON_INT_K\n        pinned_host: host2 ssh-ed25519 AAAA\n"
	e := mustStart(t, body, env, map[string][]store.ListRow{"ai.targets": {lrowOf("a1", pinnedRow)}}, nil)
	got := map[string]string{}
	for _, tg := range e.Config.AI.Targets {
		got[tg.ID] = tg.ManagedBy
	}
	want := map[string]string{"f1": "base", "claudecode": "base", "claudeapi": "base", "a1": "ui"}
	for id, by := range want {
		if got[id] != by {
			t.Errorf("%s stamped %q, want %q (all: %v)", id, got[id], by, got)
		}
	}
}
