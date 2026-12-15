package declarative

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/tidwall/gjson"

	"github.com/giovi321/panopticon/internal/integrations"
)

// MQTTID is the type id of the MQTT JSON listener.
const MQTTID = "mqtt_json"

type mqttType struct{}

func init() { integrations.Register(mqttType{}) }

func (mqttType) Manifest() integrations.Manifest {
	return integrations.Manifest{
		ID:            MQTTID,
		Name:          "MQTT JSON",
		Description:   "Listen to JSON messages on the MQTT broker and map them to nodes and values, without code",
		Version:       "1.0",
		Docs:          "integrations/mqtt-json/",
		Mode:          integrations.ModePush,
		Capabilities:  []string{integrations.CapDiscovery, integrations.CapAvailability, "catalog"},
		KeyPrefix:     "mqtt",
		SchemaVersion: 1,
		AutoAdd:       true,
		Merge:         false,
		Icon:          "radio",
	}
}

const (
	fTopic     = "topic"
	fBroker    = "broker"
	fGoneAfter = "gone_after"
)

func (mqttType) Schema() integrations.Schema {
	return integrations.Schema{Fields: []integrations.Field{
		{Key: fBroker, Label: "MQTT broker", Type: integrations.FieldString, Widget: integrations.BrokerWidget,
			Help: "The MQTT broker integration to listen on. Empty uses the default broker"},
		{Key: fTopic, Label: "Topic", Type: integrations.FieldString, Required: true, Placeholder: "zigbee2mqtt/+",
			Help: "An MQTT topic filter on that broker. + matches one level, # the rest"},
		{Key: fNodes, Label: "Mapping", Type: integrations.FieldObject, Required: true, Group: "Mapping", Placeholder: `[{"ext": "z2m-{{ index .topic 1 }}", "kind": "device", "items": [{"key": "temperature", "value": "temperature", "unit": "C"}]}]`,
			Help: "A list of node blocks: ext, name, kind, parent, items. Templates see the message fields and .topic, the topic levels"},
		{Key: fGoneAfter, Label: "Gone after silence of", Type: integrations.FieldDuration, Group: "Mapping", Advanced: true,
			Help: "An object with no message for this long counts as gone. Empty or 0 never"},
	}}
}

// ValidTopicFilter checks an MQTT topic filter.
func ValidTopicFilter(f string) error {
	if f == "" || len(f) > 256 || strings.ContainsRune(f, 0) {
		return errors.New("1 to 256 characters")
	}
	parts := strings.Split(f, "/")
	for k, p := range parts {
		switch {
		case p == "#" && k != len(parts)-1:
			return errors.New("# is only allowed as the last level")
		case strings.ContainsAny(p, "#+") && p != "#" && p != "+":
			return errors.New("+ and # must be a whole level")
		}
	}
	return nil
}

func (mqttType) Validate(cfg integrations.Config) error {
	if err := ValidTopicFilter(cfg.String(fTopic)); err != nil {
		return fmt.Errorf("config.%s: %v", fTopic, err)
	}
	if _, err := ParseMapping(cfg[fNodes]); err != nil {
		return err
	}
	if cfg.Duration(fGoneAfter, 0) < 0 {
		return fmt.Errorf("config.%s: a duration like 24h", fGoneAfter)
	}
	return nil
}

func topicData(topic string) map[string]any {
	parts := strings.Split(topic, "/")
	levels := make([]any, len(parts))
	for k, p := range parts {
		levels[k] = p
	}
	return map[string]any{"topic": levels, "topic_str": topic}
}

// busOf is the connection of the broker an instance names (empty is the
// default broker), nil while there is none.
func busOf(env integrations.Env, broker string) integrations.MQTTBus {
	switch {
	case env.MQTTBroker != nil:
		return env.MQTTBroker(broker)
	case broker == "" && env.MQTT != nil:
		return env.MQTT()
	}
	return nil
}

