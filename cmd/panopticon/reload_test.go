package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/history"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/storage"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/triage"
)

var quietLog = slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))

// liveFrom builds the live settings from a config file body, as the binary
// does at start.
func liveFrom(t *testing.T, body string) (*settings.Live, config.Sources) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte("auth: {mode: none}\n"+body), 0o600); err != nil {
		t.Fatal(err)
	}
	f, src, err := config.LoadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	eff, err := settings.Resolve(f, func(string) string { return "" }, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return settings.NewLive(&eff), src
}

// save is what the API does after a page save: the candidate, then Swap.
func save(t *testing.T, live *settings.Live, section string, draft map[string]string) {
	t.Helper()
	d := map[string]json.RawMessage{}
	for k, v := range draft {
		d[k] = json.RawMessage(v)
	}
	live.Lock()
	defer live.Unlock()
	next, err := settings.Candidate(*live.Get(), section, d)
	if err != nil {
		t.Fatal(err)
	}
	live.Swap(&next, []string{section})
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 500; i++ {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

type purgeDB struct {
	mu      sync.Mutex
	cutoffs []time.Time
}

func (p *purgeDB) Snapshot(dest string) error { return os.WriteFile(dest, []byte("db"), 0o600) }
func (p *purgeDB) PurgeResolved(c time.Time) (store.Purged, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cutoffs = append(p.cutoffs, c)
	return store.Purged{}, nil
}
func (p *purgeDB) last() time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.cutoffs) == 0 {
		return time.Time{}
	}
	return p.cutoffs[len(p.cutoffs)-1]
}

// A retention saved in Settings is used by the next nightly run, with no
// restart.
func TestRetentionHotReload(t *testing.T) {
	live, _ := liveFrom(t, "database: "+filepath.ToSlash(filepath.Join(t.TempDir(), "p.db"))+"\n")
	cfg := live.Get().Config
	o, err := storageOptions(cfg)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 3, 30, 0, 0, time.UTC)
	o.Clock = storage.Clock{Now: func() time.Time { return now }, After: time.After}
	o.Log = quietLog
	db := &purgeDB{}
	k, err := storage.New(db, o)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	followStorage(ctx, live, k, quietLog)

	k.RunOnce()
	if want := now.AddDate(0, 0, -400); !db.last().Equal(want) {
		t.Fatalf("before the change: cutoff %v, want %v", db.last(), want)
	}
	save(t, live, "data", map[string]string{"storage.retention.resolved_days": "30"})
	waitUntil(t, "the new retention", func() bool {
		k.RunOnce()
		return db.last().Equal(now.AddDate(0, 0, -30))
	})
	save(t, live, "data", map[string]string{"storage.retention.resolved_days": "0"})
	waitUntil(t, "retention off", func() bool {
		n := len(db.cutoffs)
		k.RunOnce()
		return len(db.cutoffs) == n
	})
}

// The snapshot folder, keep count and time of day follow Settings too.
func TestSnapshotSettingsHotReload(t *testing.T) {
	dir := t.TempDir()
	live, _ := liveFrom(t, "database: "+filepath.ToSlash(filepath.Join(dir, "p.db"))+"\n")
	o, _ := storageOptions(live.Get().Config)
	k, err := storage.New(&purgeDB{}, func() storage.Options { o.Log = quietLog; return o }())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	followStorage(ctx, live, k, quietLog)
	save(t, live, "data", map[string]string{"storage.snapshot.at": `"04:15"`, "storage.snapshot.keep": "0"})
	waitUntil(t, "the new time", func() bool {
		n := k.Next(time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC))
		return n.Hour() == 4 && n.Minute() == 15
	})
}

type tuner struct {
	mu     sync.Mutex
	b      channels.Backoff
	grace  time.Duration
	poll   time.Duration
	sw     time.Duration
	zone   *time.Location
	calls  int
	zcalls int
}

