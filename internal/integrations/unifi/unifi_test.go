package unifi_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/bindings"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/integrations/unifi"
	"github.com/giovi321/panopticon/internal/integrations/unifi/unififake"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/topo"
)

const apiKey = "0123456789abcdef-secret-key-value"

const (
	siteID = "88f7af54-98f8-306a-a1c7-c9349722b1f6"
	gwID   = "0a000000-0000-4000-8000-000000000001"
	sw1ID  = "0a000000-0000-4000-8000-000000000002"
	sw2ID  = "0a000000-0000-4000-8000-000000000003"
	ap1ID  = "0a000000-0000-4000-8000-000000000004"
	ap2ID  = "0a000000-0000-4000-8000-000000000005"
)

var t0 = time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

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

type rig struct {
	t      *testing.T
	clk    *integrations.FakeClock
	st     *state.State
	mp     *topo.Map
	db     *store.Store
	eng    *engine.Engine
	m      *integrations.Manager
	fake   *unififake.Fake
	srv    *httptest.Server
	logs   *syncWriter
	mu     sync.Mutex
	forgot []string
	wait   time.Duration
}

const sitesPath = unififake.Prefix + "/sites"

func newRig(t *testing.T, fake *unififake.Fake) *rig {
	t.Helper()
	r := &rig{t: t, clk: integrations.NewFakeClock(t0), logs: &syncWriter{}, fake: fake, wait: 5 * time.Second}
	r.srv = httptest.NewServer(fake.Handler())
	t.Cleanup(r.srv.Close)
	r.st = state.New(r.clk.Now, 5*time.Minute)
	var err error
	r.db, err = store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.db.Close() })
	r.mp, err = topo.New(r.db, r.st, r.clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	r.eng = engine.New(r.db, r.st, r.clk.Now, 5*time.Minute, nil)
	r.eng.SetDeps(r.mp, engine.DefaultSettle)
	if err := r.eng.Load(); err != nil {
		t.Fatal(err)
	}
	r.m = integrations.New(integrations.Options{Repo: r.db, State: r.st, Map: r.mp, Clock: r.clk,
		Log:     slog.New(slog.NewTextHandler(r.logs, nil)),
		Secrets: &integrations.Secrets{Getenv: func(k string) string { return map[string]string{"PANOPTICON_INT_UNIFI_KEY": apiKey}[k] }},
		Jitter:  func(time.Duration) time.Duration { return 0 },
		Forget: func(id string) error {
			r.mu.Lock()
			r.forgot = append(r.forgot, id)
			r.mu.Unlock()
			return nil
		}})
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

func (r *rig) config(extra integrations.Config) integrations.Config {
	cfg := integrations.Config{"url": r.srv.URL, "api_key": "env:PANOPTICON_INT_UNIFI_KEY", "allow_networks": []any{"127.0.0.1/32"}}
	for k, v := range extra {
		cfg[k] = v
	}
	return cfg
}

func (r *rig) create(extra integrations.Config) {
	r.t.Helper()
	if _, err := r.m.Create(integrations.Input{ID: "net", Type: unifi.ID, Config: r.config(extra)}, "tester"); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) eventually(what string, ok func() bool) {
	r.t.Helper()
	deadline := time.Now().Add(r.wait)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	r.t.Fatalf("timed out waiting for %s; log:\n%s", what, r.logs.String())
}

// nextPoll moves the fake clock through one poll interval and waits for the
// next poll to have read the sites.
func (r *rig) nextPoll() {
	r.t.Helper()
	before := r.fake.Calls(sitesPath)
	if !r.clk.WaitForWaiters(2, 5*time.Second) {
		r.t.Fatal("the instance is not waiting for its next poll")
	}
	r.clk.Advance(61 * time.Second)
	r.eventually("the next poll", func() bool { return r.fake.Calls(sitesPath) > before })
	time.Sleep(30 * time.Millisecond)
}

func (r *rig) item(node, key string) (state.Item, bool) {
	for _, it := range r.st.Items(node) {
		if it.Key == key {
			return it, true
		}
	}
	return state.Item{}, false
}

func (r *rig) via(node string) string {
	for _, l := range r.mp.Links() {
		if l.From == node && l.Type == topo.NetworkVia {
			return l.To
		}
	}
	return ""
}

func (r *rig) itemIs(node, key, want string) func() bool {
	return func() bool { it, ok := r.item(node, key); return ok && it.Value == want }
}

func (r *rig) all(checks ...func() bool) func() bool {
	return func() bool {
		for _, c := range checks {
			if !c() {
				return false
			}
		}
		return true
	}
}

func TestMapsDevicesItemsAndUplinks(t *testing.T) {
	f := unififake.Demo(apiKey)
	r := newRig(t, f)
	r.create(nil)
	r.eventually("the devices", r.all(
		r.itemIs("gw", "unifi/cpu_pct", "12.5"), r.itemIs("sw-core", "unifi/mem_pct", "38.7"),
		r.itemIs("ap-garden", "unifi/uptime", "432000"), r.itemIs("harbour-lane", "unifi/clients", "37"),
		r.itemIs("sw-core", "unifi/firmware_update_available", "true"), r.itemIs("sw-attic", "unifi/firmware_update_available", "false"),
		r.itemIs("gw", "unifi/firmware", "4.1.13")))

	n, ok := r.st.Node("gw")
	if !ok || n.Kind != "device" || n.Address != "10.0.0.1" {
		t.Fatalf("gateway %+v", n)
	}
	tags := strings.Join(n.Tags, ",")
	for _, want := range []string{"unifi", "gateway", "switch"} {
		if !strings.Contains(tags, want) {
			t.Errorf("gateway tags %q miss %s", tags, want)
		}
	}
	if n, _ := r.st.Node("ap-garden"); !strings.Contains(strings.Join(n.Tags, ","), "ap") || n.Kind != "device" {
		t.Fatalf("ap %+v", n)
	}
	if n, _ := r.st.Node("harbour-lane"); n.Kind != "site" {
		t.Fatalf("site %+v", n)
	}
	// Uplinks: network_via from each device to the device it hangs off.
	for node, want := range map[string]string{"sw-core": "gw", "sw-attic": "sw-core", "ap-garden": "sw-core", "ap-loft": "sw-attic"} {
		if got := r.via(node); got != want {
			t.Errorf("network_via of %s = %q, want %s", node, got, want)
		}
	}
	if got := r.via("gw"); got != "" {
		t.Errorf("the gateway has an uplink %q", got)
	}
	// Meta and units.
	if it, _ := r.item("gw", "unifi/cpu_pct"); it.Unit != "%" || it.Kind != state.KindNumber {
		t.Errorf("cpu meta %+v", it)
	}
	// Availability: online devices up, the offline one down and with no usage items.
	r.eventually("availability", func() bool {
		a, _ := r.st.Node("ap-loft")
		g, _ := r.st.Node("gw")
		return a.Availability == "offline" && g.Availability == "online"
	})
	if _, ok := r.item("ap-loft", "unifi/cpu_pct"); ok {
		t.Error("an offline device has a CPU item")
	}
	if it, _ := r.item("ap-loft", "unifi/state"); it.Value != "OFFLINE" {
		t.Errorf("state %+v", it)
	}
	// WAN state is not in the API: nothing is invented.
	for _, nd := range r.st.Nodes() {
		for _, it := range r.st.Items(nd.ID) {
			if strings.Contains(strings.ToLower(it.Key), "wan") {
				t.Errorf("wan item %s on %s", it.Key, nd.ID)
			}
		}
	}
	// The key and the secret never reach the log, and only GET is sent.
	if strings.Contains(r.logs.String(), apiKey) {
		t.Fatal("the API key is in the log")
	}
	if f.NonGET() != 0 {
		t.Fatalf("%d requests other than GET", f.NonGET())
	}
}

func TestPagesThroughEveryDevice(t *testing.T) {
	f := unififake.New(apiKey)
	f.SetSites([]unififake.Entry{unififake.SiteEntry(siteID, "Default")})
	var list []unififake.Entry
	for k := 0; k < 201; k++ {
		id := "0b000000-0000-4000-8000-" + strings.Repeat("0", 12-len(strconv.Itoa(k))) + strconv.Itoa(k)
		list = append(list, unififake.DeviceEntry(id, "ap-"+strconv.Itoa(k), "U6-Lite", "10.0."+strconv.Itoa(k/250)+"."+strconv.Itoa(k%250+1), "OFFLINE", []string{"accessPoint"}, "", "6.7.10", false))
	}
	f.SetDevices(siteID, list)
	srv := httptest.NewServer(f.Handler())
	defer srv.Close()
	inst, err := typ(t).New(integrations.Config{"url": srv.URL, "api_key": "env:X"}, directEnv(map[string]string{"api_key": apiKey}))
	if err != nil {
		t.Fatal(err)
	}
	inv, err := inst.Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(inv.Nodes) != 202 {
		t.Fatalf("%d nodes, want 201 devices and a site", len(inv.Nodes))
	}
	pages := f.Pages(unififake.Prefix + "/sites/" + siteID + "/devices")
	if len(pages) != 2 || pages[0]["offset"] != 0 || pages[0]["limit"] != 200 || pages[1]["offset"] != 200 {
		t.Fatalf("pages %v", pages)
	}
}

func TestUplinkFollowsAChange(t *testing.T) {
	r := newRig(t, unififake.Demo(apiKey))
	r.create(nil)
	r.eventually("the uplink", func() bool { return r.via("ap-garden") == "sw-core" })
	r.fake.Update(ap1ID, unififake.Entry{"uplink": unififake.Entry{"deviceId": sw2ID}})
	r.nextPoll()
	r.eventually("the link to follow", func() bool { return r.via("ap-garden") == "sw-attic" })
	n := 0
	for _, l := range r.mp.Links() {
		if l.From == "ap-garden" && l.Type == topo.NetworkVia {
			n++
			if l.Origin != topo.OriginIntegration+"net" {
				t.Errorf("origin %q", l.Origin)
			}
		}
	}
	if n != 1 {
		t.Fatalf("%d network_via links from ap-garden", n)
	}
}

func TestOfflineDeviceThenBackAndGone(t *testing.T) {
	r := newRig(t, unififake.Demo(apiKey))
	r.create(nil)
	r.eventually("the offline ap", func() bool { n, _ := r.st.Node("ap-loft"); return n.Availability == "offline" })
	r.fake.Update(ap2ID, unififake.Entry{"state": "ONLINE"})
	r.fake.SetStats(ap2ID, unififake.StatsEntry(100, 3, 20))
	r.nextPoll()
	r.eventually("back online", func() bool { n, _ := r.st.Node("ap-loft"); return n.Availability == "online" })
	r.eventually("its cpu", r.itemIs("ap-loft", "unifi/cpu_pct", "3"))
	// An upgrade is not an outage: no availability is reported for it.
	r.fake.Update(ap2ID, unififake.Entry{"state": "UPDATING"})
	r.nextPoll()
	if it, _ := r.item("ap-loft", "unifi/state"); it.Value != "UPDATING" {
		r.eventually("state", r.itemIs("ap-loft", "unifi/state", "UPDATING"))
	}
	// A device that leaves the list is gone, and forgotten after 7 days.
	f2 := unififake.Demo(apiKey)
	_ = f2
	list := []unififake.Entry{
		unififake.DeviceEntry(gwID, "gw", "UDMPRO", "10.0.0.1", "ONLINE", []string{"gateway", "switching"}, "", "4.1.13", false),
	}
	r.fake.SetDevices(siteID, list)
	r.nextPoll()
	r.eventually("gone", func() bool {
		for _, o := range r.m.Objects() {
			if o.Ext == "device/"+ap2ID {
				return o.State == integrations.BindGone
			}
		}
		return false
	})
	r.clk.Advance(6 * 24 * time.Hour)
	r.m.Sweep()
	r.mu.Lock()
	n := len(r.forgot)
	r.mu.Unlock()
	if n != 0 {
		t.Fatalf("forgotten after 6 days: %v", r.forgot)
	}
	r.clk.Advance(25 * time.Hour)
	r.m.Sweep()
	r.mu.Lock()
	defer r.mu.Unlock()
	found := false
	for _, id := range r.forgot {
		if id == "ap-loft" {
			found = true
		}
	}
	if !found {
		t.Fatalf("not forgotten after 7 days: %v", r.forgot)
	}
}

func TestFailedListingHoldsBackGone(t *testing.T) {
	r := newRig(t, unififake.Demo(apiKey))
	r.create(nil)
	r.eventually("the devices", func() bool { _, ok := r.st.Node("ap-garden"); return ok })
	r.fake.Deny(unififake.Prefix+"/sites/"+siteID+"/devices", 500)
	r.nextPoll()
	r.eventually("degraded", func() bool {
		v, _ := r.m.Get("net")
		return v.Health.Status == integrations.StatusDegraded && strings.Contains(v.Health.Detail, "devices of site")
	})
	for _, o := range r.m.Objects() {
		if o.State == integrations.BindGone {
			t.Fatalf("gone while the list failed: %+v", o.Binding)
		}
	}
}

func rules(t *testing.T, eng *engine.Engine) map[string]engine.Rule {
	t.Helper()
	rs, err := eng.Rules()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]engine.Rule{}
	for _, r := range rs {
		out[r.Name] = r
	}
	return out
}