// notConnected says why there is no usable connection: the broker is gone or
// disabled, or it is not reachable now.
func notConnected(bus integrations.MQTTBus, broker string) string {
	if p, ok := bus.(integrations.BusProblem); ok {
		if err := p.Problem(); err != nil {
			return err.Error() + "; choose one in Settings > Integrations > MQTT broker"
		}
		return "the MQTT broker is not connected; check it in Settings > Integrations > MQTT broker"
	}
	if broker != "" {
		return fmt.Sprintf("not connected to MQTT broker %q; check it in Settings > Integrations > MQTT broker", broker)
	}
	return "Panopticon is not connected to an MQTT broker; add one in Settings > Integrations > MQTT broker"
}

// sample waits for one message on filter, for at most wait.
func sample(ctx context.Context, env integrations.Env, broker, filter string, wait time.Duration) (topic string, payload []byte, err error) {
	bus := busOf(env, broker)
	if bus == nil || !bus.Connected() {
		return "", nil, errors.New(notConnected(bus, broker))
	}
	type msg struct {
		topic   string
		payload []byte
	}
	got := make(chan msg, 1)
	stop, err := bus.Watch(filter, func(t string, p []byte) {
		select {
		case got <- msg{t, append([]byte(nil), p...)}:
		default:
		}
	})
	if err != nil {
		return "", nil, err
	}
	defer stop()
	for {
		select {
		case m := <-got:
			if !gjson.ValidBytes(m.payload) {
				continue
			}
			return m.topic, m.payload, nil
		case <-ctx.Done():
			return "", nil, ctx.Err()
		case <-env.Clock.After(wait):
			return "", nil, nil
		}
	}
}

const sampleWait = 5 * time.Second

func (mqttType) Test(ctx context.Context, cfg integrations.Config, env integrations.Env) integrations.TestResult {
	m, err := ParseMapping(cfg[fNodes])
	if err != nil {
		return integrations.TestResult{Summary: err.Error()}
	}
	m.Quiet = true
	topic, doc, err := sample(ctx, env, cfg.String(fBroker), cfg.String(fTopic), sampleWait)
	if err != nil {
		return integrations.TestResult{Summary: err.Error() + "."}
	}
	if doc == nil {
		return integrations.TestResult{OK: true, Summary: fmt.Sprintf("Connected to the broker. No JSON message on %s in %d s, so the mapping was not tried; it is checked on the first message.",
			cfg.String(fTopic), int(sampleWait.Seconds()))}
	}
	res := m.Apply(doc, topicData(topic), env.Clock.Now())
	sum := fmt.Sprintf("A message on %s mapped to %d nodes, %d values, %d links", topic, len(res.Nodes), len(res.Values), len(res.Links))
	counts := map[string]int{"nodes": len(res.Nodes), "items": len(res.Values), "links": len(res.Links)}
	if len(res.Problems) > 0 {
		return integrations.TestResult{Summary: sum + ". Not mapped: " + strings.Join(res.Problems, "; ") + ".", Counts: counts}
	}
	if len(res.Nodes) == 0 {
		return integrations.TestResult{Summary: sum + ". The mapping found no node in it; check for_each and ext.", Counts: counts}
	}
	return integrations.TestResult{OK: true, Summary: sum + ".", Counts: counts}
}

func (mqttType) Catalog(ctx context.Context, cfg integrations.Config, env integrations.Env) (integrations.Catalog, error) {
	m, err := ParseMapping(cfg[fNodes])
	if err != nil {
		return integrations.Catalog{}, err
	}
	m.Quiet = true
	topic, doc, err := sample(ctx, env, cfg.String(fBroker), cfg.String(fTopic), sampleWait)
	if err != nil {
		return integrations.Catalog{}, err
	}
	if doc == nil {
		return integrations.Catalog{Data: Preview{Response: "No JSON message arrived in " + sampleWait.String() + ".", Items: []Entry{}}}, nil
	}
	res := m.Apply(doc, topicData(topic), env.Clock.Now())
	return integrations.Catalog{Nodes: res.Nodes, Data: previewOf(doc, 0, res)}, nil
}

