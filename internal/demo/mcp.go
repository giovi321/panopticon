package demo

import (
	"encoding/json"
	"time"

	"github.com/giovi321/panopticon/internal/dashboard"
	"github.com/giovi321/panopticon/internal/store"
)

// MCPSeeder is the part of the store SeedMCP writes to.
type MCPSeeder interface {
	MCPAudit(limit int) ([]store.MCPAuditRow, error)
	PutMCPAudit(store.MCPAuditRow) error
	DashboardVersions(id string, limit int) ([]store.DashboardVersion, error)
	PutDashboardVersioned(id, name string, layout json.RawMessage, m store.VersionMeta) (int, error)
}

// SeedMCP gives the MCP activity page and the dashboard layout history
// something to show: a few write calls by a laptop token and by the
// triage, one of them refused, and three layout versions. It does nothing
// when either already holds rows, so a restart does not repeat it.
func SeedMCP(db MCPSeeder, now time.Time) error {
	if rows, err := db.MCPAudit(1); err != nil || len(rows) > 0 {
		return err
	}
	calls := []struct {
		ago           time.Duration
		actor, tool   string
		args, errText string
	}{
		{95 * time.Minute, "ops-laptop", "add_dashboard_card", `{"type":"timeseries","settings":{"key":"cpu_usage","nodes":["orion","nimbus"],"range":"24h"}}`, ""},
		{92 * time.Minute, "ops-laptop", "move_dashboard_card", `{"id":"timeseries","x":0,"y":0}`, "invalid dashboard: cards timeseries and fleet overlap"},
		{90 * time.Minute, "ops-laptop", "move_dashboard_card", `{"id":"timeseries","x":0,"y":18}`, ""},
		{64 * time.Minute, "ops-laptop", "create_rule", `{"rule":{"name":"CPU high","selector":{"key":"cpu_usage"},"raise":"[VALUE] > 90","raiseFor":"10m","clear":"[VALUE] < 80","clearFor":"10m"}}`, ""},
		{41 * time.Minute, "triage", "snooze_issue", `{"issue":"L3","for":"2h"}`, ""},
		{12 * time.Minute, "ops-laptop", "delete_rule", `{"id":99}`, "not found"},
	}
	for _, c := range calls {
		r := store.MCPAuditRow{At: now.Add(-c.ago), Actor: c.actor, Tool: c.tool, Arguments: c.args, Outcome: "ok"}
		if c.errText != "" {
			r.Outcome, r.Error = "error", c.errText
		}
		if err := db.PutMCPAudit(r); err != nil {
			return err
		}
	}
	if vs, err := db.DashboardVersions(dashboard.HomeID, 1); err != nil || len(vs) > 0 {
		return err
	}
	d := dashboard.Default()
	steps := []struct {
		ago        time.Duration
		actor, src string
		note       string
		mutate     func(*dashboard.Layout)
	}{
		{3 * time.Hour, "alex", store.SourceWeb, "", func(*dashboard.Layout) {}},
		{95 * time.Minute, "ops-laptop", store.SourceMCP, "add card timeseries", func(l *dashboard.Layout) {
			l.Cards = append(l.Cards, dashboard.Card{ID: "timeseries", Type: "timeseries", X: 0, Y: 18, W: 6, H: 5,
				Settings: json.RawMessage(`{"key":"cpu_usage","nodes":["orion","nimbus"],"range":"24h"}`)})
		}},
		{40 * time.Minute, "alex", store.SourceWeb, "", func(l *dashboard.Layout) { l.Cards[2].W = 5 }},
		{20 * time.Minute, "alex", store.SourceWeb, "", func(l *dashboard.Layout) {
			l.Cards = append(l.Cards, dashboard.Card{ID: "memory", Type: "timeseries", X: 6, Y: 8, W: 6, H: 10,
				Settings: json.RawMessage(`{"key":"memory_used","nodes":["orion","nimbus"],"range":"24h"}`)})
			l.Cards = append(l.Cards, dashboard.Card{ID: "disks", Type: "disks", X: 6, Y: 18, W: 6, H: 4, Settings: json.RawMessage(`{}`)})
		}},
	}
	for _, s := range steps {
		s.mutate(&d)
		raw, err := json.Marshal(d)
		if err != nil {
			return err
		}
		if _, err := db.PutDashboardVersioned(dashboard.HomeID, "Home", raw, store.VersionMeta{At: now.Add(-s.ago), Actor: s.actor, Source: s.src, Note: s.note}); err != nil {
			return err
		}
	}
	return nil
}