// evaluate steps the fake clock through d in poll-sized steps, evaluating
// the rules after each, and lists the open issues by rule name and node.
func (r *rig) evaluate(d time.Duration) []engine.Issue {
	r.t.Helper()
	for end := r.clk.Now().Add(d); r.clk.Now().Before(end); {
		r.nextPoll()
		r.eng.Evaluate()
	}
	ps, err := r.eng.Issues(false)
	if err != nil {
		r.t.Fatal(err)
	}
	return ps
}

func TestFirmwareUpdateIsInformationalAndOfflineRaises(t *testing.T) {
	r := newRig(t, unififake.Demo(apiKey))
	rs := rules(t, r.eng)
	fw, ok := rs["Network device firmware update available"]
	if !ok || !fw.Informational || !fw.Enabled || fw.Digest != "daily 08:00" {
		t.Fatalf("firmware rule %+v", fw)
	}
	off, ok := rs["Network device offline"]
	if !ok || off.Type != engine.TypeAvailability || len(off.Selector.Tags) != 1 || off.Selector.Tags[0] != "unifi" {
		t.Fatalf("offline rule %+v", off)
	}
	r.create(nil)
	r.eventually("the devices", r.itemIs("sw-core", "unifi/firmware_update_available", "true"))
	ps := r.evaluate(15 * time.Minute)
	var update, offline, machine bool
	for _, p := range ps {
		switch {
		case p.Node == "sw-core" && p.Informational && strings.Contains(p.Title, "pdate"):
			update = true
		case p.Node == "sw-attic" || p.Node == "ap-loft" || p.Root == "sw-attic":
			offline = true
		case strings.Contains(p.Title, "unreachable"):
			machine = true
		}
	}
	if !update {
		t.Errorf("no informational firmware issue for sw-core: %+v", ps)
	}
	if !offline {
		t.Errorf("no issue for the offline switch and its access point: %+v", ps)
	}
	if machine {
		t.Errorf("Machine unreachable fired for a network device: %+v", ps)
	}
	for _, p := range ps {
		if p.Node == "sw-attic" && p.Informational {
			t.Errorf("update issue for a device with no update: %+v", p)
		}
	}
}

