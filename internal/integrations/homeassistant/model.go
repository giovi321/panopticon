package homeassistant

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/haclient"
	"github.com/giovi321/panopticon/internal/integrations"
)

// InstanceExt is the ext id of the node of the Home Assistant instance
// itself: entities without a device go there unless default_node is set.
const InstanceExt = "hass"

// DeviceExt is the ext id of a device node.
func DeviceExt(id string) string { return "device:" + id }

// EntityExt is the ext id of an entity in the inventory.
func EntityExt(id string) string { return "entity:" + id }

// model is what Home Assistant reported: registries and states.
type model struct {
	version string
	// fallback says why the registries were not read, when they were not;
	// the entities then come from the states alone.
	fallback string
	areas    map[string]haclient.Area
	devices  map[string]haclient.Device
	entities []haclient.Entity
	states   map[string]haclient.State
	// platform of each device: the platform of its first entity.
	platform map[string]string
	// agentDev marks devices of the server-status agent.
	agentDev map[string]bool
}

// load reads the registries and the states. A user that may not list a
// registry (a future Home Assistant that makes them admin-only) still gets
// the entities from get_states, without devices and areas.
func load(ctx context.Context, conn *haclient.Conn) (*model, error) {
	m := &model{version: conn.Version(), areas: map[string]haclient.Area{}, devices: map[string]haclient.Device{},
		states: map[string]haclient.State{}, platform: map[string]string{}, agentDev: map[string]bool{}}
	states, err := conn.States(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range states {
		m.states[s.EntityID] = s
	}
	var notes []string
	ents, err := conn.Entities(ctx)
	switch {
	case err == nil:
		m.entities = ents
	case haclient.Unauthorized(err) || haclient.UnknownCommand(err):
		notes = append(notes, "the entity registry")
		m.entities = fromStates(states)
	default:
		return nil, err
	}
	if devs, err := conn.Devices(ctx); err == nil {
		for _, d := range devs {
			m.devices[d.ID] = d
		}
	} else if haclient.Unauthorized(err) || haclient.UnknownCommand(err) {
		notes = append(notes, "the device registry")
	} else {
		return nil, err
	}
	if areas, err := conn.Areas(ctx); err == nil {
		for _, a := range areas {
			m.areas[a.AreaID] = a
		}
	} else if haclient.Unauthorized(err) || haclient.UnknownCommand(err) {
		notes = append(notes, "the area registry")
	} else {
		return nil, err
	}
	if len(notes) > 0 {
		m.fallback = "Home Assistant refused to list " + strings.Join(notes, ", ") + " to this user; entities come from their states"
	}
	m.index()
	return m, nil
}

// fromStates derives registry entries from states alone.
func fromStates(states []haclient.State) []haclient.Entity {
	out := make([]haclient.Entity, 0, len(states))
	for _, s := range states {
		e := haclient.Entity{EntityID: s.EntityID}
		e.Name = haclient.AttrText(s.Attributes, "friendly_name")
		e.DeviceClass = haclient.AttrText(s.Attributes, "device_class")
		out = append(out, e)
	}
	return out
}

func (m *model) index() {
	sort.Slice(m.entities, func(i, j int) bool { return m.entities[i].EntityID < m.entities[j].EntityID })
	for _, d := range m.devices {
		for _, v := range d.IdentifierValues() {
			if strings.HasPrefix(v, AgentPrefix) {
				m.agentDev[d.ID] = true
			}
		}
	}
	for _, e := range m.entities {
		if e.DeviceID != "" && m.platform[e.DeviceID] == "" && e.Platform != "" {
			m.platform[e.DeviceID] = e.Platform
		}
	}
}

func domainOf(id string) string {
	d, _, _ := strings.Cut(id, ".")
	return d
}

// entry is what the selection rules see of an entity.
func (m *model) entry(e haclient.Entity) Entry {
	en := Entry{ID: e.EntityID, Domain: domainOf(e.EntityID), Platform: e.Platform, Device: e.DeviceID,
		Hidden: e.HiddenBy != "", Disabled: e.DisabledBy != ""}
	en.Area = e.AreaID
	if en.Area == "" && e.DeviceID != "" {
		en.Area = m.devices[e.DeviceID].AreaID
	}
	if a, ok := m.areas[en.Area]; ok {
		en.AreaName = a.Name
	}
	en.DeviceClass = e.DeviceClass
	if en.DeviceClass == "" {
		en.DeviceClass = e.OriginalDeviceClass
	}
	if en.DeviceClass == "" {
		en.DeviceClass = haclient.AttrText(m.states[e.EntityID].Attributes, "device_class")
	}
	en.Agent = strings.HasPrefix(e.UniqueID, AgentPrefix) || m.agentDev[e.DeviceID]
	return en
}

func deviceName(d haclient.Device) string {
	if d.NameByUser != "" {
		return d.NameByUser
	}
	if d.Name != "" {
		return d.Name
	}
	return d.ID
}

// deviceKind guesses a node kind (spec 6.3): a service entry is a service,
// a Proxmox VE device a host or a vm, everything else a device.
func deviceKind(d haclient.Device, platform string) string {
	if d.EntryType == "service" {
		return "service"
	}
	if platform == "proxmoxve" {
		mo := strings.ToLower(d.Model)
		switch {
		case strings.Contains(mo, "node"):
			return "host"
		case strings.Contains(mo, "lxc"), strings.Contains(mo, "container"):
			return "container"
		}
		return "vm"
	}
	return "device"
}

// slug is an area name as a tag value.
func slug(s string) string { return integrations.Slug(s) }

func (m *model) deviceNode(id string) integrations.ExtNode {
	d := m.devices[id]
	n := integrations.ExtNode{Ext: DeviceExt(id), Name: deviceName(d), Kind: deviceKind(d, m.platform[id])}
	if a, ok := m.areas[d.AreaID]; ok {
		n.Tags = []string{"area:" + slug(a.Name)}
	}
	return n
}

func instanceNode() integrations.ExtNode {
	return integrations.ExtNode{Ext: InstanceExt, Name: "Home Assistant", Kind: "service"}
}

// target is where one selected entity goes and how.
type target struct {
	entity string
	// ext is the node object; nodeID an existing node instead.
	ext    string
	nodeID string
	key    string
	name   string
	unit   string
	kind   string
	avail  bool
}

// plan is the result of applying a selection to the model.
type plan struct {
	nodes   []integrations.ExtNode
	links   []integrations.ExtLink
	targets map[string]target
	ids     []string
	// keys maps item keys (without the instance's key prefix, "ha/" or
	// "ha/<id>/") to entity ids.
	keys map[string]string
}

// plan applies the selection: the device of each selected entity becomes
// a node; entities without a device go to defaultNode, or to the instance
// node.
func (m *model) plan(sel Selection, defaultNode string, viaLinks bool) plan {
	p := plan{targets: map[string]target{}, keys: map[string]string{}}
	devs := map[string]bool{}
	hass := false
	for _, e := range m.entities {
		en := m.entry(e)
		if !sel.Selected(en) {
			continue
		}
		ov := sel.Map[e.EntityID]
		t := target{entity: e.EntityID, key: e.EntityID, name: ov.Name, unit: ov.Unit, kind: ov.Kind, avail: ov.Availability}
		if ov.Key != "" {
			t.key = ov.Key
		}
		switch {
		case ov.Node != "":
			t.nodeID = ov.Node
		case e.DeviceID != "" && !m.agentDev[e.DeviceID] && m.devices[e.DeviceID].ID != "":
			t.ext = DeviceExt(e.DeviceID)
			devs[e.DeviceID] = true
		case defaultNode != "":
			t.nodeID = defaultNode
		default:
			t.ext = InstanceExt
			hass = true
		}
		p.targets[e.EntityID] = t
		p.ids = append(p.ids, e.EntityID)
		p.keys[t.key] = e.EntityID
	}
	ids := make([]string, 0, len(devs))
	for id := range devs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		p.nodes = append(p.nodes, m.deviceNode(id))
	}
	if hass {
		p.nodes = append(p.nodes, instanceNode())
	}
	if viaLinks {
		for _, id := range ids {
			via := m.devices[id].ViaDeviceID
			if via == "" || !devs[via] {
				continue
			}
			typ := "network_via"
			if m.platform[id] == "proxmoxve" {
				typ = "runs_on"
			}
			p.links = append(p.links, integrations.ExtLink{From: DeviceExt(id), To: DeviceExt(via), Type: typ})
		}
	}
	return p
}

