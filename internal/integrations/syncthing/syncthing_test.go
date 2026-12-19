package syncthing_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"errors"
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
	"github.com/giovi321/panopticon/internal/integrations/syncthing"
	"github.com/giovi321/panopticon/internal/integrations/syncthing/syncthingfake"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/topo"
)

const (
	apiKey = "0123456789abcdef-secret-key-value"
	selfID = "AAAAAAA-BBBBBBB-CCCCCCC-DDDDDDD-EEEEEEE-FFFFFFF-GGGGGGG-HHHHHHH"
	peer1  = "1111111-2222222-3333333-4444444-5555555-6666666-7777777-8888888"
	peer2  = "9999999-8888888-7777777-6666666-5555555-4444444-3333333-2222222"
	node   = "syncthing-host1"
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

// demo is a daemon with three folders (one receiving normally, one that
// never received a file, one in error) and two peers (one down).
func demo() *syncthingfake.Fake {
	f := syncthingfake.New(apiKey, selfID)
	f.SetDevices([]syncthingfake.Device{{ID: selfID, Name: "host1"}, {ID: peer1, Name: "Laptop One"}, {ID: peer2, Name: "Phone"}})
	f.SetFolders([]syncthingfake.Folder{
		{ID: "docs", Label: "Documents", Devices: []string{selfID, peer1}},
		{ID: "inbox", Label: "Inbox", Devices: []string{selfID, peer1}},
		{ID: "photos", Label: "Photos", Devices: []string{selfID, peer2}},
	})
	f.SetStatus("docs", syncthingfake.FolderStatus{State: "idle", NeedFiles: 2, NeedBytes: 2048})
	f.SetStatus("inbox", syncthingfake.FolderStatus{State: "idle"})
	f.SetStatus("photos", syncthingfake.FolderStatus{State: "error", Errors: 1})
	f.SetFolderErrors("photos", []string{"IMG_1.jpg", "IMG_2.jpg", "IMG_3.jpg"})
	f.SetLastScan("docs", t0.Add(-10*time.Minute))
	f.SetLastScan("inbox", t0.Add(-3*time.Minute))
	f.SetLastScan("photos", t0.Add(-1*time.Hour))
	f.SetLastFile("docs", syncthingfake.LastFile{At: t0.Add(-90 * time.Second), Filename: "a.txt"})
	// inbox never received a file: its lastFile.at is the zero time.
	f.SetLastFile("photos", syncthingfake.LastFile{At: t0.Add(-26 * time.Hour), Filename: "old.jpg"})
	f.SetPeer(peer1, true, t0.Add(-5*time.Second), 87.46)
	f.SetPeer(peer2, false, t0.Add(-2*time.Hour), 100)
	f.SetErrors([]string{"one", "two"})
	return f
}

type rig struct {
	t    *testing.T
	clk  *integrations.FakeClock
	st   *state.State
	mp   *topo.Map
	m    *integrations.Manager
	fake *syncthingfake.Fake
	srv  *httptest.Server
	logs *syncWriter
}

func newRig(t *testing.T, fake *syncthingfake.Fake) *rig {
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
		Secrets: &integrations.Secrets{Getenv: func(k string) string { return map[string]string{"PANOPTICON_INT_SYNCTHING_KEY": apiKey}[k] }},
		Jitter:  func(time.Duration) time.Duration { return 0 },
		Forget:  func(string) error { return nil }})
	ctx, cancel := context.WithCancel(context.Background())
	if err := r.m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); r.m.Wait() })
	return r
}

