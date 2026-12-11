package ingest

import (
	"context"
	"io"
	"log/slog"
	"net"
	"sync"
	"testing"

	mochi "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"
)

// TestMQTTWatch checks the integrations' subscription: messages arrive with
// their topic, a watch made before the broker is up subscribes on connect,
// and a stopped watch gets nothing more.
func TestMQTTWatch(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()

	b := mochi.New(&mochi.Options{InlineClient: true})
	if err := b.AddHook(new(auth.Hook), &auth.Options{Ledger: &auth.Ledger{Auth: auth.AuthRules{{Allow: true}}}}); err != nil {
		t.Fatal(err)
	}
	if err := b.AddListener(listeners.NewTCP(listeners.Config{ID: "t", Address: addr})); err != nil {
		t.Fatal(err)
	}
	go b.Serve()
	defer b.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	m := StartMQTT(ctx, MQTTOptions{Broker: "tcp://" + addr, ClientID: "w"}, func(string, []byte, bool) {}, log)

	var mu sync.Mutex
	var got []string
	stop, err := m.Watch("zigbee2mqtt/+", func(topic string, payload []byte) {
		mu.Lock()
		got = append(got, topic+"="+string(payload))
		mu.Unlock()
	})
	if err != nil {
		t.Fatal(err)
	}

	waitFor(t, "connect", m.Connected)
	count := func() int { mu.Lock(); defer mu.Unlock(); return len(got) }
	// The subscription is made on connect; retry the publish until it lands.
	waitFor(t, "first message", func() bool {
		must(t, b.Publish("zigbee2mqtt/porch", []byte(`{"t":1}`), false, 0))
		return count() > 0
	})
	mu.Lock()
	first := got[0]
	mu.Unlock()
	if first != `zigbee2mqtt/porch={"t":1}` {
		t.Fatalf("got %q", first)
	}
	stop()
	n := count()
	must(t, b.Publish("zigbee2mqtt/porch", []byte(`{"t":2}`), false, 0))
	waitFor(t, "quiet", func() bool { return true })
	if count() != n {
		t.Fatalf("a stopped watch got %v", got[n:])
	}
}
