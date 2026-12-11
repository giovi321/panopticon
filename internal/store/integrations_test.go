package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/integrations"
)

func TestIntegrationsRoundTrip(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	rec := integrations.Record{ID: "ha", Type: "homeassistant", Name: "Home Assistant", Enabled: true,
		Config:      integrations.Config{"url": "http://ha.lan:8123", "token": "file:ha_token", "devices": 3.0},
		SecretHosts: map[string]string{"token": "ha.lan:8123"}, SchemaVersion: 1, ManagedBy: integrations.ManagedUI,
		CreatedAt: at, UpdatedAt: at, ScopedKeys: true}
	if err := s.PutIntegration(rec); err != nil {
		t.Fatal(err)
	}
	if err := s.SetIntegrationHealth("ha", at.Add(time.Minute), "401", at.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	// A replace keeps the health columns and the key scope.
	rec.Name, rec.ScopedKeys = "HA", false
	rec.UpdatedAt = at.Add(time.Hour)
	if err := s.PutIntegration(rec); err != nil {
		t.Fatal(err)
	}
	list, err := s.Integrations()
	if err != nil || len(list) != 1 {
		t.Fatalf("%v %v", list, err)
	}
	got := list[0]
	if got.Name != "HA" || got.Config.String("token") != "file:ha_token" || got.Config.Int("devices", 0) != 3 ||
		got.SecretHosts["token"] != "ha.lan:8123" || !got.LastOKAt.Equal(at.Add(time.Minute)) || got.LastError != "401" ||
		!got.CreatedAt.Equal(at) || !got.UpdatedAt.Equal(at.Add(time.Hour)) || !got.ScopedKeys {
		t.Fatalf("got %+v", got)
	}

	b := integrations.Binding{Instance: "ha", Ext: "dev1", NodeID: "ups", State: integrations.BindActive, ExtName: "UPS",
		FirstSeen: at, LastSeen: at}
	if err := s.PutBinding(b); err != nil {
		t.Fatal(err)
	}
	b.State, b.GoneSince = integrations.BindGone, at.Add(time.Hour)
	if err := s.PutBinding(b); err != nil {
		t.Fatal(err)
	}
	bs, err := s.Bindings("ha")
	if err != nil || len(bs) != 1 || bs[0].State != integrations.BindGone || !bs[0].GoneSince.Equal(at.Add(time.Hour)) || !bs[0].FirstSeen.Equal(at) {
		t.Fatalf("bindings %+v %v", bs, err)
	}
	// Deleting the instance deletes its bindings.
	if err := s.DeleteIntegration("ha"); err != nil {
		t.Fatal(err)
	}
	if bs, _ := s.Bindings("ha"); len(bs) != 0 {
		t.Fatalf("bindings left: %+v", bs)
	}
}