func TestSeedingIsOncePerDatabase(t *testing.T) {
	r := newRig(t, unififake.New(apiKey))
	count := func() int {
		n := 0
		for name := range rules(t, r.eng) {
			if strings.HasPrefix(name, "Network device") {
				n++
			}
		}
		return n
	}
	if count() != 2 {
		t.Fatalf("%d unifi rules", count())
	}
	if err := r.db.SeedRuleSet(engine.UnifiRulesKey, engine.UnifiRules()); err != nil {
		t.Fatal(err)
	}
	if count() != 2 {
		t.Fatalf("seeded twice: %d", count())
	}
	if engine.UnifiRulesKey != "rules_seeded_unifi" {
		t.Fatalf("key %q", engine.UnifiRulesKey)
	}
}

// directEnv is an Env without the guard, for Test against an httptest
// server, including a TLS one.
func directEnv(secrets map[string]string) integrations.Env {
	d := &net.Dialer{Timeout: 5 * time.Second}
	dial := d.DialContext
	return integrations.Env{ID: "t", Clock: integrations.RealClock{}, Log: slog.New(slog.DiscardHandler), Secrets: secrets,
		HTTP:    integrations.HTTPClient(dial, integrations.TLSOptions{}),
		NewHTTP: func(o integrations.TLSOptions) *http.Client { return integrations.HTTPClient(dial, o) }}
}

