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

	"github.com/giovi321/panopticon/internal/state"
)

// TestMQTTEndToEnd runs a real broker in the process: a retained discovery
// config and availability are waiting before Panopticon connects, then live
// values arrive. Username and password are checked by the broker.
func TestMQTTEndToEnd(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()

	b := mochi.New(&mochi.Options{InlineClient: true})
	if err := b.AddHook(new(auth.Hook), &auth.Options{Ledger: &auth.Ledger{
		Auth: auth.AuthRules{{Username: "panopticon", Password: "secret-for-tests", Allow: true}},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := b.AddListener(listeners.NewTCP(listeners.Config{ID: "t", Address: addr})); err != nil {
		t.Fatal(err)
	}
	go b.Serve()
	defer b.Close()

	disc := `{"name":"CPU usage","state_topic":"server-status/heron/cpu_usage","unit_of_measurement":"%","state_class":"measurement","device":{"identifiers":["server-status-heron"],"name":"HERON"}}`
	must(t, b.Publish("homeassistant/sensor/heron/heron_cpu_usage/config", []byte(disc), true, 0))
	must(t, b.Publish("server-status/heron/availability", []byte("online"), true, 0))

	now := time.Now().UTC()
	st := state.New(func() time.Time { return now }, 5*time.Minute)
	ss := &ServerStatus{Base: "server-status", Discovery: "homeassistant", State: st, Now: func() time.Time { return now }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	bad := StartMQTT(ctx, MQTTOptions{Broker: "tcp://" + addr, Username: "panopticon", Password: "wrong", ClientID: "bad", Topics: ss.Topics()}, ss.Handle, log)
	m := StartMQTT(ctx, MQTTOptions{Broker: "tcp://" + addr, Username: "panopticon", Password: "secret-for-tests", ClientID: "p", Topics: ss.Topics()}, ss.Handle, log)

	waitFor(t, "connect", m.Connected)
	waitFor(t, "retained availability", func() bool {
		n := st.Nodes()
		return len(n) == 1 && n[0].Name == "HERON" && n[0].Availability == "online"
	})
	if bad.Connected() {
		t.Fatal("broker accepted a wrong password")
	}

	must(t, b.Publish("server-status/heron/cpu_usage", []byte("7.25"), false, 0))
	waitFor(t, "live value", func() bool { h := st.Hosts(); return len(h) == 1 && h[0].CPU != nil && *h[0].CPU == 7.3 })
	if h := st.Hosts()[0]; h.State != "up" {
		t.Fatalf("host %+v", h)
	}
	it := st.Items("heron")[0]
	if it.Name != "CPU usage" || it.Unit != "%" {
		t.Fatalf("item %+v", it)
	}

	must(t, b.Publish("server-status/heron/availability", []byte("offline"), true, 0))
	waitFor(t, "offline", func() bool { return st.Hosts()[0].State == "down" })
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// waitFor polls for delivery across the network; it does not stand in for a
// timed business rule.
func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}
