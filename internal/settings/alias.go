package settings

import (
	"encoding/json"

	"github.com/giovi321/panopticon/internal/config"
)

// aliasPairs are the old triage limit keys and the task keys that replaced
// them. Each pair is one setting under two names.
var aliasPairs = []struct{ old, new string }{
	{"triage.min_interval", "ai.tasks.triage.min_interval"},
	{"triage.max_bundle_bytes", "ai.tasks.triage.max_bundle_bytes"},
}

// sourceRank orders where a value came from: the environment beats the
// database, the database beats the default.
func sourceRank(s string) int {
	switch s {
	case "env":
		return 2
	case "db":
		return 1
	}
	return 0
}

// aliasOf returns the other name of a key of an alias pair.
func aliasOf(path string) (string, bool) {
	for _, p := range aliasPairs {
		switch path {
		case p.old:
			return p.new, true
		case p.new:
			return p.old, true
		}
	}
	return "", false
}

// aliasTriageLimits makes the old triage limits and the task keys one
// setting. The run reads the old fields (cfg.Triage), the page shows the new
// ones (cfg.AI.Tasks.Triage). The name whose value comes from the higher
// source wins (environment, then database, then default); within one source
// the new name wins, except that among defaults a value the base config sets
// (a config file not imported yet) wins over the plain default. The winner's
// value goes to both fields, and the other name shows the winner's source, so
// a name set in the environment locks the other one on the page.
func aliasTriageLimits(cfg *config.Config, vals map[string]Resolved) {
	t := &cfg.AI.Tasks.Triage
	def := config.Default()
	for _, p := range aliasPairs {
		oldV, newV := vals[p.old], vals[p.new]
		newWins := sourceRank(newV.Source) >= sourceRank(oldV.Source)
		if oldV.Source == "default" && newV.Source == "default" {
			switch p.new {
			case "ai.tasks.triage.min_interval":
				newWins = t.MinInterval != def.AI.Tasks.Triage.MinInterval || cfg.Triage.MinInterval == def.Triage.MinInterval
			case "ai.tasks.triage.max_bundle_bytes":
				newWins = t.MaxBundleBytes != def.AI.Tasks.Triage.MaxBundleBytes || cfg.Triage.MaxBundleBytes == def.Triage.MaxBundleBytes
			}
		}
		switch p.new {
		case "ai.tasks.triage.min_interval":
			if newWins {
				cfg.Triage.MinInterval = t.MinInterval
			} else {
				t.MinInterval = cfg.Triage.MinInterval
			}
		case "ai.tasks.triage.max_bundle_bytes":
			if newWins {
				cfg.Triage.MaxBundleBytes = t.MaxBundleBytes
			} else {
				t.MaxBundleBytes = cfg.Triage.MaxBundleBytes
			}
		}
		win, lose := oldV, newV
		loser := p.new
		if newWins {
			win, lose, loser = newV, oldV, p.old
		}
		if lose.Source != win.Source {
			lose.Source = win.Source
			lose.Error = ""
			vals[loser] = lose
		}
	}
}

// mirrorAlias makes a save under one name of an alias pair reach the other
// name when that one is stored in the database: both rows then hold the same
// value, so the saved value is the one in use. A clear is mirrored too.
func mirrorAlias(cur Effective, draft map[string]json.RawMessage) map[string]json.RawMessage {
	out := draft
	for name, v := range draft {
		other, ok := aliasOf(name)
		if !ok {
			continue
		}
		if _, in := draft[other]; in {
			continue
		}
		if !hasStoredRow(cur, other) {
			continue
		}
		if len(out) == len(draft) {
			out = make(map[string]json.RawMessage, len(draft)+1)
			for k, x := range draft {
				out[k] = x
			}
		}
		out[other] = v
	}
	return out
}

func hasStoredRow(cur Effective, key string) bool {
	for _, r := range cur.rows {
		if r.Key == key {
			return true
		}
	}
	return false
}
