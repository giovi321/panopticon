package demo

import (
	"encoding/json"
	"time"

	"github.com/giovi321/panopticon/internal/dashboard"
	"github.com/giovi321/panopticon/internal/store"
)

// PageStore is the part of the store SeedPages writes to.
type PageStore interface {
	Dashboard(id string) (store.DashboardRow, bool, error)
	CreateDashboard(id, name string, at time.Time) (store.DashboardRow, error)
	PutDashboardVersioned(id, name string, layout json.RawMessage, m store.VersionMeta) (int, error)
}

// SeedPages adds two more dashboard pages next to Home, "Storage" with a
// disks card and a time series and "Network" with the map and the figures of
// the estate, so the page tabs have something to switch between. A page
// that already exists is left alone, so a restart does not repeat it.
func SeedPages(db PageStore, now time.Time) error {
	pages := []struct {
		id, name string
		layout   dashboard.Layout
	}{
		{"storage", "Storage", dashboard.Layout{Version: 1, Cards: []dashboard.Card{
			{ID: "disks", Type: "disks", X: 0, Y: 0, W: 7, H: 6, Settings: json.RawMessage(`{}`)},
			{ID: "storage-host", Type: "storage", X: 0, Y: 6, W: 7, H: 8, Settings: json.RawMessage(`{"host":"orion"}`)},
			{ID: "storage-all", Type: "storage", X: 7, Y: 6, W: 5, H: 5, Settings: json.RawMessage(`{}`)},
			{ID: "timeseries", Type: "timeseries", X: 7, Y: 0, W: 5, H: 6,
				Settings: json.RawMessage(`{"key":"cpu_usage","nodes":["orion","nimbus"],"range":"24h"}`)},
		}}},
		{"network", "Network", dashboard.Layout{Version: 1, Cards: []dashboard.Card{
			{ID: "map", Type: "minimap", X: 0, Y: 0, W: 7, H: 8, Settings: json.RawMessage(`{"hl":"issues"}`)},
			{ID: "light", Type: "estate-light", X: 7, Y: 0, W: 3, H: 5, Settings: json.RawMessage(`{"words":true}`)},
			{ID: "down", Type: "stat", X: 10, Y: 0, W: 2, H: 2, Settings: json.RawMessage(`{"metric":"hosts.down"}`)},
			{ID: "gauges", Type: "gauge", X: 7, Y: 5, W: 5, H: 3,
				Settings: json.RawMessage(`{"title":"Load","gauges":[{"node":"orion","key":"cpu_usage","label":"orion CPU"},{"node":"nimbus","key":"memory_used","label":"nimbus memory"},{"node":"kestrel","key":"cpu_usage","label":"kestrel CPU"}]}`)},
			{ID: "fleet", Type: "hosts", X: 0, Y: 8, W: 7, H: 8, Settings: json.RawMessage(`{}`)},
		}}},
	}
	for _, p := range pages {
		if _, ok, err := db.Dashboard(p.id); err != nil || ok {
			if err != nil {
				return err
			}
			continue
		}
		if _, err := db.CreateDashboard(p.id, p.name, now); err != nil {
			return err
		}
		raw, err := json.Marshal(p.layout)
		if err != nil {
			return err
		}
		if _, err := db.PutDashboardVersioned(p.id, p.name, raw, store.VersionMeta{At: now, Actor: "alex", Source: store.SourceWeb}); err != nil {
			return err
		}
	}
	return nil
}
