package settings

import "github.com/giovi321/panopticon/internal/config"

// aliasTriageLimits makes the old triage limits and the task keys one
// setting. The run reads the old fields (cfg.Triage), the page shows the new
// ones (cfg.AI.Tasks.Triage): a value set in the new key (from the
// environment, the file or the database) goes to both, otherwise the old
// key's value does. The new key wins when both are set.
func aliasTriageLimits(cfg *config.Config, vals map[string]Resolved) {
	t := &cfg.AI.Tasks.Triage
	if vals["ai.tasks.triage.min_interval"].Source != "default" {
		cfg.Triage.MinInterval = t.MinInterval
	} else {
		t.MinInterval = cfg.Triage.MinInterval
	}
	if vals["ai.tasks.triage.max_bundle_bytes"].Source != "default" {
		cfg.Triage.MaxBundleBytes = t.MaxBundleBytes
	} else {
		t.MaxBundleBytes = cfg.Triage.MaxBundleBytes
	}
}
