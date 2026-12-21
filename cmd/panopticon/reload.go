package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/netip"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/history"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/storage"
	"github.com/giovi321/panopticon/internal/triage"
)

// The sections each service listens to. A saved change to a hot key reaches
// its service within a moment: the service reads its part of the settings
// again and applies it to what runs. None of these touch the MQTT connection,
// the outbox queue or a channel's connection. TestEveryHotKeyHasAListener
// checks that every section with a hot key is listened to here.
var (
	storageSections  = []string{"data", "maintenance"} // retention, snapshots, digest zone
	maintSections    = []string{"maintenance"}         // switch duration, digest zone
	channelSections  = []string{"channels", "maintenance"}
	outboxSections   = []string{"vault"} // backoff, attempts, note grace, read-back interval
	historySections  = []string{"history"}
	probeSections    = []string{"probes"}
	senderSections   = []string{"general"}
	brokerSections   = []string{"general"} // the default MQTT broker
	networkSections  = []string{"network"}
	signInSections   = []string{"sign-in"}
	triageSections   = []string{"ai-targets", "ai-tasks"}
	gateSections     = []string{"ai-tasks"} // the notification gate's dispatch settings
	listenedSections = [][]string{storageSections, maintSections, channelSections, outboxSections, historySections,
		probeSections, senderSections, networkSections, signInSections, triageSections, gateSections}
)

// onChange runs apply with the current config each time one of sections
// changes, until ctx ends. Calls of one apply never overlap. The subscription
// is made before onChange returns, so a change right after is not missed.
func onChange(ctx context.Context, live *settings.Live, apply func(config.Config), sections ...string) {
	notices := make([]<-chan struct{}, len(sections))
	for i, s := range sections {
		notices[i] = live.Subscribe(s)
	}
	var mu sync.Mutex
	for _, n := range notices {
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case <-n:
					mu.Lock()
					apply(live.Get().Config)
					mu.Unlock()
				}
			}
		}()
	}
}

// mergeNotices returns one channel that receives when any of in does.
func mergeNotices(ctx context.Context, in ...<-chan struct{}) <-chan struct{} {
	out := make(chan struct{}, 1)
	for _, n := range in {
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case <-n:
					select {
					case out <- struct{}{}:
					default:
					}
				}
			}
		}()
	}
	return out
}

// subscribeAll subscribes to every section and merges the notices.
func subscribeAll(ctx context.Context, live *settings.Live, sections []string) <-chan struct{} {
	in := make([]<-chan struct{}, len(sections))
	for i, s := range sections {
		in[i] = live.Subscribe(s)
	}
	return mergeNotices(ctx, in...)
}

// storageOptions are the keeper's options for a config.
func storageOptions(cfg config.Config) (storage.Options, error) {
	zone, err := time.LoadLocation(cfg.Digest.Timezone)
	if err != nil {
		return storage.Options{}, fmt.Errorf("digest.timezone: %w", err)
	}
	return storage.Options{
		Dir:          snapshotDir(cfg),
		Keep:         *cfg.Storage.Snapshot.Keep,
		At:           cfg.Storage.Snapshot.At,
		Zone:         zone,
		ResolvedDays: *cfg.Storage.Retention.ResolvedDays,
	}, nil
}

// followStorage applies retention, snapshot count, time and folder, and the
// digest zone to the keeper; the next nightly run, or the one waiting for its
// time, uses them.
func followStorage(ctx context.Context, live *settings.Live, k *storage.Keeper, log *slog.Logger) {
	onChange(ctx, live, func(cfg config.Config) {
		o, err := storageOptions(cfg)
		if err == nil {
			err = k.SetOptions(o)
		}
		if err != nil {
			log.Error("storage settings not applied; the running ones stay", "err", err)
		}
	}, storageSections...)
}

// followRetention lets the keeper read the retention of notices, MCP
// activity, triage spend, the settings audit and history from the live
// settings at every run, so a value saved in Settings applies to the next run
// and to "Apply retention now".
func followRetention(live *settings.Live, k *storage.Keeper) {
	k.SetPolicy(func() map[string]time.Duration { return storage.PolicyFrom(live.Get().Config) })
}

// zoneSetter takes the digest time zone.
type zoneSetter interface{ SetZone(*time.Location) }

// switchSetter is the maintenance windows' switch duration and zone.
type switchSetter interface {
	SetSwitchFor(time.Duration)
	zoneSetter
}

// followMaintenance applies the maintenance switch duration and the digest
// time zone to the windows and to the notices of the outbox.
func followMaintenance(ctx context.Context, live *settings.Live, mm switchSetter, ob zoneSetter, log *slog.Logger) {
	onChange(ctx, live, func(cfg config.Config) {
		mm.SetSwitchFor(cfg.Maintenance.SwitchFor.Duration)
		zone, err := time.LoadLocation(cfg.Digest.Timezone)
		if err != nil {
			log.Error("digest.timezone not applied; the running one stays", "err", err)
			return
		}
		mm.SetZone(zone)
		ob.SetZone(zone)
	}, maintSections...)
}

// pollSetter is the vault's read-back interval.
type pollSetter interface{ SetPollEvery(time.Duration) }

