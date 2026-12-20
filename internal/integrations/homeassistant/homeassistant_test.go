package homeassistant_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/haclient"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/integrations/homeassistant"
	"github.com/giovi321/panopticon/internal/integrations/homeassistant/hafake"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/topo"
)

const token = "llat-panopticon-test-0123456789"

var t0 = time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

// The selection cases are shared with the UI's tests (web/src/lib/ha.test.ts),
// so the picker's live count and the running instance agree.
func TestSelectionCases(t *testing.T) {
	b, err := os.ReadFile("testdata/selection_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var fx struct {
		Entries []struct {
			homeassistant.Entry
			AreaName string `json:"areaName"`
		} `json:"entries"`
		Cases []struct {
			Name     string              `json:"name"`
			Config   integrations.Config `json:"config"`
			Selected []string            `json:"selected"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(b, &fx); err != nil {
		t.Fatal(err)
	}
	for _, c := range fx.Cases {
		sel, err := homeassistant.ParseSelection(c.Config)
		if err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		got := []string{}
		for _, e := range fx.Entries {
			en := e.Entry
			en.AreaName = e.AreaName
			if sel.Selected(en) {
				got = append(got, en.ID)
			}
		}
		sort.Strings(got)
		if strings.Join(got, ",") != strings.Join(c.Selected, ",") {
			t.Errorf("%s: selected %v, want %v", c.Name, got, c.Selected)
		}
	}
}

func TestValidate(t *testing.T) {
	ty, _ := integrations.Lookup(homeassistant.ID)
	base := func() integrations.Config {
		return integrations.Config{"url": "http://ha.lan:8123", "token": "env:PANOPTICON_INT_HA"}
	}
	for name, c := range map[string]struct {
		set  func(integrations.Config)
		want string
	}{
		"merge auto":    {func(c integrations.Config) { c["merge"] = "auto" }, "always waits in the inbox"},
		"empty rule":    {func(c integrations.Config) { c["include"] = []any{map[string]any{}} }, "empty rule"},
		"unknown key":   {func(c integrations.Config) { c["include"] = []any{map[string]any{"colour": "red"}} }, "a rule takes"},
		"bad pick":      {func(c integrations.Config) { c["entities"] = []any{"not an id"} }, "not an entity id"},
		"bad map kind":  {func(c integrations.Config) { c["map"] = map[string]any{"sensor.x": map[string]any{"kind": "float"}} }, "number, bool or text"},
		"bad map field": {func(c integrations.Config) { c["map"] = map[string]any{"sensor.x": map[string]any{"colour": 1}} }, "node, key"},
		"bad pin":       {func(c integrations.Config) { c["tls_pin_sha256"] = "abc" }, "64 hex digits"},
	} {
		cfg := base()
		c.set(cfg)
		err := ty.Validate(cfg)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err %v, want %q", name, err, c.want)
		}
	}
	if err := ty.Validate(base()); err != nil {
		t.Fatal(err)
	}
}

func env(url string) integrations.Env {
	guard := &integrations.Guard{}
	allow, _ := integrations.ParsePrefixes([]string{"127.0.0.1/32"})
	dial := guard.DialFunc(allow)
	return integrations.Env{ID: "t", Clock: integrations.RealClock{}, Log: slog.New(slog.DiscardHandler),
		Secrets: map[string]string{"token": token}, Dial: dial,
		HTTP:    integrations.HTTPClient(dial, integrations.TLSOptions{}),
		NewHTTP: func(o integrations.TLSOptions) *http.Client { return integrations.HTTPClient(dial, o) }}
}

func fakeServer(t *testing.T) (*hafake.Fake, *httptest.Server) {
	t.Helper()
	f := hafake.Demo(token, nil)
	srv := httptest.NewServer(f.Handler())
	t.Cleanup(srv.Close)
	return f, srv
}

func TestTestAndCatalog(t *testing.T) {
	f, srv := fakeServer(t)
	ty, _ := integrations.Lookup(homeassistant.ID)
	cfg := integrations.Config{"url": srv.URL}
	res := ty.Test(context.Background(), cfg, env(srv.URL))
	if !res.OK || res.Counts["agent"] != 2 || !strings.Contains(res.Summary, "2026.12.1") || !strings.Contains(res.Summary, "server-status agent") {
		t.Fatalf("test %+v", res)
	}
	bad := env(srv.URL)
	bad.Secrets = map[string]string{"token": "wrong"}
	res = ty.Test(context.Background(), cfg, bad)
	if res.OK || !strings.Contains(res.Summary, "refused the token") {
		t.Fatalf("bad token %+v", res)
	}

	cat, err := ty.(integrations.Cataloguer).Catalog(context.Background(), cfg, env(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	d := cat.Data.(homeassistant.CatalogData)
	if len(d.Areas) != 3 || d.Limit != homeassistant.WarnEntities {
		t.Fatalf("catalog areas %v limit %d", d.Areas, d.Limit)
	}
	var agent, hidden bool
	for _, e := range d.Entities {
		if e.ID == "sensor.nimbus_cpu_usage" && e.Agent && e.Area == "rack" {
			agent = true
		}
		if e.ID == "sensor.rack_battery" && e.Hidden && e.Kind == "number" && e.Unit == "%" {
			hidden = true
		}
	}
	if !agent || !hidden {
		t.Fatalf("catalog entities: agent %v hidden %v", agent, hidden)
	}
	for _, n := range cat.Nodes {
		if n.Ext == "device:dev-agent" {
			t.Fatal("the agent's device is offered as a node")
		}
	}
	// A user whose registry lists are refused still gets the entities.
	f.AdminOnlyRegistries(true)
	res = ty.Test(context.Background(), cfg, env(srv.URL))
	if !res.OK || !strings.Contains(res.Summary, "refused to list the entity registry") {
		t.Fatalf("fallback test %+v", res)
	}
}

// rig is a manager on a fake clock with one Home Assistant instance.
type rig struct {
	t    *testing.T
	clk  *integrations.FakeClock
	st   *state.State
	m    *integrations.Manager
	fake *hafake.Fake
	srv  *httptest.Server
	logs *syncWriter
}

type syncWriter struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncWriter) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func newRig(t *testing.T, setup func(*hafake.Fake, *state.State)) *rig {
	t.Helper()
	r := &rig{t: t, clk: integrations.NewFakeClock(t0), logs: &syncWriter{}}
	r.fake = hafake.Demo(token, r.clk.Now)
	r.srv = httptest.NewServer(r.fake.Handler())
	t.Cleanup(r.srv.Close)
	r.st = state.New(r.clk.Now, 5*time.Minute)
	if setup != nil {
		setup(r.fake, r.st)
	}
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	mp, err := topo.New(db, r.st, r.clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	eng := engine.New(db, r.st, r.clk.Now, 5*time.Minute, nil)
	eng.SetDeps(mp, engine.DefaultSettle)
	if err := eng.Load(); err != nil {
		t.Fatal(err)
	}
	r.m = integrations.New(integrations.Options{Repo: db, State: r.st, Map: mp, Clock: r.clk,
		Log:     slog.New(slog.NewTextHandler(r.logs, nil)),
		Secrets: &integrations.Secrets{Getenv: func(k string) string { return map[string]string{"PANOPTICON_INT_HA": token}[k] }},
		Jitter:  func(time.Duration) time.Duration { return 0 },
		Forget:  func(string) error { return nil }})
	ctx, cancel := context.WithCancel(context.Background())
	if err := r.m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		r.m.Wait()
	})
	return r
}

func (r *rig) create(extra integrations.Config) {
	r.t.Helper()
	cfg := integrations.Config{"url": r.srv.URL, "token": "env:PANOPTICON_INT_HA", "allow_networks": []any{"127.0.0.1/32"}, "auto_add": "all"}
	for k, v := range extra {
		cfg[k] = v
	}
	if _, err := r.m.Create(integrations.Input{ID: "home", Type: homeassistant.ID, Config: cfg}, "tester"); err != nil {
		r.t.Fatal(err)
	}
}

// eventually polls a condition on real time: the instance works on its own
// goroutines; the clock only moves when the test says.
func (r *rig) eventually(what string, ok func() bool) {
	r.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	r.t.Fatalf("timed out waiting for %s; log:\n%s", what, r.logs.String())
}

func (r *rig) item(node, key string) (state.Item, bool) {
	for _, it := range r.st.Items(node) {
		if it.Key == key {
			return it, true
		}
	}
	return state.Item{}, false
}

func (r *rig) health() integrations.Health {
	v, err := r.m.Get("home")
	if err != nil {
		r.t.Fatal(err)
	}
	return v.Health
}

func TestRunIngestsSelectedEntities(t *testing.T) {
	r := newRig(t, nil)
	r.create(integrations.Config{
		"include":  []any{map[string]any{"area": "rack"}, map[string]any{"domain": "update"}},
		"entities": []any{"sensor.speedtest_ping"},
		"exclude":  []any{map[string]any{"entity_id": "switch.*"}},
		"map":      map[string]any{"binary_sensor.orion_status": map[string]any{"availability": true}},
	})
	r.eventually("the UPS load", func() bool { _, ok := r.item("ups-rack", "ha/sensor.ups_load"); return ok })
	it, _ := r.item("ups-rack", "ha/sensor.ups_load")
	if it.Value != "23" || it.Unit != "%" || it.Kind != state.KindNumber || it.Name != "UPS load" || !it.Seen.Equal(t0) {
		t.Fatalf("ups load %+v", it)
	}
	if n, ok := r.st.Node("ups-rack"); !ok || n.Kind != "device" || !strings.Contains(strings.Join(n.Tags, ","), "area:rack") {
		t.Fatalf("ups node %+v", n)
	}
	r.eventually("the core update", func() bool { _, ok := r.item("home-assistant-core", "ha/update.home_assistant_core_update"); return ok })
	up, _ := r.item("home-assistant-core", "ha/update.home_assistant_core_update")
	if up.Kind != state.KindBool || !strings.Contains(string(up.Attributes), "2026.12.1") {
		t.Fatalf("update item %+v", up)
	}
	if n, _ := r.st.Node("home-assistant-core"); n.Kind != "service" {
		t.Fatalf("service device kind %q", n.Kind)
	}
	// The availability comes from a later entity than the node itself, so
	// wait for it instead of reading it once.
	r.eventually("the proxmox node online", func() bool { n, _ := r.st.Node("orion"); return n.Availability == "online" })
	if n, _ := r.st.Node("orion"); n.Kind != "host" || n.Availability != "online" {
		t.Fatalf("proxmox node %+v", n)
	}
	// Entities without a device go on the instance's node.
	r.eventually("the ping", func() bool { _, ok := r.item("home-assistant", "ha/sensor.speedtest_ping"); return ok })
	// Excluded, hidden and agent entities stay out.
	for _, it := range r.st.Items("") {
		for _, bad := range []string{"switch.rack_fan", "sensor.rack_battery", "nimbus"} {
			if strings.Contains(it.Key, bad) {
				t.Fatalf("%s ingested: %+v", bad, it)
			}
		}
	}
	if _, ok := r.st.Node("nimbus"); ok {
		t.Fatal("the agent's device became a node")
	}

	// A change arrives live, stamped with Home Assistant's time.
	r.clk.Advance(3 * time.Second)
	r.fake.SetState("sensor.ups_load", "31", nil)
	r.eventually("the new load", func() bool { it, _ := r.item("ups-rack", "ha/sensor.ups_load"); return it.Value == "31" })
	if it, _ := r.item("ups-rack", "ha/sensor.ups_load"); !it.Seen.Equal(t0.Add(3 * time.Second)) {
		t.Fatalf("seen %s", it.Seen)
	}
	// unavailable is not a value: the item keeps its last one.
	r.fake.SetState("sensor.ups_load", "unavailable", nil)
	r.fake.SetState("sensor.ups_runtime", "2400", nil)
	r.eventually("the runtime", func() bool { it, _ := r.item("ups-rack", "ha/sensor.ups_runtime"); return it.Value == "2400" })
	if it, _ := r.item("ups-rack", "ha/sensor.ups_load"); it.Value != "31" {
		t.Fatalf("unavailable written: %+v", it)
	}
	// The availability entity drives the node.
	r.fake.SetState("binary_sensor.orion_status", "off", nil)
	r.eventually("orion offline", func() bool { n, _ := r.st.Node("orion"); return n.Availability == "offline" })
	r.eventually("the health sample wait", func() bool { return r.clk.Waiters() >= 3 })
	r.clk.Advance(15 * time.Second)
	r.eventually("ok", func() bool { return r.health().Status == integrations.StatusOK })
}

func TestNameMatchWaitsInInbox(t *testing.T) {
	// orion is already on the map from another source: the Home Assistant
	// device must not make a second node or bind on its own.
	r := newRig(t, func(_ *hafake.Fake, st *state.State) { st.EnsureNode("orion", "host", "mqtt") })
	r.create(integrations.Config{"include": []any{map[string]any{"device": []any{"dev-orion", "dev-ups"}}}})
	r.eventually("the UPS", func() bool { _, ok := r.item("ups-rack", "ha/sensor.ups_load"); return ok })
	list, err := r.m.Bindings("home")
	if err != nil {
		t.Fatal(err)
	}
	var pve *integrations.Binding
	for k := range list {
		if list[k].Ext == "device:dev-orion" {
			pve = &list[k]
		}
	}
	if pve == nil || pve.State != integrations.BindProposed || pve.ProposedNode != "orion" || pve.Proposal != integrations.ProposeName {
		t.Fatalf("pve binding %+v", pve)
	}
	if len(r.st.Items("orion")) != 0 {
		t.Fatal("items written to a node not yet confirmed")
	}
	for _, n := range r.st.Nodes() {
		if strings.HasPrefix(n.ID, "home.") {
			t.Fatalf("duplicate node %s", n.ID)
		}
	}
	// Accepting the proposal binds it; the next report brings the items.
	if _, err := r.m.Decide("home", []integrations.Decision{{Ext: "device:dev-orion", Action: "accept"}}, "tester"); err != nil {
		t.Fatal(err)
	}
	r.fake.RegistryUpdated()
	r.eventually("the refresh wait", func() bool { return r.clk.Waiters() >= 4 })
	r.clk.Advance(5 * time.Second)
	r.fake.SetState("sensor.orion_cpu_used", "40", nil)
	r.eventually("orion items", func() bool { it, _ := r.item("orion", "ha/sensor.orion_cpu_used"); return it.Value == "40" })
}

func TestReconnectAfterDropWithBackoff(t *testing.T) {
	r := newRig(t, nil)
	r.create(integrations.Config{"include": []any{map[string]any{"domain": "update"}}})
	r.eventually("connected", func() bool { return r.fake.Connections() == 1 && r.fake.Calls("subscribe_entities") == 1 })
	r.fake.Drop()
	r.eventually("backoff wait", func() bool { return r.health().Status == integrations.StatusDegraded })
	// The fake counts the drop when its handler returns, which can trail the
	// client's degraded health under the race detector.
	r.eventually("disconnected", func() bool { return r.fake.Connections() == 0 })
	// The backoff timer must exist on the clock before it is advanced: sweep, the stale
	// health-sample and ping waits, plus the backoff wait.
	r.eventually("backoff timer", func() bool { return r.clk.Waiters() >= 4 })
	// Not before the backoff has passed.
	r.clk.Advance(29 * time.Second)
	time.Sleep(50 * time.Millisecond)
	if r.fake.Calls("subscribe_entities") != 1 {
		t.Fatal("reconnected before the backoff")
	}
	r.clk.Advance(time.Second)
	r.eventually("reconnected with a fresh snapshot", func() bool {
		return r.fake.Connections() == 1 && r.fake.Calls("subscribe_entities") == 2 && r.fake.Calls("get_states") >= 2
	})
}

func TestPingWithoutPongDrops(t *testing.T) {
	r := newRig(t, nil)
	r.create(integrations.Config{"include": []any{map[string]any{"domain": "update"}}})
	r.eventually("connected", func() bool { return r.fake.Calls("subscribe_entities") == 1 })
	r.fake.NoPong(true)
	// Sweep, health sample, ping wait.
	r.eventually("ping wait", func() bool { return r.clk.Waiters() >= 3 })
	r.clk.Advance(30 * time.Second)
	r.eventually("ping sent", func() bool { return r.fake.Calls("ping") == 1 })
	if r.fake.Connections() != 1 {
		t.Fatal("dropped before the pong timeout")
	}
	r.eventually("pong wait", func() bool { return r.clk.Waiters() >= 3 })
	r.clk.Advance(10 * time.Second)
	r.eventually("dropped", func() bool { return r.fake.Connections() == 0 })
	if h := r.health(); !strings.Contains(h.LastError, "ping") {
		t.Fatalf("health %+v", h)
	}
}

func TestRegistryUpdateBringsNewEntity(t *testing.T) {
	r := newRig(t, nil)
	r.create(integrations.Config{"include": []any{map[string]any{"entity_id": "sensor.ups_*"}}})
	r.eventually("ups", func() bool { _, ok := r.item("ups-rack", "ha/sensor.ups_load"); return ok })
	r.fake.AddEntity(hafake.Entity{ID: "sensor.ups_input_voltage", Platform: "nut", Device: "dev-ups", Name: "UPS input voltage",
		State: "231", Attributes: map[string]any{"unit_of_measurement": "V"}})
	r.fake.RegistryUpdated()
	r.eventually("the refresh wait", func() bool { return r.clk.Waiters() >= 4 })
	time.Sleep(20 * time.Millisecond)
	if _, ok := r.item("ups-rack", "ha/sensor.ups_input_voltage"); ok {
		t.Fatal("read before the refresh wait")
	}
	r.clk.Advance(5 * time.Second)
	r.eventually("the new entity", func() bool { it, _ := r.item("ups-rack", "ha/sensor.ups_input_voltage"); return it.Value == "231" })
	if r.fake.Calls("subscribe_entities") != 2 || r.fake.Calls("unsubscribe_events") != 1 {
		t.Fatalf("subscribe %d unsubscribe %d", r.fake.Calls("subscribe_entities"), r.fake.Calls("unsubscribe_events"))
	}
}

func TestOlderHomeAssistantAndRefusedRegistries(t *testing.T) {
	r := newRig(t, func(f *hafake.Fake, _ *state.State) {
		f.OldVersion(true)
		f.AdminOnlyRegistries(true)
	})
	r.create(integrations.Config{"entities": []any{"sensor.ups_load"}})
	// Without registries there are no devices: the entity goes on the
	// instance's node.
	r.eventually("ups load", func() bool { _, ok := r.item("home-assistant", "ha/sensor.ups_load"); return ok })
	r.fake.SetState("sensor.ups_load", "44", nil)
	r.eventually("state_changed", func() bool { it, _ := r.item("home-assistant", "ha/sensor.ups_load"); return it.Value == "44" })
	r.eventually("the health sample wait", func() bool { return r.clk.Waiters() >= 3 })
	r.clk.Advance(15 * time.Second)
	r.eventually("degraded", func() bool {
		h := r.health()
		return h.Status == integrations.StatusDegraded && strings.Contains(h.Detail, "refused to list")
	})
}

func TestHistorySource(t *testing.T) {
	r := newRig(t, nil)
	r.create(integrations.Config{"include": []any{map[string]any{"area": "rack"}},
		"map": map[string]any{"sensor.rack_temperature": map[string]any{"key": "rack_temp"}}})
	r.eventually("rack", func() bool { _, ok := r.item("rack-sensor", "ha/rack_temp"); return ok })
	r.fake.SetHistory("sensor.nimbus_filesystem_usage", []haclient.Point{{At: t0.Add(-time.Hour), State: "60"}, {At: t0.Add(-30 * time.Minute), State: "unavailable"}})
	hs := r.m.Histories(homeassistant.ID)
	if len(hs) != 1 {
		t.Fatalf("history sources %d", len(hs))
	}
	h := hs[0]
	from, to := t0.Add(-8*24*time.Hour), t0.Add(time.Hour)
	pts, err := h.History(context.Background(), integrations.ItemRef{Node: "rack-sensor", Key: "ha/rack_temp"}, from, to)
	if err != nil || len(pts) < 10 {
		t.Fatalf("imported item: %d points, %v", len(pts), err)
	}
	// An agent item by the unique_id scheme.
	pts, err = h.History(context.Background(), integrations.ItemRef{Node: "nimbus", Key: "fs_usage/root"}, from, to)
	if err != nil || len(pts) != 2 || pts[0].Value != 60 || pts[1].Text != "unavailable" {
		t.Fatalf("agent item %+v %v", pts, err)
	}
	_, err = h.History(context.Background(), integrations.ItemRef{Node: "x", Key: "nothing"}, from, to)
	if !errors.Is(err, integrations.ErrNoHistory) {
		t.Fatalf("uncovered item: %v", err)
	}
}

func TestDiscoverInventory(t *testing.T) {
	_, srv := fakeServer(t)
	ty, _ := integrations.Lookup(homeassistant.ID)
	inst, err := ty.New(integrations.Config{"url": srv.URL, "include": []any{map[string]any{"domain": "update"}}}, env(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	inv, err := inst.Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var core, agent bool
	for _, n := range inv.Nodes {
		agent = agent || n.Ext == "device:dev-agent"
	}
	for _, it := range inv.Items {
		if it.Ext == "entity:update.home_assistant_core_update" && it.Selected && it.Class == "update" && it.State == "on" && it.Node == "device:dev-core" {
			core = true
		}
		agent = agent || strings.Contains(it.Key, "nimbus")
	}
	if !core || agent || len(inv.Items) < 15 {
		t.Fatalf("inventory core %v agent %v items %d", core, agent, len(inv.Items))
	}
}

func TestCatalogSuggestsNodes(t *testing.T) {
	r := newRig(t, func(_ *hafake.Fake, st *state.State) { st.EnsureNode("orion", "host", "mqtt") })
	in := integrations.Input{Type: homeassistant.ID, Config: integrations.Config{"url": r.srv.URL, "token": "env:PANOPTICON_INT_HA",
		"allow_networks": []any{"127.0.0.1/32"}, "auto_add": "all"}}
	ans, err := r.m.Catalog(context.Background(), in, "user:t")
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]integrations.Suggestion{}
	for _, s := range ans.Nodes {
		by[s.Ext] = s
	}
	if s := by["device:dev-orion"]; s.Node != "orion" || s.Match != integrations.ProposeName || s.Auto {
		t.Fatalf("orion %+v", s)
	}
	if s := by["device:dev-ups"]; s.Node != "ups-rack" || s.Match != integrations.ProposeNew || !s.Auto {
		t.Fatalf("ups %+v", s)
	}
	if _, ok := by["device:dev-agent"]; ok {
		t.Fatal("agent device suggested")
	}
	if _, ok := ans.Data.(homeassistant.CatalogData); !ok {
		t.Fatalf("data %T", ans.Data)
	}
	if _, err := r.m.Catalog(context.Background(), in, "user:t"); !errors.Is(err, integrations.ErrRateLimited) {
		t.Fatalf("second catalogue within 5 s: %v", err)
	}
}

// A second Home Assistant instance writes "ha/<id>/..." keys and answers
// history only for its own keys; the first answers only for "ha/...".
func TestSecondInstanceHistoryByItsKeys(t *testing.T) {
	r := newRig(t, nil)
	cfg := integrations.Config{"include": []any{map[string]any{"area": "rack"}},
		"map": map[string]any{"sensor.rack_temperature": map[string]any{"key": "rack_temp"}}}
	r.create(cfg)
	r.eventually("rack", func() bool { _, ok := r.item("rack-sensor", "ha/rack_temp"); return ok })
	cfg2 := integrations.Config{"url": r.srv.URL, "token": "env:PANOPTICON_INT_HA", "allow_networks": []any{"127.0.0.1/32"}}
	for k, v := range cfg {
		cfg2[k] = v
	}
	v, err := r.m.Create(integrations.Input{ID: "home2", Type: homeassistant.ID, Config: cfg2}, "tester")
	if err != nil {
		t.Fatal(err)
	}
	if v.KeyPrefix != "ha/home2/" {
		t.Fatalf("key prefix %q", v.KeyPrefix)
	}
	from, to := t0.Add(-time.Hour), t0
	var hs []integrations.HistorySource
	r.eventually("both connected", func() bool {
		hs = r.m.Histories(homeassistant.ID)
		if len(hs) != 2 {
			return false
		}
		_, err := hs[1].History(context.Background(), integrations.ItemRef{Node: "rack-sensor", Key: "ha/home2/rack_temp"}, from, to)
		return err == nil
	})
	if _, err := hs[1].History(context.Background(), integrations.ItemRef{Node: "rack-sensor", Key: "ha/rack_temp"}, from, to); !errors.Is(err, integrations.ErrNoHistory) {
		t.Fatalf("second instance on the first's key: %v", err)
	}
	if _, err := hs[0].History(context.Background(), integrations.ItemRef{Node: "rack-sensor", Key: "ha/home2/rack_temp"}, from, to); !errors.Is(err, integrations.ErrNoHistory) {
		t.Fatalf("first instance on the second's key: %v", err)
	}
	if _, err := hs[0].History(context.Background(), integrations.ItemRef{Node: "rack-sensor", Key: "ha/rack_temp"}, from, to); err != nil {
		t.Fatalf("first instance on its key: %v", err)
	}
}
