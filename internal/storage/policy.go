package storage

import (
	"time"

	"github.com/giovi321/panopticon/internal/config"
)

// PolicyFrom reads the retention of the stores beyond issues and snapshots
// from a config: the days of each retention key as a duration, and the
// history retention as it is. 0 keeps everything.
func PolicyFrom(cfg config.Config) map[string]time.Duration {
	days := func(p *int) time.Duration {
		if p == nil || *p <= 0 {
			return 0
		}
		return time.Duration(*p) * 24 * time.Hour
	}
	r := cfg.Storage.Retention
	var hist time.Duration
	if cfg.History.Retention != nil && cfg.History.Retention.Duration > 0 {
		hist = cfg.History.Retention.Duration
	}
	return map[string]time.Duration{
		"notices":        days(r.NoticesDays),
		"mcp_audit":      days(r.MCPAuditDays),
		"spend":          days(r.SpendDays),
		"settings_audit": days(r.SettingsAuditDays),
		"history":        hist,
	}
}
