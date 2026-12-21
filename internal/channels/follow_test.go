package channels_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
)

// FollowThen calls then with the set only after the outbox took it; a set the
// outbox refuses is not passed on.
func TestFollowThenRunsAfterASuccessfulReload(t *testing.T) {
	r := newRig(t)
	o, err := channels.New(r.db, nil, "", channels.DefaultBackoff(), r.clock, nil)
	if err != nil {
		t.Fatal(err)
	}
	good := []channels.Spec{{ID: "hook", Type: "webhook", Enabled: true, Events: []string{"all"}, Channel: &fake{}}}
	bad := []channels.Spec{good[0], good[0]} // the same id twice: refused
	next := make(chan []channels.Spec, 1)
	got := make(chan []channels.Spec, 4)
	notice := make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	channels.FollowThen(ctx, notice, o, func() ([]channels.Spec, []string) { return <-next, nil },
		func(s []channels.Spec) { got <- s }, slog.Default())

	next <- bad
	notice <- struct{}{}
	next <- good
	notice <- struct{}{}
	select {
	case s := <-got:
		if len(s) != 1 || s[0].ID != "hook" || !o.Known("hook") {
			t.Errorf("then got %+v", s)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("then not called after the good set")
	}
	select {
	case s := <-got:
		t.Errorf("then called twice, second with %+v", s)
	case <-time.After(50 * time.Millisecond):
	}
}
