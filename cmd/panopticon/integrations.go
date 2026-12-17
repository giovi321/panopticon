package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/disklayout"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/history"
	"github.com/giovi321/panopticon/internal/integrations"
	_ "github.com/giovi321/panopticon/internal/integrations/declarative"
	"github.com/giovi321/panopticon/internal/integrations/demotype"
	"github.com/giovi321/panopticon/internal/integrations/homeassistant"
	"github.com/giovi321/panopticon/internal/integrations/homeassistant/hafake"
	_ "github.com/giovi321/panopticon/internal/integrations/mqttbroker"
	"github.com/giovi321/panopticon/internal/integrations/proxmox/pvefake"
	_ "github.com/giovi321/panopticon/internal/integrations/push"
	_ "github.com/giovi321/panopticon/internal/integrations/syncthing"
	"github.com/giovi321/panopticon/internal/integrations/unifi"
	"github.com/giovi321/panopticon/internal/integrations/unifi/unififake"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/topo"
)

// startIntegrations builds the integrations manager and starts the
// instances. fileInstances are the instances of a config file the start
// imports (or still reads): they are stored like instances made in the UI;
// with keepStored (the file is still read) only those whose id is not stored.
// With -demo it registers the demo type and seeds the demo instances the
// first time.
func startIntegrations(ctx context.Context, cfg config.Config, fileInstances []config.IntegrationInstance, keepStored bool, db *store.Store, st *state.State, mp *topo.Map,
	eng *engine.Engine, dl *disklayout.Tracker, demoMode bool, bh integrations.BrokerHost, sealed integrations.SealedStore, log *slog.Logger) (*integrations.Manager, error) {
	allow, hosts, err := allowPrefixes(cfg)
	if err != nil {
		return nil, err
	}
	var file []integrations.FileInstance
	for _, in := range fileInstances {
		enabled := in.Enabled == nil || *in.Enabled
		file = append(file, integrations.FileInstance{ID: in.ID, Type: in.Type, Name: in.Name, Enabled: enabled, Config: in.Config})
	}
	if demoMode {
		demotype.Register()
		file = append(file, integrations.FileInstance{ID: "demo-file", Type: demotype.ID, Name: "Demo sensors",
			Enabled: true, Config: integrations.Config{"url": "http://file.demo.invalid", "devices": 2}})
	}
	var demoHA, demoPVE, demoUnifi string
	if demoMode {
		u, err := startDemoHA(ctx, log)
		if err != nil {
			return nil, err
		}
		demoHA = u
		if demoPVE, err = startDemoPVE(ctx, log); err != nil {
			return nil, err
		}
		if demoUnifi, err = startDemoUnifi(ctx, log); err != nil {
			return nil, err
		}
	}
	m := integrations.New(integrations.Options{
		Repo:  db,
		State: st,
		Map:   mp,
		Forget: func(id string) error {
			if err := eng.ForgetNode(id, db.DeleteNode); err != nil && !errors.Is(err, engine.ErrNotFound) {
				return err
			}
			mp.NodeForgotten(id)
			dl.Forget(id)
			return nil
		},
		Log:     log,
		Secrets: &integrations.Secrets{Getenv: os.Getenv, Dir: cfg.Integrations.SecretsDir, Sealed: sealed},
		Guard:   &integrations.Guard{Allow: allow, AllowHosts: hosts, Own: integrations.OwnAddresses()},
		File:    file,
		// The demo's own instance is not affected: keepStored is never set
		// with -demo.
		FileKeepStored: keepStored,
		Brokers:        bh,
	})
	if err := m.Start(ctx); err != nil {
		return nil, err
	}
	if demoMode && len(m.List()) == 1 {
		off := false
		seeds := []integrations.Input{
			{ID: "demo-lab", Type: demotype.ID, Name: "Lab sensors", Config: integrations.Config{"url": "http://lab.demo.invalid", "devices": 4.0}},
			{ID: "demo-flaky", Type: demotype.ID, Name: "Garage hub", Config: integrations.Config{"url": "http://garage.demo.invalid", "fail": true}},
			{ID: "demo-off", Type: demotype.ID, Name: "Old weather station", Enabled: &off, Config: integrations.Config{"url": "http://weather.demo.invalid"}},
			{ID: "home", Type: homeassistant.ID, Name: "Home Assistant", Config: demoHAConfig(demoHA)},
			{ID: "unifi-lab", Type: unifi.ID, Name: "UniFi Network", Config: demoUnifiConfig(demoUnifi)},
			{ID: "zfs-pools", Type: "rest", Name: "ZFS pools", Config: demoRestConfig(demoPVE)},
			{ID: "reporter", Type: "push", Name: "Array reporter", Config: integrations.Config{"sender": "array-reporter", "stale_after": "10m"}},
		}
		for _, in := range seeds {
			if _, err := m.Create(in, "demo"); err != nil {
				return nil, err
			}
		}
	}
	if demoMode {
		if rc, _ := db.Receipts("reporter", 1); len(rc) == 0 {
			seedDemoReceipts(db)
		}
		// The fakes listen on a new port each start: point the seeded
		// instances at them again.
		if v, err := m.Get("unifi-lab"); err == nil && v.Config.String("url") != demoUnifi && v.ManagedBy == integrations.ManagedUI {
			if _, err := m.Update("unifi-lab", integrations.Patch{Config: integrations.Config{"url": demoUnifi, "api_key": v.Config.String("api_key")}}, "demo"); err != nil {
				return nil, err
			}
		}
		for id, url := range map[string]string{"zfs-pools": demoPVE + "/demo/pools"} {
			if v, err := m.Get(id); err == nil && v.Config.String("url") != url && v.ManagedBy == integrations.ManagedUI {
				if _, err := m.Update(id, integrations.Patch{Config: integrations.Config{"url": url, "token": v.Config.String("token")}}, "demo"); err != nil {
					return nil, err
				}
			}
		}
		if v, err := m.Get("home"); err == nil && v.Config.String("url") != demoHA && v.ManagedBy == integrations.ManagedUI {
			if _, err := m.Update("home", integrations.Patch{Config: integrations.Config{"url": demoHA, "token": demoHAToken}}, "demo"); err != nil {
				return nil, err
			}
		}
	}
	log.Info("integrations", "instances", len(m.List()), "types", len(integrations.Types()))
	return m, nil
}

