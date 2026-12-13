package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/bindings"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/state"
)

// bindRig is the integrations rig with the map node bindings on top.
func bindRig(t *testing.T, authn *auth.Authenticator) *rig {
	t.Helper()
	r, _, m := intRig(t, authn)
	reg := bindings.NewRegistry()
	for _, p := range []bindings.Provider{bindings.AgentHosts{St: r.st}, bindings.HostItems{St: r.st}, bindings.SystemdUnits{St: r.st},
		bindings.Probes{St: r.st}, bindings.Docker{St: r.st}, bindings.Integrations{M: m, St: r.st}} {
		if err := reg.Register(p); err != nil {
			t.Fatal(err)
		}
	}
	svc := bindings.New(r.db, r.st, reg, func() time.Time { return r.now }, nil)
	if err := svc.Load(); err != nil {
		t.Fatal(err)
	}
	srv := &api.Server{State: r.st, Now: func() time.Time { return r.now }, Engine: r.eng, DeleteNode: r.db.DeleteNode,
		Auth: authn, Map: r.m, Integrations: m, Bindings: svc}
	r.h = srv.Handler()

	r.st.SetAvailability("marlin", state.SourceServerStatus, true)
	r.st.Heartbeat("marlin", r.now)
	r.st.Observe(state.Observation{Node: "marlin", Key: "systemd_failed_list", Source: state.SourceServerStatus, Raw: "", At: r.now})
	r.st.SetItemAttributes("marlin", "systemd_failed_list", state.SourceServerStatus, []byte(`{"units":["nextcloud.service"]}`))
	return r
}

type mapNodeB struct {
	ID              string `json:"id"`
	State           string `json:"state"`
	Bindings        int    `json:"bindings"`
	BindingsMissing int    `json:"bindingsMissing"`
	Unbound         bool   `json:"unbound"`
}

type nodeBindings struct {
	Node        string                `json:"node"`
	Bindings    []bindings.Binding    `json:"bindings"`
	Suggestions []bindings.Suggestion `json:"suggestions"`
}

func TestNodeBindingsUnitNotReported(t *testing.T) {
	r := bindRig(t, nil)
	r.want(r.do("POST", "/api/map/nodes", `{"id":"ghost","name":"Ghost","kind":"service"}`), 201)
	nb := decode[nodeBindings](t, r.do("PUT", "/api/map/nodes/ghost/bindings", `{"refs":["unit:marlin/ghost.service"]}`))
	if len(nb.Bindings) != 1 || nb.Bindings[0].State != "unknown" || !nb.Bindings[0].NotReported || nb.Bindings[0].Missing {
		t.Fatalf("never reported unit %+v", nb.Bindings)
	}
	w := r.do("GET", "/api/map/nodes/ghost/bindings", "")
	if !strings.Contains(w.Body.String(), `"notReported":true`) {
		t.Fatalf("body %s", w.Body.String())
	}
	n := decode[mapNodeB](t, r.do("PATCH", "/api/map/nodes/ghost", `{"doc":"ops-notes/Ghost.md"}`))
	if n.State != "unknown" || n.Bindings != 1 {
		t.Fatalf("node %+v", n)
	}
	// A unit the agent listed as failed is reported: down, then up once it
	// leaves the list.
	nb = decode[nodeBindings](t, r.do("PUT", "/api/map/nodes/ghost/bindings", `{"refs":["unit:marlin/nextcloud.service"]}`))
	if nb.Bindings[0].State != "down" || nb.Bindings[0].NotReported {
		t.Fatalf("failed unit %+v", nb.Bindings)
	}
	r.st.SetItemAttributes("marlin", "systemd_failed_list", state.SourceServerStatus, []byte(`{"units":[]}`))
	nb = decode[nodeBindings](t, r.do("GET", "/api/map/nodes/ghost/bindings", ""))
	if nb.Bindings[0].State != "up" || nb.Bindings[0].NotReported {
		t.Fatalf("recovered unit %+v", nb.Bindings)
	}
}

