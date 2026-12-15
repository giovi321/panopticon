package settings

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/store"
)

func loadWithNotes(t *testing.T, body string) (config.Config, config.Sources) {
	t.Helper()
	return loadWithSources(t, body)
}

// The old name in the file is the allowlist now: one note that names
// network.allow; the import stores it under network.allow, and while the
// file is the base it reads as default and a stored value beats it.
func TestAllowNetworksAlias(t *testing.T) {
	f, src := loadWithNotes(t, "integrations: {allow_networks: [198.51.100.0/24]}\n")
	notes := src.Deprecated()
	if len(notes) != 1 || !strings.Contains(notes[0], "network.allow") {
		t.Fatalf("deprecation notes: %q", notes)
	}
	if got := FileScalars(f, src)["network.allow"]; !reflect.DeepEqual(got, []string{"198.51.100.0/24"}) {
		t.Errorf("imported network.allow = %v", got)
	}
	e, err := Resolve(f, envOf(nil), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if v := e.Values["network.allow"]; v.Source != "default" {
		t.Errorf("source %q, want default: %+v", v.Source, v)
	}
	if !reflect.DeepEqual(e.Config.Network.Allow, []string{"198.51.100.0/24"}) {
		t.Errorf("allow %v", e.Config.Network.Allow)
	}
	if len(e.Config.Integrations.AllowNetworks) != 0 {
		t.Errorf("old field still set: %v", e.Config.Integrations.AllowNetworks)
	}
	e, err = Resolve(f, envOf(nil), []store.StoredSetting{row("network.allow", `["203.0.113.0/24"]`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if v := e.Values["network.allow"]; v.Source != "db" || !reflect.DeepEqual(e.Config.Network.Allow, []string{"203.0.113.0/24"}) {
		t.Errorf("stored over base: %+v %v", v, e.Config.Network.Allow)
	}
	if _, err := Candidate(e, "network", map[string]json.RawMessage{"network.allow": json.RawMessage(`["192.0.2.0/24"]`)}); err != nil {
		t.Errorf("save: %v", err)
	}
}

// network.allow in the file wins over the old name; the old name is still
// reported once.
func TestNetworkAllowFileWinsOverAlias(t *testing.T) {
	f, src := loadWithNotes(t, "network: {allow: [203.0.113.0/24]}\nintegrations: {allow_networks: [198.51.100.0/24]}\n")
	if n := src.Deprecated(); len(n) != 1 || !strings.Contains(n[0], "network.allow") {
		t.Fatalf("notes %q", n)
	}
	if got := FileScalars(f, src)["network.allow"]; !reflect.DeepEqual(got, []string{"203.0.113.0/24"}) {
		t.Errorf("imported network.allow = %v", got)
	}
}

// Without either name in the file a stored list applies and is checked.
func TestNetworkAllowStored(t *testing.T) {
	f, src := loadWithNotes(t, "")
	if len(src.Deprecated()) != 0 {
		t.Fatalf("notes %q", src.Deprecated())
	}
	e, err := Resolve(f, envOf(nil), []store.StoredSetting{row("network.allow", `["198.51.100.0/24"]`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if v := e.Values["network.allow"]; v.Source != "db" || !reflect.DeepEqual(e.Config.Network.Allow, []string{"198.51.100.0/24"}) {
		t.Errorf("%+v %v", v, e.Config.Network.Allow)
	}
	if _, err := Candidate(e, "network", map[string]json.RawMessage{"network.allow": json.RawMessage(`["10.0.0.0/99"]`)}); err == nil ||
		!strings.Contains(err.Error(), "network.allow") {
		t.Errorf("bad CIDR: %v", err)
	}
	for _, bad := range []string{"bad_host!", "-x.example.net", "https://api.example.net"} {
		if _, err := Candidate(e, "network", map[string]json.RawMessage{"network.allow": json.RawMessage(`["` + bad + `"]`)}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	for _, ok := range []string{"api.example.net", "192.0.2.7"} {
		if _, err := Candidate(e, "network", map[string]json.RawMessage{"network.allow": json.RawMessage(`["` + ok + `"]`)}); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
}

// The integrations instances are declared in the file only: nothing reloads
// them, so the key is restart-class.
func TestInstancesAreRestartClass(t *testing.T) {
	k, ok := Lookup("integrations.instances")
	if !ok || k.Class != Restart {
		t.Errorf("integrations.instances: %+v", k)
	}
	for _, p := range []string{"mqtt.server_status.base_topic", "probes.concurrency", "integrations.secrets_dir"} {
		if k, _ := Lookup(p); k.Class != Restart {
			t.Errorf("%s class %v, want restart", p, k.Class)
		}
	}
}
