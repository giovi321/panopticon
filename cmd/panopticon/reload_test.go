package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/history"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/settings"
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
	eff, err := settings.Resolve(f, src, func(string) string { return "" }, nil, nil)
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
	save(t, live, "maintenance", map[string]string{"maintenance.switch_for": `"30m"`, "digest.timezone": `"Europe/Zurich"`})
	waitUntil(t, "maintenance settings", func() bool { return mm.get().sw == 30*time.Minute })
	waitUntil(t, "the digest zone", func() bool { z := ob.get().zone; return z != nil && z.String() == "Europe/Zurich" })
	if z := mm.get().zone; z == nil || z.String() != "Europe/Zurich" {
		t.Errorf("windows zone %v", z)
	}
}

type fakeAllow struct {
	mu   sync.Mutex
	list []netip.Prefix
}

func (f *fakeAllow) SetAllow(p []netip.Prefix) { f.mu.Lock(); f.list = p; f.mu.Unlock() }
func (f *fakeAllow) get() []netip.Prefix       { f.mu.Lock(); defer f.mu.Unlock(); return f.list }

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

// The old name in the file is reported once, naming network.allow, and is the
// effective list with source file.
func TestAllowNetworksAlias(t *testing.T) {
	live, src := liveFrom(t, "integrations: {allow_networks: [198.51.100.0/24]}\n")
	var buf bytes.Buffer
	logDeprecated(slog.New(slog.NewTextHandler(&buf, nil)), src)
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], "network.allow") {
		t.Fatalf("log lines: %q", lines)
	}
	eff := live.Get()
	if eff.Values["network.allow"].Source != "file" {
		t.Errorf("source %q", eff.Values["network.allow"].Source)
	}
	allow, err := allowPrefixes(eff.Config)
	if err != nil || len(allow) != 1 || allow[0] != netip.MustParsePrefix("198.51.100.0/24") {
		t.Errorf("allow %v %v", allow, err)
	}
}

type namedTarget struct{ name string }

func (n namedTarget) Name() string { return n.name }
func (n namedTarget) Run(context.Context, triage.Request) (triage.Answer, error) {
	return triage.Answer{}, nil
}

// Targets, the interval and the bundle size follow Settings; a set that
// cannot be built leaves the running one.
func TestTriageHotReload(t *testing.T) {
	live, _ := liveFrom(t, "")
	svc := &triage.Service{}
	b := &triage.Builder{MaxBytes: 120000}
	var fail bool
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	followTriage(ctx, live, svc, b, func(tc config.Triage) ([]triage.TargetSpec, error) {
		if fail {
			return nil, context.Canceled
		}
		var out []triage.TargetSpec
		for _, n := range tc.Order {
			if tc.Enabled(n) {
				out = append(out, triage.TargetSpec{Target: namedTarget{n}})
			}
		}
		return out, nil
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

// Every section that holds a hot key has a service listening to it. A key whose change nothing
// would apply must be restart-class, never hot.
func TestEveryHotKeyHasAListener(t *testing.T) {
	heard := map[string]bool{}
	for _, secs := range listenedSections {
		for _, s := range secs {
			heard[s] = true
		}
	}
	for _, k := range settings.Registry() {
		if k.Class != settings.Hot {
			continue
		}
		if !heard[k.Section] {
			t.Errorf("%s is hot but no service listens to section %q", k.Path, k.Section)
		}
	}
	for s := range heard {
		known := false
		for _, name := range settings.Sections {
			known = known || name == s
		}
		if !known {
			t.Errorf("listener for unknown section %q", s)
		}
	}
	// What cannot reload safely says so.
	for _, p := range []string{"mqtt.server_status.base_topic", "probes.concurrency", "integrations.secrets_dir", "integrations.instances"} {
		if k, _ := settings.Lookup(p); k.Class != settings.Restart {
			t.Errorf("%s must be restart-class", p)
		}
	}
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