// demoHAToken is the reference of the demo Home Assistant's token.
const demoHAToken = "env:PANOPTICON_INT_DEMO_HA_TOKEN"

func demoHAConfig(url string) integrations.Config {
	return integrations.Config{"url": url, "token": demoHAToken, "allow_networks": []any{"127.0.0.1/32"}, "auto_add": "all",
		"include":  []any{map[string]any{"area": "rack"}, map[string]any{"domain": "update"}},
		"exclude":  []any{map[string]any{"entity_id": "switch.*"}},
		"entities": []any{"sensor.speedtest_ping"},
		"map":      map[string]any{"binary_sensor.orion_status": map[string]any{"availability": true}}}
}

// startDemoHA serves an invented Home Assistant on loopback for -demo, so
// the Home Assistant screens work without a real one. It returns its URL.
func startDemoHA(ctx context.Context, log *slog.Logger) (string, error) {
	const tok = "demo-home-assistant-token"
	os.Setenv(strings.TrimPrefix(demoHAToken, "env:"), tok)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	f := hafake.Demo(tok, nil)
	srv := &http.Server{Handler: f.Handler(), ReadHeaderTimeout: 5 * time.Second}
	go srv.Serve(ln)
	go f.Animate(ctx, 5*time.Second)
	go func() {
		<-ctx.Done()
		srv.Close()
	}()
	url := "http://" + ln.Addr().String()
	log.Info("demo home assistant", "url", url)
	return url, nil
}

// intHistory serves the history of one integration instance: as a part of
// a type's group, or under the instance's id (instanceSource).
type intHistory struct {
	h    integrations.HistorySource
	disc *history.Discovery
	// name is the source name; the Home Assistant type name when empty.
	name string
}

func (s intHistory) Name() string {
	if s.name != "" {
		return s.name
	}
	return history.SourceHA
}

func (s intHistory) Fetch(ctx context.Context, items []history.ItemRef, from, to time.Time) (map[string]history.Series, map[string]string, error) {
	out := map[string]history.Series{}
	reasons := map[string]string{}
	failed := 0
	var first error
	namer, _ := s.h.(interface {
		HistoryRef(integrations.ItemRef) string
	})
	// A source that answers on a fixed step says how long a value holds.
	var hold time.Duration
	if hd, ok := s.h.(interface{ HistoryHold() time.Duration }); ok {
		hold = hd.HistoryHold()
	}
	for _, it := range items {
		ref := integrations.ItemRef{Node: it.Node, Key: it.Key}
		if d, ok := s.disc.Lookup(it.ID); ok {
			ref.UniqueID = d.UniqueID
		}
		pts, err := s.h.History(ctx, ref, from, to)
		if errors.Is(err, integrations.ErrNoHistory) {
			reasons[it.ID] = strings.TrimPrefix(err.Error(), integrations.ErrNoHistory.Error()+": ")
			continue
		}
		if err != nil {
			failed++
			if first == nil {
				first = err
			}
			reasons[it.ID] = "could not be read: " + err.Error()
			continue
		}
		ser := history.Series{Points: make([]history.Point, len(pts)), Hold: hold}
		if namer != nil {
			ser.Ref = namer.HistoryRef(ref)
		}
		for k, p := range pts {
			ser.Points[k] = history.Point{At: p.At}
			if p.Text == "" {
				v := p.Value
				ser.Points[k].Num = &v
			}
		}
		out[it.ID] = ser
	}
	if failed > 0 && failed == len(items) {
		return nil, nil, first
	}
	return out, reasons, nil
}

const (
	demoPVETokenID  = "panopticon@pve!monitor"
	demoPVETokenRef = "env:PANOPTICON_INT_DEMO_PVE_TOKEN"
)