func (x *tuner) SetBackoff(b channels.Backoff) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.b = b
	x.calls++
	return nil
}
func (x *tuner) SetGrace(d time.Duration)     { x.mu.Lock(); x.grace = d; x.mu.Unlock() }
func (x *tuner) SetPollEvery(d time.Duration) { x.mu.Lock(); x.poll = d; x.mu.Unlock() }
func (x *tuner) SetSwitchFor(d time.Duration) { x.mu.Lock(); x.sw = d; x.mu.Unlock() }
func (x *tuner) SetZone(l *time.Location)     { x.mu.Lock(); x.zone = l; x.zcalls++; x.mu.Unlock() }
func (x *tuner) get() (tuner2 struct {
	b               channels.Backoff
	grace, poll, sw time.Duration
	zone            *time.Location
}) {
	x.mu.Lock()
	defer x.mu.Unlock()
	tuner2.b, tuner2.grace, tuner2.poll, tuner2.sw, tuner2.zone = x.b, x.grace, x.poll, x.sw, x.zone
	return
}

// Backoff, attempts, grace and read-back interval reach the outbox and the
// vault; the maintenance switch and the digest zone reach the windows and the
// outbox.
func TestOutboxAndMaintenanceFollowSettings(t *testing.T) {
	live, _ := liveFrom(t, "")
	ob, vault, mm := &tuner{}, &tuner{}, &tuner{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	followOutbox(ctx, live, ob, vault, quietLog)
	followMaintenance(ctx, live, mm, ob, quietLog)

	save(t, live, "vault", map[string]string{"outbox.backoff_base": `"5s"`, "outbox.backoff_max": `"2m"`, "outbox.max_attempts": "3",
		"vault.grace": `"2m"`, "vault.poll_every": `"20s"`})
	waitUntil(t, "outbox settings", func() bool { return ob.get().grace == 2*time.Minute })
	if g := ob.get(); g.b != (channels.Backoff{Base: 5 * time.Second, Max: 2 * time.Minute, MaxAttempts: 3}) {
		t.Errorf("backoff %+v", g.b)
	}
	if vault.get().poll != 20*time.Second {
		t.Errorf("poll %v", vault.get().poll)
	}
	save(t, live, "maintenance", map[string]string{"maintenance.switch_for": `"30m"`, "digest.timezone": `"Europe/Berlin"`})
	waitUntil(t, "maintenance settings", func() bool { return mm.get().sw == 30*time.Minute })
	waitUntil(t, "the digest zone", func() bool { z := ob.get().zone; return z != nil && z.String() == "Europe/Berlin" })
	if z := mm.get().zone; z == nil || z.String() != "Europe/Berlin" {
		t.Errorf("windows zone %v", z)
	}
}

type fakeAllow struct {
	mu   sync.Mutex
	list []netip.Prefix
}

func (f *fakeAllow) SetAllowList(p []netip.Prefix, _ []string) {
	f.mu.Lock()
	f.list = p
	f.mu.Unlock()
}
func (f *fakeAllow) get() []netip.Prefix { f.mu.Lock(); defer f.mu.Unlock(); return f.list }

// network.allow reaches the guard; an empty list means the private ranges.
func TestNetworkAllowHotReload(t *testing.T) {
	live, _ := liveFrom(t, "")
	g := &fakeAllow{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	followNetwork(ctx, live, g, quietLog)
	save(t, live, "network", map[string]string{"network.allow": `["198.51.100.0/24"]`})
	waitUntil(t, "the list", func() bool { return len(g.get()) == 1 })
	if g.get()[0] != netip.MustParsePrefix("198.51.100.0/24") {
		t.Errorf("list %v", g.get())
	}
	save(t, live, "network", map[string]string{"network.allow": `[]`})
	waitUntil(t, "the default list", func() bool { return len(g.get()) == len(integrations.DefaultAllowNetworks) })
}

// Host names alone add to the private ranges; a list with a range replaces them.
func TestAllowHostsKeepPrivateDefaults(t *testing.T) {
	cfg := config.Config{Network: config.Network{Allow: []string{"api.example.net"}}}
	p, h, err := allowPrefixes(cfg)
	if err != nil || len(p) != len(integrations.DefaultAllowNetworks) || len(h) != 1 || h[0] != "api.example.net" {
		t.Fatalf("hosts only: %v %v %v", p, h, err)
	}
	g := &integrations.Guard{}
	g.SetAllowList(p, h)
	if err := g.Check(netip.MustParseAddr("10.1.2.3"), nil); err != nil {
		t.Errorf("private range lost: %v", err)
	}
	cfg.Network.Allow = []string{"198.51.100.0/24", "api.example.net"}
	p, h, _ = allowPrefixes(cfg)
	if len(p) != 1 || len(h) != 1 {
		t.Errorf("a range list replaces the defaults: %v %v", p, h)
	}
}

type namedTarget struct{ name string }

func (n namedTarget) ID() string          { return n.name }
func (n namedTarget) Type() string        { return ai.TypeWebhook }
func (n namedTarget) AnswersInCall() bool { return true }
func (n namedTarget) Run(context.Context, ai.Request) (ai.Answer, error) {
	return ai.Answer{Status: ai.StatusOK, Text: "x"}, nil
}

// Targets, the interval and the bundle size follow Settings; a set that
// cannot be built leaves the running one.
func TestTriageHotReload(t *testing.T) {
	live, _ := liveFrom(t, "")
	router := ai.NewRouter(nil)
	svc := &triage.Service{Router: router}
	b := &triage.Builder{MaxBytes: 120000}
	var fail bool
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	followTriage(ctx, live, svc, b, router, func(cfg config.Config) (ai.Routing, error) {
		if fail {
			return ai.Routing{}, context.Canceled
		}
		rt := ai.Routing{Tasks: map[string][]string{}}
		for _, tc := range cfg.AI.Targets {
			if tc.Enabled {
				rt.Targets = append(rt.Targets, ai.Entry{Target: namedTarget{tc.ID}, Cfg: ai.FromFile(tc, "")})
				rt.Tasks[ai.TaskTriage] = append(rt.Tasks[ai.TaskTriage], tc.ID)
			}
		}
		return rt, nil
	}, quietLog)
	save(t, live, "ai-targets", map[string]string{"triage.webhook.enabled": "false", "triage.mqtt.enabled": "true"})
	waitUntil(t, "targets", func() bool { return strings.Join(svc.TargetNames(), ",") == "mqtt" })
	save(t, live, "ai-tasks", map[string]string{"triage.min_interval": `"1m"`, "triage.max_bundle_bytes": "50000"})
	waitUntil(t, "bundle size", func() bool { return b.Limit() == 50000 })
	if st := svc.State(); st.MinInterval != "1m0s" {
		t.Errorf("interval %q", st.MinInterval)
	}
	fail = true
	save(t, live, "ai-targets", map[string]string{"triage.mqtt.enabled": "false"})
	time.Sleep(100 * time.Millisecond)
	if got := strings.Join(svc.TargetNames(), ","); got != "mqtt" {
		t.Errorf("a failed build replaced the targets: %q", got)
	}
}

type gateRec struct {
	mu  sync.Mutex
	cfg channels.GateConfig
	n   int
}

func (g *gateRec) SetGate(c channels.GateConfig) { g.mu.Lock(); g.cfg = c; g.n++; g.mu.Unlock() }
func (g *gateRec) get() (channels.GateConfig, int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg, g.n
}

// The gate switch, pause, kinds and timeouts saved in Settings reach the
// outbox's dispatch without a restart.
func TestGateFollowsSettings(t *testing.T) {
	live, _ := liveFrom(t, "")
	g := &gateRec{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	followGate(ctx, live, g)
	save(t, live, "ai-tasks", map[string]string{"gate.enabled": "true", "gate.timeout": `"3m"`,
		"gate.availability.timeout": `"45s"`, "gate.kinds": `["raised"]`, "gate.paused_until": `"2026-12-21T12:00:00Z"`})
	waitUntil(t, "the gate settings", func() bool { c, _ := g.get(); return c.Enabled })
	c, _ := g.get()
	want := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	if c.Timeout != 3*time.Minute || c.AvailTimeout != 45*time.Second || strings.Join(c.Kinds, ",") != "raised" || !c.PausedUntil.Equal(want) {
		t.Errorf("gate config %+v", c)
	}
	save(t, live, "ai-tasks", map[string]string{"gate.enabled": "false"})
	waitUntil(t, "the gate off", func() bool { c, _ := g.get(); return !c.Enabled })
}

type srcName string

func (s srcName) Name() string { return string(s) }
func (s srcName) Fetch(context.Context, []history.ItemRef, time.Time, time.Time) (map[string]history.Series, map[string]string, error) {
	return nil, nil, nil
}

// History retention, sampling and sources follow Settings.
func TestHistoryHotReload(t *testing.T) {
	live, _ := liveFrom(t, "")
	rec := history.NewRecorder(nopWriter{}, history.RecorderOptions{})
	fetch := &history.Fetcher{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	followHistory(ctx, live, rec, fetch, func(h config.History) ([]history.Source, error) {
		var out []history.Source
		for _, n := range h.Sources {
			out = append(out, srcName(n))
		}
		return out, nil
	}, quietLog)
	save(t, live, "history", map[string]string{"history.retention": `"0s"`, "history.sample_every": `"1m"`, "history.sources": `["own"]`})
	waitUntil(t, "history settings", func() bool { return rec.Retention() == 0 && len(fetch.Configured()) == 1 })
	if rec.SampleEvery() != time.Minute || fetch.Configured()[0] != "own" {
		t.Errorf("sample %v sources %v", rec.SampleEvery(), fetch.Configured())
	}
}

type nopWriter struct{}

func (nopWriter) AppendHistory([]store.HistoryRow) error { return nil }
func (nopWriter) PruneHistory(time.Time) (int64, error)  { return 0, nil }

// hotAppliers names, for every hot key (an exact path, or a prefix ending in
// a dot), the sections whose listener applies it and the code that does.
// A hot key with no row here fails the test below: it would show as applied
// while nothing applies it, so it must get an applier or become restart-class.
var hotAppliers = []struct {
	key      string
	sections []string
	applier  string
}{
	{"ingest.senders", senderSections, "SetTokens on the ingest webhook (main)"},
	{"mqtt.default_broker", brokerSections, "brokers.Manager.Changed (main)"},
	{"maintenance.paging_channels", channelSections, "outbox.Reload paging list (followChannels)"},
	{"maintenance.switch_for", maintSections, "followMaintenance: SetSwitchFor"},
	{"digest.timezone", append(maintSections, storageSections...), "followMaintenance and followStorage: SetZone, SetOptions"},
	{"storage.retention.resolved_days", storageSections, "followStorage: SetOptions"},
	{"storage.retention.notices_days", storageSections, "followRetention: storage.PolicyFrom"},
	{"storage.retention.mcp_audit_days", storageSections, "followRetention: storage.PolicyFrom"},
	{"storage.retention.spend_days", storageSections, "followRetention: storage.PolicyFrom"},
	{"storage.retention.settings_audit_days", storageSections, "followRetention: storage.PolicyFrom"},
	{"storage.retention.auth_events_days", storageSections, "followRetention: storage.PolicyFrom"},
	{"storage.retention.sessions_days", storageSections, "followRetention: storage.PolicyFrom"},
	{"storage.retention.smart_payload_days", storageSections, "followRetention: storage.PolicyFrom"},
	{"storage.retention.gate_days", storageSections, "followRetention: storage.PolicyFrom"},
	{"storage.retention.check_results_days", storageSections, "followRetention: storage.PolicyFrom"},
	{"storage.retention.check_rollups_days", storageSections, "followRetention: storage.PolicyFrom"},
	{"storage.snapshot.", storageSections, "followStorage: SetOptions"},
	{"channels", channelSections, "outbox.Reload (followChannels)"},
	{"vault.", outboxSections, "followOutbox: SetGrace, SetPollEvery"},
	{"outbox.", outboxSections, "followOutbox: SetBackoff"},
	{"probes.", probeSections, "probe Service SetConfig (main)"},
	{"history.", historySections, "followHistory: SetLimits, SetSources"},
	{"triage.", triageSections, "followTriage: router.Set, SetMinInterval, SetMaxBytes"},
	{"ai.targets", triageSections, "followTriage: router.Set (targets rebuilt)"},
	{"ai.tasks.", triageSections, "followTriage: router.Set, SetMinInterval, SetMaxBytes"},
	{"network.allow", networkSections, "followNetwork: SetAllow"},
	{"auth.", signInSections, "followSignIn: Authenticator.Reload"},
	{"gate.", gateSections, "followGate: Outbox.SetGate (enabled, paused_until, kinds, timeouts); the gate service reads the rest from the live config at each use"},
	{"telegram.", channelSections, "followChannels: telegramButtons.wire, then apply after the reload (keyboards read the live config at each send)"},
}

func applierFor(path string) int {
	for i, a := range hotAppliers {
		if path == a.key || (strings.HasSuffix(a.key, ".") && strings.HasPrefix(path, a.key)) {
			return i
		}
	}
	return -1
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Every hot key has an applier that listens to its section. A key whose
// change nothing would apply must be restart-class, never hot.
func TestEveryHotKeyHasAnApplier(t *testing.T) {
	used := map[int]bool{}
	for _, k := range settings.Registry() {
		if k.Class != settings.Hot {
			continue
		}
		i := applierFor(k.Path)
		if i < 0 {
			t.Errorf("%s is hot but no applier is listed for it", k.Path)
			continue
		}
		used[i] = true
		if !contains(hotAppliers[i].sections, k.Section) {
			t.Errorf("%s is in section %q, which %s does not listen to", k.Path, k.Section, hotAppliers[i].applier)
		}
	}
	for i, a := range hotAppliers {
		if !used[i] {
			t.Errorf("applier row %q matches no hot key", a.key)
		}
		for _, s := range a.sections {
			if !contains(settings.Sections, s) {
				t.Errorf("row %q lists unknown section %q", a.key, s)
			}
			listened := false
			for _, secs := range listenedSections {
				listened = listened || contains(secs, s)
			}
			if !listened {
				t.Errorf("row %q: no service listens to section %q", a.key, s)
			}
		}
	}
	// What cannot reload safely says so.
	for _, p := range []string{"mqtt.server_status.base_topic", "probes.concurrency", "integrations.secrets_dir", "integrations.instances"} {
		if k, _ := settings.Lookup(p); k.Class != settings.Restart {
			t.Errorf("%s must be restart-class", p)
		}
	}
}

// The four retention keys reach the keeper's policy.
func TestRetentionKeysReachThePolicy(t *testing.T) {
	live, _ := liveFrom(t, "")
	save(t, live, "data", map[string]string{"storage.retention.notices_days": "1", "storage.retention.mcp_audit_days": "2",
		"storage.retention.spend_days": "3", "storage.retention.settings_audit_days": "4"})
	p := storage.PolicyFrom(live.Get().Config)
	day := 24 * time.Hour
	for k, want := range map[string]time.Duration{"notices": day, "mcp_audit": 2 * day, "spend": 3 * day, "settings_audit": 4 * day} {
		if p[k] != want {
			t.Errorf("policy %s = %v, want %v", k, p[k], want)
		}
	}
}

// A reload of the vault, maintenance and channel sections keeps the outbox,
// its channel and the delivery that waits for its retry.
func TestOutboxReloadKeepsQueueAndChannel(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st := state.New(clock, time.Hour)
	eng := engine.New(db, st, clock, time.Hour, nil)
	if err := eng.Load(); err != nil {
		t.Fatal(err)
	}
	rs, _ := eng.Rules()
	for _, r := range rs {
		if err := eng.DeleteRule(r.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := eng.CreateRule(engine.Rule{Name: "disk", Type: engine.TypeThreshold, Selector: engine.Selector{Node: "*", Key: "disk"},
		Raise: "[VALUE] > 90", RaiseFor: "0s", Clear: "[VALUE] < 80", ClearFor: "0s", Severity: engine.SevWarning, Track: engine.TrackNever, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	pub := &flakyChannel{fail: 1}
	ob, err := channels.New(db, []channels.Spec{{ID: "all", Type: "fake", Enabled: true, Events: []string{"all"}, Channel: pub}},
		"https://panopticon.example", channels.DefaultBackoff(), clock, nil)
	if err != nil {
		t.Fatal(err)
	}
	st.EnsureNode("a", "host", "t")
	st.SetItemMeta("a", "disk", "t", state.Meta{Name: "disk", Unit: "%", Kind: state.KindNumber})
	st.Observe(state.Observation{Node: "a", Key: "disk", Source: "t", Raw: "95", At: now})
	eng.Evaluate()
	if err := ob.Dispatch(); err != nil {
		t.Fatal(err)
	}
	if _, err := ob.DeliverDue(context.Background(), "all"); err != nil {
		t.Fatal(err)
	}
	before, err := ob.Deliveries(1)
	if err != nil || len(before) != 1 || before[0].Status != channels.StatusPending {
		t.Fatalf("setup: %+v %v", before, err)
	}

	live, _ := liveFrom(t, "")
	spy := &backoffSpy{Outbox: ob, applied: make(chan struct{}, 4)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	followOutbox(ctx, live, spy, nil, quietLog)
	followMaintenance(ctx, live, &tuner{}, ob, quietLog)
	save(t, live, "vault", map[string]string{"outbox.backoff_base": `"5s"`, "outbox.max_attempts": "3"})
	select {
	case <-spy.applied:
	case <-time.After(5 * time.Second):
		t.Fatal("the outbox settings were not applied")
	}
	save(t, live, "maintenance", map[string]string{"digest.timezone": `"Europe/Berlin"`})
	save(t, live, "channels", map[string]string{})

	if spy.Outbox != ob {
		t.Fatal("the outbox was replaced")
	}
	if infos := ob.Channels(); len(infos) != 1 || infos[0].ID != "all" {
		t.Errorf("channels after the reload: %+v", infos)
	}
	after, err := ob.Deliveries(1)
	if err != nil || len(after) != 1 || after[0].ID != before[0].ID || after[0].Status != channels.StatusPending ||
		!after[0].NextAt.Equal(before[0].NextAt) {
		t.Fatalf("pending delivery changed: before %+v after %+v (%v)", before, after, err)
	}
	// The same channel object delivers it when it is due.
	now = now.Add(30 * time.Second)
	if _, err := ob.DeliverDue(context.Background(), "all"); err != nil {
		t.Fatal(err)
	}
	if pub.sent() != 1 || pub.tries != 2 {
		t.Errorf("the original channel sent %d after %d tries, want 1 after 2", pub.sent(), pub.tries)
	}
}

// flakyChannel fails its first fail sends, then delivers.
type flakyChannel struct {
	mu    sync.Mutex
	fail  int
	tries int
	ok    int
}

func (f *flakyChannel) Send(_ context.Context, _ channels.Delivery) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tries++
	if f.fail > 0 {
		f.fail--
		return errors.New("channel down")
	}
	f.ok++
	return nil
}

func (f *flakyChannel) sent() int { f.mu.Lock(); defer f.mu.Unlock(); return f.ok }

// backoffSpy is the real outbox that reports when its backoff was set.
type backoffSpy struct {
	*channels.Outbox
	applied chan struct{}
}

func (s *backoffSpy) SetBackoff(b channels.Backoff) error {
	err := s.Outbox.SetBackoff(b)
	s.applied <- struct{}{}
	return err
}

// The retention of notices, MCP activity, triage spend and the settings audit
// is read from the settings at every run: a value saved in Settings applies
// to the next run, and 0 keeps everything.
func TestNewRetentionKeysAreHot(t *testing.T) {
	dir := t.TempDir()
	live, _ := liveFrom(t, "database: "+filepath.ToSlash(filepath.Join(dir, "p.db"))+"\n")
	db, err := store.Open(filepath.Join(dir, "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 12, 12, 3, 30, 0, 0, time.UTC)
	o, err := storageOptions(live.Get().Config)
	if err != nil {
		t.Fatal(err)
	}
	o.Clock = storage.Clock{Now: func() time.Time { return now }, After: time.After}
	o.Log = quietLog
	k, err := storage.New(db, o)
	if err != nil {
		t.Fatal(err)
	}
	followRetention(live, k)
	add := func(ref string) {
		at := now.AddDate(0, 0, -60)
		if err := db.InsertNotices([]channels.NewNotice{{Channel: "c", Kind: "k", Title: "t", Body: "b", Ref: ref}}, at); err != nil {
			t.Fatal(err)
		}
		ns, _ := db.Notices()
		if err := db.RecordNoticeAttempt(ns[len(ns)-1].ID, at, "", channels.StatusSent, at); err != nil {
			t.Fatal(err)
		}
	}
	add("a")
	k.RunOnce()
	if ns, _ := db.Notices(); len(ns) != 1 {
		t.Fatalf("default retention deleted notices: %d left", len(ns))
	}
	save(t, live, "data", map[string]string{"storage.retention.notices_days": "30"})
	k.RunOnce() // no wait: the run reads the setting itself
	if ns, _ := db.Notices(); len(ns) != 0 {
		t.Fatalf("%d notices left after the retention was saved", len(ns))
	}
	save(t, live, "data", map[string]string{"storage.retention.notices_days": "0"})
	add("b")
	k.RunOnce()
	if ns, _ := db.Notices(); len(ns) != 1 {
		t.Errorf("retention 0 deleted notices: %d left", len(ns))
	}
}

type fakeSignIn struct {
	mu  sync.Mutex
	got config.Auth
	n   int
}

func (f *fakeSignIn) Reload(_ context.Context, c config.Auth) error {
	f.mu.Lock()
	f.got, f.n = c, f.n+1
	f.mu.Unlock()
	return nil
}
func (f *fakeSignIn) get() (config.Auth, int) { f.mu.Lock(); defer f.mu.Unlock(); return f.got, f.n }

// The sign-in values reach the authenticator without a restart, with the
// break-glass users of the environment on every reload.
func TestSignInHotReload(t *testing.T) {
	live, _ := liveFrom(t, "")
	f := &fakeSignIn{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	basic := []config.BasicUser{{Name: "rescue", PasswordHash: "$argon2id$v=19$m=65536,t=3,p=2$c2FsdHNhbHQ$aGFzaGhhc2g", PasswordHashEnv: "PANOPTICON_BASIC_USER_RESCUE"}}
	followSignIn(ctx, live, f, basic, quietLog)
	save(t, live, "sign-in", map[string]string{"auth.session_ttl": `"2h"`, "auth.trusted_proxies": `["192.0.2.1"]`,
		"auth.oidc.name": `"Example"`})
	waitUntil(t, "the sign-in values", func() bool { _, n := f.get(); return n > 0 })
	a, _ := f.get()
	if a.SessionTTL.Duration != 2*time.Hour || len(a.TrustedProxies) != 1 || a.OIDC == nil || a.OIDC.Name != "Example" {
		t.Errorf("%+v", a)
	}
	if a.Mode != "none" {
		t.Errorf("mode %q: the base's none must stay", a.Mode)
	}
	if len(a.Basic.Users) != 1 || a.Basic.Users[0].Name != "rescue" {
		t.Errorf("break-glass users on reload: %+v", a.Basic.Users)
	}
}
