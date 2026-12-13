package mqttbroker_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/integrations/mqttbroker"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

// fakeHost records the connections the instances ask for.
type fakeHost struct {
	mu    sync.Mutex
	cfgs  map[string]integrations.BrokerConfig
	state integrations.BrokerState
	probe integrations.BrokerProbe
}

func (h *fakeHost) ServeBroker(ctx context.Context, id string, c integrations.BrokerConfig) error {
	h.mu.Lock()
	h.cfgs[id] = c
	h.mu.Unlock()
	<-ctx.Done()
	h.mu.Lock()
	delete(h.cfgs, id)
	h.mu.Unlock()
	return nil
}

func (h *fakeHost) BrokerState(string) integrations.BrokerState {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.state
}

func (h *fakeHost) ProbeBroker(context.Context, integrations.BrokerConfig, time.Duration) integrations.BrokerProbe {
	return h.probe
}

func (h *fakeHost) cfg(id string) (integrations.BrokerConfig, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c, ok := h.cfgs[id]
	return c, ok
}

type memSealed struct {
	mu   sync.Mutex
	vals map[string]string
}

func (m *memSealed) Available() bool { return true }
func (m *memSealed) Open(name string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.vals[name]
	return v, ok, nil
}
func (m *memSealed) Put(name, value, _ string) error {
	m.mu.Lock()
	m.vals[name] = value
	m.mu.Unlock()
	return nil
}
func (m *memSealed) Delete(name, _ string) error {
	m.mu.Lock()
	delete(m.vals, name)
	m.mu.Unlock()
	return nil
}
func (m *memSealed) has(name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.vals[name]
	return ok
}