func typ(t *testing.T) integrations.Type {
	t.Helper()
	ty, ok := integrations.Lookup(unifi.ID)
	if !ok {
		t.Fatal("unifi is not registered")
	}
	return ty
}

func TestTestReportsCountsAndIssues(t *testing.T) {
	f := unififake.Demo(apiKey)
	srv := httptest.NewServer(f.Handler())
	defer srv.Close()
	ty := typ(t)
	cfg := integrations.Config{"url": srv.URL, "api_key": "env:X"}
	run := func(secrets map[string]string) integrations.TestResult {
		return ty.Test(context.Background(), cfg, directEnv(secrets))
	}
	res := run(map[string]string{"api_key": apiKey})
	if !res.OK || res.Version != "10.0.162" || res.Counts["sites"] != 1 || res.Counts["devices"] != 5 || res.Counts["gateways"] != 1 ||
		res.Counts["switches"] != 3 || res.Counts["accessPoints"] != 2 || res.Counts["clients"] != 37 || !strings.Contains(res.Summary, "2 device(s) report offline") {
		t.Fatalf("good key: %+v", res)
	}
	if bad := run(map[string]string{"api_key": "wrong"}); bad.OK || !strings.Contains(bad.Summary, "refused the API key") {
		t.Fatalf("wrong key: %+v", bad)
	}
	if bad := run(map[string]string{}); bad.OK || !strings.Contains(bad.Summary, "API key is empty") {
		t.Fatalf("no key: %+v", bad)
	}
	f.Deny(unififake.Prefix+"/sites", 403)
	if bad := run(map[string]string{"api_key": apiKey}); bad.OK || !strings.Contains(bad.Summary, "may not read") {
		t.Fatalf("403: %+v", bad)
	}
	f.Deny(unififake.Prefix+"/sites", 0)
	f.Deny(unififake.Prefix+"/info", 404)
	if bad := run(map[string]string{"api_key": apiKey}); bad.OK || !strings.Contains(bad.Summary, "UniFi OS console") {
		t.Fatalf("404: %+v", bad)
	}
	f.Deny(unififake.Prefix+"/info", 0)
	f.SetSites(nil)
	if bad := run(map[string]string{"api_key": apiKey}); bad.OK || !strings.Contains(bad.Summary, "no site") {
		t.Fatalf("no site: %+v", bad)
	}
}

