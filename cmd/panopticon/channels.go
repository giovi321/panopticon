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
	"github.com/giovi321/panopticon/internal/maint"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/tracker"
)

// brokerConn is the broker connection a consumer without a broker setting
// of its own uses: the default broker, resolved at every use.
type brokerConn interface {
	Publish(topic string, payload []byte, retained bool) error
	Connected() bool
	WaitReplayed(ctx context.Context, quiet, max time.Duration) bool
	Subscribe(topic string, fn func(payload []byte)) (func(), error)
}

// startChannels builds the configured channels, the vault issue notes and
// the outbox, and runs them until ctx ends. Without channels nothing runs.
func startChannels(ctx context.Context, cfg config.Config, live *settings.Live, db *store.Store, eng *engine.Engine, mq brokerConn,
	mm *maint.Manager, now func() time.Time, log *slog.Logger, srv *api.Server) error {
	var pub channels.Publisher
	if mq != nil {
		pub = mq
	}
	var vault *tracker.Vault
	// build makes the specs of a config. At the start a channel of the config
	// file that cannot be built stops the start, and a saved one is skipped
	// and reported; later, in a reload, a channel that cannot be built is left
	// out and logged, and the vault channel only works if the vault was set up at the
	// start (its folder is a restart-class setting).
	build := func(cfg config.Config, start bool) ([]channels.Spec, error) {
		saved := savedChannelIDs(live.Get())
		var specs []channels.Spec
		for _, c := range cfg.Channels {
			var vc channels.Channel
			if c.Type == "vault" {
				if start {
					loc, err := time.LoadLocation(cfg.Vault.Timezone)
					if err != nil {
						return nil, fmt.Errorf("vault.timezone: %w", err)
					}
					vault = tracker.New(cfg.Vault.IssuesDir, loc, db, eng, now, log)
					vault.Nodes = srv.State.Nodes
					vault.PollEvery = cfg.Vault.PollEvery.Duration
					vault.PublicURL = cfg.PublicURL
				}
				if vault == nil {
					log.Warn("vault channel not applied: it needs a restart", "id", c.ID)
					continue
				}
				vc = vault
			}
			s, ok, err := buildChannel(c, pub, vc, start, saved, log)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			specs = append(specs, s)
			if start {
				log.Info("channel", "id", s.ID, "type", s.Type, "enabled", s.Enabled, "events", s.Events)
			}
		}
		return specs, nil
	}
	specs, err := build(cfg, true)
	if err != nil {
		return err
	}
	b := channels.Backoff{Base: cfg.Outbox.BackoffBase.Duration, Max: cfg.Outbox.BackoffMax.Duration, MaxAttempts: cfg.Outbox.MaxAttempts}
	ob, err := channels.New(db, specs, cfg.PublicURL, b, now, log)
	if err != nil {
		return err
	}
	srv.Outbox = ob
	ob.NoteLinkTemplate = cfg.Vault.NoteLink
	ob.Grace = cfg.Vault.Grace.Duration
	// Maintenance windows hold the paging channels and send their notices
	// through them; digests collect for the same channels.
	if len(cfg.Maintenance.PagingChannels) > 0 {
		if err := ob.SetPaging(cfg.Maintenance.PagingChannels); err != nil {
			return err
		}
	}
	loc, err := time.LoadLocation(cfg.Digest.Timezone)
	if err != nil {
		return fmt.Errorf("digest.timezone: %w", err)
	}
	ob.SetZone(loc)
	ob.SetMaintenance(mm)
	ob.SetHolds(channels.MuterFunc(eng.HeldAt))
	eng.SetHoldNotifier(ob)
	mm.SetNotifier(ob)
	log.Info("paging channels", "ids", ob.Paging())
	if len(specs) == 0 {
		// The outbox still runs: channels saved in Settings join it.
		log.Warn("no channels configured: issues stay in Panopticon until one is added")
	}
	changed, _ := eng.Subscribe()
	if mq != nil {
		for _, s := range specs {
			if s.Type == "mqtt" && s.Enabled {
				prefix, _ := s.Settings["prefix"].(string)
				go func() {
					if err := clearOldIssueTopics(ctx, db, mq, mq.Connected, prefix, time.Second, log); err != nil {
						log.Warn("old issue topics not cleared", "err", err)
					}
				}()
				break
			}
		}
	}
	var run vaultRunner
	if vault != nil {
		for _, s := range specs {
			if s.Type == "vault" && s.Enabled {
				srv.Vault = vault.Status
				srv.Reserve = vault.Reserve
				srv.NoteFields = vault.ReadFields
				run = vault
			}
		}
	}
	// Channels saved in Settings join the running outbox: the connections
	// and the waiting deliveries stay.
	// The paging channels are a maintenance setting, so both sections reload.
	channels.Follow(ctx, subscribeAll(ctx, live, channelSections), ob, func() ([]channels.Spec, []string) {
		c := live.Get().Config
		specs, _ := build(c, false)
		return specs, c.Maintenance.PagingChannels
	}, log)
	var poll pollSetter
	if vault != nil {
		poll = vault
	}
	followOutbox(ctx, live, ob, poll, log)
	followMaintenance(ctx, live, mm, ob, log)
	startVaultThenOutbox(ctx, run, func() { go ob.Run(ctx, changed) }, log)
	return nil
}