func rig(t *testing.T) (*integrations.Manager, *fakeHost, *memSealed) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	h := &fakeHost{cfgs: map[string]integrations.BrokerConfig{}}
	sealed := &memSealed{vals: map[string]string{}}
	m := integrations.New(integrations.Options{Repo: db, State: state.New(time.Now, 5*time.Minute), Brokers: h,
		Secrets: &integrations.Secrets{Sealed: sealed}})
	ctx, cancel := context.WithCancel(context.Background())
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		m.Wait()
	})
	return m, h, sealed
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 500; i++ {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestSchemaHasNoObjectFields(t *testing.T) {
	ty, ok := integrations.Lookup(mqttbroker.ID)
	if !ok {
		t.Fatal("type not registered")
	}
	keys := map[string]bool{}
	for _, f := range integrations.FullSchema(ty).Fields {
		keys[f.Key] = true
	}
	for _, k := range []string{integrations.FieldAutoAdd, integrations.FieldMerge, integrations.FieldForgetAfter} {
		if keys[k] {
			t.Errorf("%s offered for a broker", k)
		}
	}
	for _, k := range []string{integrations.FieldAttachNode, integrations.FieldAllowNetworks, mqttbroker.FBroker, mqttbroker.FPassword,
		mqttbroker.FAgents, mqttbroker.FShutdownGrace} {
		if !keys[k] {
			t.Errorf("%s missing", k)
		}
	}
}

func TestValidate(t *testing.T) {
	m, _, _ := rig(t)
	bad := map[string]integrations.Config{
		"no port":    {"broker": "tcp://host1"},
		"scheme":     {"broker": "mqtt://host1:1883"},
		"ws":         {"broker": "ws://host1:1883"},
		"wildcard":   {"broker": "tcp://host1:1883", "base_topic": "a/#"},
		"pw no user": {"broker": "tcp://host1:1883", "password": "env:PANOPTICON_INT_X"},
	}
	for name, c := range bad {
		if _, err := m.Create(integrations.Input{Type: mqttbroker.ID, Config: c}, "t"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	off := false
	v, err := m.Create(integrations.Input{ID: "b1", Type: mqttbroker.ID, Enabled: &off, Config: integrations.Config{"broker": "ssl://host1:8883"}}, "t")
	if err != nil {
		t.Fatal(err)
	}
	if v.Config.Bool("agents") != true || v.Config.String("base_topic") != "server-status" || v.Config.String("shutdown_grace") != "10m" {
		t.Errorf("defaults: %+v", v.Config)
	}
}

// Two brokers may not share a client id, the default one included.
func TestClientIDUniqueAcrossBrokers(t *testing.T) {
	m, _, _ := rig(t)
	off := false
	if _, err := m.Create(integrations.Input{ID: "one", Type: mqttbroker.ID, Enabled: &off, Config: integrations.Config{"broker": "tcp://host1:1883", "client_id": "shared"}}, "t"); err != nil {
		t.Fatal(err)
	}
	_, err := m.Create(integrations.Input{ID: "two", Type: mqttbroker.ID, Enabled: &off, Config: integrations.Config{"broker": "tcp://host2:1883", "client_id": "shared"}}, "t")
	if err == nil || !strings.Contains(err.Error(), `"one"`) {
		t.Errorf("same client id: %v", err)
	}
	if _, err := m.Create(integrations.Input{ID: "two", Type: mqttbroker.ID, Enabled: &off, Config: integrations.Config{"broker": "tcp://host2:1883"}}, "t"); err != nil {
		t.Fatal(err)
	}
	// "two" defaults to panopticon-two; a third may not take it.
	_, err = m.Create(integrations.Input{ID: "three", Type: mqttbroker.ID, Enabled: &off, Config: integrations.Config{"broker": "tcp://host3:1883", "client_id": "panopticon-two"}}, "t")
	if err == nil {
		t.Error("the default client id of another broker accepted")
	}
	// Editing a broker keeps its own client id.
	if _, err := m.Update("one", integrations.Patch{Config: integrations.Config{"base_topic": "lab"}}, "t"); err != nil {
		t.Errorf("edit: %v", err)
	}
}

// A sealed password reaches the connection, never the view; deleting the
// instance deletes the sealed secrets under its own prefix only.
func TestSealedPasswordAndCleanup(t *testing.T) {
	m, h, sealed := rig(t)
	ref, err := m.StoreSecret("int.b1.password", "broker-pass-1", integrations.StoreSealed, "ann")
	if err != nil || ref != "secret:int.b1.password" {
		t.Fatalf("store: %q %v", ref, err)
	}
	if _, err := m.StoreSecret("int.shared.password", "other-pass-2", integrations.StoreSealed, "ann"); err != nil {
		t.Fatal(err)
	}
	h.state = integrations.BrokerState{Connected: true, LastMessageAt: time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)}
	v, err := m.Create(integrations.Input{ID: "b1", Type: mqttbroker.ID, Config: integrations.Config{
		"broker": "tcp://host1:1883", "username": "ann", "password": ref}}, "t")
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the connection", func() bool { _, ok := h.cfg("b1"); return ok })
	c, _ := h.cfg("b1")
	if c.Password != "broker-pass-1" || c.ClientID != "panopticon-b1" || !c.Agents || c.BaseTopic != "server-status" || c.Dial == nil {
		t.Errorf("connection %+v", c)
	}
	eventually(t, "lastMessageAt in the health", func() bool {
		v, _ = m.Get("b1")
		return !v.Health.LastMessageAt.IsZero()
	})
	body, _ := json.Marshal(v)
	if strings.Contains(string(body), "broker-pass-1") || !strings.Contains(string(body), `"lastMessageAt"`) {
		t.Errorf("view %s", body)
	}
	if err := m.Delete("b1", false, "ann"); err != nil {
		t.Fatal(err)
	}
	if sealed.has("int.b1.password") {
		t.Error("the instance's sealed password survived its deletion")
	}
	if !sealed.has("int.shared.password") {
		t.Error("a secret outside the instance's prefix was deleted")
	}
}

// A connection that keeps failing before it was ever up shows its error.
func TestHealthShowsConnectError(t *testing.T) {
	m, h, _ := rig(t)
	h.state = integrations.BrokerState{LastError: "not Authorized", LastErrorAt: time.Now()}
	if _, err := m.Create(integrations.Input{ID: "b1", Type: mqttbroker.ID, Config: integrations.Config{"broker": "tcp://host1:1883"}}, "t"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the error in the health", func() bool {
		v, _ := m.Get("b1")
		return v.Health.LastError == "not Authorized" && v.Health.Status != integrations.StatusStarting && v.Health.Detail != ""
	})
}

func TestTestSummaries(t *testing.T) {
	m, h, _ := rig(t)
	h.probe = integrations.BrokerProbe{Problem: "host1 is not in network.allow, so Panopticon may not connect to it"}
	res, err := m.Test(context.Background(), integrations.Input{Type: mqttbroker.ID, Config: integrations.Config{"broker": "tcp://host1:1883"}}, "k1")
	if err != nil || res.OK || !strings.Contains(res.Summary, "network.allow") {
		t.Errorf("refused: %+v %v", res, err)
	}
	h.probe = integrations.BrokerProbe{Accepted: true, Messages: 7, Waited: 2 * time.Second}
	res, err = m.Test(context.Background(), integrations.Input{Type: mqttbroker.ID, Config: integrations.Config{"broker": "tcp://host1:1883"}}, "k2")
	if err != nil || !res.OK || res.Counts["agentMessages"] != 7 || !strings.Contains(res.Summary, "accepted the login") {
		t.Errorf("accepted: %+v %v", res, err)
	}
}

func TestDescribe(t *testing.T) {
	cases := map[string]string{
		"bad user name or password": "bad user name or password",
		"not Authorized":            "not authorised",
		"tls: handshake failure":    "TLS",
	}
	for in, want := range cases {
		if got := mqttbroker.Describe("host1", errString(in)); !strings.Contains(got, want) || !strings.Contains(got, "host1") {
			t.Errorf("%q: %q", in, got)
		}
	}
	got := mqttbroker.Describe("host1", wrapRefused{})
	if !strings.Contains(got, "network.allow") {
		t.Errorf("refused: %q", got)
	}
}

type errString string

func (e errString) Error() string { return string(e) }

type wrapRefused struct{}

func (wrapRefused) Error() string {
	return "address not allowed for integrations: 127.0.0.1 is loopback"
}
func (wrapRefused) Unwrap() error { return integrations.ErrRefused }

// A password entered in the Add form is stored under a temporary name; the
// saved instance gets its own copy (int.<id>.<field>) and the temporary one
// goes. A password replaced by another reference is deleted.
func TestNewInstanceClaimsTemporarySecret(t *testing.T) {
	m, h, sealed := rig(t)
	ref, err := m.StoreSecret("int.new-0a1b2c.password", "broker-pass-3", integrations.StoreSealed, "ann")
	if err != nil {
		t.Fatal(err)
	}
	v, err := m.Create(integrations.Input{ID: "b2", Type: mqttbroker.ID, Config: integrations.Config{
		"broker": "tcp://host1:1883", "username": "ann", "password": ref}}, "t")
	if err != nil {
		t.Fatal(err)
	}
	if got := v.Config.String("password"); got != "secret:int.b2.password" {
		t.Errorf("password ref %q", got)
	}
	if sealed.has("int.new-0a1b2c.password") || !sealed.has("int.b2.password") {
		t.Errorf("sealed names %v", sealed.vals)
	}
	eventually(t, "the connection", func() bool { c, ok := h.cfg("b2"); return ok && c.Password == "broker-pass-3" })

	if _, err := m.Update("b2", integrations.Patch{Config: integrations.Config{"password": "env:PANOPTICON_INT_BROKER"}}, "t"); err != nil {
		t.Fatal(err)
	}
	if sealed.has("int.b2.password") {
		t.Error("the replaced sealed password survived the edit")
	}
}

type listedSealed struct {
	memSealed
	at map[string]time.Time
}

func (l *listedSealed) SealedNames() ([]integrations.SealedName, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []integrations.SealedName
	for n := range l.vals {
		out = append(out, integrations.SealedName{Name: n, UpdatedAt: l.at[n]})
	}
	return out, nil
}

// At start, temporary editor secrets older than a day that no instance
// names are removed; recent ones and named ones stay.
func TestAbandonedTemporarySecretsRemovedAtStart(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	now := time.Now()
	old := now.Add(-48 * time.Hour)
	sealed := &listedSealed{memSealed: memSealed{vals: map[string]string{
		"int.new-aaaaaa.password": "a", "int.new-bbbbbb.password": "b", "int.new-cccccc.password": "c", "int.b3.password": "d"}},
		at: map[string]time.Time{"int.new-aaaaaa.password": old, "int.new-bbbbbb.password": now.Add(-time.Hour),
			"int.new-cccccc.password": old, "int.b3.password": old}}
	if err := db.PutIntegration(integrations.Record{ID: "b3", Type: mqttbroker.ID, Name: "B3", Enabled: false, CreatedAt: old, UpdatedAt: old,
		SchemaVersion: 1, ManagedBy: integrations.ManagedUI, Config: integrations.Config{"broker": "tcp://host1:1883", "username": "u",
			"password": "secret:int.new-cccccc.password"}}); err != nil {
		t.Fatal(err)
	}
	m := integrations.New(integrations.Options{Repo: db, State: state.New(time.Now, 5*time.Minute), Brokers: &fakeHost{cfgs: map[string]integrations.BrokerConfig{}},
		Secrets: &integrations.Secrets{Sealed: sealed}})
	ctx, cancel := context.WithCancel(context.Background())
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); m.Wait() })
	if sealed.has("int.new-aaaaaa.password") {
		t.Error("an abandoned temporary secret stayed")
	}
	for _, n := range []string{"int.new-bbbbbb.password", "int.new-cccccc.password", "int.b3.password"} {
		if !sealed.has(n) {
			t.Errorf("%s was removed", n)
		}
	}
}
