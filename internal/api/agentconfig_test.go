package api_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/state"
)

func TestAgentConfigEndpoints(t *testing.T) {
	r := newRig(t, nil)
	r.st.SetAgentManifest("host1", state.AgentManifest{Version: "v1.6.0", Kind: "host", Features: []string{"config"}, At: r.now})
	r.st.SetAgentManifest("host2", state.AgentManifest{Version: "v1.5.0", Kind: "host", At: r.now})
	r.st.SetAgentConfig("host1", []byte(`{"v":1,"version":"v1.6.0","config_path":"/etc/server-status/config.yaml","file_changed":true,"config":{"smart_tests":{"enabled":true}}}`), r.now)
	r.h = (&api.Server{State: r.st, Now: func() time.Time { return r.now }, Engine: r.eng, Map: r.m}).Handler()

	one := decode[map[string]any](t, r.do("GET", "/api/agents/host1/config", ""))
	if one["config_path"] != "/etc/server-status/config.yaml" || one["receivedAt"] != "2026-12-07T10:00:00Z" || one["file_changed"] != true {
		t.Fatalf("payload %v", one)
	}
	cfg, _ := one["config"].(map[string]any)
	if cfg["smart_tests"] == nil {
		t.Fatalf("config %v", one["config"])
	}
	r.want(r.do("GET", "/api/agents/host2/config", ""), http.StatusNotFound)
	r.want(r.do("GET", "/api/agents/nope/config", ""), http.StatusNotFound)

	rows := decode[[]map[string]any](t, r.do("GET", "/api/agents/configs", ""))
	if len(rows) != 2 || rows[0]["node"] != "host1" || rows[0]["publishesConfig"] != true || rows[0]["config"] == nil {
		t.Fatalf("rows %v", rows)
	}
	if rows[1]["node"] != "host2" || rows[1]["publishesConfig"] != false || rows[1]["config"] != nil || rows[1]["version"] != "v1.5.0" {
		t.Fatalf("older agent row %v", rows[1])
	}
}

func TestAgentConfigRowFollowsTheManifest(t *testing.T) {
	r := newRig(t, nil)
	r.st.SetAgentManifest("host1", state.AgentManifest{Version: "v1.5.0", Kind: "host", At: r.now})
	r.st.SetAgentConfig("host1", []byte(`{"v":1,"config":{}}`), r.now)
	r.st.SetAgentConfig("host9", []byte(`{"v":1,"config":{}}`), r.now)
	r.h = (&api.Server{State: r.st, Now: func() time.Time { return r.now }, Engine: r.eng, Map: r.m}).Handler()
	rows := decode[[]map[string]any](t, r.do("GET", "/api/agents/configs", ""))
	if len(rows) != 2 || rows[0]["publishesConfig"] != false || rows[1]["publishesConfig"] != true {
		t.Fatalf("rows %v", rows)
	}
}
