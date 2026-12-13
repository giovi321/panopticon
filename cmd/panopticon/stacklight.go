package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/demo"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/maint"
	"github.com/giovi321/panopticon/internal/stacklight"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

// startStackLight loads the stack light settings, hands the towers to the
// API and, when an enabled mqtt channel exists, publishes them retained on
// <prefix>/stacklight/<node> and <prefix>/stacklight/estate through the
// broker connection Panopticon already holds.
func startStackLight(ctx context.Context, cfg config.Config, db *store.Store, eng *engine.Engine, mq func(broker string) brokerConn,
	mm *maint.Manager, st *state.State, demoMode bool, now func() time.Time, log *slog.Logger, srv *api.Server) error {
	light := &stacklight.Service{Store: db, Issues: eng, Maint: mm, Rules: eng, Now: now, Log: log, Nodes: api.LiveNodes(st)}
	if demoMode {
		light.Nodes = api.DemoNodes
		light.Issues = demo.Samples{Of: eng}
	}
	if err := light.Load(); err != nil {
		return fmt.Errorf("stack light settings: %w", err)
	}
	srv.Light = light

	prefix, ok := mqttChannelPrefix(cfg)
	if !ok || mq == nil {
		log.Info("stack light not published: no enabled mqtt channel")
		return nil
	}
	pub := &stacklight.Publisher{Service: light, Prefix: prefix,
		// The broker is the stack light setting, resolved at every tick.
		PubFor: func(broker string) stacklight.Pub { return mq(broker) },
		Ready: func(ctx context.Context) {
			if !mq(light.Settings().Broker).WaitReplayed(ctx, 2*time.Second, 60*time.Second) && ctx.Err() == nil {
				log.Warn("stack light: retained replay not drained, publishing anyway")
			}
		}}
	ech, ecancel := eng.Subscribe()
	sch, scancel := st.Subscribe()
	mch, mcancel := mm.Subscribe()
	lch, lcancel := light.Subscribe()
	go func() {
		defer ecancel()
		defer scancel()
		defer mcancel()
		defer lcancel()
		pub.Run(ctx, 15*time.Second, ech, sch, mch, lch)
	}()
	log.Info("stack light published", "topics", prefix+"/stacklight/#", "broker", light.Settings().Broker)
	return nil
}

// mqttChannelPrefix is the prefix of the first enabled mqtt channel.
func mqttChannelPrefix(cfg config.Config) (string, bool) {
	for _, c := range cfg.Channels {
		if c.Type != "mqtt" || !c.On() {
			continue
		}
		if p, ok := c.Settings["prefix"].(string); ok && p != "" {
			return p, true
		}
		return "homelab", true
	}
	return "", false
}
