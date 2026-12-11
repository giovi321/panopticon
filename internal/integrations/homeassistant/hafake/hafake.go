// Package hafake is a scripted Home Assistant for tests and for -demo: the
// websocket API (auth, registries, get_states, subscribe_entities,
// subscribe_events, ping) and the recorder's REST history. It holds no
// real data and reaches no network.
package hafake

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/giovi321/panopticon/internal/haclient"
)

// Fake is one scripted Home Assistant. Change its fields only through
// its methods once it serves.
type Fake struct {
	Token   string
	Version string

	mu       sync.Mutex
	areas    []haclient.Area
	devices  []haclient.Device
	entities []haclient.Entity
	states   map[string]haclient.State
	history  map[string][]haclient.Point
	now      func() time.Time
	conns    map[*client]bool

	// Behaviour switches.
	registryAdminOnly bool
	noSubscribeEntity bool
	noPong            bool
	// Calls counts commands by type.
	calls map[string]int
}

type client struct {
	ws   *websocket.Conn
	wmu  sync.Mutex
	ents map[int][]string // subscribe_entities id -> filter
	evs  map[int]string   // subscribe_events id -> event type
}

// New returns an empty fake.
func New(token string) *Fake {
	return &Fake{Token: token, Version: "2026.12.1", states: map[string]haclient.State{}, history: map[string][]haclient.Point{},
		conns: map[*client]bool{}, calls: map[string]int{}, now: func() time.Time { return time.Now().UTC() }}
}

// SetNow sets the clock states are stamped with.
func (f *Fake) SetNow(now func() time.Time) {
	f.mu.Lock()
	f.now = now
	f.mu.Unlock()
}

// AdminOnlyRegistries makes the registry lists answer unauthorized, as
// they would if Home Assistant ever made them admin-only.
func (f *Fake) AdminOnlyRegistries(on bool) { f.mu.Lock(); f.registryAdminOnly = on; f.mu.Unlock() }

// OldVersion makes subscribe_entities unknown, as before Home Assistant
// 2022.4.
func (f *Fake) OldVersion(on bool) { f.mu.Lock(); f.noSubscribeEntity = on; f.mu.Unlock() }

// NoPong makes pings go unanswered.
func (f *Fake) NoPong(on bool) { f.mu.Lock(); f.noPong = on; f.mu.Unlock() }

// Calls returns how often a command was received.
func (f *Fake) Calls(typ string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[typ]
}

// Connections counts the open websockets.
func (f *Fake) Connections() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.conns)
}

// AddArea adds an area.
func (f *Fake) AddArea(id, name string) {
	f.mu.Lock()
	f.areas = append(f.areas, haclient.Area{AreaID: id, Name: name})
	f.mu.Unlock()
}

// Device describes a device to add.
type Device struct {
	ID, Name, Area, Manufacturer, Model, EntryType, Via string
	// Identifier is the second element of its one identifier pair.
	Identifier string
}

// AddDevice adds a device.
func (f *Fake) AddDevice(d Device) {
	ident, _ := json.Marshal([]string{"fake", d.Identifier})
	if d.Identifier == "" {
		ident, _ = json.Marshal([]string{"fake", d.ID})
	}
	f.mu.Lock()
	f.devices = append(f.devices, haclient.Device{ID: d.ID, Name: d.Name, AreaID: d.Area, Manufacturer: d.Manufacturer, Model: d.Model,
		EntryType: d.EntryType, ViaDeviceID: d.Via, Identifiers: []json.RawMessage{ident}})
	f.mu.Unlock()
}

// Entity describes an entity to add.
type Entity struct {
	ID, UniqueID, Platform, Device, Area, Name, DeviceClass string
	Hidden, Disabled                                        bool
	State                                                   string
	Attributes                                              map[string]any
}

// AddEntity adds an entity and its state (none when disabled).
func (f *Fake) AddEntity(e Entity) {
	f.mu.Lock()
	defer f.mu.Unlock()
	re := haclient.Entity{EntityID: e.ID, UniqueID: e.UniqueID, Platform: e.Platform, DeviceID: e.Device, AreaID: e.Area,
		OriginalName: e.Name, OriginalDeviceClass: e.DeviceClass}
	if e.Hidden {
		re.HiddenBy = "user"
	}
	if e.Disabled {
		re.DisabledBy = "user"
		f.entities = append(f.entities, re)
		return
	}
	f.entities = append(f.entities, re)
	attrs := map[string]any{"friendly_name": e.Name}
	if e.DeviceClass != "" {
		attrs["device_class"] = e.DeviceClass
	}
	for k, v := range e.Attributes {
		attrs[k] = v
	}
	now := f.now()
	f.states[e.ID] = haclient.State{EntityID: e.ID, State: e.State, Attributes: attrs, LastChanged: now, LastUpdated: now}
}

