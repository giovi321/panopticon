package declarative_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/integrations/declarative"
	"github.com/giovi321/panopticon/internal/integrations/inttest"
	"github.com/giovi321/panopticon/internal/integrations/mqttbroker"
	"github.com/giovi321/panopticon/internal/state"
)

const poolsDoc = `{"pools":[
 {"name":"tank","used_percent":71.5,"status":"ONLINE","disks":4},
 {"name":"scratch","used_percent":12,"status":"DEGRADED","disks":2}]}`

func poolNodes() []any {
	return []any{map[string]any{
		"for_each": "pools", "ext": "pool-{{ .name }}", "name": "NAS pool {{ .name }}", "node_id": "pool-{{ .name }}", "kind": "device", "parent": "orion",
		"tags": []any{"storage"}, "up": "status", "up_map": map[string]any{"ONLINE": true, "DEGRADED": false},
		"items": []any{
			map[string]any{"key": "pool/used_pct", "value": "used_percent", "unit": "%", "name": "Pool used"},
			map[string]any{"key": "pool/healthy", "value": "status", "map": map[string]any{"ONLINE": true, "DEGRADED": false}},
			map[string]any{"key": "pool/disks", "value": "disks"},
		}}}
}

func mustMapping(t *testing.T, v any) *declarative.Compiled {
	t.Helper()
	m, err := declarative.ParseMapping(v)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestApplyMapsNodesItemsAndParent(t *testing.T) {
	m := mustMapping(t, poolNodes())
	res := m.Apply([]byte(poolsDoc), nil, inttest.T0)
	if len(res.Problems) != 0 || len(res.Nodes) != 2 {
		t.Fatalf("result %+v", res)
	}
	if n := res.Nodes[0]; n.Ext != "pool-tank" || n.Name != "NAS pool tank" || n.Kind != "device" || n.Tags[0] != "storage" {
		t.Fatalf("node %+v", n)
	}
	// orion is not an object of this instance, so it is a node id: a
	// runs_on link to it, not a Parent.
	if res.Nodes[0].Parent != "" || len(res.Links) != 2 || res.Links[0].ToNode != "orion" || res.Links[0].Type != "runs_on" {
		t.Fatalf("parent: nodes %+v links %+v", res.Nodes[0], res.Links)
	}
	got := map[string]string{}
	for _, v := range res.Values {
		got[v.Node+"|"+v.Key] = v.Raw + "|" + v.Kind
	}
	for k, want := range map[string]string{
		"pool-tank|pool/used_pct": "71.5|number", "pool-tank|pool/healthy": "true|bool", "pool-scratch|pool/healthy": "false|bool",
		"pool-scratch|pool/used_pct": "12|number", "pool-tank|pool/disks": "4|number",
	} {
		if got[k] != want {
			t.Errorf("%s = %q, want %q", k, got[k], want)
		}
	}
	if !res.Up["pool-tank"] || res.Up["pool-scratch"] {
		t.Errorf("up %+v", res.Up)
	}
}

func TestApplyParentThatIsAnotherObjectIsAnExt(t *testing.T) {
	m := mustMapping(t, []any{
		map[string]any{"ext": "nas", "kind": "device", "items": []any{map[string]any{"key": "up", "value": "alive", "kind": "bool"}}},
		map[string]any{"for_each": "disks", "ext": "disk-{{ .id }}", "parent": "nas", "kind": "device",
			"links": []any{map[string]any{"to": "orion", "type": "network_via"}}},
	})
	res := m.Apply([]byte(`{"alive": true, "disks":[{"id": 7}, {"id": 8}]}`), nil, inttest.T0)
	if len(res.Problems) != 0 {
		t.Fatal(res.Problems)
	}
	if res.Nodes[1].Ext != "disk-7" || res.Nodes[1].Parent != "nas" || len(res.Links) != 2 || res.Links[0].ToNode != "orion" {
		t.Fatalf("%+v %+v", res.Nodes, res.Links)
	}
	if res.Values[0].Raw != "true" || res.Values[0].Kind != "bool" {
		t.Fatalf("value %+v", res.Values[0])
	}
}

func TestApplyProblemsAreReportedOnce(t *testing.T) {
	m := mustMapping(t, []any{map[string]any{
		"for_each": "pools", "ext": "pool-{{ .nme }}", "items": []any{}}})
	res := m.Apply([]byte(poolsDoc), nil, inttest.T0)
	if len(res.Nodes) != 0 || len(res.Problems) != 1 || !strings.Contains(res.Problems[0], "nme") {
		t.Fatalf("%+v", res)
	}
	m = mustMapping(t, []any{map[string]any{"for_each": "nope", "ext": "x"}})
	res = m.Apply([]byte(poolsDoc), nil, inttest.T0)
	if len(res.Problems) != 1 || !strings.Contains(res.Problems[0], `for_each "nope"`) {
		t.Fatalf("%+v", res.Problems)
	}
	m = mustMapping(t, poolNodes())
	res = m.Apply([]byte(`{"pools":[{"name":"x","used_percent":1,"status":"RESILVERING","disks":1}]}`), nil, inttest.T0)
	found := false
	for _, p := range res.Problems {
		if strings.Contains(p, "RESILVERING") {
			found = true
		}
	}
	if !found {
		t.Fatalf("unmapped value not reported: %+v", res.Problems)
	}
	if res = m.Apply([]byte(`not json`), nil, inttest.T0); len(res.Problems) != 1 {
		t.Fatalf("%+v", res)
	}
}

func TestApplyTemplatesAndScale(t *testing.T) {
	m := mustMapping(t, []any{map[string]any{
		"for_each": "devices", "ext": "{{ .key | slug }}", "name": "{{ .key }} ({{ .index }})",
		"items": []any{
			map[string]any{"key": "load_pct", "value": "load", "scale": 100.0, "unit": "%"},
			map[string]any{"key": "label", "value": "{{ upper .model }}"},
			map[string]any{"key": "big", "value": "bytes"},
		}}})
	res := m.Apply([]byte(`{"devices":{"Rack UPS":{"load":0.235,"model":"eaton","bytes":1000000}}}`), nil, inttest.T0)
	if len(res.Problems) != 0 || len(res.Nodes) != 1 || res.Nodes[0].Ext != "rack-ups" || res.Nodes[0].Name != "Rack UPS (0)" {
		t.Fatalf("%+v", res)
	}
	got := map[string]string{}
	for _, v := range res.Values {
		got[v.Key] = v.Raw
	}
	if got["load_pct"] != "23.5" || got["label"] != "EATON" || got["big"] != "1000000" {
		t.Fatalf("values %+v", got)
	}
}

func TestParseMappingRejectsMistakes(t *testing.T) {
	for name, v := range map[string]any{
		"no nodes":      []any{},
		"unknown field": []any{map[string]any{"ext": "a", "nmae": "x"}},
		"no ext":        []any{map[string]any{"name": "x"}},
		"bad template":  []any{map[string]any{"ext": "{{ .a"}},
		"bad kind":      []any{map[string]any{"ext": "a", "kind": "toaster"}},
		"item no value": []any{map[string]any{"ext": "a", "items": []any{map[string]any{"key": "k"}}}},
		"dup key":       []any{map[string]any{"ext": "a", "items": []any{map[string]any{"key": "k", "value": "a"}, map[string]any{"key": "k", "value": "b"}}}},
		"bad link type": []any{map[string]any{"ext": "a", "links": []any{map[string]any{"to": "b", "type": "knows"}}}},
	} {
		if _, err := declarative.ParseMapping(v); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// restRig serves the pools document and records the request headers.
type restRig struct {
	*inttest.Rig
	srv   *httptest.Server
	doc   atomic.Value
	calls atomic.Int32
	mu    sync.Mutex
	auth  string
	xkey  string
}

func newRest(t *testing.T) *restRig {
	t.Helper()
	r := &restRig{Rig: inttest.New(t, map[string]string{"PANOPTICON_INT_NAS": "s3cret-token"})}
	r.doc.Store(poolsDoc)
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		r.calls.Add(1)
		r.mu.Lock()
		r.auth, r.xkey = q.Header.Get("Authorization"), q.Header.Get("X-Custom")
		r.mu.Unlock()
		if q.Header.Get("Authorization") != "Bearer s3cret-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(r.doc.Load().(string)))
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *restRig) create(extra integrations.Config) error {
	cfg := integrations.Config{"url": r.srv.URL + "/api/pools", "token": "env:PANOPTICON_INT_NAS", "allow_networks": []any{"127.0.0.1/32"},
		"nodes": poolNodes(), "complete": true, "headers": map[string]any{"X-Custom": "yes"}}
	for k, v := range extra {
		cfg[k] = v
	}
	_, err := r.M.Create(integrations.Input{ID: "nas", Type: declarative.RestID, Config: cfg}, "tester")
	return err
}

func TestRestPollsMapsAndForgets(t *testing.T) {
	r := newRest(t)
	if err := r.create(nil); err != nil {
		t.Fatal(err)
	}
	r.Eventually("the pools", func() bool { _, ok := r.Item("pool-tank", "rest/pool/used_pct"); return ok })
	// The parent is a node of the map, drawn once it exists.
	r.State.EnsureNode("orion", "host", "manual")
	it, _ := r.Item("pool-tank", "rest/pool/used_pct")
	if it.Value != "71.5" || it.Unit != "%" || it.Name != "Pool used" || !it.Seen.Equal(inttest.T0) {
		t.Fatalf("item %+v", it)
	}
	// One poll writes both pools, one after the other: wait for the second
	// as well instead of reading it the moment the first appears.
	r.Eventually("the scratch pool offline", func() bool { n, _ := r.State.Node("pool-scratch"); return n.Availability == "offline" })
	if n, _ := r.State.Node("pool-scratch"); n.Kind != "device" {
		t.Fatalf("scratch %+v", n)
	}
	r.Poll(time.Minute, func() int { return int(r.calls.Load()) })
	r.Eventually("runs_on", func() bool {
		for _, l := range r.Map.Links() {
			if l.From == "pool-tank" && l.To == "orion" && l.Type == "runs_on" {
				return true
			}
		}
		return false
	})
	r.mu.Lock()
	hdr := r.xkey
	r.mu.Unlock()
	if hdr != "yes" {
		t.Fatalf("custom header %q", hdr)
	}

	// A new value shows at the next poll, on the fake clock.
	r.doc.Store(strings.Replace(poolsDoc, "71.5", "80.25", 1))
	r.Poll(time.Minute, func() int { return int(r.calls.Load()) })
	r.Eventually("the new value", func() bool { it, _ := r.Item("pool-tank", "rest/pool/used_pct"); return it.Value == "80.25" })

	// With complete, a pool missing from the answer is gone, and forgotten
	// after seven days.
	r.doc.Store(`{"pools":[{"name":"tank","used_percent":80.25,"status":"ONLINE","disks":4}]}`)
	r.Poll(time.Minute, func() int { return int(r.calls.Load()) })
	r.Eventually("scratch gone", func() bool {
		for _, o := range r.M.Objects() {
			if o.Ext == "pool-scratch" {
				return o.State == integrations.BindGone
			}
		}
		return false
	})
	r.Clock.Advance(7*24*time.Hour + time.Hour)
	r.M.Sweep()
	// The sweep loop wakes on the advanced clock too, so the call may repeat.
	f := r.Forgotten()
	if len(f) == 0 {
		t.Fatalf("nothing forgotten")
	}
	for _, id := range f {
		if id != "pool-scratch" {
			t.Fatalf("forgotten %v", f)
		}
	}
}

func TestRestPartialAnswerDoesNotCompleteAndSurfacesProblems(t *testing.T) {
	r := newRest(t)
	if err := r.create(nil); err != nil {
		t.Fatal(err)
	}
	r.Eventually("the pools", func() bool { _, ok := r.Item("pool-scratch", "rest/pool/used_pct"); return ok })
	// An unknown status leaves a problem: the run is degraded and nothing
	// is declared gone even though scratch is missing.
	r.doc.Store(`{"pools":[{"name":"tank","used_percent":1,"status":"RESILVERING","disks":4}]}`)
	r.Poll(time.Minute, func() int { return int(r.calls.Load()) })
	r.Eventually("degraded", func() bool {
		v, _ := r.M.Get("nas")
		return v.Health.Status == integrations.StatusDegraded && strings.Contains(v.Health.Detail, "RESILVERING")
	})
	for _, o := range r.M.Objects() {
		if o.Ext == "pool-scratch" && o.State == integrations.BindGone {
			t.Fatal("gone after a run with problems")
		}
	}
}

func TestRestTestAndErrors(t *testing.T) {
	r := newRest(t)
	ty, _ := integrations.Lookup(declarative.RestID)
	env := func(secrets map[string]string) integrations.Env {
		d := &net.Dialer{Timeout: 5 * time.Second}
		return integrations.Env{ID: "t", Clock: integrations.RealClock{}, Secrets: secrets, HTTP: integrations.HTTPClient(d.DialContext, integrations.TLSOptions{})}
	}
	cfg := integrations.Config{"url": r.srv.URL + "/api/pools", "token": "env:X", "nodes": poolNodes()}
	res := ty.Test(context.Background(), cfg, env(map[string]string{"token": "s3cret-token"}))
	if !res.OK || res.Counts["nodes"] != 2 || res.Counts["items"] != 6 || !strings.Contains(res.Summary, "2 nodes") {
		t.Fatalf("good: %+v", res)
	}
	if res := ty.Test(context.Background(), cfg, env(map[string]string{"token": "bad"})); res.OK || !strings.Contains(res.Summary, "401") {
		t.Fatalf("401: %+v", res)
	}
	cfg["nodes"] = []any{map[string]any{"for_each": "nothing", "ext": "x"}}
	if res := ty.Test(context.Background(), cfg, env(map[string]string{"token": "s3cret-token"})); res.OK || !strings.Contains(res.Summary, "nothing") {
		t.Fatalf("bad mapping: %+v", res)
	}
	// The catalogue shows the response next to what was extracted.
	cat := ty.(integrations.Cataloguer)
	cfg["nodes"] = poolNodes()
	c, err := cat.Catalog(context.Background(), cfg, env(map[string]string{"token": "s3cret-token"}))
	if err != nil || len(c.Nodes) != 2 {
		t.Fatalf("catalog %+v %v", c, err)
	}
	p := c.Data.(declarative.Preview)
	if !strings.Contains(p.Response, `"tank"`) || len(p.Items) != 6 {
		t.Fatalf("preview %+v", p)
	}
}

func TestRestValidate(t *testing.T) {
	ty, _ := integrations.Lookup(declarative.RestID)
	good := func() integrations.Config { return integrations.Config{"nodes": poolNodes()} }
	if err := ty.Validate(good()); err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(integrations.Config){
		"header that is the token's": func(c integrations.Config) {
			c["token"] = "env:PANOPTICON_INT_X"
			c["headers"] = map[string]any{"authorization": "x"}
		},
		"forbidden header": func(c integrations.Config) { c["headers"] = map[string]any{"Host": "evil"} },
		"header injection": func(c integrations.Config) { c["headers"] = map[string]any{"X-A": "a\r\nB: c"} },
		"timeout too long": func(c integrations.Config) { c["timeout"] = "5m" },
		"body with get":    func(c integrations.Config) { c["body"] = "{}" },
		"bad pin":          func(c integrations.Config) { c["tls_pin_sha256"] = "zz" },
		"bad mapping":      func(c integrations.Config) { c["nodes"] = []any{} },
	} {
		c := good()
		edit(c)
		if err := ty.Validate(c); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestRestRefusesAddressesOutsideAllowNetworks(t *testing.T) {
	r := newRest(t)
	err := r.create(integrations.Config{"allow_networks": []any{"10.0.0.0/8"}})
	if err != nil {
		t.Fatal(err)
	}
	r.Eventually("refused", func() bool {
		v, _ := r.M.Get("nas")
		return strings.Contains(v.Health.LastError, "loopback") || strings.Contains(v.Health.LastError, "not allowed")
	})
	if r.calls.Load() != 0 {
		t.Fatal("the guarded dialer let a loopback request through")
	}
}

func TestRestSecretNeverLogged(t *testing.T) {
	r := newRest(t)
	if err := r.create(nil); err != nil {
		t.Fatal(err)
	}
	r.Eventually("the pools", func() bool { _, ok := r.Item("pool-tank", "rest/pool/used_pct"); return ok })
	if strings.Contains(r.Logs.String(), "s3cret-token") {
		t.Fatal("secret in the log")
	}
	b, _ := json.Marshal(r.M.List())
	if strings.Contains(string(b), "s3cret-token") {
		t.Fatal("secret in the API view")
	}
}

// fakeBus is an MQTT connection that tests feed.
type fakeBus struct {
	mu        sync.Mutex
	connected bool
	watches   map[int]func(string, []byte)
	filters   []string
	next      int
}

func newBus() *fakeBus { return &fakeBus{connected: true, watches: map[int]func(string, []byte){}} }

func (b *fakeBus) Connected() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.connected
}

func (b *fakeBus) Watch(filter string, fn func(string, []byte)) (func(), error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.next++
	id := b.next
	b.watches[id] = fn
	b.filters = append(b.filters, filter)
	return func() {
		b.mu.Lock()
		delete(b.watches, id)
		b.mu.Unlock()
	}, nil
}

func (b *fakeBus) publish(topic, payload string) {
	b.mu.Lock()
	var fns []func(string, []byte)
	for _, f := range b.watches {
		fns = append(fns, f)
	}
	b.mu.Unlock()
	for _, f := range fns {
		f(topic, []byte(payload))
	}
}

func (b *fakeBus) watching() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.watches)
}

func mqttNodes() []any {
	return []any{map[string]any{
		"ext": "z2m-{{ index .topic 1 }}", "name": "{{ index .topic 1 }}", "kind": "device", "tags": []any{"zigbee"},
		"items": []any{
			map[string]any{"key": "temperature", "value": "temperature", "unit": "C"},
			map[string]any{"key": "battery", "value": "battery", "unit": "%"},
			map[string]any{"key": "contact", "value": "contact"},
		}}}
}

func TestMQTTJSONMapsMessagesAndGoesGone(t *testing.T) {
	r := inttest.New(t, nil)
	bus := newBus()
	r.M.SetMQTT(bus)
	_, err := r.M.Create(integrations.Input{ID: "z2m", Type: declarative.MQTTID, Config: integrations.Config{
		"topic": "zigbee2mqtt/+", "nodes": mqttNodes(), "gone_after": "1h"}}, "tester")
	if err != nil {
		t.Fatal(err)
	}
	r.Eventually("the subscription", func() bool { return bus.watching() == 1 })
	bus.publish("zigbee2mqtt/hall-sensor", `{"temperature": 21.5, "battery": 88, "contact": true}`)
	bus.publish("zigbee2mqtt/bridge", `online`)
	bus.publish("zigbee2mqtt/bridge/state", `{"state":"online"}`)
	r.Eventually("the sensor", func() bool { _, ok := r.Item("hall-sensor", "mqtt/temperature"); return ok })
	if it, _ := r.Item("hall-sensor", "mqtt/battery"); it.Value != "88" || it.Unit != "%" || it.Kind != state.KindNumber {
		t.Fatalf("battery %+v", it)
	}
	if it, _ := r.Item("hall-sensor", "mqtt/contact"); it.Value != "true" || it.Kind != state.KindBool {
		t.Fatalf("contact %+v", it)
	}
	if n, _ := r.State.Node("hall-sensor"); n.Kind != "device" || n.Name != "hall-sensor" {
		t.Fatalf("node %+v", n)
	}
	v, _ := r.M.Get("z2m")
	if v.Health.Status == integrations.StatusDegraded {
		t.Fatalf("non-matching messages degraded the instance: %+v", v.Health)
	}

	// After an hour of silence the object is gone; a message brings it back.
	r.Clock.WaitForWaiters(2, 5*time.Second)
	for i := 0; i < 61; i++ {
		r.Clock.WaitForWaiters(2, 2*time.Second)
		r.Clock.Advance(time.Minute)
	}
	r.Eventually("gone", func() bool {
		for _, o := range r.M.Objects() {
			if o.Ext == "z2m-hall-sensor" {
				return o.State == integrations.BindGone
			}
		}
		return false
	})
	bus.publish("zigbee2mqtt/hall-sensor", `{"temperature": 22}`)
	r.Eventually("back", func() bool {
		for _, o := range r.M.Objects() {
			if o.Ext == "z2m-hall-sensor" {
				return o.State == integrations.BindActive
			}
		}
		return false
	})
}

func TestMQTTJSONWaitsForTheBroker(t *testing.T) {
	r := inttest.New(t, nil)
	_, err := r.M.Create(integrations.Input{ID: "z2m", Type: declarative.MQTTID, Config: integrations.Config{
		"topic": "zigbee2mqtt/+", "nodes": mqttNodes()}}, "tester")
	if err != nil {
		t.Fatal(err)
	}
	bus := newBus()
	r.M.SetMQTT(bus)
	for i := 0; i < 5 && bus.watching() == 0; i++ {
		r.Clock.WaitForWaiters(2, time.Second)
		r.Clock.Advance(3 * time.Second)
		time.Sleep(20 * time.Millisecond)
	}
	r.Eventually("the subscription once the broker is there", func() bool { return bus.watching() == 1 })
}

func TestMQTTJSONTestSamplesAMessage(t *testing.T) {
	ty, _ := integrations.Lookup(declarative.MQTTID)
	bus := newBus()
	clk := integrations.NewFakeClock(inttest.T0)
	env := integrations.Env{Clock: clk, MQTT: func() integrations.MQTTBus { return bus }}
	cfg := integrations.Config{"topic": "zigbee2mqtt/+", "nodes": mqttNodes()}

	done := make(chan integrations.TestResult, 1)
	go func() { done <- ty.Test(context.Background(), cfg, env) }()
	for bus.watching() == 0 {
		time.Sleep(time.Millisecond)
	}
	bus.publish("zigbee2mqtt/porch", `{"temperature": 4.5}`)
	res := <-done
	if !res.OK || res.Counts["nodes"] != 1 || !strings.Contains(res.Summary, "zigbee2mqtt/porch") {
		t.Fatalf("%+v", res)
	}

	// Silence for the sample time is a pass with a note, found by moving the
	// fake clock through the wait.
	go func() { done <- ty.Test(context.Background(), cfg, env) }()
	for bus.watching() == 0 {
		time.Sleep(time.Millisecond)
	}
	clk.WaitForWaiters(1, time.Second)
	clk.Advance(6 * time.Second)
	res = <-done
	if !res.OK || !strings.Contains(res.Summary, "No JSON message") {
		t.Fatalf("silent: %+v", res)
	}

	// No broker.
	env.MQTT = func() integrations.MQTTBus { return nil }
	if res := ty.Test(context.Background(), cfg, env); res.OK || !strings.Contains(res.Summary, "MQTT broker") {
		t.Fatalf("no broker: %+v", res)
	}
}

func TestMQTTJSONValidate(t *testing.T) {
	ty, _ := integrations.Lookup(declarative.MQTTID)
	for topic, ok := range map[string]bool{"a/b": true, "a/+/c": true, "a/#": true, "#": true, "a/#/b": false, "a/b#": false, "a/+b": false, "": false} {
		err := ty.Validate(integrations.Config{"topic": topic, "nodes": mqttNodes()})
		if (err == nil) != ok {
			t.Errorf("topic %q: error %v", topic, err)
		}
	}
}

// brokerBus is a fakeBus that can say its broker is gone.
type brokerBus struct {
	*fakeBus
	problem atomic.Pointer[error]
}

func (b *brokerBus) Problem() error {
	if p := b.problem.Load(); p != nil {
		return *p
	}
	return nil
}

// addBroker saves an mqtt broker integration, so mqtt_json can name it.
func addBroker(t *testing.T, r *inttest.Rig, id string) {
	t.Helper()
	_, err := r.M.Create(integrations.Input{ID: id, Type: mqttbroker.ID, Config: integrations.Config{
		"broker": "tcp://host1:1883", "agents": false}}, "tester")
	if err != nil {
		t.Fatalf("broker %s: %v", id, err)
	}
}

func TestMQTTJSONWatchesItsBroker(t *testing.T) {
	r := inttest.New(t, nil)
	addBroker(t, r, "main")
	addBroker(t, r, "edge")
	def, edge := newBus(), newBus()
	r.M.SetMQTTBrokers(func(id string) integrations.MQTTBus {
		if id == "edge" {
			return edge
		}
		return def
	})
	// A fixed order: a map's random order made the runs differ.
	for _, in := range []struct {
		id  string
		cfg integrations.Config
	}{
		{"onedge", integrations.Config{"broker": "edge", "topic": "edge/+", "nodes": mqttNodes()}},
		{"ondefault", integrations.Config{"topic": "main/+", "nodes": mqttNodes()}},
	} {
		if _, err := r.M.Create(integrations.Input{ID: in.id, Type: declarative.MQTTID, Config: in.cfg}, "tester"); err != nil {
			t.Fatal(err)
		}
	}
	r.Eventually("both subscriptions", func() bool { return edge.watching() == 1 && def.watching() == 1 })
	edge.mu.Lock()
	gotEdge := append([]string(nil), edge.filters...)
	edge.mu.Unlock()
	def.mu.Lock()
	gotDef := append([]string(nil), def.filters...)
	def.mu.Unlock()
	if len(gotEdge) != 1 || gotEdge[0] != "edge/+" || len(gotDef) != 1 || gotDef[0] != "main/+" {
		t.Fatalf("edge filters %v, default filters %v", gotEdge, gotDef)
	}
	// The watch counted above can belong to an instance that is being
	// restarted, which drops a single message: publish until it lands. Only
	// the edge broker carries edge/+, so the routing is still what is tested.
	r.Eventually("the node from the edge broker", func() bool {
		edge.publish("edge/porch", `{"temperature": 4.5}`)
		_, ok := r.Item("porch", "mqtt/temperature")
		return ok
	})
}

func TestMQTTJSONRefusesAMissingBroker(t *testing.T) {
	r := inttest.New(t, nil)
	_, err := r.M.Create(integrations.Input{ID: "z2m", Type: declarative.MQTTID, Config: integrations.Config{
		"broker": "nope", "topic": "zigbee2mqtt/+", "nodes": mqttNodes()}}, "tester")
	if err == nil || !strings.Contains(err.Error(), `broker "nope" is not an MQTT broker integration`) {
		t.Fatalf("got %v", err)
	}
	// Not an MQTT broker either: another type's id does not count.
	if _, err := r.M.Create(integrations.Input{ID: "other", Type: declarative.MQTTID, Config: integrations.Config{
		"topic": "a/+", "nodes": mqttNodes()}}, "tester"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.M.Create(integrations.Input{ID: "z2m", Type: declarative.MQTTID, Config: integrations.Config{
		"broker": "other", "topic": "zigbee2mqtt/+", "nodes": mqttNodes()}}, "tester"); err == nil {
		t.Fatal("an mqtt_json instance was accepted as a broker")
	}
	// Update goes through the same check.
	addBroker(t, r, "main")
	if _, err := r.M.Update("other", integrations.Patch{Config: integrations.Config{
		"broker": "main", "topic": "a/+", "nodes": mqttNodes()}}, "tester"); err != nil {
		t.Fatalf("update with a known broker: %v", err)
	}
	if _, err := r.M.Update("other", integrations.Patch{Config: integrations.Config{
		"broker": "gone", "topic": "a/+", "nodes": mqttNodes()}}, "tester"); err == nil {
		t.Fatal("update with a missing broker was accepted")
	}
}

func TestMQTTJSONHealthShowsAMissingBroker(t *testing.T) {
	r := inttest.New(t, nil)
	addBroker(t, r, "edge")
	bus := &brokerBus{fakeBus: newBus()}
	r.M.SetMQTTBrokers(func(string) integrations.MQTTBus { return bus })
	if _, err := r.M.Create(integrations.Input{ID: "z2m", Type: declarative.MQTTID, Config: integrations.Config{
		"broker": "edge", "topic": "zigbee2mqtt/+", "nodes": mqttNodes()}}, "tester"); err != nil {
		t.Fatal(err)
	}
	r.Eventually("the subscription", func() bool { return bus.watching() == 1 })
	err := errors.New(`MQTT broker "edge" is disabled`)
	bus.problem.Store(&err)
	bus.mu.Lock()
	bus.connected = false
	bus.mu.Unlock()
	r.Eventually("the broker is named in the health detail", func() bool {
		v, _ := r.M.Get("z2m")
		return v.Health.Status == integrations.StatusDegraded && strings.Contains(v.Health.Detail, `broker "edge" is disabled`)
	})
}

func TestMQTTJSONTestNamesTheBrokerSetting(t *testing.T) {
	ty, _ := integrations.Lookup(declarative.MQTTID)
	env := integrations.Env{Clock: integrations.NewFakeClock(inttest.T0),
		MQTTBroker: func(string) integrations.MQTTBus { return nil }}
	res := ty.Test(context.Background(), integrations.Config{"topic": "a/+", "nodes": mqttNodes()}, env)
	if res.OK || strings.Contains(res.Summary, "config file") || !strings.Contains(res.Summary, "Settings > Integrations > MQTT broker") {
		t.Fatalf("%+v", res)
	}
}

func messageMapping(t *testing.T, message string) *declarative.Compiled {
	t.Helper()
	return mustMapping(t, []any{map[string]any{
		"ext": "h1", "name": "hook",
		"items": []any{map[string]any{
			"key": "plaud-sync/failing", "value": "status",
			"map":     map[string]any{"failure": true, "ok": false},
			"message": message,
		}}}})
}

func TestApplyItemMessageGoesToAttributes(t *testing.T) {
	m := messageMapping(t, "{{ .detail }}")
	res := m.Apply([]byte(`{"status":"failure","detail":"auth: HTTP 401"}`), nil, inttest.T0)
	if len(res.Values) != 1 || res.Values[0].Raw != "true" {
		t.Fatalf("%+v", res)
	}
	if got := string(res.Values[0].Attributes); got != `{"message":"auth: HTTP 401"}` {
		t.Fatalf("attributes %q", got)
	}
}

func TestApplyItemMessageCutAt1000Runes(t *testing.T) {
	m := messageMapping(t, "{{ .detail }}")
	doc, _ := json.Marshal(map[string]string{"status": "failure", "detail": strings.Repeat("é", 1200)})
	res := m.Apply(doc, nil, inttest.T0)
	if len(res.Values) != 1 {
		t.Fatalf("%+v", res)
	}
	var a struct{ Message string }
	if err := json.Unmarshal(res.Values[0].Attributes, &a); err != nil {
		t.Fatal(err)
	}
	if n := utf8.RuneCountInString(a.Message); n != 1000 || !utf8.ValidString(a.Message) {
		t.Fatalf("runes %d valid %v", n, utf8.ValidString(a.Message))
	}
}

// An item with a message template whose text is empty clears the old
// message with an empty attribute object.
func TestApplyEmptyMessageClearsAttributes(t *testing.T) {
	m := messageMapping(t, "{{ .detail }}")
	res := m.Apply([]byte(`{"status":"ok","detail":""}`), nil, inttest.T0)
	if len(res.Values) != 1 || string(res.Values[0].Attributes) != "{}" {
		t.Fatalf("%+v", res)
	}
}

func TestApplyMapMissIsUnmapped(t *testing.T) {
	m := messageMapping(t, "")
	res := m.Apply([]byte(`{"status":"weird"}`), nil, inttest.T0)
	if len(res.Values) != 0 || len(res.Unmapped) != 1 || res.Unmapped[0] != "plaud-sync/failing=weird" || len(res.Problems) == 0 {
		t.Fatalf("%+v", res)
	}
}

// The message is decoration: a template that cannot render (an ok post with
// no detail) emits the value bare and records no problem, so a clean post
// does not degrade the instance.
func TestApplyMessageRenderFailureIsSilent(t *testing.T) {
	m := messageMapping(t, "{{ .detail }}")
	res := m.Apply([]byte(`{"status":"ok"}`), nil, inttest.T0)
	if len(res.Values) != 1 || res.Values[0].Raw != "false" || string(res.Values[0].Attributes) != "{}" {
		t.Fatalf("%+v", res)
	}
	if len(res.Problems) != 0 {
		t.Fatalf("problems %v", res.Problems)
	}
}

// An item without a message template never writes attributes.
func TestApplyNoTemplateLeavesNoAttributes(t *testing.T) {
	m := messageMapping(t, "")
	res := m.Apply([]byte(`{"status":"ok"}`), nil, inttest.T0)
	if len(res.Values) != 1 || res.Values[0].Attributes != nil {
		t.Fatalf("%+v", res)
	}
}
