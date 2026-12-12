package tracker_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/tracker"
)

// countingStore counts read-back passes through Notes.
type countingStore struct {
	tracker.Store
	polls atomic.Int64
}

func (c *countingStore) Notes() ([]tracker.NoteRef, error) {
	c.polls.Add(1)
	return c.Store.Notes()
}

// A new read-back interval applies to the running loop.
func TestSetPollEveryChangesTheRunningLoop(t *testing.T) {
	r := newRig(t)
	cs := &countingStore{Store: r.db}
	v := tracker.New(r.dir, testLoc(t), cs, r.eng, r.clock, quiet)
	v.PollEvery = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go v.Run(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for cs.polls.Load() < 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if cs.polls.Load() != 1 {
		t.Fatalf("polls at start: %d", cs.polls.Load())
	}
	time.Sleep(100 * time.Millisecond)
	if cs.polls.Load() != 1 {
		t.Fatalf("polled again within the hour: %d", cs.polls.Load())
	}
	v.SetPollEvery(20 * time.Millisecond)
	for cs.polls.Load() < 4 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := cs.polls.Load(); n < 4 {
		t.Fatalf("polls after the change: %d", n)
	}
	v.SetPollEvery(0) // refused: the interval in force stays
	if v.Interval() != 20*time.Millisecond {
		t.Errorf("interval %v", v.Interval())
	}
}