func demoPVEConfig(url string) integrations.Config {
	return integrations.Config{"url": url, "token_id": demoPVETokenID, "token": demoPVETokenRef, "allow_networks": []any{"127.0.0.1/32"}}
}

func demoRestConfig(base string) integrations.Config {
	return integrations.Config{"url": base + "/demo/pools", "token": demoPVETokenRef, "allow_networks": []any{"127.0.0.1/32"}, "complete": true,
		"nodes": []any{map[string]any{
			"for_each": "pools", "ext": "pool-{{ .name }}", "name": "Pool {{ .name }}", "kind": "device", "tags": []any{"storage"},
			"up": "status", "up_map": map[string]any{"ONLINE": true, "DEGRADED": false},
			"items": []any{
				map[string]any{"key": "pool/used_pct", "name": "Pool used", "value": "used_percent", "unit": "%"},
				map[string]any{"key": "pool/healthy", "name": "Pool healthy", "value": "status", "map": map[string]any{"ONLINE": true, "DEGRADED": false}},
			}}}}
}

const demoUnifiKeyRef = "env:PANOPTICON_INT_DEMO_UNIFI_KEY"

func demoUnifiConfig(url string) integrations.Config {
	return integrations.Config{"url": url, "api_key": demoUnifiKeyRef, "allow_networks": []any{"127.0.0.1/32"}}
}

// startDemoUnifi serves an invented UniFi Network Integration API on
// loopback and returns its base URL.
func startDemoUnifi(ctx context.Context, log *slog.Logger) (string, error) {
	const key = "demo-unifi-api-key"
	os.Setenv(strings.TrimPrefix(demoUnifiKeyRef, "env:"), key)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	f := unififake.Demo(key)
	srv := &http.Server{Handler: f.Handler(), ReadHeaderTimeout: 5 * time.Second}
	go srv.Serve(ln)
	go f.Animate(ctx, 5*time.Second)
	go func() {
		<-ctx.Done()
		srv.Close()
	}()
	url := "http://" + ln.Addr().String()
	log.Info("demo unifi", "url", url)
	return url, nil
}

// startDemoPVE serves an invented Proxmox VE API, and a small JSON API for
// the REST demo, on loopback. It returns the base URL.
func startDemoPVE(ctx context.Context, log *slog.Logger) (string, error) {
	const tok = "demo-proxmox-token-secret"
	os.Setenv(strings.TrimPrefix(demoPVETokenRef, "env:"), tok)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	f := pvefake.Demo(demoPVETokenID, tok)
	mux := http.NewServeMux()
	mux.Handle("/api2/", f.Handler())
	mux.HandleFunc("/demo/pools", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+tok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"pools":[{"name":"tank","used_percent":64.2,"status":"ONLINE"},{"name":"scratch","used_percent":12,"status":"ONLINE"}]}`)
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go srv.Serve(ln)
	go f.Animate(ctx, 5*time.Second)
	go func() {
		<-ctx.Done()
		srv.Close()
	}()
	url := "http://" + ln.Addr().String()
	log.Info("demo proxmox", "url", url)
	return url, nil
}

// seedDemoReceipts gives the demo push instance a few received pushes, so
// the push inbox has something to show.
func seedDemoReceipts(db *store.Store) {
	now := time.Now()
	good := `{"v":1,"complete":true,"nodes":[{"ext":"array","name":"Array","kind":"device","up":true}],"items":[{"node":"array","key":"pool/used_pct","value":64.2,"unit":"%"},{"node":"array","key":"pool/state","value":"ONLINE"}]}`
	rows := []integrations.Receipt{
		{At: now.Add(-3 * time.Hour), Accepted: true, Nodes: 1, Items: 2, Complete: true, Preview: good, Size: len(good)},
		{At: now.Add(-100 * time.Minute), Error: "invalid: items[1].value is required", Preview: `{"v":1,"items":[{"node":"array","key":"pool/used_pct","value":64.2},{"node":"array","key":"pool/state"}]}`, Size: 96},
		{At: now.Add(-40 * time.Minute), Accepted: true, Nodes: 1, Links: 1, Items: 3, WaitingN: 2, Waiting: []string{"ups-rack", "sw-core"}, Preview: good, Size: 14200, Complete: false},
		{At: now.Add(-9 * time.Minute), Error: "forbidden: the token belongs to sender \"other\", not the one this instance accepts", Sender: "other", Preview: good, Size: len(good)},
		{At: now.Add(-2 * time.Minute), Accepted: true, Nodes: 1, Items: 2, Preview: good, Size: len(good)},
	}
	for _, r := range rows {
		r.Instance = "reporter"
		if r.Sender == "" {
			r.Sender = "array-reporter"
		}
		if r.Size > integrations.ReceiptPreview && len(r.Preview) > 100 {
			r.Preview = r.Preview[:100]
		}
		_ = db.PutReceipt(r, integrations.ReceiptKeep)
	}
}
