package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/brokerref"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/maint"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/tracker"
)

// brokerConn is the connection of one broker as a consumer uses it, resolved
// at every use: an empty broker id is the default broker.
type brokerConn interface {
	Publish(topic string, payload []byte, retained bool) error
	Connected() bool
	WaitReplayed(ctx context.Context, quiet, max time.Duration) bool
	Subscribe(topic string, fn func(payload []byte)) (func(), error)
}

// startChannels builds the configured channels, the vault issue notes and
// the outbox, and runs them until ctx ends. Without channels nothing runs.
func startChannels(ctx context.Context, cfg config.Config, live *settings.Live, db *store.Store, eng *engine.Engine, mq func(broker string) brokerConn,
	mm *maint.Manager, now func() time.Time, log *slog.Logger, srv *api.Server) error {
	var pubs channels.Publishers
	if mq != nil {
		pubs = func(broker string) channels.Publisher { return mq(broker) }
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
			s, ok, err := buildChannel(c, pubs, vc, start, saved, log)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			s.Source = "db"
			specs = append(specs, s)
			if start {
				log.Info("channel", "id", s.ID, "type", s.Type, "enabled", s.Enabled, "events", s.Events)
				if b, _ := s.Settings["broker"].(string); s.Type == "mqtt" && b != "" {
					// Saved rows are checked when they are saved; a channel of
					// the file is checked here, once the instances are loaded
					// (the check is set before the channels start).
					if err := brokerref.Check(b); err != nil {
						log.Warn("channel names a broker that does not exist", "id", s.ID, "err", err)
					}
				}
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
	// Telegram buttons and the pollers of their presses follow the channels.
	tb := startTelegramButtons(ctx, live, db, srv, ob.Zone, now, log)
	tb.wire(specs)
	tb.apply(specs)
	ob.SetMaintenance(mm)
	ob.SetHolds(channels.MuterFunc(eng.HeldAt))
	// The notification gate: paging events in scope wait for its decision;
	// an event dispatch holds gets its hold note in the thread.
	ob.SetGate(channels.GateConfigFrom(cfg.Gate))
	ob.SetOnHold(func(id int64, text string) {
		if err := eng.AddNote(id, engine.EvGateHold, "gate", text); err != nil {
			log.Warn("gate: hold note not written", "issue", id, "err", err)
		}
	})
	eng.SetHoldNotifier(ob)
	mm.SetNotifier(ob)
	log.Info("paging channels", "ids", ob.Paging())
	if len(specs) == 0 {
		// The outbox still runs: channels saved in Settings join it.
		log.Warn("no channels configured: issues stay in Panopticon until one is added")
	}
	changed, _ := eng.Subscribe()
	if mq != nil {
		// Each broker an enabled mqtt channel publishes on is cleaned once
		// per prefix, on that broker, resolved when the cleanup runs.
		done := map[string]bool{}
		for _, s := range specs {
			if s.Type != "mqtt" || !s.Enabled {
				continue
			}
			prefix, _ := s.Settings["prefix"].(string)
			broker, _ := s.Settings["broker"].(string)
			if done[broker+"\x00"+prefix] {
				continue
			}
			done[broker+"\x00"+prefix] = true
			conn := func() brokerConn { return mq(broker) }
			go func() {
				if err := clearOldIssueTopicsOn(ctx, db, oldTopicsKeyFor(broker), conn, prefix, time.Second, log); err != nil {
					log.Warn("old issue topics not cleared", "err", err)
				}
			}()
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
	channels.FollowThen(ctx, subscribeAll(ctx, live, channelSections), ob, func() ([]channels.Spec, []string) {
		c := live.Get().Config
		specs, _ := build(c, false)
		tb.wire(specs)
		return specs, c.Maintenance.PagingChannels
	}, tb.apply, log)
	var poll pollSetter
	if vault != nil {
		poll = vault
	}
	followOutbox(ctx, live, ob, poll, log)
	followGate(ctx, live, ob)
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
func buildChannel(c config.Channel, pubs channels.Publishers, vc channels.Channel, start bool, saved map[string]bool, log *slog.Logger) (s channels.Spec, ok bool, err error) {
	s, err = channels.Build(c, pubs, vc)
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
	return clearOldIssueTopicsOn(ctx, db, oldTopicsKey, func() brokerConn { return fixedConn{pub, connected} }, prefix, every, log)
}

// oldTopicsKeyFor is the meta key of a broker's cleanup: the plain key for the
// default broker (as before), one per named broker otherwise.
func oldTopicsKeyFor(broker string) string {
	if broker == "" {
		return oldTopicsKey
	}
	return oldTopicsKey + ":" + broker
}

// fixedConn is a publisher with a connected check, as brokerConn for the
// cleanup of one connection.
type fixedConn struct {
	channels.Publisher
	connected func() bool
}

func (f fixedConn) Connected() bool                                               { return f.connected() }
func (fixedConn) WaitReplayed(context.Context, time.Duration, time.Duration) bool { return true }
func (fixedConn) Subscribe(string, func([]byte)) (func(), error) {
	return nil, errors.New("not supported")
}

// clearOldIssueTopicsOn is clearOldIssueTopics on the broker conn gives at each
// use, under the meta key key.
func clearOldIssueTopicsOn(ctx context.Context, db oldTopicsStore, key string, conn func() brokerConn,
	prefix string, every time.Duration, log *slog.Logger) error {
	done, err := db.MetaDone(key)
	if err != nil || done {
		return err
	}
	for !conn().Connected() {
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
	if err := channels.ClearOldTopics(conn(), prefix, ids); err != nil {
		log.Warn("old issue topics not cleared", "err", err)
		return nil
	}
	return db.SetMeta(key, time.Now().UTC().Format(time.RFC3339))
}

// forwardNotices lets webhook instances in forward mode queue notices through
// the outbox. A notice held back by maintenance reports it as
// integrations.ErrNoticeHeld.
func forwardNotices(im *integrations.Manager, ob *channels.Outbox) {
	if im == nil || ob == nil {
		return
	}
	im.SetNotifier(forwardNotifier(ob))
	im.SetChannelChecker(ob.CheckForwardChannels)
}

// noticeTo is what forwardNotifier needs from the outbox.
type noticeTo interface {
	NoticeTo(node string, to []string, kind, title, body, ref string) error
}

func forwardNotifier(ob noticeTo) func(node string, to []string, title, body, ref string) error {
	return func(node string, to []string, title, body, ref string) error {
		err := ob.NoticeTo(node, to, channels.KindWebhookForward, title, body, ref)
		if errors.Is(err, channels.ErrHeld) {
			return integrations.ErrNoticeHeld
		}
		return err
	}
}
