package proxmox_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/integrations/proxmox"
	"github.com/giovi321/panopticon/internal/integrations/proxmox/pvefake"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/topo"
)

const (
	tokenID = "panopticon@pve!monitor"
	secret  = "f3a1c2d4-0000-4aaa-bbbb-secret-value"
)

var t0 = time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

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
	m      *integrations.Manager
	fake   *pvefake.Fake
	srv    *httptest.Server
	logs   *syncWriter
	mu     sync.Mutex
	forgot []string
}

func newRig(t *testing.T, fake *pvefake.Fake) *rig {
	t.Helper()
	r := &rig{t: t, clk: integrations.NewFakeClock(t0), logs: &syncWriter{}, fake: fake}
	r.srv = httptest.NewServer(fake.Handler())
	t.Cleanup(r.srv.Close)
	r.st = state.New(r.clk.Now, 5*time.Minute)
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	r.mp, err = topo.New(db, r.st, r.clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	eng := engine.New(db, r.st, r.clk.Now, 5*time.Minute, nil)
	eng.SetDeps(r.mp, engine.DefaultSettle)
	if err := eng.Load(); err != nil {
		t.Fatal(err)
	}
	r.m = integrations.New(integrations.Options{Repo: db, State: r.st, Map: r.mp, Clock: r.clk,
		Log:     slog.New(slog.NewTextHandler(r.logs, nil)),
		Secrets: &integrations.Secrets{Getenv: func(k string) string { return map[string]string{"PANOPTICON_INT_PVE": secret}[k] }},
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
	cfg := integrations.Config{"url": r.srv.URL, "token_id": tokenID, "token": "env:PANOPTICON_INT_PVE",
		"allow_networks": []any{"127.0.0.1/32"}}
	for k, v := range extra {
		cfg[k] = v
	}
	return cfg
}

func (r *rig) create(extra integrations.Config) {
	r.t.Helper()
	if _, err := r.m.Create(integrations.Input{ID: "lab", Type: proxmox.ID, Config: r.config(extra)}, "tester"); err != nil {
		r.t.Fatal(err)
	}
}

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

// nextPoll moves the fake clock through one poll interval and waits for the
// next poll to have read the resources.
func (r *rig) nextPoll() {
	r.t.Helper()
	before := r.fake.Calls("/api2/json/cluster/resources")
	if !r.clk.WaitForWaiters(2, 5*time.Second) {
		r.t.Fatal("the instance is not waiting for its next poll")
	}
	r.clk.Advance(61 * time.Second)
	r.eventually("the next poll", func() bool { return r.fake.Calls("/api2/json/cluster/resources") > before })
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

func (r *rig) runsOn(node string) string {
	for _, l := range r.mp.Links() {
		if l.From == node && l.Type == topo.RunsOn {
			return l.To
		}
	}
	return ""
}

func demoFake() *pvefake.Fake {
	f := pvefake.Demo(tokenID, secret)
	return f
}

func TestMapsNodesGuestsAndItems(t *testing.T) {
	r := newRig(t, demoFake())
	r.create(nil)
	// The poll writes items one after the other (meta before value): wait
	// until the last values this test reads have arrived, not only the
	// first guest's. A wrong value still fails, by timing out.
	r.eventually("the guests", func() bool {
		for _, w := range [][3]string{
			{"guest-a", "pve/running", "true"}, {"guest-a", "pve/lock", "none"},
			{"ct-a", "pve/disk_pct", "9.4"},
			{"pve1", "pve/quorate", "true"}, {"pve1", "pve/storage/local-zfs/active", "true"},
		} {
			if it, ok := r.item(w[0], w[1]); !ok || it.Value != w[2] {
				return false
			}
		}
		return true
	})

	if n, ok := r.st.Node("pve1"); !ok || n.Kind != "host" || n.Address != "203.0.113.11" {
		t.Fatalf("pve1 %+v", n)
	}
	if n, _ := r.st.Node("guest-a"); n.Kind != "vm" || n.Name != "guest-a" || !strings.Contains(strings.Join(n.Tags, ","), "proxmox") {
		t.Fatalf("vm %+v", n)
	}
	if n, _ := r.st.Node("ct-a"); n.Kind != "lxc" {
		t.Fatalf("lxc %+v", n)
	}
	if got := r.runsOn("guest-a"); got != "pve1" {
		t.Fatalf("runs_on %q", got)
	}
	if got := r.runsOn("ct-a"); got != "pve2" {
		t.Fatalf("lxc runs_on %q", got)
	}
	want := map[string]string{"pve/status": "running", "pve/running": "true", "pve/cpu_pct": "5", "pve/mem_pct": "77.5", "pve/uptime": "86400", "pve/lock": "none"}
	for k, v := range want {
		if it, ok := r.item("guest-a", k); !ok || it.Value != v {
			t.Errorf("guest %s = %+v (%v), want %s", k, it, ok, v)
		}
	}
	// A qemu guest has no disk usage without the guest agent, an lxc does.
	if it, ok := r.item("guest-a", "pve/disk_pct"); !ok || it.Value != "0" {
		// The fake reports disk 0 for qemu; the item exists because maxdisk is set.
		t.Logf("qemu disk item: %+v %v", it, ok)
	}
	if it, _ := r.item("ct-a", "pve/disk_pct"); it.Value != "9.4" {
		t.Errorf("lxc disk %+v", it)
	}
	if it, _ := r.item("guest-a", "pve/cpu_pct"); it.Unit != "%" || it.Kind != state.KindNumber {
		t.Errorf("cpu meta %+v", it)
	}
	// The stopped guest has no onboot option: it is off on purpose, with no
	// usage items.
	r.eventually("the stopped guest to read off", func() bool { n, _ := r.st.Node("pve1.test"); return n.Availability == "off" })
	if st := r.st.NodeState(mustNode(r, "pve1.test")); st != "off" {
		t.Fatalf("stopped guest state %q", st)
	}
	if it, _ := r.item("pve1.test", "pve/running"); it.Value != "false" {
		t.Errorf("running %+v", it)
	}
	if n, _ := r.st.Node("guest-a"); n.Availability != "online" {
		t.Fatalf("running guest availability %q", n.Availability)
	}
	// Storage and quorum are items of the PVE node.
	if it, _ := r.item("pve1", "pve/storage/local-zfs/used_pct"); it.Value != "45.8" {
		t.Errorf("storage %+v", it)
	}
	if it, _ := r.item("pve1", "pve/storage/local-zfs/active"); it.Value != "true" {
		t.Errorf("storage active %+v", it)
	}
	if it, _ := r.item("pve1", "pve/quorate"); it.Value != "true" {
		t.Errorf("quorate %+v", it)
	}
	if strings.Contains(r.logs.String(), secret) {
		t.Fatal("the token secret is in the log")
	}
}

func TestTemplatesAreSkippedAndUnknownGuestsReportNothing(t *testing.T) {
	f := demoFake()
	res := []pvefake.Entry{
		pvefake.NodeEntry("pve1", "online", 0.1, 8, 32),
		pvefake.QemuEntry(900, "debian-template", "pve1", "stopped", 0, 0, 2),
		pvefake.NodeEntry("pve3", "offline", 0, 0, 0),
		pvefake.LXCEntry(202, "build-lxc", "pve3", "unknown", 0, 0, 2),
	}
	res[1]["template"] = 1
	f.SetResources(res)
	r := newRig(t, f)
	r.create(nil)
	r.eventually("the lxc node", func() bool { _, ok := r.st.Node("build-lxc"); return ok })
	if _, ok := r.st.Node("debian-template"); ok {
		t.Fatal("a template became a node")
	}
	if items := r.st.Items("build-lxc"); len(items) != 0 {
		t.Fatalf("a guest on an offline node has items: %+v", items)
	}
	if n, _ := r.st.Node("build-lxc"); n.Availability == "offline" {
		t.Fatal("a guest on an offline node was declared offline")
	}
	r.eventually("pve3 offline", func() bool { n, _ := r.st.Node("pve3"); return n.Availability == "offline" })
}

func TestIDsWithCollisions(t *testing.T) {
	f := demoFake()
	res := []pvefake.Entry{
		pvefake.NodeEntry("pve1", "online", 0.1, 8, 32),
		pvefake.NodeEntry("pve2", "online", 0.1, 8, 32),
		pvefake.QemuEntry(102, "test", "pve1", "running", 0.1, 1, 2),
		pvefake.QemuEntry(103, "test", "pve2", "running", 0.1, 1, 2),
		pvefake.QemuEntry(104, "dup", "pve2", "running", 0.1, 1, 2),
		pvefake.QemuEntry(105, "dup", "pve2", "running", 0.1, 1, 2),
		pvefake.LXCEntry(106, "pve2", "pve2", "running", 0.1, 1, 2),
		pvefake.QemuEntry(107, "Web Server", "pve1", "running", 0.1, 1, 2),
	}
	f.SetResources(res)
	r := newRig(t, f)
	r.create(nil)
	r.eventually("the guests", func() bool { _, ok := r.st.Node("web-server"); return ok })
	for _, id := range []string{"pve1.test", "pve2.test", "pve2.dup", "pve2.pve2"} {
		if _, ok := r.st.Node(id); !ok {
			t.Errorf("no node %q", id)
		}
	}
	nodes := r.st.Nodes()
	hashed := 0
	for _, n := range nodes {
		if strings.HasPrefix(n.ID, "pve2.dup-") {
			hashed++
		}
	}
	if hashed != 1 {
		t.Errorf("want one hash-suffixed dup id, got %d in %v", hashed, ids(nodes))
	}
	// The PVE node keeps its own name; the lxc that shares it does not take it.
	if n, _ := r.st.Node("pve2"); n.Kind != "host" {
		t.Errorf("pve2 %+v", n)
	}
	if n, _ := r.st.Node("pve1.test"); n.Name != "test" {
		t.Errorf("name %+v", n)
	}
}

func ids(ns []state.Node) []string {
	var out []string
	for _, n := range ns {
		out = append(out, n.ID)
	}
	return out
}

func TestMigrationMovesRunsOn(t *testing.T) {
	r := newRig(t, demoFake())
	r.create(nil)
	r.eventually("the guests", func() bool { _, ok := r.item("guest-b", "pve/running"); return ok })
	if got := r.runsOn("guest-b"); got != "pve1" {
		t.Fatalf("runs_on %q", got)
	}
	r.fake.Update("qemu/101", pvefake.Entry{"node": "pve2"})
	r.nextPoll()
	r.eventually("the link to follow", func() bool { return r.runsOn("guest-b") == "pve2" })
	// It is still one node with its history.
	if _, ok := r.st.Node("guest-b"); !ok {
		t.Fatal("the guest lost its node")
	}
}

func TestOfflineNodeHoldsBackGoneThenForgets(t *testing.T) {
	r := newRig(t, demoFake())
	r.create(nil)
	r.eventually("the guests", func() bool { _, ok := r.item("guest-b", "pve/running"); return ok })

	// A guest leaves the list while pve3 is offline: the list may be
	// incomplete, so nothing is gone.
	res := []pvefake.Entry{
		pvefake.NodeEntry("pve1", "online", 0.1, 8, 32),
		pvefake.NodeEntry("pve2", "online", 0.1, 8, 32),
		pvefake.NodeEntry("pve3", "offline", 0, 0, 0),
		pvefake.QemuEntry(100, "guest-a", "pve1", "running", 0.05, 3, 4),
	}
	r.fake.SetResources(res)
	r.nextPoll()
	v, _ := r.m.Get("lab")
	if v.Health.Status != integrations.StatusDegraded || !strings.Contains(v.Health.Detail, "pve3") {
		t.Fatalf("health %+v", v.Health)
	}
	for _, o := range r.m.Objects() {
		if o.Ext == "qemu/101" && o.State != integrations.BindActive {
			t.Fatalf("gone while a node is offline: %+v", o.Binding)
		}
	}

	// pve3 answers again: the list is complete and the missing guests are gone.
	res[2] = pvefake.NodeEntry("pve3", "online", 0.1, 8, 32)
	r.fake.SetResources(res)
	r.nextPoll()
	r.eventually("gone", func() bool {
		for _, o := range r.m.Objects() {
			if o.Ext == "qemu/101" {
				return o.State == integrations.BindGone
			}
		}
		return false
	})
	// Seven days later the node is forgotten; one day before it is not.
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
		if id == "guest-b" {
			found = true
		}
	}
	if !found {
		t.Fatalf("not forgotten after 7 days: %v", r.forgot)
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
	ty, ok := integrations.Lookup(proxmox.ID)
	if !ok {
		t.Fatal("proxmox is not registered")
	}
	return ty
}

func TestTestReportsPermissionIssues(t *testing.T) {
	f := demoFake()
	srv := httptest.NewServer(f.Handler())
	defer srv.Close()
	ty := typ(t)
	cfg := integrations.Config{"url": srv.URL, "token_id": tokenID, "token": "env:X"}
	run := func(secrets map[string]string) integrations.TestResult {
		return ty.Test(context.Background(), cfg, directEnv(secrets))
	}

	res := run(map[string]string{"token": secret})
	if !res.OK || res.Counts["nodes"] != 3 || res.Counts["vms"] != 4 || res.Counts["containers"] != 3 || res.Version != "8.3.2" {
		t.Fatalf("good token: %+v", res)
	}
	if bad := run(map[string]string{"token": "wrong"}); bad.OK || !strings.Contains(bad.Summary, "refused the API token") {
		t.Fatalf("wrong secret: %+v", bad)
	}
	f.Deny("/api2/json/cluster/resources", 403)
	if bad := run(map[string]string{"token": secret}); bad.OK || !strings.Contains(bad.Summary, "PVEAuditor") || !strings.Contains(bad.Summary, "/api2/json/cluster/resources") {
		t.Fatalf("403: %+v", bad)
	}
	f.Deny("/api2/json/cluster/resources", 0)
	f.SetResources(nil)
	if bad := run(map[string]string{"token": secret}); bad.OK || !strings.Contains(bad.Summary, "sees no nodes") || !strings.Contains(bad.Summary, "privilege separation") {
		t.Fatalf("empty list: %+v", bad)
	}
}

func TestTLSPinAndTrust(t *testing.T) {
	f := demoFake()
	srv := httptest.NewTLSServer(f.Handler())
	defer srv.Close()
	sum := sha256.Sum256(srv.Certificate().Raw)
	pin := hex.EncodeToString(sum[:])
	ty := typ(t)
	cfg := func(extra integrations.Config) integrations.Config {
		c := integrations.Config{"url": srv.URL, "token_id": tokenID, "token": "env:X"}
		for k, v := range extra {
			c[k] = v
		}
		return c
	}
	env := directEnv(map[string]string{"token": secret})

	if res := ty.Test(context.Background(), cfg(nil), env); res.OK || !strings.Contains(res.Summary, "does not trust") {
		t.Fatalf("self-signed, no pin: %+v", res)
	}
	if res := ty.Test(context.Background(), cfg(integrations.Config{"tls_pin_sha256": pin}), env); !res.OK {
		t.Fatalf("right pin: %+v", res)
	}
	colons := strings.ToUpper(strings.Join(splitN(pin, 2), ":"))
	if res := ty.Test(context.Background(), cfg(integrations.Config{"tls_pin_sha256": colons}), env); !res.OK {
		t.Fatalf("pin with colons: %+v", res)
	}
	wrong := strings.Repeat("ab", 32)
	if res := ty.Test(context.Background(), cfg(integrations.Config{"tls_pin_sha256": wrong}), env); res.OK || !strings.Contains(res.Summary, "pinned") {
		t.Fatalf("wrong pin: %+v", res)
	}
	if res := ty.Test(context.Background(), cfg(integrations.Config{"tls_insecure": true}), env); !res.OK {
		t.Fatalf("insecure: %+v", res)
	}
}

func splitN(s string, n int) []string {
	var out []string
	for len(s) > 0 {
		k := min(n, len(s))
		out = append(out, s[:k])
		s = s[k:]
	}
	return out
}

func TestValidate(t *testing.T) {
	ty := typ(t)
	for name, c := range map[string]integrations.Config{
		"token id without realm": {"token_id": "panopticon!monitor"},
		"token id without name":  {"token_id": "panopticon@pve"},
		"pin too short":          {"token_id": tokenID, "tls_pin_sha256": "abcd"},
	} {
		if err := ty.Validate(c); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := ty.Validate(integrations.Config{"token_id": tokenID}); err != nil {
		t.Errorf("good config: %v", err)
	}
}

func TestDiscoverIsIdempotent(t *testing.T) {
	f := demoFake()
	srv := httptest.NewServer(f.Handler())
	defer srv.Close()
	ty := typ(t)
	cfg := integrations.Config{"url": srv.URL, "token_id": tokenID, "token": "env:X"}
	inst, err := ty.New(cfg, directEnv(map[string]string{"token": secret}))
	if err != nil {
		t.Fatal(err)
	}
	a, err := inst.Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := inst.Discover(context.Background())
	if len(a.Nodes) != 10 || len(a.Nodes) != len(b.Nodes) {
		t.Fatalf("discover: %d then %d nodes", len(a.Nodes), len(b.Nodes))
	}
	for k := range a.Nodes {
		if a.Nodes[k].Ext != b.Nodes[k].Ext || a.Nodes[k].NodeID != b.Nodes[k].NodeID {
			t.Fatalf("node %d differs: %+v vs %+v", k, a.Nodes[k], b.Nodes[k])
		}
	}
}

func TestMissingSecretIsAnErrorState(t *testing.T) {
	f := demoFake()
	r := newRig(t, f)
	cfg := r.config(nil)
	cfg["token"] = "env:PANOPTICON_INT_NOT_SET"
	if _, err := r.m.Create(integrations.Input{ID: "bad", Type: proxmox.ID, Config: cfg}, "tester"); err != nil {
		t.Fatal(err)
	}
	v, _ := r.m.Get("bad")
	if v.Health.Status != integrations.StatusError || !strings.Contains(v.Health.Detail, "PANOPTICON_INT_NOT_SET") {
		t.Fatalf("health %+v", v.Health)
	}
}

func mustNode(r *rig, id string) state.Node {
	n, ok := r.st.Node(id)
	if !ok {
		r.t.Fatalf("no node %q", id)
	}
	return n
}

// stoppedFake is one PVE node with a running guest and a stopped one.
func stoppedFake(extra ...pvefake.Entry) *pvefake.Fake {
	f := pvefake.New(tokenID, secret)
	f.SetResources(append([]pvefake.Entry{
		pvefake.NodeEntry("pve1", "online", 0.1, 8, 32),
		pvefake.QemuEntry(100, "web", "pve1", "running", 0.1, 1, 2),
		pvefake.QemuEntry(999, "debian-template", "pve1", "stopped", 0, 0, 2),
	}, extra...))
	return f
}

// machineRuleOpen runs the seeded "Machine unreachable" rule against the
// rig's state through the fake clock, past the rule's for, and lists the
// roots of the issues it has open.
func machineRuleOpen(t *testing.T, r *rig, eng *engine.Engine) map[string]bool {
	t.Helper()
	rules, err := eng.Rules()
	if err != nil {
		t.Fatal(err)
	}
	var forD time.Duration
	for _, ru := range rules {
		if ru.Name == "Machine unreachable" {
			forD, _ = time.ParseDuration(ru.RaiseFor)
		}
	}
	if forD == 0 {
		t.Fatal("no Machine unreachable rule")
	}
	// Step through the rule's for and the settle window in poll-sized steps
	// and evaluate after each.
	for end := r.clk.Now().Add(forD + engine.DefaultSettle + 2*time.Minute); r.clk.Now().Before(end); {
		r.nextPoll()
		eng.Evaluate()
	}
	ps, err := eng.Issues(false)
	if err != nil {
		t.Fatal(err)
	}
	open := map[string]bool{}
	for _, p := range ps {
		open[p.Root] = true
	}
	return open
}

func newEngineFor(t *testing.T, r *rig) *engine.Engine {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "e.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	eng := engine.New(db, r.st, r.clk.Now, 5*time.Minute, nil)
	eng.SetDeps(r.mp, engine.DefaultSettle)
	if err := eng.Load(); err != nil {
		t.Fatal(err)
	}
	return eng
}

func TestStoppedGuestWithoutOnbootIsOffAndOpensNothing(t *testing.T) {
	for name, cfg := range map[string]pvefake.Entry{"unset": nil, "zero": {"onboot": 0}} {
		t.Run(name, func(t *testing.T) {
			f := stoppedFake()
			f.SetConfig("qemu", 999, cfg)
			r := newRig(t, f)
			eng := newEngineFor(t, r)
			r.create(nil)
			r.eventually("the guest", func() bool { n, _ := r.st.Node("debian-template"); return n.Availability != "" })
			if n, _ := r.st.Node("debian-template"); n.Availability != "off" {
				t.Fatalf("availability %q", n.Availability)
			}
			if got := machineRuleOpen(t, r, eng); len(got) != 0 {
				t.Fatalf("issues for a guest that is off on purpose: %v", got)
			}
			if n := mustNode(r, "debian-template"); r.st.NodeState(n) != "off" {
				t.Fatalf("state %q", r.st.NodeState(n))
			}
		})
	}
}

func TestStoppedGuestWithOnbootIsDownAndOpensTheIssue(t *testing.T) {
	f := stoppedFake()
	f.SetConfig("qemu", 999, pvefake.Entry{"onboot": 1})
	r := newRig(t, f)
	eng := newEngineFor(t, r)
	r.create(nil)
	r.eventually("the guest", func() bool { n, _ := r.st.Node("debian-template"); return n.Availability != "" })
	if n, _ := r.st.Node("debian-template"); n.Availability != "offline" {
		t.Fatalf("availability %q", n.Availability)
	}
	if got := machineRuleOpen(t, r, eng); !got["debian-template"] {
		t.Fatalf("no issue for a stopped guest that starts on boot: %v", got)
	}
}

func TestOffClearsAnOpenIssue(t *testing.T) {
	f := stoppedFake()
	f.SetConfig("qemu", 999, pvefake.Entry{"onboot": 1})
	r := newRig(t, f)
	eng := newEngineFor(t, r)
	r.create(nil)
	r.eventually("the guest", func() bool { n, _ := r.st.Node("debian-template"); return n.Availability == "offline" })
	if got := machineRuleOpen(t, r, eng); !got["debian-template"] {
		t.Fatalf("not open: %v", got)
	}
	// onboot is switched off; the config is read again after 10 minutes.
	f.SetConfig("qemu", 999, pvefake.Entry{"onboot": 0})
	r.clk.Advance(10 * time.Minute)
	if got := machineRuleOpen(t, r, eng); got["debian-template"] {
		t.Fatalf("still open after the guest went off: %v", got)
	}
}

func TestOnbootIsReadAgainOnlyAfterTenMinutes(t *testing.T) {
	f := stoppedFake()
	f.SetConfig("qemu", 999, pvefake.Entry{"onboot": 1})
	r := newRig(t, f)
	r.create(nil)
	path := pvefake.ConfigPath("pve1", "qemu", 999)
	r.eventually("the first read", func() bool { return f.Calls(path) == 1 })
	// Polls every minute for 8 minutes: no second read.
	for i := 0; i < 8; i++ {
		r.nextPoll()
	}
	if got := f.Calls(path); got != 1 {
		t.Fatalf("read %d times within 10 minutes", got)
	}
	f.SetConfig("qemu", 999, pvefake.Entry{"onboot": 0})
	if n, _ := r.st.Node("debian-template"); n.Availability != "offline" {
		t.Fatalf("changed before the re-read: %q", n.Availability)
	}
	for i := 0; i < 3; i++ {
		r.nextPoll()
	}
	r.eventually("the re-read", func() bool { return f.Calls(path) == 2 })
	r.eventually("off after the re-read", func() bool { n, _ := r.st.Node("debian-template"); return n.Availability == "off" })
}

func TestOnbootReadFailureKeepsTheLastValue(t *testing.T) {
	f := stoppedFake()
	f.SetConfig("qemu", 999, pvefake.Entry{"onboot": 0})
	r := newRig(t, f)
	r.create(nil)
	r.eventually("off", func() bool { n, _ := r.st.Node("debian-template"); return n.Availability == "off" })
	path := pvefake.ConfigPath("pve1", "qemu", 999)
	f.Deny(path, 403)
	for i := 0; i < 12; i++ {
		r.nextPoll()
	}
	if f.Calls(path) < 2 {
		t.Fatalf("no second read, %d calls", f.Calls(path))
	}
	if n, _ := r.st.Node("debian-template"); n.Availability != "off" {
		t.Fatalf("the last value was lost: %q", n.Availability)
	}
}

func TestOnbootReadFailureWithNoValueIsDownAndLoggedOnce(t *testing.T) {
	f := stoppedFake()
	path := pvefake.ConfigPath("pve1", "qemu", 999)
	f.Deny(path, 403)
	r := newRig(t, f)
	r.create(nil)
	r.eventually("down", func() bool { n, _ := r.st.Node("debian-template"); return n.Availability == "offline" })
	for i := 0; i < 25; i++ {
		r.nextPoll()
	}
	if f.Calls(path) < 3 {
		t.Fatalf("read %d times", f.Calls(path))
	}
	if n, _ := r.st.Node("debian-template"); n.Availability != "offline" {
		t.Fatalf("availability %q", n.Availability)
	}
	if c := strings.Count(r.logs.String(), "guest config not read"); c != 1 {
		t.Fatalf("logged %d times:\n%s", c, r.logs.String())
	}
}

func TestIgnoreGuests(t *testing.T) {
	f := stoppedFake(
		pvefake.LXCEntry(200, "dns", "pve1", "running", 0.1, 1, 2),
		pvefake.QemuEntry(310, "scratch", "pve1", "running", 0.1, 1, 2),
		pvefake.QemuEntry(501, "keep", "pve1", "running", 0.1, 1, 2),
	)
	r := newRig(t, f)
	r.create(integrations.Config{"ignore_guests": []any{"debian-*", "dns", "31?"}})
	r.eventually("the kept guests", func() bool { _, ok := r.st.Node("keep"); _, ok2 := r.st.Node("web"); return ok && ok2 })
	for _, id := range []string{"debian-template", "dns", "scratch"} {
		if _, ok := r.st.Node(id); ok {
			t.Errorf("ignored guest %q has a node", id)
		}
		if items := r.st.Items(id); len(items) != 0 {
			t.Errorf("ignored guest %q has items", id)
		}
	}
	for _, o := range r.m.Objects() {
		if o.Ext == "qemu/999" || o.Ext == "lxc/200" || o.Ext == "qemu/310" {
			t.Errorf("ignored guest %s is an object: %+v", o.Ext, o.Binding)
		}
	}
	if f.Calls(pvefake.ConfigPath("pve1", "qemu", 999)) != 0 {
		t.Error("the config of an ignored guest was read")
	}
}

func TestIgnoreByVMIDGlob(t *testing.T) {
	f := stoppedFake(pvefake.QemuEntry(901, "x", "pve1", "running", 0.1, 1, 2), pvefake.QemuEntry(100, "web2", "pve1", "running", 0.1, 1, 2))
	r := newRig(t, f)
	r.create(integrations.Config{"ignore_guests": []any{"9*"}})
	r.eventually("web", func() bool { _, ok := r.st.Node("web"); return ok })
	for _, id := range []string{"debian-template", "x"} {
		if _, ok := r.st.Node(id); ok {
			t.Errorf("guest %q with a vmid matching 9* has a node", id)
		}
	}
}

func TestKnownGuestThatBecomesIgnoredIsGone(t *testing.T) {
	f := stoppedFake()
	r := newRig(t, f)
	r.create(nil)
	r.eventually("the guest", func() bool { _, ok := r.st.Node("debian-template"); return ok })
	cfg := r.config(integrations.Config{"ignore_guests": []any{"debian-template"}})
	if _, err := r.m.Update("lab", integrations.Patch{Config: cfg}, "tester"); err != nil {
		t.Fatal(err)
	}
	r.eventually("gone", func() bool {
		for _, o := range r.m.Objects() {
			if o.Ext == "qemu/999" {
				return o.State == integrations.BindGone
			}
		}
		return false
	})
}

func TestValidateIgnorePattern(t *testing.T) {
	ty := typ(t)
	if err := ty.Validate(integrations.Config{"token_id": tokenID, "ignore_guests": []any{"[bad"}}); err == nil {
		t.Error("an invalid pattern was accepted")
	}
	if err := ty.Validate(integrations.Config{"token_id": tokenID, "ignore_guests": []any{"debian-*", "9*"}}); err != nil {
		t.Errorf("good patterns: %v", err)
	}
	var found bool
	for _, f := range ty.Schema().Fields {
		if f.Key == "ignore_guests" && f.Type == integrations.FieldList {
			found = true
		}
	}
	if !found {
		t.Error("ignore_guests is not in the schema")
	}
}

func TestRunningGuestConfigRead(t *testing.T) {
	f := stoppedFake()
	f.SetConfig("qemu", 100, pvefake.Entry{"scsi0": "local-zfs:vm-100-disk-0,size=32G", "hostpci0": "0000:01:00.0,pcie=1"})
	r := newRig(t, f)
	r.create(nil)
	path := pvefake.ConfigPath("pve1", "qemu", 100)
	r.eventually("the first read", func() bool { return f.Calls(path) == 1 })
	r.eventually("the disks item", func() bool {
		it, ok := r.item("web", "pve/guest_disks")
		return ok && it.Value == "1" && len(it.Attributes) > 0
	})
	it, _ := r.item("web", "pve/guest_disks")
	if it.Value != "1" || it.Name != "Proxmox disks" {
		t.Fatalf("item %+v", it)
	}
	var g struct {
		VMID    int    `json:"vmid"`
		Type    string `json:"type"`
		PVENode string `json:"pveNode"`
		Disks   []struct {
			Bus    string `json:"bus"`
			Volume string `json:"volume"`
		} `json:"disks"`
		HostPCI []string `json:"hostpci"`
	}
	if err := json.Unmarshal(it.Attributes, &g); err != nil {
		t.Fatalf("attributes %s: %v", it.Attributes, err)
	}
	if g.VMID != 100 || g.Type != "qemu" || g.PVENode != "pve1" || len(g.Disks) != 1 ||
		g.Disks[0].Bus != "scsi0" || g.Disks[0].Volume != "local-zfs:vm-100-disk-0" || len(g.HostPCI) != 1 {
		t.Fatalf("attributes %s", it.Attributes)
	}
	for i := 0; i < 8; i++ {
		r.nextPoll()
	}
	if got := f.Calls(path); got != 1 {
		t.Fatalf("read %d times within 10 minutes", got)
	}
	f.SetConfig("qemu", 100, pvefake.Entry{"scsi0": "local-zfs:vm-100-disk-0,size=32G", "scsi1": "local-zfs:vm-100-disk-1,size=8G"})
	for i := 0; i < 3; i++ {
		r.nextPoll()
	}
	r.eventually("the re-read", func() bool { return f.Calls(path) == 2 })
	r.eventually("two disks", func() bool { it, _ := r.item("web", "pve/guest_disks"); return it.Value == "2" })
}