// SetHistory sets what the recorder answers for an entity.
func (f *Fake) SetHistory(entity string, pts []haclient.Point) {
	f.mu.Lock()
	f.history[entity] = pts
	f.mu.Unlock()
}

// State returns an entity's state.
func (f *Fake) State(id string) (haclient.State, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.states[id]
	return s, ok
}

// SetState changes an entity's state and tells the subscribers.
func (f *Fake) SetState(id, state string, attrs map[string]any) {
	f.mu.Lock()
	st, ok := f.states[id]
	if !ok {
		st = haclient.State{EntityID: id, Attributes: map[string]any{}}
	}
	now := f.now()
	old := st
	if st.State != state {
		st.LastChanged = now
	}
	st.State, st.LastUpdated = state, now
	na := map[string]any{}
	for k, v := range st.Attributes {
		na[k] = v
	}
	for k, v := range attrs {
		na[k] = v
	}
	st.Attributes = na
	f.states[id] = st
	conns := f.clients()
	f.mu.Unlock()
	plus := map[string]any{"s": state, "lu": epoch(st.LastUpdated)}
	if st.LastChanged.Equal(now) {
		plus["lc"] = epoch(now)
		delete(plus, "lu")
	}
	if len(attrs) > 0 {
		plus["a"] = attrs
	}
	for _, c := range conns {
		c.wmu.Lock()
		subs := make(map[int][]string, len(c.ents))
		for k, v := range c.ents {
			subs[k] = v
		}
		evs := make(map[int]string, len(c.evs))
		for k, v := range c.evs {
			evs[k] = v
		}
		c.wmu.Unlock()
		for sid, filter := range subs {
			if len(filter) > 0 && !contains(filter, id) {
				continue
			}
			c.write(map[string]any{"id": sid, "type": "event", "event": map[string]any{"c": map[string]any{id: map[string]any{"+": plus}}}})
		}
		for sid, typ := range evs {
			if typ == "state_changed" {
				c.write(map[string]any{"id": sid, "type": "event", "event": map[string]any{"event_type": "state_changed",
					"data": map[string]any{"entity_id": id, "old_state": old, "new_state": st}}})
			}
		}
	}
}

// RegistryUpdated sends an entity_registry_updated event to subscribers.
func (f *Fake) RegistryUpdated() {
	f.mu.Lock()
	conns := f.clients()
	f.mu.Unlock()
	for _, c := range conns {
		c.wmu.Lock()
		var ids []int
		for sid, typ := range c.evs {
			if typ == "entity_registry_updated" {
				ids = append(ids, sid)
			}
		}
		c.wmu.Unlock()
		for _, sid := range ids {
			c.write(map[string]any{"id": sid, "type": "event", "event": map[string]any{"event_type": "entity_registry_updated",
				"data": map[string]any{"action": "create"}}})
		}
	}
}

// Drop closes every websocket, as a restart of Home Assistant would.
func (f *Fake) Drop() {
	f.mu.Lock()
	conns := f.clients()
	f.mu.Unlock()
	for _, c := range conns {
		c.ws.Close()
	}
}

func (f *Fake) clients() []*client {
	out := make([]*client, 0, len(f.conns))
	for c := range f.conns {
		out = append(out, c)
	}
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func epoch(t time.Time) float64 { return float64(t.UnixNano()) / 1e9 }

func (c *client) write(v any) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.ws.WriteJSON(v)
}

func compress(s haclient.State) map[string]any {
	out := map[string]any{"s": s.State, "a": s.Attributes, "lc": epoch(s.LastChanged), "c": "ctx"}
	if !s.LastUpdated.Equal(s.LastChanged) {
		out["lu"] = epoch(s.LastUpdated)
	}
	return out
}

// Handler serves /api/websocket and /api/history/period/.
func (f *Fake) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/websocket", f.websocket)
	mux.HandleFunc("/api/history/period/", f.historyPeriod)
	return mux
}

func (f *Fake) websocket(w http.ResponseWriter, r *http.Request) {
	up := websocket.Upgrader{}
	ws, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	c := &client{ws: ws, ents: map[int][]string{}, evs: map[int]string{}}
	c.write(map[string]any{"type": "auth_required", "ha_version": f.Version})
	var auth map[string]any
	if ws.ReadJSON(&auth) != nil {
		return
	}
	if auth["type"] != "auth" || auth["access_token"] != f.Token {
		c.write(map[string]any{"type": "auth_invalid", "message": "Invalid access token or password"})
		return
	}
	c.write(map[string]any{"type": "auth_ok", "ha_version": f.Version})
	f.mu.Lock()
	f.conns[c] = true
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		delete(f.conns, c)
		f.mu.Unlock()
	}()
	for {
		var cmd map[string]any
		if err := ws.ReadJSON(&cmd); err != nil {
			return
		}
		f.handle(c, cmd)
	}
}