var boolDomains = map[string]bool{"binary_sensor": true, "switch": true, "input_boolean": true, "update": true, "light": true,
	"fan": true, "siren": true, "remote": true, "automation": true, "schedule": true}

var numberDomains = map[string]bool{"number": true, "input_number": true, "counter": true}

// unknownState reports Home Assistant states that are not a value.
func unknownState(s string) bool { return s == "" || s == "unavailable" || s == "unknown" }

// kindOf guesses the item kind from the domain and the state (spec 6.3).
func kindOf(entity string, st haclient.State) string {
	d := domainOf(entity)
	switch {
	case boolDomains[d]:
		return "bool"
	case numberDomains[d]:
		return "number"
	case d == "sensor":
		if _, ok := st.Attributes["unit_of_measurement"]; ok {
			return "number"
		}
		if _, ok := st.Attributes["state_class"]; ok {
			return "number"
		}
		if _, err := strconv.ParseFloat(st.State, 64); err == nil {
			return "number"
		}
	}
	return "text"
}

func attrString(st haclient.State, k string) string {
	return haclient.AttrText(st.Attributes, k)
}

// at is when Home Assistant last saw the value: last_updated or
// last_reported, else last_changed. A snapshot after a reconnect carries
// these, so a stale entity does not look fresh.
func at(st haclient.State) time.Time {
	t := st.LastUpdated
	if st.LastReported.After(t) {
		t = st.LastReported
	}
	if t.IsZero() {
		t = st.LastChanged
	}
	return t.UTC()
}

