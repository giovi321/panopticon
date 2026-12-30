// Command panopticon runs the Panopticon server: ingest, state, API and the
// embedded web UI.
//
// Startup values come from the environment (PANOPTICON_LISTEN,
// PANOPTICON_DATABASE, PANOPTICON_SECRETS_KEY, ...); every other setting is
// stored in the database and edited in the web UI. -config (or
// PANOPTICON_CONFIG) names an old config file to import once.
//
//	panopticon
//	panopticon -import-map outage-dependencies.json
//	panopticon hash-password      reads a password on stdin, prints an argon2id hash
//	panopticon user add|passwd|enable|disable|list ...   manages local accounts in the database
//	panopticon auth mode local    reopens the sign-in form (break-glass)
//	panopticon health [url]       exits 0 when /api/health answers 200 (container healthcheck)
//	panopticon record -out week.jsonl [-until 2026-12-14T17:30:00Z]
//	panopticon replay -in week.jsonl [-rules-from copy.db] [-json out.json]
//	panopticon compare -replay out.json -alerts n8n.csv [-tolerance 10m]
//	panopticon runner-test -host 192.0.2.10 -user triage -key ./key   checks a runner host against runner contract v1
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/brokerref"
	"github.com/giovi321/panopticon/internal/brokers"
	"github.com/giovi321/panopticon/internal/checks"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/demo"
	"github.com/giovi321/panopticon/internal/disklayout"
	"github.com/giovi321/panopticon/internal/diskretire"
	"github.com/giovi321/panopticon/internal/disks"
	"github.com/giovi321/panopticon/internal/docker"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/history"
	"github.com/giovi321/panopticon/internal/ingest"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/maint"
	"github.com/giovi321/panopticon/internal/mcptoken"
	"github.com/giovi321/panopticon/internal/probe"
	"github.com/giovi321/panopticon/internal/ruletest"
	"github.com/giovi321/panopticon/internal/sealing"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/storage"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/topo"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "hash-password" {
		if err := hashPassword(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 {
		var err error
		ran := true
		switch os.Args[1] {
		case "record":
			err = record(os.Args[2:], slog.New(slog.NewTextHandler(os.Stderr, nil)))
		case "replay":
			err = runReplay(os.Args[2:], os.Stdout)
		case "compare":
			err = compare(os.Args[2:], os.Stdout)
		case "runner-test":
			err = runnerTest(os.Args[2:], os.Stdout)
		case "vault-plan":
			err = vaultPlan(os.Args[2:], os.Stdout)
		case "user":
			err = userCmd(os.Args[2:], os.Stdin, os.Stdout)
		case "auth":
			err = authCmd(os.Args[2:], os.Stdin, os.Stdout)
		default:
			ran = false
		}
		if ran {
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		}
	}
	if len(os.Args) > 1 && os.Args[1] == "health" {
		u := "http://127.0.0.1:8080/api/health"
		if len(os.Args) > 2 {
			u = os.Args[2]
		}
		c := &http.Client{Timeout: 4 * time.Second}
		resp, err := c.Get(u)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			fmt.Fprintln(os.Stderr, "health answered", resp.Status)
			os.Exit(1)
		}
		return
	}
	cfgPath := flag.String("config", os.Getenv("PANOPTICON_CONFIG"), "an old config file (YAML) to import into the database once; default PANOPTICON_CONFIG")
	addr := flag.String("addr", "", "listen address; PANOPTICON_LISTEN wins over it")
	demoMode := flag.Bool("demo", false, "serve fixed sample hosts and issues")
	importMap := flag.String("import-map", "", "import this outage-dependencies.json into the map at start, then serve; safe to repeat, an import never applies the same entry twice")
	flag.Parse()

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	err := run(*cfgPath, *addr, *demoMode, *importMap, log)
	if errors.Is(err, errRestart) {
		log.Info("restarting")
	} else if err != nil {
		log.Error("stopped", "err", err)
	}
	os.Exit(exitCode(err))
}

// databaseSize is the size of the database file and of its write-ahead
// log (0 when there is none).
func databaseSize(path string) (db, wal int64, err error) {
	fi, err := os.Stat(path)
	if err != nil {
		return 0, 0, err
	}
	if wi, err := os.Stat(path + "-wal"); err == nil {
		wal = wi.Size()
	}
	return fi.Size(), wal, nil
}

