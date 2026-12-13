package channels_test

import (
	"strings"
	"sync"
	"testing"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/engine"
)

// recPub records what is published on one broker.
type recPub struct {
	mu     sync.Mutex
	topics []string
}

func (r *recPub) Publish(topic string, _ []byte, _ bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.topics = append(r.topics, topic)
	return nil
}

func (r *recPub) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.topics)
}

// An mqtt channel publishes on the broker its settings name; empty is the
// default broker. The broker is asked for at every send.
func TestMQTTChannelHonoursItsBroker(t *testing.T) {
	def, edge := &recPub{}, &recPub{}
	pubs := channels.Publishers(func(id string) channels.Publisher {
		if id == "edge" {
			return edge
		}
		if id == "" {
			return def
		}
		return nil
	})
	build := func(id string, settings map[string]any) channels.Spec {
		spec, err := channels.Build(config.Channel{ID: id, Type: "mqtt", Events: []string{"all"}, Settings: settings}, pubs, nil)
		if err != nil {
			t.Fatal(err)
		}
		return spec
	}
	r := newRig(t)
	r.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	o := r.outbox(build("onedge", map[string]any{"prefix": "homelab", "broker": "edge"}), build("ondefault", map[string]any{"prefix": "homelab"}))
	r.feed("orion", "disk", "95")
	step(t, o, "onedge")
	step(t, o, "ondefault")
	if edge.count() == 0 || def.count() == 0 {
		t.Fatalf("edge %d messages, default %d: each channel must publish on its own broker", edge.count(), def.count())
	}
	for _, p := range [][]string{edge.topics, def.topics} {
		if len(p) != 2 || !strings.HasPrefix(p[0], "homelab/issues/") {
			t.Fatalf("topics %v", p)
		}
	}
}

func TestMQTTChannelBrokerSettingAndNoBroker(t *testing.T) {
	spec, err := channels.Build(config.Channel{ID: "bus", Type: "mqtt", Settings: map[string]any{"broker": "edge"}}, channels.Fixed(&recPub{}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if spec.Settings["broker"] != "edge" {
		t.Fatalf("the broker is part of the shown settings: %v", spec.Settings)
	}
	if _, err := channels.Build(config.Channel{ID: "bus", Type: "mqtt"}, nil, nil); err == nil || !strings.Contains(err.Error(), "MQTT broker") {
		t.Fatalf("an enabled mqtt channel with no broker support: %v", err)
	}
}