// value is the item of one entity's state.
func (m *model) value(t target, st haclient.State) integrations.ExtValue {
	v := integrations.ExtValue{Node: t.ext, NodeID: t.nodeID, Key: t.key, Name: t.name, Unit: t.unit, Kind: t.kind,
		Raw: st.State, Unknown: unknownState(st.State), At: at(st)}
	if v.NodeID != "" {
		v.Node = ""
	}
	if v.Name == "" {
		v.Name = attrString(st, "friendly_name")
	}
	if v.Name == "" {
		for _, e := range m.entities {
			if e.EntityID == t.entity {
				v.Name = e.Name
				if v.Name == "" {
					v.Name = e.OriginalName
				}
				break
			}
		}
	}
	if v.Unit == "" {
		v.Unit = attrString(st, "unit_of_measurement")
	}
	if v.Kind == "" {
		v.Kind = kindOf(t.entity, st)
	}
	if domainOf(t.entity) == "update" {
		a := map[string]any{}
		for _, k := range []string{"installed_version", "latest_version", "title", "release_url", "in_progress"} {
			if x, ok := st.Attributes[k]; ok && x != nil {
				a[k] = x
			}
		}
		if len(a) > 0 {
			v.Attributes, _ = json.Marshal(a)
		}
	}
	return v
}

var upStates = map[string]bool{"on": true, "home": true, "online": true, "connected": true, "true": true, "ok": true, "running": true, "up": true}

// up reads an availability entity: unavailable counts as down.
func up(state string) bool { return upStates[strings.ToLower(state)] }
