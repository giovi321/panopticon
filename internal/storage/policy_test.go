package storage

import (
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/config"
)

func TestPolicyFromConfig(t *testing.T) {
	n, m, sp, a := 30, 90, 400, 365
	var cfg config.Config
	cfg.Storage.Retention = config.Retention{NoticesDays: &n, MCPAuditDays: &m, SpendDays: &sp, SettingsAuditDays: &a}
	cfg.History.Retention = &config.Duration{Duration: 168 * time.Hour}
	p := PolicyFrom(cfg)
	want := map[string]time.Duration{"notices": 30 * day, "mcp_audit": 90 * day, "spend": 400 * day,
		"settings_audit": 365 * day, "history": 168 * time.Hour}
	for id, d := range want {
		if p[id] != d {
			t.Errorf("%s: %v, want %v", id, p[id], d)
		}
	}
	// Unset fields keep everything.
	p = PolicyFrom(config.Config{})
	for _, id := range []string{"notices", "mcp_audit", "spend", "settings_audit", "history"} {
		if p[id] != 0 {
			t.Errorf("%s: %v, want 0", id, p[id])
		}
	}
}
