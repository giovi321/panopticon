package ingest

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

const configHost1 = `{"v":1,"agent":"server-status","version":"v1.6.0","config_path":"/etc/server-status/config.yaml",
 "loaded_at":"2026-12-07T09:58:31Z","file_sha256":"abc","file_changed":false,
 "config":{"node":"host1","smart_tests":{"enabled":true,"type":"short"}},"flags":{}}`

func configRig(t *testing.T) (clockSS, *store.Store, string) {
	t.Helper()
	c := newClockSS()
	path := filepath.Join(t.TempDir(), "p.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	c.Configs = db
	return c, db, path
}

func TestAgentConfigStored(t *testing.T) {
	c, db, _ := configRig(t)
	c.Handle("server-status/host1/panopticon/config", []byte(configHost1), true)

	got, ok := c.st.AgentConfigOf("host1")
	if !ok {
		t.Fatal("config not in memory")
	}
	var m map[string]any
	if err := json.Unmarshal(got.Payload, &m); err != nil || m["config_path"] != "/etc/server-status/config.yaml" {
		t.Fatalf("payload %s (%v)", got.Payload, err)
	}
	row, ok, err := db.AgentConfig("host1")
	if err != nil || !ok || row.Version != "v1.6.0" {
		t.Fatalf("table row %+v ok=%v err=%v", row, ok, err)
	}
	// A later publish replaces the earlier one.
	c.Handle("server-status/host1/panopticon/config", []byte(`{"v":1,"version":"v1.6.1","file_changed":true,"config":{}}`), false)
	row, _, _ = db.AgentConfig("host1")
	if row.Version != "v1.6.1" {
		t.Fatalf("not replaced: %+v", row)
	}
}

func TestAgentConfigV2Ignored(t *testing.T) {
	c, db, _ := configRig(t)
	c.Handle("server-status/host1/panopticon/config", []byte(`{"v":2,"version":"v9","config":{}}`), true)
	c.Handle("server-status/host1/panopticon/config", []byte(`not json`), true)
	c.Handle("server-status/host1/panopticon/config", nil, true)
	if _, ok := c.st.AgentConfigOf("host1"); ok {
		t.Fatal("kept in memory")
	}
	if _, ok, _ := db.AgentConfig("host1"); ok {
		t.Fatal("kept in the table")
	}
}

func TestAgentConfigSurvivesRestart(t *testing.T) {
	c, db, path := configRig(t)
	c.Handle("server-status/host1/panopticon/config", []byte(configHost1), true)
	db.Close()

	db2, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	st := state.New(func() time.Time { return time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC) }, 5*time.Minute)
	if err := LoadAgentConfigs(st, db2); err != nil {
		t.Fatal(err)
	}
	got, ok := st.AgentConfigOf("host1")
	if !ok || got.ReceivedAt.IsZero() {
		t.Fatalf("not loaded: %+v ok=%v", got, ok)
	}
}

func TestManifestFeatureConfig(t *testing.T) {
	c := newClockSS()
	c.Handle("server-status/host1/panopticon/manifest",
		[]byte(`{"v":1,"agent":"server-status","version":"v1.6.0","kind":"host","features":["containers","config"]}`), true)
	a, _ := c.st.Agent("host1")
	if !a.PublishesConfig() {
		t.Fatalf("features %v", a.Features)
	}
}

