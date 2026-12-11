package ingest

import (
	"context"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	mochi "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"
	"github.com/mochi-mqtt/server/v2/packets"

	"github.com/giovi321/panopticon/internal/state"
)

// TestAgentContractEndToEnd runs a real broker: the retained manifest and
// maintenance request wait on the broker before Panopticon connects, a live
// start event follows, and a refresh published by Panopticon reaches a fake
// agent whose answer is recorded.
func TestAgentContractEndToEnd(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	b := mochi.New(&mochi.Options{InlineClient: true})
	must(t, b.AddHook(new(auth.AllowHook), nil))
	must(t, b.AddListener(listeners.NewTCP(listeners.Config{ID: "t", Address: addr})))
	go b.Serve()
	defer b.Close()

	must(t, b.Publish("server-status/web-vm/availability", []byte("online"), true, 0))
	must(t, b.Publish("server-status/web-vm/panopticon/manifest", []byte(manifestWeb), true, 0))
	must(t, b.Publish("server-status/web-vm/panopticon/maintenance",
		[]byte(`{"v":1,"on":true,"at":"2026-12-07T09:59:00Z","until":"2026-12-07T11:00:00Z","reason":"disk swap"}`), true, 0))

	// The fake agent answers refresh like server-status-go does.
	refreshes := make(chan string, 4)
	must(t, b.Subscribe("server-status/web-vm/cmd/+", 1, func(_ *mochi.Client, _ packets.Subscription, pk packets.Packet) {
		if pk.FixedHeader.Retain {
			return
		}
		refreshes <- string(pk.Payload)
		_ = b.Publish("server-status/web-vm/cmd/refresh/result", []byte(`{"ok":true,"message":"refresh queued"}`), false, 0)
	}))

	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	st := state.New(clock, 5*time.Minute)
	ss := &ServerStatus{Base: "server-status", Discovery: "homeassistant", State: st, Now: clock}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	m := StartMQTT(ctx, MQTTOptions{Broker: "tcp://" + addr, ClientID: "p", Topics: ss.Topics()}, ss.Handle, log)
	waitFor(t, "connect", m.Connected)

	waitFor(t, "retained manifest and maintenance", func() bool {
		a, ok := st.Agent("web-vm")
		return ok && a.Kind == "vm" && a.Maintenance != nil && a.Maintenance.Reason == "disk swap"
	})
	if d := st.StaleAfterFor("web-vm"); d != 3*time.Minute {
		t.Fatalf("stale after %v", d)
	}

	must(t, b.Publish("server-status/web-vm/panopticon/event",
		[]byte(`{"v":1,"event":"start","at":"2026-12-07T10:00:00Z","boot":"2026-12-07T09:59:30Z","started":"2026-12-07T09:59:58Z","version":"v1.5.1"}`), false, 0))
	waitFor(t, "start event", func() bool { a, _ := st.Agent("web-vm"); return a.Version == "v1.5.1" })

	must(t, m.Publish(ss.CommandTopic("web-vm", "refresh"), []byte("1"), false))
	select {
	case p := <-refreshes:
		if p != "1" {
			t.Fatalf("refresh payload %q", p)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the agent never got the refresh")
	}
	waitFor(t, "result", func() bool {
		a, _ := st.Agent("web-vm")
		return a.LastCommand != nil && a.LastCommand.OK && a.LastCommand.Name == "refresh"
	})
}
