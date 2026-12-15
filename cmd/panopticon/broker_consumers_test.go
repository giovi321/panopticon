package main

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/brokerref"
	"github.com/giovi321/panopticon/internal/triage"
)

// namedPS is a broker connection that records what reaches it.
type namedPS struct {
	mu     sync.Mutex
	topics []string
	subs   []string
}

func (p *namedPS) Publish(topic string, _ []byte, _ bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.topics = append(p.topics, topic)
	return nil
}

func (p *namedPS) Subscribe(topic string, _ func([]byte)) (func(), error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.subs = append(p.subs, topic)
	return func() {}, nil
}

func (p *namedPS) seen() ([]string, []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.topics...), append([]string(nil), p.subs...)
}

// An MQTT target publishes its request and listens for the reply on the
// broker its config names; empty is the default broker.
func TestMQTTTargetUsesItsBroker(t *testing.T) {
	def, edge := &namedPS{}, &namedPS{}
	d := aiDeps{Log: slog.New(slog.NewTextHandler(io.Discard, nil)), MQ: func(id string) triage.PubSub {
		if id == "edge" {
			return edge
		}
		return def
	}}
	run := func(broker string) {
		tc := ai.TargetConfig{ID: "m1", Type: ai.TypeMQTT, Enabled: true, ManagedBy: "ui",
			MQTT: &ai.MQTTConfig{Prefix: "homelab/triage", Broker: broker}}
		tgt, err := buildTarget(tc, d.resolver(""), d, "")
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		tgt.Run(ctx, ai.Request{Kind: ai.KindTriage, Session: "s1", Data: &triage.Bundle{}})
	}
	run("edge")
	if pub, sub := edge.seen(); len(pub) != 1 || !strings.HasPrefix(pub[0], "homelab/triage/requests/") || len(sub) != 1 || sub[0] != "homelab/triage/replies/s1" {
		t.Fatalf("edge got publishes %v, subscriptions %v", pub, sub)
	}
	if pub, sub := def.seen(); len(pub)+len(sub) != 0 {
		t.Fatalf("the default broker got traffic meant for edge: %v %v", pub, sub)
	}
	run("")
	if pub, _ := def.seen(); len(pub) != 1 {
		t.Fatalf("an empty broker goes to the default broker: %v", pub)
	}
}

// A target of the config file that names a missing broker is built (the
// instances can be added later) and the problem is logged.
func TestMQTTTargetWithMissingBrokerIsReported(t *testing.T) {
	brokerref.SetCheck(func(string) bool { return false })
	t.Cleanup(func() { brokerref.SetCheck(nil) })
	var buf strings.Builder
	d := aiDeps{Log: slog.New(slog.NewTextHandler(&buf, nil)), MQ: func(string) triage.PubSub { return &namedPS{} }}
	tc := ai.TargetConfig{ID: "m1", Type: ai.TypeMQTT, Enabled: true, MQTT: &ai.MQTTConfig{Prefix: "homelab/triage", Broker: "nope"}}
	if _, err := buildTarget(tc, d.resolver(""), d, ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `broker \"nope\" is not an MQTT broker integration`) {
		t.Fatalf("log: %s", buf.String())
	}
	if _, err := buildTarget(tc, d.resolver(""), aiDeps{Log: d.Log}, ""); err == nil || !strings.Contains(err.Error(), "MQTT broker") {
		t.Fatalf("no broker support: %v", err)
	}
}

// The cleanup of the old issue topics runs on the broker of its channel, and
// a broker that is not connected yet is waited for.
func TestClearOldIssueTopicsOnAChosenBroker(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	db := &fakeOldStore{meta: map[string]string{}, ids: []int64{3}}
	def, edge := &fakeOldPub{}, &fakeOldPub{}
	up := make(chan struct{})
	conn := func() brokerConn {
		select {
		case <-up:
			return fixedConn{edge, func() bool { return true }}
		default:
			return fixedConn{edge, func() bool { return false }}
		}
	}
	done := make(chan error, 1)
	go func() {
		done <- clearOldIssueTopicsOn(context.Background(), db, oldTopicsKeyFor("edge"), conn, "homelab", time.Millisecond, log)
	}()
	time.Sleep(20 * time.Millisecond)
	if len(edge.topics) != 0 {
		t.Fatal("published before the broker was connected")
	}
	close(up)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if len(edge.topics) != 1 || edge.topics[0] != "homelab/problems/3" || len(def.topics) != 0 {
		t.Fatalf("edge %v, default %v", edge.topics, def.topics)
	}
	if _, ok := db.meta[oldTopicsKey+":edge"]; !ok || db.meta[oldTopicsKey] != "" {
		t.Fatalf("meta %v: the default broker's key must stay free", db.meta)
	}
}
