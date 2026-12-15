package api_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/brokers"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/integrations/demotype"
	"github.com/giovi321/panopticon/internal/settings"
)

var brokerT0 = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

func twoBrokers() []brokers.Instance {
	return []brokers.Instance{
		{ID: "lab", Name: "Lab broker", Enabled: true, CreatedAt: brokerT0.Add(time.Hour), Broker: "tcp://host2:1883", Agents: true, BaseTopic: "lab"},
		{ID: "main", Name: "Main broker", Enabled: true, CreatedAt: brokerT0, Broker: "tcp://host1:1883", Agents: true, BaseTopic: "server-status"},
		{ID: "old", Name: "Old broker", Enabled: false, CreatedAt: brokerT0.Add(2 * time.Hour), Broker: "tcp://host3:1883"},
	}
}

func brokerRig(t *testing.T, list []brokers.Instance) *cfgRig {
	t.Helper()
	return newCfgRigFull(t, "", nil, nil, func(live *settings.Live) *brokers.Manager {
		return brokers.New(brokers.Options{Instances: func() []brokers.Instance { return list },
			Default: func() string { return live.Get().Config.MQTT.DefaultBroker }})
	})
}

func TestBrokersOverviewAndDefault(t *testing.T) {
	r := brokerRig(t, twoBrokers())
	w := r.do("GET", "/api/brokers", "")
	if w.Code != 200 {
		t.Fatalf("GET = %d %s", w.Code, w.Body)
	}
	var ov brokers.Overview
	if err := json.Unmarshal(w.Body.Bytes(), &ov); err != nil {
		t.Fatal(err)
	}
	if ov.Default != "main" || len(ov.Brokers) != 3 || ov.Brokers[0].ID != "main" || !ov.Brokers[0].Default || ov.LegacyKeys == nil {
		t.Fatalf("overview %s", w.Body)
	}
	for _, k := range []string{`"default"`, `"brokers"`, `"legacyKeys"`, `"notice"`, `"baseTopic"`, `"connected"`, `"lastError"`} {
		if !strings.Contains(w.Body.String(), k) {
			t.Errorf("answer lacks %s: %s", k, w.Body)
		}
	}

	if w := r.do("PUT", "/api/brokers/default", `{"id":"nope"}`); w.Code != 400 || !strings.Contains(w.Body.String(), "not an MQTT broker") {
		t.Errorf("unknown id = %d %s", w.Code, w.Body)
	}
	if w := r.do("PUT", "/api/brokers/default", `{"broker":"lab"}`); w.Code != 400 {
		t.Errorf("unknown field = %d", w.Code)
	}
	w = r.do("PUT", "/api/brokers/default", `{"id":"lab"}`)
	if w.Code != 200 {
		t.Fatalf("PUT = %d %s", w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &ov); err != nil || ov.Default != "lab" {
		t.Errorf("after PUT %s", w.Body)
	}
	rows, err := r.db.SettingRows("mqtt.default_broker")
	if err != nil || len(rows) != 1 || string(rows[0].Value) != `"lab"` {
		t.Errorf("stored %+v %v", rows, err)
	}
	w = r.do("PUT", "/api/brokers/default", `{"id":""}`)
	if err := json.Unmarshal(w.Body.Bytes(), &ov); w.Code != 200 || err != nil || ov.Default != "main" {
		t.Errorf("cleared: %d %s", w.Code, w.Body)
	}

	// A viewer reads the overview but cannot change the default.
	r.mu.Lock()
	r.principal = &auth.Principal{Name: "vic", Role: "viewer", Method: "local"}
	r.mu.Unlock()
	viewer := auth.Principal{Name: "vic", Role: "viewer", Method: "local"}
	if !api.RequireRole(viewer, "GET", "/api/brokers") || api.RequireRole(viewer, "PUT", "/api/brokers/default") {
		t.Error("viewer roles")
	}
}

// The deprecated mqtt.* keys and the default broker key are not offered on
// the Settings screen.
func TestSchemaHidesBrokerKeys(t *testing.T) {
	r := newCfgRig(t, "mqtt: {broker: 'tcp://host1:1883'}\n", nil)
	w := r.do("GET", "/api/config/schema", "")
	if strings.Contains(w.Body.String(), `"mqtt.`) {
		t.Errorf("schema serves mqtt keys: %s", w.Body)
	}
}

type brokerHealthBody struct {
	MQTT        string            `json:"mqtt"`
	MQTTBrokers []json.RawMessage `json:"mqttBrokers"`
	Ages        map[string]any    `json:"ingestAgeSeconds"`
}

func TestHealthBrokers(t *testing.T) {
	// No broker: mqtt off, no per-broker list.
	r := brokerRig(t, nil)
	w := r.do("GET", "/api/health", "")
	var h brokerHealthBody
	if err := json.Unmarshal(w.Body.Bytes(), &h); err != nil {
		t.Fatal(err)
	}
	if h.MQTT != "off" || strings.Contains(w.Body.String(), "mqttBrokers") {
		t.Errorf("no broker: %s", w.Body)
	}
	if _, ok := h.Ages["mqtt"]; ok {
		t.Error("mqtt ingest age listed without a broker")
	}

	// Enabled brokers that are not connected: disconnected, each listed.
	r = brokerRig(t, twoBrokers())
	w = r.do("GET", "/api/health", "")
	h = brokerHealthBody{}
	if err := json.Unmarshal(w.Body.Bytes(), &h); err != nil {
		t.Fatal(err)
	}
	if h.MQTT != "disconnected" || len(h.MQTTBrokers) != 3 {
		t.Fatalf("brokers: %s", w.Body)
	}
	var first struct {
		ID, Name, Status string
		Default          bool
	}
	_ = json.Unmarshal(h.MQTTBrokers[0], &first)
	if first.ID != "main" || !first.Default || first.Status != "disconnected" {
		t.Errorf("first broker %s", h.MQTTBrokers[0])
	}
	if !strings.Contains(string(h.MQTTBrokers[2]), `"status":"disabled"`) {
		t.Errorf("disabled broker %s", h.MQTTBrokers[2])
	}
	if _, ok := h.Ages["mqtt"]; !ok {
		t.Error("mqtt ingest age not listed with brokers")
	}

	m := r.do("GET", "/metrics", "").Body.String()
	for _, want := range []string{"panopticon_mqtt_connected 0", `panopticon_mqtt_broker_connected{broker="main"} 0`, `panopticon_mqtt_broker_connected{broker="old"} 0`} {
		if !strings.Contains(m, want) {
			t.Errorf("metrics lack %q", want)
		}
	}
}

// Without a broker manager the old field still drives the health.
func TestHealthWithoutBrokerManager(t *testing.T) {
	srv := &api.Server{State: newRig(t, nil).st, Now: time.Now, MQTT: func() bool { return true }}
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/api/health", nil))
	if !strings.Contains(w.Body.String(), `"mqtt":"connected"`) || strings.Contains(w.Body.String(), "mqttBrokers") {
		t.Errorf("health %s", w.Body)
	}
}

type apiSealed struct{ vals map[string]string }

func (a *apiSealed) Available() bool { return true }
func (a *apiSealed) Open(n string) (string, bool, error) {
	v, ok := a.vals[n]
	return v, ok, nil
}
func (a *apiSealed) Put(n, v, _ string) error { a.vals[n] = v; return nil }
func (a *apiSealed) Delete(n, _ string) error { delete(a.vals, n); return nil }

// A key entered in the editor can be stored sealed in the database; the
// value is never part of an answer.
func TestIntegrationSecretSealedStore(t *testing.T) {
	demotype.Register()
	r := newRig(t, nil)
	sealed := &apiSealed{vals: map[string]string{}}
	m := integrations.New(integrations.Options{Repo: r.db, State: r.st, Map: r.m, Secrets: &integrations.Secrets{Sealed: sealed}})
	ctx, cancel := context.WithCancel(context.Background())
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); m.Wait() })
	srv := &api.Server{State: r.st, Now: time.Now, Engine: r.eng, Map: r.m, Integrations: m}
	r.h = srv.Handler()

	refs := r.do("GET", "/api/integrations/secret-refs", "")
	if !strings.Contains(refs.Body.String(), `"sealed":true`) {
		t.Errorf("secret-refs %s", refs.Body)
	}
	w := r.do("PUT", "/api/integration-secrets/int.new-0a1b2c.password", `{"value":"sealed-value-123","store":"sealed"}`)
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"ref":"secret:int.new-0a1b2c.password"}` {
		t.Fatalf("put = %d %s", w.Code, w.Body)
	}
	if sealed.vals["int.new-0a1b2c.password"] != "sealed-value-123" {
		t.Error("not sealed")
	}
	w = r.do("GET", "/api/integration-secrets/int.new-0a1b2c.password?store=sealed", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"stored":true`) || strings.Contains(w.Body.String(), "sealed-value-123") {
		t.Errorf("get = %d %s", w.Code, w.Body)
	}
	if w := r.do("PUT", "/api/integration-secrets/x", `{"value":"v","store":"vault"}`); w.Code != 400 {
		t.Errorf("bad store = %d", w.Code)
	}
	if w := r.do("PUT", "/api/integration-secrets/Bad", `{"value":"v","store":"sealed"}`); w.Code != 400 {
		t.Errorf("bad name = %d", w.Code)
	}
	// Names outside the integration namespace belong to Settings and the
	// AI targets: neither stored nor checked through this route.
	sealed.vals["auth.oidc.client_secret_env"] = "oidc-value-123"
	if w := r.do("PUT", "/api/integration-secrets/auth.oidc.client_secret_env", `{"value":"x","store":"sealed"}`); w.Code != 400 {
		t.Errorf("settings secret put = %d %s", w.Code, w.Body)
	}
	if sealed.vals["auth.oidc.client_secret_env"] != "oidc-value-123" {
		t.Error("settings secret replaced")
	}
	if w := r.do("GET", "/api/integration-secrets/auth.oidc.client_secret_env?store=sealed", ""); w.Code != 400 {
		t.Errorf("settings secret check = %d %s", w.Code, w.Body)
	}
	// The default store is still the file store, here without a folder.
	if w := r.do("PUT", "/api/integration-secrets/tok", `{"value":"v"}`); w.Code != 400 || !strings.Contains(w.Body.String(), "secrets_dir") {
		t.Errorf("file store = %d %s", w.Code, w.Body)
	}
}
