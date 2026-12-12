package config

import (
	"os"
	"path/filepath"
	"testing"
)

func loadSources(t *testing.T, body string) (Config, Sources) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	c, s, err := LoadWithSources(p, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	return c, s
}

func TestSourcesPresentAtDefault(t *testing.T) {
	c, s := loadSources(t, "auth: {mode: none}\nstorage: {retention: {resolved_days: 400}}\n")
	if !s.InFile("storage.retention.resolved_days") {
		t.Fatal("key set to its default value must count as present")
	}
	if !s.InFile("storage.retention") || !s.InFile("storage") {
		t.Fatal("parent mappings must count as present")
	}
	if c.Storage.Retention.ResolvedDays == nil || *c.Storage.Retention.ResolvedDays != 400 {
		t.Fatalf("resolved_days = %v", c.Storage.Retention.ResolvedDays)
	}
}

func TestSourcesAbsent(t *testing.T) {
	c, s := loadSources(t, "auth: {mode: none}\n")
	if s.InFile("storage.retention.resolved_days") {
		t.Fatal("absent key reported present")
	}
	if c.Storage.Retention.ResolvedDays == nil || *c.Storage.Retention.ResolvedDays != 400 {
		t.Fatalf("resolved_days = %d, want default 400", c.Storage.Retention.ResolvedDays)
	}
}

func TestSourcesListIDs(t *testing.T) {
	_, s := loadSources(t, "auth: {mode: none}\nchannels:\n  - {id: tg1, type: telegram, token_env: X}\n")
	if !s.InFile("channels[tg1]") {
		t.Fatal("channels[tg1] not present")
	}
	if !s.InFile("channels[tg1].type") {
		t.Fatal("channels[tg1].type not present")
	}
	if s.InFile("channels[tg2]") {
		t.Fatal("channels[tg2] reported present")
	}
}

// LoadFile reads the file and applies the defaults but reads no secret and
// runs no check, so a file that relies on a secret from elsewhere loads.
func TestLoadFileReadsNoSecrets(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte("mqtt: {broker: 'tcp://host1:1883', username: u}\nstorage: {retention: {resolved_days: 400}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, s, err := LoadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.MQTT.Username != "u" || c.MQTT.Password != "" || c.Database != "panopticon.db" {
		t.Errorf("%+v", c.MQTT)
	}
	if !s.InFile("storage.retention.resolved_days") {
		t.Error("sources not recorded")
	}
	if _, _, err := LoadFile(filepath.Join(t.TempDir(), "missing.yaml")); err == nil {
		t.Error("a missing file loaded")
	}
}