func (r *rig) create(extra integrations.Config) {
	r.t.Helper()
	cfg := integrations.Config{"url": r.srv.URL, "api_key": "env:PANOPTICON_INT_SYNCTHING_KEY", "allow_networks": []any{"127.0.0.1/32"}}
	for k, v := range extra {
		cfg[k] = v
	}
	if _, err := r.m.Create(integrations.Input{ID: "sync", Type: syncthing.ID, Config: cfg}, "tester"); err != nil {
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

func (r *rig) item(n, key string) (state.Item, bool) {
	for _, it := range r.st.Items(n) {
		if it.Key == key {
			return it, true
		}
	}
	return state.Item{}, false
}

func (r *rig) itemIs(n, key, want string) func() bool {
	return func() bool { it, ok := r.item(n, key); return ok && it.Value == want }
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

func (r *rig) daemonNode() string {
	for _, n := range r.st.Nodes() {
		if n.Kind == "service" && strings.HasPrefix(n.Name, "Syncthing ") {
			return n.ID
		}
	}
	return ""
}

func TestMapsFoldersAndPeersToItems(t *testing.T) {
	f := demo()
	r := newRig(t, f)
	// The host node the daemon runs on.
	if _, err := r.mp.CreateNode(topo.NodeInput{ID: "host1", Name: "host1", Kind: "host"}); err != nil {
		t.Fatal(err)
	}
	r.create(integrations.Config{"host_node": "host1"})
	r.eventually("the daemon", func() bool { return r.daemonNode() != "" })
	n := r.daemonNode()
	r.eventually("items", r.all(
		r.itemIs(n, "syncthing/folder/docs/state", "idle"),
		r.itemIs(n, "syncthing/folder/docs/need_files", "2"),
		r.itemIs(n, "syncthing/folder/docs/need_bytes", "2048"),
		r.itemIs(n, "syncthing/folder/docs/error", "false"),
		r.itemIs(n, "syncthing/folder/docs/errors", "0"),
		r.itemIs(n, "syncthing/folder/docs/paused", "false"),
		r.itemIs(n, "syncthing/folder/docs/last_scan_age", "600"),
		r.itemIs(n, "syncthing/folder/docs/last_file_age", "90"),
		r.itemIs(n, "syncthing/peer/laptop-one/connected", "true"),
		r.itemIs(n, "syncthing/peer/laptop-one/last_seen_age", "5"),
		r.itemIs(n, "syncthing/peer/laptop-one/completion", "87.5"),
		r.itemIs(n, "syncthing/peer/laptop-one/paused", "false"),
		r.itemIs(n, "syncthing/system/errors", "2"),
		r.itemIs(n, "syncthing/system/version", "v1.27.12"),
		r.itemIs(n, "syncthing/system/uptime", "3600")))
	nd, _ := r.st.Node(n)
	if nd.Name != "Syncthing 127.0.0.1" || nd.Kind != "service" {
		t.Fatalf("daemon node %+v", nd)
	}
	// Folders and peers are items, not nodes: the host, the daemon and the
	// instance's own health node.
	if got := len(r.st.Nodes()); got != 3 {
		t.Errorf("%d nodes, want 3: %+v", got, r.st.Nodes())
	}
	// The daemon runs on the host node.
	runs := false
	for _, l := range r.mp.Links() {
		if l.From == n && l.To == "host1" && l.Type == topo.RunsOn {
			runs = true
		}
	}
	if !runs {
		t.Error("no runs_on link to the host node")
	}
	// Availability follows the health endpoint.
	r.eventually("up", func() bool { x, _ := r.st.Node(n); return x.Availability == "online" })
	// The device's own ID is never a peer.
	for _, it := range r.st.Items(n) {
		if strings.Contains(it.Key, "peer/host1") {
			t.Errorf("own device as peer: %s", it.Key)
		}
	}
	if it, _ := r.item(n, "syncthing/folder/docs/last_file_age"); it.Unit != "s" || it.Kind != state.KindNumber {
		t.Errorf("age meta %+v", it)
	}
	if strings.Contains(r.logs.String(), apiKey) {
		t.Fatal("the API key is in the log")
	}
	if f.NonGET() != 0 {
		t.Fatalf("%d requests other than GET", f.NonGET())
	}
}

func TestNeverReceivedFolderWritesNoLastFileAge(t *testing.T) {
	r := newRig(t, demo())
	r.create(nil)
	r.eventually("the inbox folder", r.itemIs(r.waitNode(), "syncthing/folder/inbox/state", "idle"))
	n := r.daemonNode()
	if _, ok := r.item(n, "syncthing/folder/inbox/last_file_age"); ok {
		t.Error("a folder that never received a file has a last_file_age")
	}
	if _, ok := r.item(n, "syncthing/folder/inbox/last_scan_age"); !ok {
		t.Error("the scan age is missing")
	}
}

func (r *rig) waitNode() string {
	r.eventually("the daemon node", func() bool { return r.daemonNode() != "" })
	return r.daemonNode()
}

func TestErrorFolder(t *testing.T) {
	r := newRig(t, demo())
	r.create(nil)
	n := r.waitNode()
	r.eventually("the error folder", r.all(
		r.itemIs(n, "syncthing/folder/photos/state", "error"),
		r.itemIs(n, "syncthing/folder/photos/error", "true"),
		// errors from /db/status (1) and /folder/errors (3): the larger count.
		r.itemIs(n, "syncthing/folder/photos/errors", "3"),
		r.itemIs(n, "syncthing/folder/photos/last_file_age", "93600")))
}

func TestErrorsWithIdleStateStillRaiseTheErrorFlag(t *testing.T) {
	f := demo()
	f.SetStatus("docs", syncthingfake.FolderStatus{State: "idle", PullErrors: 2})
	r := newRig(t, f)
	r.create(nil)
	n := r.waitNode()
	r.eventually("pull errors", r.all(r.itemIs(n, "syncthing/folder/docs/error", "true"), r.itemIs(n, "syncthing/folder/docs/errors", "2")))
}

func TestDisconnectedPeer(t *testing.T) {
	f := demo()
	r := newRig(t, f)
	r.create(nil)
	n := r.waitNode()
	r.eventually("the phone", r.all(
		r.itemIs(n, "syncthing/peer/phone/connected", "false"),
		r.itemIs(n, "syncthing/peer/phone/last_seen_age", "7200")))
	// Completion of a peer that is not connected is not asked for.
	if _, ok := r.item(n, "syncthing/peer/phone/completion"); ok {
		t.Error("a disconnected peer has a completion item")
	}
	if f.Calls("/rest/db/completion") != 1 {
		t.Errorf("%d completion requests, want 1 (the connected peer)", f.Calls("/rest/db/completion"))
	}
}

func TestHealthDownMarksTheDaemonOffline(t *testing.T) {
	f := demo()
	r := newRig(t, f)
	r.create(nil)
	n := r.waitNode()
	r.eventually("online", func() bool { x, _ := r.st.Node(n); return x.Availability == "online" })
	f.SetHealth("starting")
	if !r.clk.WaitForWaiters(2, 5*time.Second) {
		t.Fatal("the instance is not waiting for its next poll")
	}
	r.clk.Advance(61 * time.Second)
	r.eventually("offline", func() bool { x, _ := r.st.Node(n); return x.Availability == "offline" })
}

func TestFailedFolderListHoldsBackItemsButNotTheDaemon(t *testing.T) {
	f := demo()
	f.Deny("/rest/config/folders", 500)
	r := newRig(t, f)
	r.create(nil)
	n := r.waitNode()
	r.eventually("degraded", func() bool {
		v, _ := r.m.Get("sync")
		return v.Health.Status == integrations.StatusDegraded && strings.Contains(v.Health.Detail, "folders")
	})
	if _, ok := r.item(n, "syncthing/folder/docs/state"); ok {
		t.Error("folder items written without a folder list")
	}
	r.eventually("uptime", r.itemIs(n, "syncthing/system/uptime", "3600"))
}

func typ(t *testing.T) integrations.Type {
	t.Helper()
	ty, ok := integrations.Lookup(syncthing.ID)
	if !ok {
		t.Fatal("syncthing is not registered")
	}
	return ty
}

func directEnv(secrets map[string]string) integrations.Env {
	d := &net.Dialer{Timeout: 5 * time.Second}
	return integrations.Env{ID: "t", Clock: integrations.RealClock{}, Log: slog.New(slog.DiscardHandler), Secrets: secrets,
		HTTP: integrations.HTTPClient(d.DialContext, integrations.TLSOptions{})}
}

func TestTestReportsCounts(t *testing.T) {
	srv := httptest.NewServer(demo().Handler())
	defer srv.Close()
	cfg := integrations.Config{"url": srv.URL, "api_key": "env:X"}
	res := typ(t).Test(context.Background(), cfg, directEnv(map[string]string{"api_key": apiKey}))
	if !res.OK || res.Version != "v1.27.12" || res.Counts["folders"] != 3 || res.Counts["peers"] != 2 ||
		!strings.Contains(res.Summary, "3 folder(s) and 2 peer(s)") {
		t.Fatalf("good key: %+v", res)
	}
}

func TestAuthFailureNamesTheKeyAndNeverLeaksIt(t *testing.T) {
	srv := httptest.NewServer(demo().Handler())
	defer srv.Close()
	cfg := integrations.Config{"url": srv.URL, "api_key": "env:X"}
	const wrong = "wrong-key-value-12345"
	res := typ(t).Test(context.Background(), cfg, directEnv(map[string]string{"api_key": wrong}))
	if res.OK || !strings.Contains(res.Summary, "refused the API key") || !strings.Contains(res.Summary, "Settings > General > API Key") {
		t.Fatalf("wrong key: %+v", res)
	}
	if strings.Contains(res.Summary, wrong) || strings.Contains(res.Summary, apiKey) {
		t.Fatal("the key is in the summary")
	}
	empty := typ(t).Test(context.Background(), cfg, directEnv(map[string]string{}))
	if empty.OK || !strings.Contains(empty.Summary, "API key is empty") {
		t.Fatalf("no key: %+v", empty)
	}
}

type refuse struct{}

func (refuse) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.Join(integrations.ErrRefused, errors.New("192.0.2.7 is not allowed"))
}

func TestRefusedByAllowedNetworks(t *testing.T) {
	env := directEnv(map[string]string{"api_key": apiKey})
	env.HTTP = &http.Client{Transport: refuse{}}
	res := typ(t).Test(context.Background(), integrations.Config{"url": "http://192.0.2.7:8384", "api_key": "env:X"}, env)
	if res.OK || !strings.Contains(res.Summary, "network.allow") || !strings.Contains(res.Summary, "allow_networks") {
		t.Fatalf("refused: %+v", res)
	}
}

func TestValidate(t *testing.T) {
	ty := typ(t)
	for _, tc := range []struct {
		name string
		cfg  integrations.Config
		ok   bool
	}{
		{"default", integrations.Config{}, true},
		{"timeout 30s", integrations.Config{"timeout": "30s"}, true},
		{"timeout too small", integrations.Config{"timeout": "100ms"}, false},
		{"timeout too large", integrations.Config{"timeout": "1h"}, false},
		{"timeout not a duration", integrations.Config{"timeout": "soon"}, false},
	} {
		err := ty.Validate(tc.cfg)
		if (err == nil) != tc.ok {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	// The schema is checked by the core: address and key are required.
	if _, err := ty.Schema().Normalize(integrations.Config{"url": "http://host1:8384"}); err == nil {
		t.Error("a config without the API key is accepted")
	}
	if _, err := ty.Schema().Normalize(integrations.Config{"api_key": "env:X"}); err == nil {
		t.Error("a config without the address is accepted")
	}
	if _, err := ty.Schema().Normalize(integrations.Config{"url": "ftp://host1", "api_key": "env:X"}); err == nil {
		t.Error("an ftp address is accepted")
	}
}

func tlsCfg(srv *httptest.Server, extra integrations.Config) integrations.Config {
	c := integrations.Config{"url": srv.URL, "api_key": "env:X"}
	for k, v := range extra {
		c[k] = v
	}
	return c
}

func tlsEnv() integrations.Env {
	env := directEnv(map[string]string{"api_key": apiKey})
	d := &net.Dialer{Timeout: 5 * time.Second}
	env.NewHTTP = func(o integrations.TLSOptions) *http.Client { return integrations.HTTPClient(d.DialContext, o) }
	return env
}

func TestTLSPrivateCAPinAndInsecure(t *testing.T) {
	srv := httptest.NewTLSServer(demo().Handler())
	defer srv.Close()
	ty := typ(t)
	ctx := context.Background()
	sum := sha256.Sum256(srv.Certificate().Raw)
	pin := hex.EncodeToString(sum[:])
	caPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))

	if res := ty.Test(ctx, tlsCfg(srv, nil), tlsEnv()); res.OK || !strings.Contains(res.Summary, "does not trust") {
		t.Fatalf("no TLS options: %+v", res)
	}
	env := tlsEnv()
	env.Secrets["tls_ca"] = caPEM
	if res := ty.Test(ctx, tlsCfg(srv, nil), env); !res.OK {
		t.Fatalf("private CA: %+v", res)
	}
	if res := ty.Test(ctx, tlsCfg(srv, integrations.Config{"tls_pin_sha256": pin}), tlsEnv()); !res.OK {
		t.Fatalf("right pin: %+v", res)
	}
	colons := strings.ToUpper(strings.Join(splitEvery(pin, 2), ":"))
	if res := ty.Test(ctx, tlsCfg(srv, integrations.Config{"tls_pin_sha256": colons}), tlsEnv()); !res.OK {
		t.Fatalf("pin with colons: %+v", res)
	}
	wrong := strings.Repeat("ab", 32)
	if res := ty.Test(ctx, tlsCfg(srv, integrations.Config{"tls_pin_sha256": wrong}), tlsEnv()); res.OK || !strings.Contains(res.Summary, "does not match the pinned SHA-256") {
		t.Fatalf("wrong pin: %+v", res)
	}
	if res := ty.Test(ctx, tlsCfg(srv, integrations.Config{"tls_insecure": true}), tlsEnv()); !res.OK {
		t.Fatalf("insecure: %+v", res)
	}

	// The running instance uses the same options.
	inst, err := ty.New(tlsCfg(srv, integrations.Config{"tls_pin_sha256": pin}), tlsEnv())
	if err != nil {
		t.Fatal(err)
	}
	if inv, err := inst.Discover(ctx); err != nil || len(inv.Nodes) != 1 {
		t.Fatalf("instance with pin: %v %+v", err, inv)
	}
	bad, err := ty.New(tlsCfg(srv, nil), tlsEnv())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bad.Discover(ctx); err == nil {
		t.Fatal("instance without TLS options reached a self-signed server")
	}
}

func TestValidatePin(t *testing.T) {
	ty := typ(t)
	if err := ty.Validate(integrations.Config{"tls_pin_sha256": "abcd"}); err == nil {
		t.Error("short pin accepted")
	}
	if err := ty.Validate(integrations.Config{"tls_pin_sha256": strings.Repeat("zz", 32)}); err == nil {
		t.Error("non-hex pin accepted")
	}
	if err := ty.Validate(integrations.Config{"tls_pin_sha256": strings.Repeat("ab", 32)}); err != nil {
		t.Error(err)
	}
	if err := ty.Validate(integrations.Config{"tls_ca": "env:X"}); err != nil {
		t.Error(err)
	}
}

func splitEvery(s string, n int) []string {
	var out []string
	for len(s) > 0 {
		k := min(n, len(s))
		out = append(out, s[:k])
		s = s[k:]
	}
	return out
}
