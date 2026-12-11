package homeassistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/haclient"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/state"
)

// instance is one running Home Assistant connection.
type instance struct {
	env         integrations.Env
	client      *haclient.Client
	sel         Selection
	defaultNode string
	via         bool

	mu        sync.Mutex
	model     *model
	plan      plan
	states    map[string]haclient.State
	connected bool
}

// registry events that make the instance read the registries again.
var registryEvents = []string{"entity_registry_updated", "device_registry_updated", "area_registry_updated"}

// session is one connection's subscriptions.
type session struct {
	conn     *haclient.Conn
	states   int // subscribe_entities or state_changed subscription
	legacy   bool
	registry map[int]bool
	ids      []string
}

func (i *instance) setConnected(on bool) {
	i.mu.Lock()
	i.connected = on
	i.mu.Unlock()
}

// Run keeps the connection: auth, registries, states, then events until
// the connection drops or ctx ends. The supervisor reconnects with backoff;
// each connection starts from a fresh snapshot.
func (i *instance) Run(ctx context.Context, sink integrations.Sink) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	conn, err := i.client.Connect(ctx)
	if err != nil {
		return errors.New(explain(err))
	}
	defer conn.Close()
	i.setConnected(true)
	defer i.setConnected(false)

	s := &session{conn: conn, registry: map[int]bool{}}
	if err := i.reload(ctx, s, sink); err != nil {
		return err
	}
	for _, ev := range registryEvents {
		cctx, c := context.WithTimeout(ctx, callTimeout)
		id, err := conn.Subscribe(cctx, "subscribe_events", map[string]any{"event_type": ev})
		c()
		if err != nil {
			i.env.Log.Warn("home assistant: cannot follow registry changes", "event", ev, "err", err)
			continue
		}
		s.registry[id] = true
	}

	clk := i.env.Clock
	pingDue := clk.After(pingEvery)
	var pongTimeout, refresh <-chan time.Time
	pong := make(chan error, 1)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-conn.Done():
			return conn.Err()
		case ev := <-conn.Events():
			switch {
			case s.registry[ev.Sub]:
				if refresh == nil {
					refresh = clk.After(refreshAfter)
				}
			case ev.Sub == s.states:
				i.onStates(s, ev.Data, sink)
			}
		case <-pingDue:
			pingDue = nil
			pongTimeout = clk.After(pongWithin)
			go func() {
				pong <- conn.Ping(ctx)
			}()
		case err := <-pong:
			if err != nil {
				return fmt.Errorf("home assistant ping: %w", err)
			}
			pongTimeout = nil
			pingDue = clk.After(pingEvery)
		case <-pongTimeout:
			return fmt.Errorf("home assistant did not answer a ping within %d s", int(pongWithin.Seconds()))
		case <-refresh:
			refresh = nil
			if err := i.reload(ctx, s, sink); err != nil {
				return err
			}
		}
	}
}

// reload reads the registries and states, declares the nodes, and
// subscribes to the selected entities when the selection changed.
func (i *instance) reload(ctx context.Context, s *session, sink integrations.Sink) error {
	cctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	m, err := load(cctx, s.conn)
	if err != nil {
		return err
	}
	p := m.plan(i.sel, i.defaultNode, i.via)
	now := i.env.Clock.Now()
	for _, n := range p.nodes {
		sink.Node(n)
	}
	for _, l := range p.links {
		sink.Link(l)
	}
	sink.Complete("", now)

	i.mu.Lock()
	i.model, i.plan = m, p
	if i.states == nil {
		i.states = map[string]haclient.State{}
	}
	i.mu.Unlock()

	if same(s.ids, p.ids) && (s.states != 0 || len(p.ids) == 0) {
		return nil
	}
	if s.states != 0 {
		if err := s.conn.Unsubscribe(cctx, s.states); err != nil && !haclient.UnknownCommand(err) {
			return err
		}
		s.states = 0
	}
	s.ids = p.ids
	if len(p.ids) == 0 {
		// No entity id would subscribe to every entity.
		return nil
	}
	if !s.legacy {
		id, err := s.conn.Subscribe(cctx, "subscribe_entities", map[string]any{"entity_ids": p.ids})
		if err == nil {
			s.states = id
			return nil
		}
		if !haclient.UnknownCommand(err) {
			return err
		}
		s.legacy = true
	}
	// An older Home Assistant: the snapshot from get_states, then every
	// state_changed, filtered here.
	id, err := s.conn.Subscribe(cctx, "subscribe_events", map[string]any{"event_type": "state_changed"})
	if err != nil {
		return err
	}
	s.states = id
	i.mu.Lock()
	for _, eid := range p.ids {
		if st, ok := m.states[eid]; ok {
			i.states[eid] = st
		}
	}
	i.mu.Unlock()
	i.emit(p.ids, sink)
	return nil
}