func TestNodeBindingsAPI(t *testing.T) {
	r := bindRig(t, nil)
	r.want(r.do("POST", "/api/map/nodes", `{"id":"nextcloud","name":"Nextcloud","kind":"service"}`), 201)
	r.want(r.do("POST", "/api/map/nodes", `{"id":"isp-fibre","name":"Fibre uplink","kind":"network"}`), 201)

	mv := decode[struct{ Nodes []mapNodeB }](t, r.do("GET", "/api/map", ""))
	unbound := map[string]bool{}
	for _, n := range mv.Nodes {
		unbound[n.ID] = n.Unbound
	}
	if !unbound["nextcloud"] || !unbound["isp-fibre"] || unbound["marlin"] {
		t.Fatalf("unbound %v", unbound)
	}

	// The failed unit with the node's name is suggested, not bound.
	nb := decode[nodeBindings](t, r.do("GET", "/api/map/nodes/nextcloud/bindings", ""))
	if len(nb.Bindings) != 0 || len(nb.Suggestions) != 1 || nb.Suggestions[0].Ref != "unit:marlin/nextcloud.service" {
		t.Fatalf("before %+v", nb)
	}
	all := decode[[]bindings.Suggestion](t, r.do("GET", "/api/bindings/suggestions", ""))
	if len(all) != 1 || all[0].Node != "nextcloud" {
		t.Fatalf("all suggestions %+v", all)
	}

	// Accept it: the node follows the unit and reads down.
	nb = decode[nodeBindings](t, r.do("POST", "/api/map/nodes/nextcloud/bindings/accept", `{"ref":"unit:marlin/nextcloud.service"}`))
	if len(nb.Bindings) != 1 || nb.Bindings[0].State != "down" || len(nb.Suggestions) != 0 {
		t.Fatalf("after accept %+v", nb)
	}
	n := decode[mapNodeB](t, r.do("PATCH", "/api/map/nodes/nextcloud", `{"doc":"ops-notes/Nextcloud.md"}`))
	if n.State != "down" || n.Bindings != 1 || n.Unbound {
		t.Fatalf("node %+v", n)
	}

	// PUT replaces the list.
	nb = decode[nodeBindings](t, r.do("PUT", "/api/map/nodes/nextcloud/bindings", `{"refs":["agent:marlin"]}`))
	if len(nb.Bindings) != 1 || nb.Bindings[0].Ref != "agent:marlin" || nb.Bindings[0].ProviderLabel != "Agent hosts" {
		t.Fatalf("after put %+v", nb)
	}
	r.want(r.do("PUT", "/api/map/nodes/nextcloud/bindings", `{"refs":["agent:workbench"]}`), http.StatusBadRequest)
	r.want(r.do("PUT", "/api/map/nodes/nextcloud/bindings", `{"refs":["workbench"]}`), http.StatusBadRequest)
	r.want(r.do("PUT", "/api/map/nodes/nextcloud/bindings", `{}`), http.StatusBadRequest)
	r.want(r.do("PUT", "/api/map/nodes/nope/bindings", `{"refs":[]}`), http.StatusNotFound)
	r.want(r.do("GET", "/api/map/nodes/nope/bindings", ""), http.StatusNotFound)

	// Dismiss a suggestion on the other node.
	r.want(r.do("POST", "/api/map/nodes/isp-fibre/bindings/dismiss", `{"ref":"agent:marlin"}`), 200)

	// The picker groups by provider and marks what is bound where.
	ents := decode[struct{ Groups []bindings.Group }](t, r.do("GET", "/api/bindings/entities?q=marlin", ""))
	if len(ents.Groups) == 0 || ents.Groups[0].Provider != "agent" || len(ents.Groups[0].Entities) != 1 ||
		strings.Join(ents.Groups[0].Entities[0].BoundTo, ",") != "nextcloud" {
		t.Fatalf("entities %+v", ents)
	}
	r.want(r.do("GET", "/api/bindings/entities?limit=0", ""), http.StatusBadRequest)

	// Both exports carry the bindings.
	for _, path := range []string{"/api/map/bindings/export", "/api/integrations/export"} {
		w := r.do("GET", path, "")
		r.want(w, 200)
		if !strings.Contains(w.Body.String(), "bindings:\n") || !strings.Contains(w.Body.String(), "- agent:marlin") {
			t.Fatalf("%s:\n%s", path, w.Body.String())
		}
	}

	// Deleting the node drops its bindings.
	r.want(r.do("DELETE", "/api/map/nodes/nextcloud", ""), http.StatusNoContent)
	rows, err := r.db.NodeBindings()
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Node == "nextcloud" {
			t.Fatalf("row left %+v", row)
		}
	}
}

func TestNodeBindingsBehindAuth(t *testing.T) {
	h, _ := bcrypt.GenerateFromPassword([]byte("correct horse battery"), bcrypt.MinCost)
	authn, err := auth.New(t.Context(), config.Auth{Basic: config.Basic{Users: []config.BasicUser{{Name: "alex", PasswordHash: string(h)}}}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := bindRig(t, authn)
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/map/nodes/x/bindings"}, {"PUT", "/api/map/nodes/x/bindings"}, {"POST", "/api/map/nodes/x/bindings/accept"},
		{"POST", "/api/map/nodes/x/bindings/dismiss"}, {"GET", "/api/bindings/entities"}, {"GET", "/api/bindings/suggestions"},
		{"GET", "/api/map/bindings/export"},
	} {
		req := httptest.NewRequest(c.method, c.path, strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		w := httptest.NewRecorder()
		r.h.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without sign-in: %d", c.method, c.path, w.Code)
		}
	}
}
