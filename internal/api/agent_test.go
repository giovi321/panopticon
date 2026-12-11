package api_test

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/state"
)

func agentRig(t *testing.T, refresh func(string) (string, error)) *rig {
	t.Helper()
	r := newRig(t, nil)
	srv := &api.Server{State: r.st, Now: func() time.Time { return r.now }, Engine: r.eng, Map: r.m, Refresh: refresh}
	r.h = srv.Handler()
	return r
}

func TestRefreshNode(t *testing.T) {
	var sent []string
	r := agentRig(t, func(node string) (string, error) {
		sent = append(sent, node)
		return "server-status/" + node + "/cmd/refresh", nil
	})
	r.st.EnsureNode("web-vm", "host", "server-status")
	r.st.EnsureNode("router", "device", "webhook:n8n")

	w := r.do("POST", "/api/nodes/web-vm/refresh", "")
	r.want(w, http.StatusAccepted)
	if got := decode[map[string]string](t, w); got["topic"] != "server-status/web-vm/cmd/refresh" || len(sent) != 1 {
		t.Fatalf("answer %v, sent %v", got, sent)
	}
	r.want(r.do("POST", "/api/nodes/router/refresh", ""), http.StatusConflict)
	r.want(r.do("POST", "/api/nodes/nope/refresh", ""), http.StatusNotFound)
	if len(sent) != 1 {
		t.Fatalf("sent %v", sent)
	}
}

func TestRefreshWithoutMQTT(t *testing.T) {
	r := agentRig(t, nil)
	r.st.EnsureNode("web-vm", "host", "server-status")
	r.want(r.do("POST", "/api/nodes/web-vm/refresh", ""), http.StatusServiceUnavailable)

	r = agentRig(t, func(string) (string, error) { return "", errors.New("mqtt: not connected") })
	r.st.EnsureNode("web-vm", "host", "server-status")
	r.want(r.do("POST", "/api/nodes/web-vm/refresh", ""), http.StatusServiceUnavailable)
}

func TestNodeAgent(t *testing.T) {
	r := agentRig(t, nil)
	r.st.EnsureNode("old", "host", "server-status")
	r.want(r.do("GET", "/api/nodes/old/agent", ""), http.StatusNotFound)
	r.want(r.do("GET", "/api/nodes/nope/agent", ""), http.StatusNotFound)

	r.st.EnsureNode("web-vm", "host", "server-status")
	r.st.SetAgentManifest("web-vm", state.AgentManifest{Version: "v1.5.0", Kind: "vm", Interval: 2 * time.Minute,
		Features: []string{"containers"}})
	w := r.do("GET", "/api/nodes/web-vm/agent", "")
	r.want(w, http.StatusOK)
	got := decode[map[string]any](t, w)
	if got["version"] != "v1.5.0" || got["intervalSeconds"] != 120.0 || got["staleAfterSeconds"] != 360.0 || got["state"] != "unknown" {
		t.Fatalf("agent %v", got)
	}
	if f, _ := got["features"].([]any); len(f) != 1 || f[0] != "containers" {
		t.Fatalf("features %v", got["features"])
	}
}