// snapshotDir is storage.snapshot.dir, or "snapshots" next to the database.
func snapshotDir(cfg config.Config) string {
	if cfg.Storage.Snapshot.Dir != "" {
		return cfg.Storage.Snapshot.Dir
	}
	return filepath.Join(filepath.Dir(cfg.Database), "snapshots")
}

func hashPassword() error {
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return fmt.Errorf("read password from stdin: %w", err)
	}
	pw := strings.TrimRight(line, "\r\n")
	if len(pw) < 12 {
		return fmt.Errorf("password shorter than 12 characters")
	}
	h, err := auth.Hash(pw)
	if err != nil {
		return err
	}
	fmt.Println(h)
	return nil
}

// loopbackListen keeps the port of listen and binds it to 127.0.0.1. A
// loopback address, or one that does not parse, is returned unchanged.
func loopbackListen(listen string) string {
	if config.Loopback(listen) {
		return listen
	}
	_, port, err := net.SplitHostPort(listen)
	if err != nil {
		return listen
	}
	return net.JoinHostPort("127.0.0.1", port)
}

func run(cfgPath, addr string, demoMode bool, importMap string, log *slog.Logger) error {
	var rs restarter
	// Without a config file the start reads the defaults, the environment
	// and the database. A config file is imported into the database once;
	// until that can run it is read as the base under those.
	def := config.Default()
	if !demoMode {
		// With no mode in the environment or the database, sign-in uses
		// local accounts. Only PANOPTICON_AUTH_MODE=none switches it off;
		// the demo keeps it off.
		def.Auth.Mode = ""
	}
	if addr != "" {
		// PANOPTICON_LISTEN, when set, wins over the flag.
		def.Listen = addr
	}
	boot, err := settings.ApplyBootstrapEnv(def, os.Getenv)
	if err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	var cf *configFile
	if !demoMode {
		if cf, err = openConfigFile(cfgPath, addr, boot, log); err != nil {
			return err
		}
	} else if cfgPath != "" {
		log.Info("demo: the config file is not read", "file", cfgPath)
	}
	if cf != nil && cf.mode == importFallback {
		if boot, err = settings.ApplyBootstrapEnv(cf.cfg, os.Getenv); err != nil {
			return fmt.Errorf("settings: %w", err)
		}
	}
	// Break-glass users come from PANOPTICON_BASIC_USER_<NAME>; a bad one
	// refuses the start.
	basicUsers, err := auth.EnvUsers(os.Environ())
	if err != nil {
		return fmt.Errorf("break-glass users: %w", err)
	}
	auth.LogBasicUsers(log, basicUsers)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// stopped closes when run has finished, after the final flush and the
	// database close, so a restart from Settings waits for a clean stop.
	stopped := make(chan struct{})
	defer close(stopped)

	// The database holds the settings saved in the UI, so it opens before
	// anything reads the config. Its path is a bootstrap key (environment
	// only), so the store opens at the effective path; the settings then
	// resolve with the stored rows.
	db, err := store.Open(boot.Database)
	if err != nil {
		return err
	}
	defer db.Close()
	// Without a usable key, stored secrets read as unreadable.
	sealer, sealErr := sealing.FromEnv(os.Getenv)
	if sealErr != nil && !errors.Is(sealErr, sealing.ErrNoKey) {
		log.Warn("stored secrets cannot be read", "variable", sealing.KeyEnv, "err", sealErr)
	}
	readStored := func() ([]store.StoredSetting, map[string][]store.ListRow, error) {
		rows, err := db.SettingRows("")
		if err != nil {
			return nil, nil, fmt.Errorf("read stored settings: %w", err)
		}
		lists, err := settings.StoredLists(db)
		if err != nil {
			return nil, nil, fmt.Errorf("settings: %w", err)
		}
		return rows, lists, nil
	}
	var usable *sealing.Sealer
	if sealErr == nil {
		usable = sealer
	}
	if err := cf.run(def, os.Getenv, db, settings.StoreOpener(sealer, db), usable, log); err != nil {
		return err
	}
	rows, lists, err := readStored()
	if err != nil {
		return err
	}
	eff, err := settings.Resolve(cf.base(def), os.Getenv, rows, settings.StoreOpener(sealer, db), settings.WithLists(lists))
	if err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	cfg := eff.Config
	if demoMode && addr == "" {
		// The image sets PANOPTICON_LISTEN=:8080; the demo, which keeps
		// sign-in off, stays on loopback unless -addr was given.
		cfg.Listen = loopbackListen(cfg.Listen)
	}
	cfg.Auth.Basic.Users = withFileUsers(basicUsers, cf, cfg.Auth.Basic.Users)
	live := settings.NewLive(&eff)
	if keys := eff.DBKeys(); len(keys) > 0 {
		log.Info("settings from the database", "keys", keys)
	}
	if bad := eff.BadLists(); len(bad) > 0 {
		msgs := make([]string, 0, len(bad))
		for _, key := range bad {
			path, _, _ := strings.Cut(key, "[")
			for _, it := range eff.Lists[path] {
				if it.Error != "" && key == path+"["+it.ID+"]" {
					msgs = append(msgs, it.Error)
				}
			}
		}
		log.Warn("saved list items not used; the other items apply", "items", bad, "errors", msgs)
	}
	if bad := eff.BadRows(); len(bad) > 0 {
		msgs := make([]string, 0, len(bad))
		for _, k := range bad {
			msgs = append(msgs, eff.Values[k].Error)
		}
		log.Warn("stored or environment settings not used; the next source or the default applies", "keys", bad, "errors", msgs)
	}

	authn, err := auth.New(ctx, cfg.Auth, db, log)
	if err != nil {
		return fmt.Errorf("auth: %w", err)
	}
	if demoMode {
		authn.AnonymousName = "alex"
	}
	if !authn.Enabled() {
		if !config.Loopback(cfg.Listen) {
			return fmt.Errorf("auth is off and %s is not a loopback address; set PANOPTICON_AUTH_MODE (local, oidc or both)", cfg.Listen)
		}
		log.Warn("auth off: loopback only")
	}

	now := func() time.Time { return time.Now().UTC() }
	st := state.New(now, cfg.StaleAfter.Duration)
	st.SetShutdownGrace(cfg.MQTT.ServerStatus.ShutdownGrace.Duration)
	nodes, items, err := db.Load()
	if err != nil {
		return err
	}
	st.Load(nodes, items)
	log.Info("state loaded", "nodes", len(nodes), "items", len(items))

	// Own rolling history: written from the flush below, off the ingest path.
	// The recorder always exists: a retention of 0 switches it off, and a
	// retention saved in Settings switches it on without a restart.
	rec := history.NewRecorder(db, history.RecorderOptions{Retention: cfg.History.Retention.Duration,
		SampleEvery: cfg.History.SampleEvery.Duration, Now: now, Log: log})
	rec.SetLimits(cfg.History.Retention.Duration, cfg.History.SampleEvery.Duration)
	go rec.Run(ctx)
	if demoMode && rec.Retention() > 0 {
		if err := demo.SeedHistory(st, db, now()); err != nil {
			return fmt.Errorf("demo history: %w", err)
		}
	}
	flush := func() {
		n, i := st.TakeDirty()
		if err := db.Save(n, i); err != nil {
			log.Error("save state", "err", err)
		}
		if err := db.DeleteItems(st.TakeGone()); err != nil {
			log.Error("delete items", "err", err)
		}
		if err := rec.Record(i); err != nil {
			log.Error("save history", "err", err)
		}
	}
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				flush()
			}
		}
	}()

	mp, err := topo.New(db, st, now)
	if err != nil {
		return fmt.Errorf("map: %w", err)
	}
	if importMap != "" {
		body, err := os.ReadFile(importMap)
		if err != nil {
			return fmt.Errorf("import-map: %w", err)
		}
		res, err := mp.Import(body)
		if err != nil {
			return fmt.Errorf("import-map %s: %w", importMap, err)
		}
		log.Info("map imported", "file", importMap, "nodesCreated", len(res.NodesCreated), "nodesUpdated", len(res.NodesUpdated),
			"linksCreated", len(res.LinksCreated), "alreadyImported", res.AlreadyImported, "skipped", len(res.Skipped))
		for _, s := range res.Skipped {
			log.Warn("map import skipped", "entry", s)
		}
	}

	if demoMode && importMap == "" {
		// The sample estate's map, so the service nodes, the uplink and the
		// links of the sample issues exist without a file. Safe to repeat.
		if _, err := mp.Import(demo.MapJSON); err != nil {
			return fmt.Errorf("demo map: %w", err)
		}
	}

	if demoMode {
		// Sample issues for every stack light state, replaced at each start.
		if err := db.SeedRules(engine.DefaultRules()); err != nil {
			return fmt.Errorf("seed rules: %w", err)
		}
		if err := demo.SeedIssues(db, now()); err != nil {
			return fmt.Errorf("demo issues: %w", err)
		}
		if err := demo.SeedHolds(db, now()); err != nil {
			return fmt.Errorf("demo holds: %w", err)
		}
		if err := demo.SeedOverrides(db, now()); err != nil {
			return fmt.Errorf("demo overrides: %w", err)
		}
		if err := demo.SeedFolders(db, now()); err != nil {
			return fmt.Errorf("demo folders: %w", err)
		}
	}
	if demoMode {
		if err := demo.SeedMCP(db, now()); err != nil {
			return fmt.Errorf("demo mcp activity: %w", err)
		}
		if err := demo.SeedPages(db, now()); err != nil {
			return fmt.Errorf("demo pages: %w", err)
		}
	}
	eng := engine.New(db, st, now, cfg.StaleAfter.Duration, log)
	eng.SetDeps(mp, cfg.SettleWindow.Duration)
	eng.SetOverrideRepo(db)
	eng.SetBootGrace(cfg.BootGrace.Duration)
	if err := eng.Load(); err != nil {
		return fmt.Errorf("engine: %w", err)
	}
	// The derived disk health score item of every disk the agents report.
	diskScores := &disks.Service{State: st}
	go diskScores.Run(ctx)
	// Disks an admin marked removed: kept out of the state until they report again.
	diskRetire := &diskretire.Service{State: st, Store: db, Issues: eng, Now: now, Log: log}
	if err := diskRetire.Load(); err != nil {
		return fmt.Errorf("disk retirements: %w", err)
	}
	go diskRetire.Run(ctx)

	// The disk and pool layout of every host, restored before ingest starts.
	dl := &disklayout.Tracker{Repo: db, State: st, Now: now, Log: log, Acked: eng.AcknowledgedAt}
	if err := dl.Load(); err != nil {
		return fmt.Errorf("disk layouts: %w", err)
	}
	go dl.Run(ctx, time.Minute)

	// Containers and compose stacks from the hosts' container lists.
	dk := &docker.Tracker{State: st, Map: mp, Now: now, Log: log,
		Forget: func(id string) error {
			if err := eng.ForgetNode(id, db.DeleteNode); err != nil {
				return err
			}
			mp.NodeForgotten(id)
			dl.Forget(id)
			return db.ForgetImportKeys("docker:" + id + ":")
		}}
	go dk.Run(ctx.Done(), 10*time.Minute)
	if demoMode {
		go demo.RunContainers(ctx, st, dk, now)
		if rec.Retention() > 0 {
			// RunMetrics refreshes the items SeedHistory loaded; without
			// history there are none, and it would create them unnamed.
			go demo.RunMetrics(ctx, st, now)
		}
		go demo.RunDisks(ctx, st, now)
		go demo.RunLayouts(ctx, st, dl, now)
	}

	ver, rev, built := buildInfo()
	srv := &api.Server{State: st, Version: ver, Commit: rev, BuildDate: built, Started: now(), Now: now, Ping: db.Ping,
		Demo: demoMode, Auth: authn, Accounts: db, Engine: eng, DeleteNode: db.DeleteNode, Map: mp, Backlog: db.Backlog, GateCounts: db.GateCounts, Dashboards: db, Prefs: db, Folders: db,
		DatabaseSize: func() (int64, int64, error) { return databaseSize(cfg.Database) }, Containers: dk, Storage: dl, Retire: diskRetire,
		Config: live, ConfigStore: db, Gate: db, Getenv: os.Getenv, ImportNotice: cf.importNotice(),
		Sealer: func() (*sealing.Sealer, error) { return sealer, sealErr },
		Stop:   rs.stopFunc(stop, stopped, 10*time.Second, log),
		// Exit is the fallback when the stop does not finish in time; a stop
		// that finishes makes run return errRestart and main exit with 75.
		Exit: os.Exit}
	srv.NoteLinkTemplate = cfg.Vault.NoteLink
	if demoMode {
		if srv.NoteLinkTemplate == "" {
			srv.NoteLinkTemplate = "https://notes.example.invalid/Issues/{file}"
		}
		srv.NoteFields = demo.NoteFields
	}

	srv.MCPTokens = &mcptoken.Service{Store: db, Now: now}
	if demoMode {
		// Sample tokens for the Settings screen; the plain values are dropped.
		for _, n := range []string{"ops-laptop", "triage"} {
			_, _, _ = srv.MCPTokens.Create(n, "demo")
		}
	}

	// The MQTT brokers are integration instances; the broker manager owns
	// their connections and serves each consumer the broker it names.
	disc := &history.Discovery{}
	sealed := sealedStore{sealer: sealer, db: db}
	var im *integrations.Manager
	var imRef atomic.Pointer[integrations.Manager]
	mgr := brokers.New(brokers.Options{
		Log:       log,
		Instances: func() []brokers.Instance { return brokerInstances(imRef.Load()) },
		Default:   func() string { return live.Get().Config.MQTT.DefaultBroker },
	})
	if !demoMode {
		if err := ingest.LoadAgentConfigs(st, db); err != nil {
			log.Warn("stored agent configs not loaded", "err", err)
		}
		mgr.SetAgents(func(id string, c integrations.BrokerConfig) ([]string, func(string, []byte, bool)) {
			ss := &ingest.ServerStatus{Base: c.BaseTopic, Discovery: c.DiscoveryPrefix, State: st, Now: now, Map: mp, Log: log.With("broker", id),
				Docker: dk, Storage: dl, Configs: db, Smart: db, Discovered: disc.Discovered}
			prefix := c.BaseTopic + "/"
			return ss.Topics(), func(topic string, payload []byte, retained bool) {
				if rest, ok := strings.CutPrefix(topic, prefix); ok {
					if node, _, ok := strings.Cut(rest, "/"); ok && node != "" {
						mgr.NoteNode(node, id)
					}
				}
				ss.Handle(topic, payload, retained)
			}
		})
	}
	im, err = startIntegrations(ctx, cfg, cf.instances(), cf.keepStored(), db, st, mp, eng, dl, demoMode, mgr, sealed, log)
	if err != nil {
		return fmt.Errorf("integrations: %w", err)
	}
	// Settings, lists, secrets and instances are written: the file's
	// settings are not read again, whatever the migrations below do.
	cf.markImported(db, log)
	imRef.Store(im)
	mgr.Changed()
	srv.Integrations = im
	srv.Brokers = mgr
	// The start migrations of the old mqtt.* and history keys read the
	// config file's blocks while it is imported, and on later starts until
	// they finish.
	migEff := eff
	if cf != nil && (cf.mode == importRun || cf.mode == importMigrate) {
		if migEff, err = settings.Resolve(cf.migrationBase(def), os.Getenv, rows, settings.StoreOpener(sealer, db), settings.WithLists(lists)); err != nil {
			return fmt.Errorf("config file %s: %w", cf.path, err)
		}
	}
	var legacy *legacyRun
	mqttLegacy := false
	if !demoMode {
		mig := migrateMQTT(migEff, im, sealed, im.Guard(), db, log)
		mqttLegacy = mig.Legacy
		mgr.SetExtra(mig.Extra)
		if mig.Legacy {
			legacy = startLegacy(ctx, mgr, migEff.Config.MQTT)
		}
	}
	{
		// A deleted or added instance can change the default broker: move
		// the watches that follow it.
		ch, cancel := im.Subscribe()
		go func() {
			defer cancel()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ch:
					// The broker of the old keys gives way to the first
					// mqtt instance.
					legacy.retire(migEff, im, mgr, db, log)
					mgr.Changed()
					applyShutdownGrace(st, im, mgr)
				}
			}
		}()
		legacy.retire(migEff, im, mgr, db, log)
	}
	// The old history source keys move into integrations once, before the
	// history sources are built.
	var histMig historyMigration
	if !demoMode {
		histMig = migrateHistory(migEff, im, sealed, im.Guard(), db, db, log)
		if histMig.Rewrote {
			refreshStored(live, func() ([]store.StoredSetting, map[string][]store.ListRow, error) {
				rows, err := db.SettingRows("")
				if err != nil {
					return nil, nil, err
				}
				lists, err := settings.StoredLists(db)
				return rows, lists, err
			}, log)
		}
	}
	cf.logMigrations(mqttLegacy, histMig.LegacyHA || histMig.LegacyO2, usable != nil, log)
	applyShutdownGrace(st, im, mgr)
	// The default broker setting is read at every use; a change moves the
	// watches that follow it.
	onChange(ctx, live, func(config.Config) {
		mgr.Changed()
		applyShutdownGrace(st, im, mgr)
	}, brokerSections...)
	if len(mgr.Overview().Brokers) == 0 {
		log.Warn("mqtt off: no MQTT broker integration")
	}
	if !demoMode {
		srv.Refresh = func(node string) (string, error) { return mgr.Command(node, "refresh", []byte("1")) }
		srv.SmartRun = func(node string, payload []byte) (string, error) { return mgr.Command(node, "smart-test-run", payload) }
	}
	// Consumers that have no broker setting of their own use the default
	// broker, resolved at every use.
	// mqtt_json instances listen on the broker they name; the connection they
	// get resolves it at every use.
	im.SetMQTTBrokers(func(id string) integrations.MQTTBus { return brokers.Ref{M: mgr, ID: id} })
	// Consumers with a broker setting resolve it at every use. Saving one
	// that names something that is not an MQTT broker integration is refused.
	brokerFor := func(id string) brokerConn { return brokers.Ref{M: mgr, ID: id} }
	brokerref.SetCheck(mgr.IsInstance)
	followNetwork(ctx, live, im.Guard(), log)
	followSignIn(ctx, live, authn, cfg.Auth.Basic.Users, log)
	followStore(ctx, db, live, func() ([]store.StoredSetting, map[string][]store.ListRow, error) {
		rows, err := db.SettingRows("")
		if err != nil {
			return nil, nil, err
		}
		lists, err := settings.StoredLists(db)
		return rows, lists, err
	}, storeWatchEvery, log)

	bsvc, err := startBindings(db, st, im, demoMode, now, log)
	if err != nil {
		return fmt.Errorf("bindings: %w", err)
	}
	srv.Bindings = bsvc

	// The fetcher is always served: the history setting can add a source
	// later, and until then the endpoints answer that none is configured.
	// Instance sources look their instance up per request, so instances
	// added or changed in Settings count without a rebuild.
	// A source left on the old keys runs from the settings the migration
	// read: the config file's history block while it is still read.
	legacyHistory := migEff.Config.History
	hb := historyBuilder{db: db, now: now, disc: disc, im: im, mig: histMig, legacy: &legacyHistory, log: log}
	buildSources := func(h config.History) ([]history.Source, error) { return hb.build(h), nil }
	fetch := &history.Fetcher{}
	fetch.SetSources(hb.build(live.Get().Config.History))
	srv.History = fetch
	srv.HistoryOverview = func() history.Overview { return historyOverview(live.Get(), im, fetch, histMig) }
	srv.RuleTest = &ruletest.Tester{State: st, Fetch: fetch, StaleAfter: cfg.StaleAfter.Duration, Now: now}
	followHistory(ctx, live, rec, fetch, buildSources, log)
	log.Info("rule test history", "sources", fetch.Configured(), "retention", cfg.History.Retention.Duration.String())

	{
		// Always set up: senders saved in Settings take effect without a
		// restart, and the endpoint answers 404 while there are none.
		senderTokens := func(c config.Config) map[string]string {
			tokens := map[string]string{}
			for _, s := range c.Ingest.Senders {
				tokens[s.Token] = s.Name
			}
			return tokens
		}
		wh := &ingest.Webhook{State: st, Now: now}
		wh.SetTokens(senderTokens(cfg))
		srv.Ingest = wh
		srv.SwitchSender = wh.Sender
		onChange(ctx, live, func(c config.Config) { wh.SetTokens(senderTokens(c)) }, senderSections...)
	}

	zone, err := time.LoadLocation(cfg.Digest.Timezone)
	if err != nil {
		return fmt.Errorf("digest.timezone: %w", err)
	}
	// -demo keeps its windows in memory, seeded with sample ones.
	var windows maint.Repo = db
	if demoMode {
		windows = demo.NewMaintRepo(now())
	}
	mm := maint.New(windows, st, now, nil, zone, cfg.Maintenance.SwitchFor.Duration, log)
	if err := mm.Load(); err != nil {
		return fmt.Errorf("maintenance: %w", err)
	}
	srv.Maint = mm
	// Closed once the check results still queued at the stop are stored.
	checksSaved := make(chan struct{})
	quiet := func(node string, at time.Time) bool { return mm.Muted(node, at) || eng.HeldAt(node, at) }
	if demoMode {
		// -demo runs no probes: its checks have seeded results. Before the
		// writer, which reads the newest ones.
		if err := demo.SeedChecks(db, now()); err != nil {
			return fmt.Errorf("demo checks: %w", err)
		}
	}
	results := checks.NewWriter(db, quiet, log, 0)
	checkService := &checks.Service{Store: db, Writer: results, State: st,
		Defaults: func() config.ProbeDefaults { return live.Get().Config.Probes.Defaults }, Now: now,
		Issues: eng, Audit: db.AddSettingsAudit, Rules: eng.RuleCover}
	var ps *probe.Scheduler
	if demoMode {
		close(checksSaved)
		checkService.Source = demo.NewCheckSource()
		checkService.Run = func(_ context.Context, c config.ProbeCheck) probe.Result { return demo.TestCheck(c) }
	} else {
		go func() { defer close(checksSaved); results.Run(ctx) }()
		// Always running: checks saved in Settings start and stop without a
		// restart. Without checks a tick does nothing.
		ps = probe.New(cfg.Probes, probe.Deps{State: st, Now: now, Log: log, Results: results})
		checkService.Source = ps
	}
	srv.Checks = checkService
	// Before the first tick, so a paused check does not run at the start.
	if err := checkService.LoadPauses(); err != nil {
		return fmt.Errorf("check pauses: %w", err)
	}
	if ps != nil {
		go ps.Run(ctx)
		onChange(ctx, live, func(c config.Config) { ps.SetConfig(c.Probes) }, probeSections...)
	}
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				checkService.Tick(now())
			}
		}
	}()
	if err := startChannels(ctx, cfg, live, db, eng, brokerFor, mm, now, log, srv); err != nil {
		return err
	}
	forwardNotices(im, srv.Outbox)
	// Started only now, so the first evaluation already has the hold notifier.
	go eng.Run(ctx)
	if err := startStackLight(ctx, cfg, db, eng, brokerFor, mm, st, demoMode, now, log, srv); err != nil {
		return err
	}
	if err := startTriage(ctx, cfg, live, db, eng, mp, brokerFor, settings.StoreOpener(sealer, db), now, log, srv, st, diskScores); err != nil {
		return err
	}
	go mm.Run(ctx)

	opts, err := storageOptions(cfg)
	if err != nil {
		return err
	}
	opts.Log = log
	keeper, err := storage.New(db, opts)
	if err != nil {
		return fmt.Errorf("storage: %w", err)
	}
	go keeper.Run(ctx)
	followStorage(ctx, live, keeper, log)
	followRetention(live, keeper)
	db.SetSnapshotInfo(keeper.SnapshotInfo)
	srv.Data, srv.Housekeeping = db, keeper
	// Always wired: with snapshots off the snapshot fields are left out of
	// the answer, and they appear when the setting turns snapshots on.
	srv.LastSnapshot = keeper.Last
	srv.NextSnapshot = keeper.Next
	srv.SnapshotsOn = func() bool { return *live.Get().Config.Storage.Snapshot.Keep > 0 }

	hs := &http.Server{Addr: cfg.Listen, Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", cfg.Listen, "version", ver, "commit", rev, "demo", demoMode, "auth", authn.Describe())
		errc <- hs.ListenAndServe()
	}()

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := hs.Shutdown(shut); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Warn("shutdown", "err", err)
	}
	im.Wait()
	flush()
	<-checksSaved
	log.Info("stopped cleanly")
	return rs.result(nil)
}