func TestTLSPinAndTrust(t *testing.T) {
	f := unififake.Demo(apiKey)
	srv := httptest.NewTLSServer(f.Handler())
	defer srv.Close()
	sum := sha256.Sum256(srv.Certificate().Raw)
	pin := hex.EncodeToString(sum[:])
	ty := typ(t)
	cfg := func(extra integrations.Config) integrations.Config {
		c := integrations.Config{"url": srv.URL, "api_key": "env:X"}
		for k, v := range extra {
			c[k] = v
		}
		return c
	}
	env := directEnv(map[string]string{"api_key": apiKey})
	if res := ty.Test(context.Background(), cfg(nil), env); res.OK || !strings.Contains(res.Summary, "does not trust") {
		t.Fatalf("self-signed, no pin: %+v", res)
	}
	if res := ty.Test(context.Background(), cfg(integrations.Config{"tls_pin_sha256": pin}), env); !res.OK {
		t.Fatalf("right pin: %+v", res)
	}
	var parts []string
	for k := 0; k < len(pin); k += 2 {
		parts = append(parts, pin[k:k+2])
	}
	colons := strings.ToUpper(strings.Join(parts, ":"))
	if res := ty.Test(context.Background(), cfg(integrations.Config{"tls_pin_sha256": colons}), env); !res.OK {
		t.Fatalf("pin with colons: %+v", res)
	}
	wrong := strings.Repeat("ab", 32)
	if res := ty.Test(context.Background(), cfg(integrations.Config{"tls_pin_sha256": wrong}), env); res.OK || !strings.Contains(res.Summary, "does not match the pinned") {
		t.Fatalf("wrong pin: %+v", res)
	}
	if res := ty.Test(context.Background(), cfg(integrations.Config{"tls_insecure": true}), env); !res.OK {
		t.Fatalf("insecure: %+v", res)
	}
}

func TestValidate(t *testing.T) {
	ty := typ(t)
	if err := ty.Validate(integrations.Config{"tls_pin_sha256": "abcd"}); err == nil {
		t.Error("short pin accepted")
	}
	if err := ty.Validate(integrations.Config{"tls_pin_sha256": strings.Repeat("zz", 32)}); err == nil {
		t.Error("non-hex pin accepted")
	}
	if err := ty.Validate(integrations.Config{}); err != nil {
		t.Errorf("good config: %v", err)
	}
	var fields []string
	for _, f := range ty.Schema().Fields {
		fields = append(fields, f.Key)
	}
	for _, want := range []string{"url", "api_key", "tls_ca", "tls_pin_sha256", "tls_insecure"} {
		if !strings.Contains(strings.Join(fields, " "), want) {
			t.Errorf("schema has no %s: %v", want, fields)
		}
	}
	for _, f := range ty.Schema().Fields {
		if f.Key == "api_key" && (f.Type != integrations.FieldSecret || !f.Required) {
			t.Errorf("api_key %+v", f)
		}
	}
}

