package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// A restart from Settings stops run, which then returns errRestart so main
// exits with 75 after the final flush and the database close.
func TestStopAsksForARestart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	var rs restarter
	stop := rs.stopFunc(cancel, stopped, time.Second, quietLog)
	done := make(chan struct{})
	go func() { stop(); close(done) }()
	<-ctx.Done() // run sees the cancel, finishes and closes stopped
	close(stopped)
	<-done
	if err := rs.result(nil); !errors.Is(err, errRestart) {
		t.Fatalf("run returned %v, want errRestart", err)
	}
}

// Without a restart request a clean stop stays nil, and a failure stays itself.
func TestResultWithoutARestart(t *testing.T) {
	var rs restarter
	if err := rs.result(nil); err != nil {
		t.Errorf("clean stop: %v", err)
	}
	boom := errors.New("boom")
	if err := rs.result(boom); !errors.Is(err, boom) {
		t.Errorf("failure: %v", err)
	}
}

func TestExitCodeMapping(t *testing.T) {
	for _, c := range []struct {
		err  error
		code int
	}{{nil, 0}, {errRestart, 75}, {errors.Join(errors.New("x"), errRestart), 75}, {errors.New("boom"), 1}} {
		if got := exitCode(c.err); got != c.code {
			t.Errorf("exitCode(%v) = %d, want %d", c.err, got, c.code)
		}
	}
}

// When run does not finish within the cap, Stop returns anyway and says so.
func TestStopWarnsWhenTheCapIsHit(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	var rs restarter
	stop := rs.stopFunc(func() {}, make(chan struct{}), 20*time.Millisecond, log)
	stop()
	if !strings.Contains(buf.String(), "did not finish") {
		t.Errorf("no warning logged: %q", buf.String())
	}
	if !rs.asked.Load() {
		t.Error("the restart flag is not set")
	}
}
