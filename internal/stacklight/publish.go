package stacklight

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Publisher sends the towers retained to MQTT: one topic per host,
// <prefix>/stacklight/<node>, and <prefix>/stacklight/estate. It publishes
// at start and then only a topic whose payload changed. A host that is gone
// gets its retained message cleared.
type Publisher struct {
	Service *Service
	Pub     Pub
	// PubFor, when set, gives the connection of the broker the settings
	// name (empty is the default broker), asked at every tick, so a
	// replaced connection or a changed choice is picked up. It replaces Pub.
	PubFor func(broker string) Pub
	// Prefix is the mqtt channel's prefix ("homelab").
	Prefix string
	// Ready, when set, is waited on before the first publish. The wiring
	// uses it to hold the towers back until the broker's retained replay
	// after connect has been handled.
	Ready func(ctx context.Context)

	last       map[string]string
	lastBroker string
	started    bool
}

// Pub is what the publisher needs of a broker connection.
type Pub interface {
	Publish(topic string, payload []byte, retained bool) error
}

// Payload is the retained message of one tower. Lamps the tower does not
// have are left out, so a three-lamp tower has no blue or white key.
type Payload struct {
	V      int    `json:"v"`
	Scope  string `json:"scope"` // estate or node
	Node   string `json:"node,omitempty"`
	Name   string `json:"name,omitempty"`
	Lamps  int    `json:"lamps"`
	RateHz int    `json:"rateHz"`
	Red    string `json:"red"`
	Yellow string `json:"yellow"`
	Green  string `json:"green"`
	Blue   string `json:"blue,omitempty"`
	White  string `json:"white,omitempty"`
}

// PayloadOf turns a tower into its MQTT payload.
func PayloadOf(t Tower, scope, node, name string) Payload {
	p := Payload{V: 1, Scope: scope, Node: node, Name: name, Lamps: len(t.Lamps), RateHz: t.RateHz}
	for _, l := range t.Lamps {
		switch l.Colour {
		case Red:
			p.Red = l.State
		case Yellow:
			p.Yellow = l.State
		case Green:
			p.Green = l.State
		case Blue:
			p.Blue = l.State
		case White:
			p.White = l.State
		}
	}
	return p
}

// TopicSegment makes a node id safe as one MQTT topic level: "/", "+" and
// "#" become "_", and the id is lowercased.
func TopicSegment(id string) string {
	return strings.ToLower(strings.NewReplacer("/", "_", "+", "_", "#", "_").Replace(id))
}

func (p *Publisher) topic(level string) string {
	prefix := strings.TrimRight(p.Prefix, "/")
	if prefix == "" {
		prefix = "homelab"
	}
	return prefix + "/stacklight/" + level
}

// Tick computes every tower and publishes the ones that changed since the
// last successful publish. A failed publish is retried on the next tick.
func (p *Publisher) Tick() error {
	snap, err := p.Service.Snapshot(nil)
	if err != nil {
		return err
	}
	want := map[string]string{}
	est, _ := json.Marshal(PayloadOf(snap.Estate, "estate", "", ""))
	want[p.topic("estate")] = string(est)
	for _, n := range snap.NodeList {
		b, _ := json.Marshal(PayloadOf(snap.Nodes[n.ID], "node", n.ID, n.Name))
		want[p.topic(TopicSegment(n.ID))] = string(b)
	}
	pub := p.Pub
	broker := p.Service.Settings().Broker
	if p.PubFor != nil {
		pub = p.PubFor(broker)
	}
	if pub == nil {
		return fmt.Errorf("no MQTT broker is set up")
	}
	// A new broker has none of the retained towers: publish them all.
	if p.last == nil || (p.started && broker != p.lastBroker) {
		p.last = map[string]string{}
	}
	p.started, p.lastBroker = true, broker
	// The first failure ends the tick: the broker is not answering, and
	// trying every remaining topic would wait out one timeout each. Nothing
	// is lost, since p.last only records what was acknowledged and the next
	// tick sends the rest.
	for topic, body := range want {
		if prev, ok := p.last[topic]; ok && prev == body {
			continue
		}
		if err := pub.Publish(topic, []byte(body), true); err != nil {
			return err
		}
		p.last[topic] = body
	}
	for topic := range p.last {
		if _, ok := want[topic]; ok {
			continue
		}
		if err := pub.Publish(topic, nil, true); err != nil {
			return err
		}
		delete(p.last, topic)
	}
	return nil
}

// Run publishes at start (after Ready, if set), after each signal on changed (debounced to one
// tick a second) and every interval, so time-driven changes (a node going
// stale, a window starting) reach the topics too.
func (p *Publisher) Run(ctx context.Context, interval time.Duration, changed ...<-chan struct{}) {
	merged := make(chan struct{}, 1)
	for _, ch := range changed {
		go func(ch <-chan struct{}) {
			for {
				select {
				case <-ctx.Done():
					return
				case <-ch:
					select {
					case merged <- struct{}{}:
					default:
					}
				}
			}
		}(ch)
	}
	if p.Ready != nil {
		p.Ready(ctx)
		if ctx.Err() != nil {
			return
		}
	}
	// A failure is logged when it appears or changes, and the recovery once,
	// not at every tick.
	failing := ""
	tick := func() {
		err := p.Tick()
		switch {
		case err != nil && err.Error() != failing:
			failing = err.Error()
			if p.Service.Log != nil {
				p.Service.Log.Warn("stack light publish", "err", err)
			}
		case err == nil && failing != "":
			failing = ""
			if p.Service.Log != nil {
				p.Service.Log.Info("stack light publishing again")
			}
		}
	}
	tick()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			tick()
		case <-merged:
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
			tick()
		}
	}
}
