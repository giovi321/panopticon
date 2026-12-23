// Package ingest turns MQTT messages and webhook posts into observations.
package ingest

import (
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

const SourceServerStatus = "server-status"

// ServerStatus maps the topics published by server-status:
//
//	<base>/<node>/availability                  online or offline (retained, LWT)
//	<base>/<node>[/<component>]/<key>[/<inst>]   the value
//	<base>/<node>/.../attributes                 JSON attributes of the item
//	<base>/<node>/cmd/<name>/result              command result (recorded)
//	<base>/<node>/cmd/<name>  <base>/<node>/agent/update   control topics (ignored)
//	<base>/<node>/panopticon/manifest|event|maintenance|containers  the opt-in agent
//	                                             contract (panopticon.go)
//	<discovery>/<sensor|binary_sensor>/<node>/<object>/config   name, unit, kind
//
// The item key is the topic path after the node, so it is unique and stable.
type ServerStatus struct {
	Base      string
	Discovery string
	State     *state.State
	Now       func() time.Time
	// Map, when set, receives each manifest to fill the map node and its
	// runs_on link. Nil leaves the map alone.
	Map AgentMap
	// Log reports manifests the map could not apply; nil discards.
	Log *slog.Logger
	// Discovered, when set, receives each discovery config of an item: its
	// unique_id and the entity id it asks for (default_entity_id, or
	// <component>.<object_id>), so the history can find the item's Home
	// Assistant entity.
	Discovered func(node, key, uniqueID, entityID string)
	// Docker, when set, receives each host's container list: the attributes
	// of docker/docker_containers and the panopticon/containers topic.
	Docker DockerLists
	// Storage, when set, receives each host's panopticon/storage payload;
	// nil ignores the topic. disklayout.Tracker implements it.
	Storage StorageLayouts
	// Configs, when set, keeps each agent's published config across
	// restarts; nil keeps it in memory only.
	Configs ConfigStore
	// Smart, when set, stores the SMART self-test results and queues their
	// reviews; nil drops the results (the run view is kept in memory).
	Smart SmartStore
}

// StorageLayouts takes the storage layout payload of a host.
type StorageLayouts interface {
	Topic(node string, payload []byte, retained bool)
}

// DockerLists takes the container lists of a host. docker.Tracker
// implements it.
type DockerLists interface {
	Attributes(host string, payload []byte, retained bool)
	Topic(host string, payload []byte, retained bool)
}

// Topics lists the subscriptions this mapping needs, in the order they are
// to be made. The agents' manifests and maintenance requests come first, on
// their own: they are retained and published again only when they change,
// so a copy the broker drops from the large retained replay of the base
// topic and the discovery configs would be missing until the agent
// restarts. The base topic covers them, so each copy is handled once.
func (s *ServerStatus) Topics() []string {
	return []string{
		s.Base + "/+/panopticon/manifest",
		s.Base + "/+/panopticon/maintenance",
		s.Base + "/#",
		s.Discovery + "/+/+/+/config",
	}
}

// Handle processes one message. retained marks a message replayed by the
// broker on subscribe, whose publish time is unknown.
func (s *ServerStatus) Handle(topic string, payload []byte, retained bool) {
	switch {
	case strings.HasPrefix(topic, s.Base+"/"):
		s.handleState(topic, payload, retained)
	case strings.HasPrefix(topic, s.Discovery+"/") && strings.HasSuffix(topic, "/config"):
		s.handleDiscovery(topic, payload)
	}
}

// split returns the node and the item key for a state topic. A node with
// glob characters is refused: the id reaches maintenance scopes.
func (s *ServerStatus) split(topic string) (node, key string, ok bool) {
	rest, found := strings.CutPrefix(topic, s.Base+"/")
	if !found {
		return "", "", false
	}
	node, key, found = strings.Cut(rest, "/")
	if !found || node == "" || key == "" || state.HasGlobChars(node) {
		return "", "", false
	}
	return node, key, true
}

func (s *ServerStatus) handleState(topic string, payload []byte, retained bool) {
	node, key, ok := s.split(topic)
	if !ok {
		return
	}
	if key == "availability" {
		online := strings.TrimSpace(string(payload)) == "online"
		s.State.EnsureNode(node, "host", SourceServerStatus)
		if online {
			s.State.AgentOnline(node)
		}
		s.State.SetAvailability(node, SourceServerStatus, online)
		return
	}
	if rest, ok := strings.CutPrefix(key, "panopticon/"); ok {
		s.handleAgent(node, rest, payload, retained)
		return
	}
	if name, ok := strings.CutPrefix(key, "cmd/"); ok {
		if name, ok = strings.CutSuffix(name, "/result"); ok && !retained {
			s.handleResult(node, name, payload)
		}
		return
	}
	if item, ok := strings.CutSuffix(key, "/attributes"); ok {
		s.State.EnsureNode(node, "host", SourceServerStatus)
		s.State.SetItemAttributes(node, item, SourceServerStatus, payload)
		if item == "docker/docker_containers" && s.Docker != nil {
			s.Docker.Attributes(node, payload, retained)
		}
		return
	}
	if key == "agent/update" {
		return
	}
	s.State.EnsureNode(node, "host", SourceServerStatus)
	var at time.Time
	if !retained {
		at = s.Now()
	}
	s.State.Observe(state.Observation{Node: node, Key: key, Source: SourceServerStatus, Raw: string(payload), At: at})
	if key == "last_seen" {
		// The agent writes its publish time here, so even a retained copy
		// tells how fresh the host is.
		if t, err := time.Parse(time.RFC3339, strings.TrimSpace(string(payload))); err == nil {
			s.State.Heartbeat(node, t)
		}
	}
}

type discovery struct {
	Name        string `json:"name"`
	StateTopic  string `json:"state_topic"`
	Unit        string `json:"unit_of_measurement"`
	DeviceClass string `json:"device_class"`
	StateClass  string `json:"state_class"`
	UniqueID    string `json:"unique_id"`
	ObjectID    string `json:"object_id"`
	DefaultID   string `json:"default_entity_id"`
	Device      struct {
		Identifiers []string `json:"identifiers"`
		Name        string   `json:"name"`
		ViaDevice   string   `json:"via_device"`
	} `json:"device"`
}

func (s *ServerStatus) handleDiscovery(topic string, payload []byte) {
	if len(payload) == 0 {
		return
	}
	var d discovery
	if err := json.Unmarshal(payload, &d); err != nil {
		return
	}
	node, key, ok := s.split(d.StateTopic)
	if !ok {
		return // another publisher's entity
	}
	parts := strings.Split(topic, "/")
	var kind state.Kind
	switch {
	case len(parts) > 1 && parts[1] == "binary_sensor":
		kind = state.KindBool
	case d.DeviceClass == "timestamp":
		kind = state.KindText
	case d.Unit != "" || d.StateClass != "":
		kind = state.KindNumber
	}
	name := d.Name
	hostID := "server-status-" + node
	isHost := len(d.Device.Identifiers) > 0 && d.Device.Identifiers[0] == hostID
	if !isHost && d.Device.Name != "" {
		// A component's device is named "<host> <component>"; keep the
		// component in the item name so items stay distinguishable.
		name = d.Device.Name + " " + d.Name
	}
	s.State.EnsureNode(node, "host", SourceServerStatus)
	s.State.SetItemMeta(node, key, SourceServerStatus, state.Meta{Name: name, Unit: d.Unit, Kind: kind})
	if s.Discovered != nil {
		entity := d.DefaultID
		if entity == "" && d.ObjectID != "" && len(parts) > 1 {
			entity = parts[1] + "." + d.ObjectID
		}
		s.Discovered(node, key, d.UniqueID, entity)
	}
	if isHost {
		parent, _ := strings.CutPrefix(d.Device.ViaDevice, "server-status-")
		s.State.SetNodeInfo(node, d.Device.Name, parent, SourceServerStatus)
	}
}
