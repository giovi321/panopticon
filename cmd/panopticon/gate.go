package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/gate"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/topo"
)

// startGate runs the notification gate's decision worker beside triage, with
// the router the AI tasks use. The worker reads the live settings at every
// step, so switching gate.enabled or changing a time reaches it without a
// restart. ob may be nil (no channels). The worker only decides rows the
// outbox wrote as gated; the outbox itself releases a row at its deadline.
func startGate(ctx context.Context, live *settings.Live, db *store.Store, router gate.Runner, eng *engine.Engine, ob *channels.Outbox,
	st *state.State, links func() []topo.Link, now func() time.Time, log *slog.Logger) *gate.Service {
	svc := &gate.Service{
		Store:  db,
		Router: router,
		Config: func() gate.Config { return gate.ConfigOf(live.Get().Config) },
		Now:    now,
		Log:    log,
		Links:  links,
	}
	if eng != nil {
		svc.Notes = func(issueID int64, text string) error {
			return eng.AddNote(issueID, engine.EvGateHold, "gate", text)
		}
	}
	if st != nil {
		svc.Item = func(node, key string) (state.Item, bool) {
			for _, it := range st.Items(node) {
				if it.Key == key {
					return it, true
				}
			}
			return state.Item{}, false
		}
	}
	// The outbox pokes the worker after a commit that wrote gated rows, so an
	// availability event is decided at once instead of at the next poll.
	if ob != nil {
		ob.SetOnGated(svc.Poke)
	}
	if tt, ok := router.(interface{ TaskTargets(string) []string }); ok && len(tt.TaskTargets(ai.TaskNotifyGate)) == 0 {
		log.Warn("no notify-gate target enabled: with the gate on, every gated event is sent unjudged")
	}
	go svc.Run(ctx)
	startBackstops(ctx, svc, db, ob, now, log)
	return svc
}

// startBackstops runs the gate's backstops on their own tick next to the
// worker: the late review, the maximum hold, the hold-rate alarm and the
// monthly summary. They read the same live settings as the worker.
func startBackstops(ctx context.Context, svc *gate.Service, db *store.Store, ob *channels.Outbox, now func() time.Time, log *slog.Logger) *gate.Backstops {
	bs := &gate.Backstops{Svc: svc, Store: db, Config: svc.Config, Now: now, Log: log}
	if ob != nil {
		bs.Notices = ob
	}
	go bs.Run(ctx)
	return bs
}