func same(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if a[k] != b[k] {
			return false
		}
	}
	return true
}

// onStates applies one state event and writes the changed items.
func (i *instance) onStates(s *session, data []byte, sink integrations.Sink) {
	var changed []string
	i.mu.Lock()
	if s.legacy {
		var ev stateChanged
		if err := decode(data, &ev); err != nil {
			i.env.Log.Warn("home assistant: skipped an unreadable state_changed event", "err", err)
		} else if ev.Data.NewState != nil {
			id := string(ev.Data.EntityID)
			if _, sel := i.plan.targets[id]; sel {
				i.states[id] = *ev.Data.NewState
				changed = []string{id}
			}
		}
	} else {
		c, _, sk, err := apply(i.states, data)
		if err != nil {
			i.env.Log.Warn("home assistant: unreadable state event", "err", err)
		}
		if sk.Count > 0 {
			i.env.Log.Warn("home assistant: skipped unreadable entities in a state event", "skipped", sk.Count, "of", sk.Total, "first", sk.First)
		}
		changed = c
	}
	i.mu.Unlock()
	i.emit(changed, sink)
}

// emit writes the items, and availability, of entities.
func (i *instance) emit(ids []string, sink integrations.Sink) {
	i.mu.Lock()
	m, p := i.model, i.plan
	type out struct {
		v     integrations.ExtValue
		ext   string
		avail bool
		up    bool
	}
	var list []out
	for _, id := range ids {
		t, ok := p.targets[id]
		st, have := i.states[id]
		if !ok || !have || m == nil {
			continue
		}
		list = append(list, out{v: m.value(t, st), ext: t.ext, avail: t.avail && t.ext != "", up: up(st.State)})
	}
	i.mu.Unlock()
	for _, o := range list {
		sink.Item(o.v)
		if o.avail {
			sink.Availability(o.ext, o.up)
		}
	}
}

// Discover lists every device and entity Home Assistant offers, except
// the agent's: devices as nodes ("device:<id>", plus "hass" for the
// instance), entities as items ("entity:<entity_id>") with their domain,
// state and whether the selection brings them in.
func (i *instance) Discover(ctx context.Context) (integrations.Inventory, error) {
	conn, err := i.client.Connect(ctx)
	if err != nil {
		return integrations.Inventory{}, errors.New(explain(err))
	}
	defer conn.Close()
	m, err := load(ctx, conn)
	if err != nil {
		return integrations.Inventory{}, err
	}
	return m.inventory(i.sel, i.defaultNode), nil
}

