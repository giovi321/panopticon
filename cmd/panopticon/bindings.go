package main

import (
	"log/slog"
	"time"

	"github.com/giovi321/panopticon/internal/bindings"
	"github.com/giovi321/panopticon/internal/demo"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

// startBindings registers the binding providers and loads the map node
// bindings. A new source registers its provider here: a Docker
// listing can replace bindings.Docker, and an integration type needs no
// provider of its own, since bindings.Integrations reads every instance's
// objects. With -demo it binds a few sample nodes once.
func startBindings(db *store.Store, st *state.State, im *integrations.Manager, demoMode bool,
	now func() time.Time, log *slog.Logger) (*bindings.Service, error) {
	reg := bindings.NewRegistry()
	providers := []bindings.Provider{
		bindings.AgentHosts{St: st},
		bindings.HostItems{St: st},
		bindings.SystemdUnits{St: st},
		bindings.Probes{St: st},
		bindings.Docker{St: st},
	}
	if im != nil {
		providers = append(providers, bindings.Integrations{M: im, St: st})
	}
	for _, p := range providers {
		if err := reg.Register(p); err != nil {
			return nil, err
		}
	}
	svc := bindings.New(db, st, reg, now, log)
	if err := svc.Load(); err != nil {
		return nil, err
	}
	if demoMode {
		if err := demo.SeedBindings(st, svc, now()); err != nil {
			return nil, err
		}
	}
	return svc, nil
}