// outboxTuner is what the outbox lets the settings change while it runs.
type outboxTuner interface {
	SetBackoff(channels.Backoff) error
	SetGrace(time.Duration)
}

// followOutbox applies the retry backoff, the attempt limit, the note grace
// and the vault read-back interval. The queue, the workers and the channels'
// connections stay as they are; vault may be nil.
func followOutbox(ctx context.Context, live *settings.Live, ob outboxTuner, vault pollSetter, log *slog.Logger) {
	onChange(ctx, live, func(cfg config.Config) {
		b := channels.Backoff{Base: cfg.Outbox.BackoffBase.Duration, Max: cfg.Outbox.BackoffMax.Duration, MaxAttempts: cfg.Outbox.MaxAttempts}
		if err := ob.SetBackoff(b); err != nil {
			log.Error("outbox settings not applied; the running ones stay", "err", err)
		}
		ob.SetGrace(cfg.Vault.Grace.Duration)
		if vault != nil {
			vault.SetPollEvery(cfg.Vault.PollEvery.Duration)
		}
	}, outboxSections...)
}

// followHistory applies the own history's retention and sampling, and builds
// the sources again (their order, addresses and credentials).
func followHistory(ctx context.Context, live *settings.Live, rec *history.Recorder, fetch *history.Fetcher,
	build func(config.History) ([]history.Source, error), log *slog.Logger) {
	onChange(ctx, live, func(cfg config.Config) {
		srcs, err := build(cfg.History)
		if err != nil {
			log.Error("history settings not applied; the running ones stay", "err", err)
			return
		}
		rec.SetLimits(cfg.History.Retention.Duration, cfg.History.SampleEvery.Duration)
		fetch.SetSources(srcs)
	}, historySections...)
}

// allowSetter is the outbound allowlist of the integrations guard.
type allowSetter interface {
	SetAllowList([]netip.Prefix, []string)
}

// allowPrefixes reads network.allow; empty means the private ranges.
func allowPrefixes(cfg config.Config) ([]netip.Prefix, []string, error) {
	list := cfg.Network.Allow
	if len(list) == 0 {
		list = integrations.DefaultAllowNetworks
	}
	prefixes, hosts, err := integrations.ParseAllow(list)
	if err != nil {
		return nil, nil, err
	}
	if len(prefixes) == 0 {
		// Host names alone add to the private ranges; a list with an address
		// range or an address replaces them.
		prefixes, _, err = integrations.ParseAllow(integrations.DefaultAllowNetworks)
	}
	return prefixes, hosts, err
}

// followNetwork applies network.allow to the guard every outgoing connection
// of an integration goes through; connections already open stay.
func followNetwork(ctx context.Context, live *settings.Live, g allowSetter, log *slog.Logger) {
	onChange(ctx, live, func(cfg config.Config) {
		allow, hosts, err := allowPrefixes(cfg)
		if err != nil {
			log.Error("network.allow not applied; the running list stays", "err", err)
			return
		}
		g.SetAllowList(allow, hosts)
	}, networkSections...)
}

// signInReloader is the authenticator's part that follows the settings.
type signInReloader interface {
	Reload(context.Context, config.Auth) error
}

// followSignIn applies the sign-in settings to the authenticator: the OIDC
// values, the session limits and the trusted proxies. Discovery of the
// provider is done again when the issuer changed; sessions that exist stay.
func followSignIn(ctx context.Context, live *settings.Live, a signInReloader, basic []config.BasicUser, log *slog.Logger) {
	onChange(ctx, live, func(cfg config.Config) {
		c := cfg.Auth
		// The break-glass users come from the environment, read once at
		// start.
		c.Basic.Users = basic
		if err := a.Reload(ctx, c); err != nil {
			log.Error("sign-in settings not applied; the running ones stay", "err", err)
		}
	}, signInSections...)
}

var _ signInReloader = (*auth.Authenticator)(nil)

// followTriage applies the AI targets and task lists, the shortest time
// between runs and the bundle size. A set of targets that cannot be built is
// logged and the running one stays.
func followTriage(ctx context.Context, live *settings.Live, svc *triage.Service, b *triage.Builder, router *ai.Router,
	build func(config.Config) (ai.Routing, error), log *slog.Logger) {
	onChange(ctx, live, func(cfg config.Config) {
		rt, err := build(cfg)
		if err != nil {
			log.Error("triage settings not applied; the running ones stay", "err", err)
			return
		}
		router.Set(rt)
		svc.SetMinInterval(cfg.AI.Tasks.Triage.MinInterval.Duration)
		b.SetMaxBytes(cfg.AI.Tasks.Triage.MaxBundleBytes)
	}, triageSections...)
}

// gateSetter takes the gate settings dispatch applies.
type gateSetter interface{ SetGate(channels.GateConfig) }

// followGate applies the gate switch, pause, judged kinds and timeouts to the
// outbox; the next dispatch uses them. Deliveries already gated keep their
// deadline.
func followGate(ctx context.Context, live *settings.Live, ob gateSetter) {
	onChange(ctx, live, func(cfg config.Config) { ob.SetGate(channels.GateConfigFrom(cfg.Gate)) }, gateSections...)
}
