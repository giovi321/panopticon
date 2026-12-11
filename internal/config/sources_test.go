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
