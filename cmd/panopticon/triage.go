package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/ingest"
	"github.com/giovi321/panopticon/internal/mcp"
	"github.com/giovi321/panopticon/internal/mcpwrite"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/topo"
	"github.com/giovi321/panopticon/internal/triage"
)

// startTriage builds the triage targets in the configured order and the
// MCP server, and runs the triage service until ctx ends. The MCP server
// is always on: the read-only toolbox over the vault copy and the state,
// and the write toolset (dashboards, rules, mutes, map bindings).
func startTriage(ctx context.Context, cfg config.Config, db *store.Store, eng *engine.Engine, mp *topo.Map, mq *ingest.MQTT,
	now func() time.Time, log *slog.Logger, srv *api.Server) error {
	tc := cfg.Triage
	src := triage.Sources{Issues: eng, State: srv.State, Links: mp.Links}
	vault := triage.Vault{VaultDir: tc.VaultDir, DocsDir: tc.DocsDir, IssuesDir: tc.IssuesDir}
	if srv.Integrations != nil {
		src.Integrations = srv.Integrations
	}
	if srv.Storage != nil {
		src.Storage = srv.Storage
	}
	tools := &triage.Toolbox{Src: src, Vault: vault}
	srv.MCPAudit = db
	// One write toolset serves the MCP server and the claudeapi target; the
	// target calls it as the actor "triage".
	write := &mcpwrite.Toolset{
		Dashboards: srv.DashboardService(), Rules: srv.RuleOps(), Engine: eng, State: srv.State, Bindings: srv.Bindings,
		Audit: db, AfterDecision: srv.AckOnDecision, Reserve: srv.Reserve, Now: now, Log: log,
	}
	srv.MCP = &mcp.Server{Tools: tools, Version: version, Write: write}

	var specs []triage.TargetSpec
	for _, name := range tc.Order {
		if !tc.Enabled(name) {
			continue
		}
		var t triage.TargetSpec
		switch name {
		case "claudecode":
			c := tc.ClaudeCode
			r, err := triage.NewSSHRunner(c.Host, c.Port, c.User, c.KeyFile, c.KnownHosts)
			if err != nil {
				// A missing key must not stop monitoring: the target is left
				// out and the next one in the order takes over.
				log.Error("triage target claudecode left out", "err", err)
				continue
			}
			t = triage.TargetSpec{Target: &triage.ClaudeCode{Runner: r, Command: c.Command, Model: c.Model},
				Timeout: c.Timeout.Duration, DailyCapUSD: c.DailyCapUSD}
		case "claudeapi":
			a := tc.ClaudeAPI
			t = triage.TargetSpec{Target: &triage.ClaudeAPI{
				Client: triage.NewClaudeAPI(a.APIKey, a.BaseURL), Model: a.Model, Effort: a.Effort,
				TokensPerIssue: a.TokensPerIssue, InputPrice: a.InputUSDPerMTok, OutputPrice: a.OutputUSDPerMTok,
				Fallbacks: *a.Fallbacks, Tools: tools, Extra: write,
			}, Timeout: a.Timeout.Duration, DailyCapUSD: a.DailyCapUSD}
		case "webhook":
			w := tc.Webhook
			t = triage.TargetSpec{Target: &triage.Webhook{URL: w.URL, Secret: w.Secret}, Timeout: w.Timeout.Duration}
		case "mqtt":
			if mq == nil {
				return fmt.Errorf("triage.mqtt needs mqtt.broker")
			}
			t = triage.TargetSpec{Target: &triage.MQTT{Prefix: tc.MQTT.Prefix, Conn: mq}, Timeout: tc.MQTT.Timeout.Duration}
		}
		specs = append(specs, t)
		log.Info("triage target", "name", name, "timeout", t.Timeout, "dailyCapUSD", t.DailyCapUSD)
	}
	b := &triage.Builder{Src: src, Vault: vault, MaxBytes: tc.MaxBundleBytes, Now: now,
		Link: func(ref string) string { return channels.IssueLink(cfg.PublicURL, ref) }}
	svc := &triage.Service{Engine: eng, Store: db, Builder: b, Targets: specs, MinInterval: tc.MinInterval.Duration, Now: now, Log: log}
	srv.Triage = svc
	if len(specs) == 0 {
		log.Warn("no triage target enabled: triage requests are answered as not started")
	}
	go svc.Run(ctx)
	return nil
}