func (mqttType) New(cfg integrations.Config, env integrations.Env) (integrations.Instance, error) {
	m, err := ParseMapping(cfg[fNodes])
	if err != nil {
		return nil, err
	}
	m.Quiet = true
	return &mqttInstance{m: m, env: env, broker: cfg.String(fBroker), filter: cfg.String(fTopic), goneAfter: cfg.Duration(fGoneAfter, 0), seen: map[string]time.Time{}}, nil
}

type mqttInstance struct {
	m         *Compiled
	env       integrations.Env
	broker    string
	filter    string
	goneAfter time.Duration

	mu       sync.Mutex
	bus      integrations.MQTTBus
	watching bool
	seen     map[string]time.Time
	nodes    map[string]integrations.ExtNode
	problems []string
}

const busPoll = 2 * time.Second

func (i *mqttInstance) Run(ctx context.Context, sink integrations.Sink) error {
	var bus integrations.MQTTBus
	for bus == nil {
		bus = busOf(i.env, i.broker)
		if bus != nil {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-i.env.Clock.After(busPoll):
		}
	}
	stop, err := bus.Watch(i.filter, func(topic string, payload []byte) { i.handle(sink, topic, payload) })
	if err != nil {
		return err
	}
	defer stop()
	i.mu.Lock()
	i.bus, i.watching = bus, true
	i.mu.Unlock()
	defer func() {
		i.mu.Lock()
		i.watching = false
		i.mu.Unlock()
	}()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-i.env.Clock.After(time.Minute):
			i.sweepGone(sink)
		}
	}
}

func (i *mqttInstance) handle(sink integrations.Sink, topic string, payload []byte) {
	if !gjson.ValidBytes(payload) {
		return
	}
	if t := strings.TrimSpace(string(payload)); t == "" || (t[0] != '{' && t[0] != '[') {
		return
	}
	now := i.env.Clock.Now()
	res := i.m.Apply(payload, topicData(topic), now)
	res.Emit(sink, false, now)
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.nodes == nil {
		i.nodes = map[string]integrations.ExtNode{}
	}
	for _, n := range res.Nodes {
		i.seen[n.Ext] = now
		i.nodes[n.Ext] = n
	}
	i.problems = res.Problems
}

func (i *mqttInstance) sweepGone(sink integrations.Sink) {
	if i.goneAfter <= 0 {
		return
	}
	now := i.env.Clock.Now()
	i.mu.Lock()
	var gone []string
	for ext, at := range i.seen {
		if now.Sub(at) >= i.goneAfter {
			gone = append(gone, ext)
			delete(i.seen, ext)
		}
	}
	i.mu.Unlock()
	for _, ext := range gone {
		sink.Gone(ext, now)
	}
}

func (i *mqttInstance) Discover(context.Context) (integrations.Inventory, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	inv := integrations.Inventory{}
	for _, n := range i.nodes {
		inv.Nodes = append(inv.Nodes, n)
	}
	return inv, nil
}

func (i *mqttInstance) Health() integrations.InstanceHealth {
	i.mu.Lock()
	bus, watching, problems := i.bus, i.watching, i.problems
	i.mu.Unlock()
	h := integrations.InstanceHealth{Connected: watching && bus != nil && bus.Connected()}
	if p, ok := bus.(integrations.BusProblem); ok {
		if err := p.Problem(); err != nil {
			// The broker is gone or disabled: the watch waits for it.
			h.Degraded, h.Detail = true, err.Error()
			return h
		}
	}
	if len(problems) > 0 {
		h.Degraded, h.Detail = true, "not mapped: "+strings.Join(problems, "; ")
	}
	return h
}

func (i *mqttInstance) Close(context.Context) error { return nil }