func TestWrongKeyAndMissingSecretAreErrorStates(t *testing.T) {
	f := unififake.Demo("another-key")
	r := newRig(t, f)
	if _, err := r.m.Create(integrations.Input{ID: "net", Type: unifi.ID, Config: r.config(nil)}, "tester"); err != nil {
		t.Fatal(err)
	}
	r.eventually("the 401", func() bool {
		v, _ := r.m.Get("net")
		return v.Health.Status == integrations.StatusDegraded && strings.Contains(v.Health.LastError, "refused the API key")
	})
	// Three intervals without a success turn the instance to error; the
	// wait is passed on the fake clock.
	r.clk.Advance(4 * time.Minute)
	if v, _ := r.m.Get("net"); v.Health.Status != integrations.StatusError {
		t.Fatalf("after three failed polls: %+v", v.Health)
	}
	cfg := r.config(nil)
	cfg["api_key"] = "env:PANOPTICON_INT_NOT_SET"
	if _, err := r.m.Create(integrations.Input{ID: "bad", Type: unifi.ID, Config: cfg}, "tester"); err != nil {
		t.Fatal(err)
	}
	v, _ := r.m.Get("bad")
	if v.Health.Status != integrations.StatusError || !strings.Contains(v.Health.Detail, "PANOPTICON_INT_NOT_SET") {
		t.Fatalf("health %+v", v.Health)
	}
	if strings.Contains(r.logs.String(), "another-key") || strings.Contains(r.logs.String(), apiKey) {
		t.Fatal("a key is in the log")
	}
}

func TestDuplicateNamesGetDistinctIDs(t *testing.T) {
	f := unififake.New(apiKey)
	f.SetSites([]unififake.Entry{unififake.SiteEntry(siteID, "Default")})
	f.SetDevices(siteID, []unififake.Entry{
		unififake.DeviceEntry(ap1ID, "AP", "U6-Lite", "10.0.0.4", "OFFLINE", []string{"accessPoint"}, "", "1", false),
		unififake.DeviceEntry(ap2ID, "AP", "U6-Lite", "10.0.0.5", "OFFLINE", []string{"accessPoint"}, "", "1", false),
	})
	r := newRig(t, f)
	r.create(nil)
	r.eventually("both", func() bool {
		n := 0
		for _, nd := range r.st.Nodes() {
			if strings.HasPrefix(nd.ID, "ap-") {
				n++
			}
		}
		return n == 2
	})
}

func TestDiscoverIsIdempotent(t *testing.T) {
	f := unififake.Demo(apiKey)
	srv := httptest.NewServer(f.Handler())
	defer srv.Close()
	inst, err := typ(t).New(integrations.Config{"url": srv.URL, "api_key": "env:X"}, directEnv(map[string]string{"api_key": apiKey}))
	if err != nil {
		t.Fatal(err)
	}
	a, err := inst.Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := inst.Discover(context.Background())
	if len(a.Nodes) != 6 || len(a.Nodes) != len(b.Nodes) {
		t.Fatalf("discover: %d then %d nodes", len(a.Nodes), len(b.Nodes))
	}
	for k := range a.Nodes {
		if a.Nodes[k].Ext != b.Nodes[k].Ext {
			t.Fatalf("node %d differs", k)
		}
	}
}

// A UniFi object is offered by the bindings picker, like any integration
// object, so it can be bound to a map element.
func TestObjectsAppearInBindingEntities(t *testing.T) {
	r := newRig(t, unififake.Demo(apiKey))
	r.create(nil)
	r.eventually("the devices", func() bool { _, ok := r.st.Node("sw-core"); return ok })

	reg := bindings.NewRegistry()
	if err := reg.Register(bindings.Integrations{M: r.m, St: r.st}); err != nil {
		t.Fatal(err)
	}
	svc := bindings.New(r.db, r.st, reg, r.clk.Now, nil)
	if err := svc.Load(); err != nil {
		t.Fatal(err)
	}
	srv := &api.Server{State: r.st, Now: r.clk.Now, Engine: r.eng, DeleteNode: r.db.DeleteNode, Map: r.mp, Integrations: r.m, Bindings: svc}
	h := srv.Handler()
	req := httptest.NewRequest("GET", "/api/bindings/entities?q=sw-core", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, `"integration:net/device/`+sw1ID+`"`) || !strings.Contains(body, `"kind":"device"`) {
		t.Fatalf("entities %d: %s", w.Code, body)
	}
}