func (f *Fake) handle(c *client, cmd map[string]any) {
	id := int(num(cmd["id"]))
	typ, _ := cmd["type"].(string)
	ok := func(result any) {
		c.write(map[string]any{"id": id, "type": "result", "success": true, "result": result})
	}
	fail := func(code, msg string) {
		c.write(map[string]any{"id": id, "type": "result", "success": false, "error": map[string]string{"code": code, "message": msg}})
	}
	f.mu.Lock()
	f.calls[typ]++
	adminOnly, old, noPong := f.registryAdminOnly, f.noSubscribeEntity, f.noPong
	f.mu.Unlock()
	switch typ {
	case "ping":
		if !noPong {
			c.write(map[string]any{"id": id, "type": "pong"})
		}
	case "get_states":
		f.mu.Lock()
		list := make([]haclient.State, 0, len(f.states))
		for _, s := range f.states {
			list = append(list, s)
		}
		f.mu.Unlock()
		sort.Slice(list, func(i, j int) bool { return list[i].EntityID < list[j].EntityID })
		ok(list)
	case "config/entity_registry/list", "config/device_registry/list", "config/area_registry/list":
		if adminOnly {
			fail("unauthorized", "Unauthorized")
			return
		}
		f.mu.Lock()
		var res any
		switch typ {
		case "config/entity_registry/list":
			res = append([]haclient.Entity(nil), f.entities...)
		case "config/device_registry/list":
			res = append([]haclient.Device(nil), f.devices...)
		default:
			res = append([]haclient.Area(nil), f.areas...)
		}
		f.mu.Unlock()
		ok(res)
	case "subscribe_entities":
		if old {
			fail("unknown_command", "Unknown command.")
			return
		}
		filter, _ := strs(cmd["entity_ids"])
		c.wmu.Lock()
		c.ents[id] = filter
		c.wmu.Unlock()
		ok(nil)
		f.mu.Lock()
		add := map[string]any{}
		for eid, s := range f.states {
			if len(filter) == 0 || contains(filter, eid) {
				add[eid] = compress(s)
			}
		}
		f.mu.Unlock()
		c.write(map[string]any{"id": id, "type": "event", "event": map[string]any{"a": add}})
	case "subscribe_events":
		ev, _ := cmd["event_type"].(string)
		c.wmu.Lock()
		c.evs[id] = ev
		c.wmu.Unlock()
		ok(nil)
	case "unsubscribe_events":
		sub := int(num(cmd["subscription"]))
		c.wmu.Lock()
		_, a := c.ents[sub]
		_, b := c.evs[sub]
		delete(c.ents, sub)
		delete(c.evs, sub)
		c.wmu.Unlock()
		if !a && !b {
			fail("not_found", "Subscription not found.")
			return
		}
		ok(nil)
	default:
		fail("unknown_command", "Unknown command.")
	}
}

func num(v any) float64 {
	f, _ := v.(float64)
	return f
}

func strs(v any) ([]string, bool) {
	list, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(list))
	for _, e := range list {
		if s, ok := e.(string); ok {
			out = append(out, s)
		}
	}
	return out, true
}

func (f *Fake) historyPeriod(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+f.Token {
		http.Error(w, "401: Unauthorized", http.StatusUnauthorized)
		return
	}
	from, err := time.Parse(time.RFC3339, strings.TrimPrefix(r.URL.Path, "/api/history/period/"))
	if err != nil {
		http.Error(w, "bad start", http.StatusBadRequest)
		return
	}
	to, err := time.Parse(time.RFC3339, r.URL.Query().Get("end_time"))
	if err != nil {
		to = time.Now()
	}
	var out [][]map[string]any
	f.mu.Lock()
	for _, eid := range strings.Split(r.URL.Query().Get("filter_entity_id"), ",") {
		var g []map[string]any
		for _, p := range f.history[eid] {
			if p.At.Before(from) || p.At.After(to) {
				continue
			}
			e := map[string]any{"state": p.State, "last_changed": p.At.Format(time.RFC3339Nano)}
			if len(g) == 0 {
				e["entity_id"] = eid
			}
			g = append(g, e)
		}
		if len(g) > 0 {
			out = append(out, g)
		}
	}
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

// String names the fake in logs.
func (f *Fake) String() string { return fmt.Sprintf("fake Home Assistant %s", f.Version) }