func (m *model) inventory(sel Selection, defaultNode string) integrations.Inventory {
	inv := integrations.Inventory{Nodes: []integrations.ExtNode{}, Items: []integrations.ExtItem{}}
	p := m.plan(sel, defaultNode, false)
	for _, d := range m.devices {
		if m.agentDev[d.ID] {
			continue
		}
		inv.Nodes = append(inv.Nodes, m.deviceNode(d.ID))
	}
	inv.Nodes = append(inv.Nodes, instanceNode())
	for _, e := range m.entities {
		en := m.entry(e)
		if en.Agent {
			continue
		}
		st := m.states[e.EntityID]
		key := e.EntityID
		if o, ok := sel.Map[e.EntityID]; ok && o.Key != "" {
			key = o.Key
		}
		node := ""
		if e.DeviceID != "" && m.devices[e.DeviceID].ID != "" {
			node = DeviceExt(e.DeviceID)
		}
		name := attrString(st, "friendly_name")
		if name == "" {
			name = e.Name
		}
		_, selected := p.targets[e.EntityID]
		inv.Items = append(inv.Items, integrations.ExtItem{Node: node, Key: key, Name: name, Unit: attrString(st, "unit_of_measurement"),
			Ext: EntityExt(e.EntityID), Class: en.Domain, State: st.State, Selected: selected})
	}
	return inv
}

// Health says whether the websocket is up, and degraded when the
// registries could not be read.
func (i *instance) Health() integrations.InstanceHealth {
	i.mu.Lock()
	defer i.mu.Unlock()
	h := integrations.InstanceHealth{Connected: i.connected}
	if i.model != nil && i.model.fallback != "" {
		h.Degraded, h.Detail = true, i.model.fallback
	}
	return h
}

func (i *instance) Close(ctx context.Context) error { return nil }

// entityFor finds the entity of an item (spec 6.5): an item this instance
// imports by its key (under the instance's own key prefix, so a later
// instance's "ha/<id>/" items are not looked up here); an agent item by its discovery unique_id in the
// entity registry (the hint the ingest saw, else
// server-status-<node>-<key with / as ->), MQTT platform only.
func (i *instance) entityFor(ref integrations.ItemRef) (string, error) {
	i.mu.Lock()
	m, p := i.model, i.plan
	i.mu.Unlock()
	if m == nil {
		return "", errors.New("not connected to Home Assistant yet")
	}
	prefix := i.env.KeyPrefix
	if prefix == "" {
		prefix = KeyPrefix + "/"
	}
	if k, ok := strings.CutPrefix(ref.Key, prefix); ok {
		if e, ok := p.keys[k]; ok {
			return e, nil
		}
		if _, ok := m.states[k]; ok {
			return k, nil
		}
		return "", fmt.Errorf("%w: has no entity for this item", integrations.ErrNoHistory)
	}
	for _, uid := range []string{ref.UniqueID, AgentPrefix + ref.Node + "-" + strings.ReplaceAll(ref.Key, "/", "-")} {
		if uid == "" {
			continue
		}
		for _, e := range m.entities {
			if e.Platform == "mqtt" && e.UniqueID == uid {
				return e.EntityID, nil
			}
		}
	}
	return "", fmt.Errorf("%w: has no entity for this item", integrations.ErrNoHistory)
}

// HistoryRef names the entity an item reads, for the rule test's answer.
func (i *instance) HistoryRef(ref integrations.ItemRef) string {
	e, _ := i.entityFor(ref)
	return e
}

// History reads the recorder for one item.
func (i *instance) History(ctx context.Context, ref integrations.ItemRef, from, to time.Time) ([]integrations.Point, error) {
	entity, err := i.entityFor(ref)
	if err != nil {
		return nil, err
	}
	raw, err := i.client.History(ctx, []string{entity}, from, to)
	if err != nil {
		return nil, err
	}
	pts := raw[entity]
	if len(pts) == 0 {
		return nil, fmt.Errorf("%w: recorded nothing for %s", integrations.ErrNoHistory, entity)
	}
	out := make([]integrations.Point, len(pts))
	for k, pt := range pts {
		out[k] = toPoint(pt)
	}
	return out, nil
}

func decode(data []byte, v any) error { return json.Unmarshal(data, v) }

// toPoint reads a recorded state: a number or on/off as a value, anything
// else as text.
func toPoint(p haclient.Point) integrations.Point {
	_, num, _ := state.ParseValue(p.State, "")
	if num != nil {
		return integrations.Point{At: p.At, Value: *num}
	}
	return integrations.Point{At: p.At, Text: p.State}
}