// savedChannelIDs are the ids of the channels saved in Settings that are in
// use.
func savedChannelIDs(e *settings.Effective) map[string]bool {
	saved := map[string]bool{}
	for _, it := range e.Lists["channels"] {
		if it.Source == "db" && !it.Hidden && it.Error == "" {
			saved[it.ID] = true
		}
	}
	return saved
}

// buildChannel builds one channel. A channel of the config file that cannot be
// built stops the start (an error); a channel saved in Settings that cannot
// be built, at the start or in a reload, is left out and logged (ok false), so
// a saved row never keeps Panopticon from starting.
func buildChannel(c config.Channel, pub channels.Publisher, vc channels.Channel, start bool, saved map[string]bool, log *slog.Logger) (s channels.Spec, ok bool, err error) {
	s, err = channels.Build(c, pub, vc)
	switch {
	case err == nil:
		return s, true, nil
	case start && !saved[c.ID]:
		return channels.Spec{}, false, err
	}
	log.Warn("channel not applied", "id", c.ID, "err", err)
	return channels.Spec{}, false, nil
}

// vaultRunner is the vault as startVaultThenOutbox uses it.
type vaultRunner interface {
	Check() error
	Poll() error
	Run(ctx context.Context)
}

// startVaultThenOutbox runs the vault's first poll (repair of clashing
// numbers, link rows) synchronously, then starts the outbox and the vault's
// read-back loop, so a backfilled note cannot take a number before the repair
// and the numbers match what vault-plan printed. A vault that is unavailable
// is warned about and not polled; the outbox starts anyway, its deliveries
// wait and retry. Without a vault (nil) only the outbox starts.
func startVaultThenOutbox(ctx context.Context, v vaultRunner, startOutbox func(), log *slog.Logger) {
	if v != nil {
		if err := v.Check(); err != nil {
			log.Warn("vault issue notes unavailable; deliveries wait and retry", "err", err)
		} else if err := v.Poll(); err != nil {
			log.Warn("vault read-back", "err", err)
		}
	}
	startOutbox()
	if v != nil {
		go v.Run(ctx)
	}
}

// oldTopicsKey is the meta key set once the retained <prefix>/problems/<id>
// messages are cleared.
const oldTopicsKey = "mqtt_problem_topics_cleared"

type oldTopicsStore interface {
	MetaDone(key string) (bool, error)
	SetMeta(key, value string) error
	UnresolvedIssueIDs() ([]int64, error)
}

// clearOldIssueTopics exists to clean the broker after migration 0028
// renamed <prefix>/problems/<id> to <prefix>/issues/<id>: it clears the
// retained old topic of every unresolved issue, once. It waits, checking
// connected every `every`, until the broker is connected or ctx ends. The
// meta key is set only when every publish succeeded; a failure is logged
// and the next start tries again.
func clearOldIssueTopics(ctx context.Context, db oldTopicsStore, pub channels.Publisher, connected func() bool,
	prefix string, every time.Duration, log *slog.Logger) error {
	done, err := db.MetaDone(oldTopicsKey)
	if err != nil || done {
		return err
	}
	for !connected() {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(every):
		}
	}
	ids, err := db.UnresolvedIssueIDs()
	if err != nil {
		return err
	}
	if err := channels.ClearOldTopics(pub, prefix, ids); err != nil {
		log.Warn("old issue topics not cleared", "err", err)
		return nil
	}
	return db.SetMeta(oldTopicsKey, time.Now().UTC().Format(time.RFC3339))
}
