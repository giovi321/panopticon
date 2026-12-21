package channels

import (
	"context"
	"log/slog"
)

// Follow reloads the outbox's channels each time notice fires, until ctx
// ends. next returns the channels and the paging channels as the settings say
// now. A set the outbox refuses is logged and the running one stays. notice
// should already be subscribed, so a change that arrives before the goroutine
// starts is not missed. Follow returns at once.
func Follow(ctx context.Context, notice <-chan struct{}, o *Outbox, next func() ([]Spec, []string), log *slog.Logger) {
	FollowThen(ctx, notice, o, next, nil, log)
}

// FollowThen is Follow that calls then with each set the outbox took, after
// the reload; a refused set is not passed on. then may be nil.
func FollowThen(ctx context.Context, notice <-chan struct{}, o *Outbox, next func() ([]Spec, []string), then func([]Spec), log *slog.Logger) {
	if log == nil {
		log = slog.Default()
	}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-notice:
				specs, paging := next()
				if err := o.Reload(specs, paging); err != nil {
					log.Error("channels not reloaded; the running ones stay", "err", err)
					continue
				}
				log.Info("channels reloaded", "channels", len(specs))
				if then != nil {
					then(specs)
				}
			}
		}
	}()
}