func TestAgentConfigIdenticalPayloadKeepsReceivedAt(t *testing.T) {
	c, db, _ := configRig(t)
	c.Handle("server-status/host1/panopticon/config", []byte(configHost1), true)
	first, _ := c.st.AgentConfigOf("host1")
	c.advance(time.Hour)
	c.Handle("server-status/host1/panopticon/config", []byte(configHost1), true)
	again, _ := c.st.AgentConfigOf("host1")
	if !again.ReceivedAt.Equal(first.ReceivedAt) {
		t.Fatalf("receivedAt moved: %v -> %v", first.ReceivedAt, again.ReceivedAt)
	}
	row, _, _ := db.AgentConfig("host1")
	if !row.ReceivedAt.Equal(first.ReceivedAt) {
		t.Fatalf("table time moved: %v", row.ReceivedAt)
	}
	// A different payload does move it.
	c.Handle("server-status/host1/panopticon/config", []byte(`{"v":1,"version":"v1.6.0","config":{"node":"x"}}`), false)
	changed, _ := c.st.AgentConfigOf("host1")
	if !changed.ReceivedAt.After(first.ReceivedAt) {
		t.Fatal("a changed payload kept the old time")
	}
}

func TestAgentConfigOversizeDropped(t *testing.T) {
	c, db, _ := configRig(t)
	big := `{"v":1,"version":"v1.6.0","config":{},"flags":{"x":"` + strings.Repeat("a", 300<<10) + `"}}`
	c.Handle("server-status/host1/panopticon/config", []byte(big), true)
	if _, ok := c.st.AgentConfigOf("host1"); ok {
		t.Fatal("oversize payload kept in memory")
	}
	if _, ok, _ := db.AgentConfig("host1"); ok {
		t.Fatal("oversize payload kept in the table")
	}
}

func TestAgentConfigUsesOneClock(t *testing.T) {
	c, db, path := configRig(t)
	c.Handle("server-status/host1/panopticon/config", []byte(configHost1), true)
	mem, _ := c.st.AgentConfigOf("host1")
	db.Close()
	db2, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	st := state.New(func() time.Time { return mem.ReceivedAt }, 5*time.Minute)
	if err := LoadAgentConfigs(st, db2); err != nil {
		t.Fatal(err)
	}
	got, _ := st.AgentConfigOf("host1")
	if !got.ReceivedAt.Equal(mem.ReceivedAt) {
		t.Fatalf("loaded %v, ingest said %v", got.ReceivedAt, mem.ReceivedAt)
	}
}

func TestDeletedNodeConfigDoesNotComeBack(t *testing.T) {
	c, db, path := configRig(t)
	c.Handle("server-status/host1/panopticon/config", []byte(configHost1), true)
	if err := db.DeleteNode("host1"); err != nil {
		t.Fatal(err)
	}
	c.st.Forget("host1")
	db.Close()
	db2, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	st := state.New(func() time.Time { return time.Now() }, 5*time.Minute)
	if err := LoadAgentConfigs(st, db2); err != nil {
		t.Fatal(err)
	}
	if _, ok := st.AgentConfigOf("host1"); ok {
		t.Fatal("deleted node's config came back")
	}
}

func TestAgentConfigURLCredentialsStripped(t *testing.T) {
	c, db, _ := configRig(t)
	body := `{"v":1,"version":"v1.6.0","config":{"sink":"mqtt://user:pw@broker.example.net:1883?token=x","web":"https://example.net/a?k=1","n":12345678901234567890,"plain":"mqtt://broker.example.net:1883"}}`
	c.Handle("server-status/host1/panopticon/config", []byte(body), true)
	row, ok, err := db.AgentConfig("host1")
	if err != nil || !ok {
		t.Fatalf("row %v %v", ok, err)
	}
	got := string(row.Payload)
	for _, bad := range []string{"pw", "user", "token=x", "k=1"} {
		if strings.Contains(got, bad) {
			t.Errorf("stored payload still holds %q: %s", bad, got)
		}
	}
	for _, want := range []string{"mqtt://broker.example.net:1883", "https://example.net/a", "12345678901234567890"} {
		if !strings.Contains(got, want) {
			t.Errorf("stored payload lost %q: %s", want, got)
		}
	}
	mem, _ := c.st.AgentConfigOf("host1")
	if string(mem.Payload) != got {
		t.Errorf("memory and table differ: %s", mem.Payload)
	}
}
