package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/checks"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/disks"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/mcp"
	"github.com/giovi321/panopticon/internal/mcpread"
	"github.com/giovi321/panopticon/internal/mcpwrite"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/smartreview"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/topo"
	"github.com/giovi321/panopticon/internal/triage"
)

// The checks service must serve the MCP check tools: startTriage asserts it
// from srv.Checks at run time.
var _ mcpwrite.CheckOps = (*checks.Service)(nil)

// startTriage builds the triage targets in the configured order and the
// MCP server, and runs the triage service until ctx ends. The MCP server
// is always on: the read-only toolbox over the vault copy and the state,
// and the write toolset (dashboards, rules, mutes, map bindings).
func startTriage(ctx context.Context, cfg config.Config, live *settings.Live, db *store.Store, eng *engine.Engine, mp *topo.Map, mq func(broker string) brokerConn,
	open settings.Opener, now func() time.Time, log *slog.Logger, srv *api.Server, st *state.State, scores *disks.Service) error {
	tc := cfg.Triage
	src := triage.Sources{Issues: eng, State: srv.State, Links: mp.Links}
	vault := triage.Vault{VaultDir: tc.VaultDir, DocsDir: tc.DocsDir, IssuesDir: tc.IssuesDir}
	if srv.Integrations != nil {
		src.Integrations = srv.Integrations
	}
	if srv.Storage != nil {
		src.Storage = srv.Storage
	}
	// The read tools of the HTTP API's read endpoints, next to the toolbox:
	// the MCP server and the claudeapi target both offer them.
	src.Gate = func(id int64) any {
		if g := srv.IssueGate(id); g != nil {
			return g
		}
		return nil
	}
	tools := &triage.Toolbox{Src: src, Vault: vault, Reads: &mcpread.Toolset{Views: srv}}
	srv.MCPAudit = db
	// One write toolset serves the MCP server and the claudeapi target; the
	// target calls it as the actor "triage".
	write := &mcpwrite.Toolset{
		Dashboards: srv.DashboardService(), Rules: srv.RuleOps(), Engine: eng, State: srv.State, Bindings: srv.Bindings,
		Audit: db, AfterDecision: srv.AckOnDecision, Reserve: srv.Reserve, Now: now, Log: log,
		Acknowledge: srv.AckIssue, Maint: srv.Maint, Map: mp, Integrations: srv.Integrations, Smart: srv,
		Disks: srv,
	}
	// srv.Checks is nil where checks do not run; the tools then say so.
	if ops, ok := srv.Checks.(mcpwrite.CheckOps); ok {
		write.Checks = ops
	}
	if srv.Gate != nil {
		write.GateFeedback = func(ctx context.Context, id int64, verdict, note, via string) (any, error) {
			return srv.GateFeedback(ctx, id, verdict, note, via)
		}
	}
	srv.Smart = db
	srv.MCP = &mcp.Server{Tools: tools, Version: version, Write: write, Smart: db}

	deps := aiDeps{Tools: triage.APITools{Box: tools, Extra: write}, MQ: triageMQ(mq), Open: open, Log: log}
	if srv.Integrations != nil {
		deps.Guard = srv.Integrations.Guard()
	}
	srv.AITasks = db
	srv.AIBuild = func(t ai.TargetConfig) (ai.Target, error) {
		dir := live.Get().Config.Integrations.SecretsDir
		return buildTarget(t, deps.resolver(dir), deps, dir)
	}
	router := ai.NewRouter(db)
	router.Now, router.Log = now, log
	router.CapShare = func(key string) float64 {
		f, _ := live.Get().Values[key].Value.(float64)
		return f
	}
	// The SMART review task gets its first target before the routing is read.
	var enabled []string
	for _, t := range cfg.AI.Targets {
		if t.Enabled {
			enabled = append(enabled, t.ID)
		}
	}
	if err := smartreview.Seed(db, enabled); err != nil {
		return err
	}
	rt, err := buildRouting(cfg, db, deps)
	if err != nil {
		return err
	}
	router.Set(rt)
	b := &triage.Builder{Src: src, Vault: vault, MaxBytes: cfg.AI.Tasks.Triage.MaxBundleBytes, Now: now,
		Link: func(ref string) string { return channels.IssueLink(cfg.PublicURL, ref) }}
	svc := &triage.Service{Engine: eng, Store: db, Builder: b, Router: router, Task: ai.TaskTriage,
		MinInterval: cfg.AI.Tasks.Triage.MinInterval.Duration, Now: now, Log: log}
	srv.Triage = svc
	for _, id := range router.TaskTargets(ai.TaskTriage) {
		log.Info("triage target", "name", id)
	}
	if len(router.TaskTargets(ai.TaskTriage)) == 0 {
		log.Warn("no triage target enabled: triage requests are answered as not started")
	}
	// Targets, their limits and the bundle size follow the settings.
	followTriage(ctx, live, svc, b, router, func(c config.Config) (ai.Routing, error) {
		return buildRouting(c, db, deps)
	}, log)
	go svc.Run(ctx)
	srv.SmartReviewer = startSmartReview(ctx, live, db, router, st, srv.Storage, eng, scores, now, log)
	startGate(ctx, live, db, router, eng, srv.Outbox, st, mp.Links, now, log)
	return nil
}

// triageMQ gives the MQTT target the connection of its broker.
func triageMQ(mq func(broker string) brokerConn) func(broker string) triage.PubSub {
	if mq == nil {
		return nil
	}
	return func(broker string) triage.PubSub { return mq(broker) }
}
