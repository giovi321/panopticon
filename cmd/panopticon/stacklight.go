package main

import (
	"context"
	"fmt"
	"log/slog"
	"sync/atomic"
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
			changed, cancel := light.Subscribe()
			defer cancel()
			waitForLightBroker(ctx, func() string { return light.Settings().Broker }, mq, changed, 5*time.Second, log)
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

// waitForLightBroker waits for the retained replay of the broker the stack
// light names before its first publish. The setting is read again on every
// pass, so a change in Settings takes effect without a restart. A broker that
// does not exist or is disabled is not waited for in silence: the state is
// logged once, and the wait goes on with the new setting when it changes or
// the broker appears. A broker that is only slow to connect is waited for as
// before. changed signals a settings save; recheck is how often a broker that
// was fine is looked at again while its replay is waited for.
func waitForLightBroker(ctx context.Context, broker func() string, mq func(string) brokerConn, changed <-chan struct{},
	recheck time.Duration, log *slog.Logger) {
	problem := func(c brokerConn) error {
		if p, ok := c.(interface{ Problem() error }); ok {
			return p.Problem()
		}
		return nil
	}
	warned := ""
	for ctx.Err() == nil {
		c := mq(broker())
		if err := problem(c); err != nil {
			if err.Error() != warned {
				warned = err.Error()
				log.Warn("stack light waits for its broker before publishing", "broker", broker(), "err", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-changed:
			case <-time.After(recheck):
			}
			continue
		}
		wctx, cancel := context.WithCancel(ctx)
		var again atomic.Bool
		go func() {
			defer cancel()
			t := time.NewTicker(recheck)
			defer t.Stop()
			for {
				select {
				case <-wctx.Done():
					return
				case <-changed:
					again.Store(true)
					return
				case <-t.C:
					if problem(c) != nil {
						again.Store(true)
						return
					}
				}
			}
		}()
		ok := c.WaitReplayed(wctx, 2*time.Second, 60*time.Second)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if again.Load() {
			continue
		}
		if !ok {
			log.Warn("stack light: retained replay not drained, publishing anyway")
		}
		return
	}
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
