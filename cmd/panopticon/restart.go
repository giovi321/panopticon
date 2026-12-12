package main

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"
)

// restartExit is the exit status after a restart asked for in Settings:
// nonzero, so a restart policy of on-failure starts Panopticon again.
const restartExit = 75

// errRestart is what run returns after a restart was asked for.
var errRestart = errors.New("restart requested")

// restarter ties the restart request of the API to run's return value.
type restarter struct{ asked atomic.Bool }

// stopFunc returns the API's Stop: it marks the restart, ends the services and
// waits until run has finished (after the final flush and the database close),
// for at most limit.
func (r *restarter) stopFunc(stop context.CancelFunc, stopped <-chan struct{}, limit time.Duration, log *slog.Logger) func() {
	return func() {
		r.asked.Store(true)
		stop()
		select {
		case <-stopped:
		case <-time.After(limit):
			log.Warn("stop did not finish in time; exiting anyway", "limit", limit)
		}
	}
}

// result is what run returns: errRestart after a restart request, else err.
func (r *restarter) result(err error) error {
	if err == nil && r.asked.Load() {
		return errRestart
	}
	return err
}

// exitCode maps run's result to the process exit status.
func exitCode(err error) int {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errRestart):
		return restartExit
	}
	return 1
}
