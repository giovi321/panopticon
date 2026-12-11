package homeassistant

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/topo"
)

// AgentPrefix starts the unique_id of every entity the server-status agent
// publishes through MQTT discovery. Those entities are never ingested from
// Home Assistant: Panopticon reads the agent directly (decision 44.1).
const AgentPrefix = "server-status-"

// Rule matches entities. Every key present must match (and); within a key
// any value may match (or). A rule with no key is refused.
type Rule struct {
	Domain      []string `json:"domain,omitempty"`
	Platform    []string `json:"platform,omitempty"`
	Area        []string `json:"area,omitempty"`
	Device      []string `json:"device,omitempty"`
	DeviceClass []string `json:"device_class,omitempty"`
	// EntityID holds globs: * any run of characters, ? one character.
	EntityID []string `json:"entity_id,omitempty"`
}

// Override changes how one entity is ingested.
type Override struct {
	// Node puts the item on this existing map node instead of the node of
	// its device.
	Node string `json:"node,omitempty"`
	// Key replaces the item key after the instance's key prefix ("ha/" or
	// "ha/<id>/"; default: the entity id).
	Key  string `json:"key,omitempty"`
	Name string `json:"name,omitempty"`
	Unit string `json:"unit,omitempty"`
	// Kind is number, bool or text.
	Kind string `json:"kind,omitempty"`
	// Availability makes the entity the availability of its node: on,
	// home, online and similar mean up.
	Availability bool `json:"availability,omitempty"`
}

// Selection is the saved choice of entities: a saved selection, not a
// frozen list, so a new entity that matches an include rule comes in on
// its own.
type Selection struct {
	Include []Rule
	Exclude []Rule
	// Entities are explicit picks; Skip explicit refusals.
	Entities map[string]bool
	Skip     map[string]bool
	// Hidden includes hidden and disabled entities that match a rule.
	Hidden bool
	Map    map[string]Override
}

// Entry is what a rule sees of an entity.
type Entry struct {
	ID          string `json:"id"`
	Domain      string `json:"domain"`
	Platform    string `json:"platform,omitempty"`
	Area        string `json:"area,omitempty"`
	AreaName    string `json:"-"`
	Device      string `json:"device,omitempty"`
	DeviceClass string `json:"deviceClass,omitempty"`
	Hidden      bool   `json:"hidden,omitempty"`
	Disabled    bool   `json:"disabled,omitempty"`
	// Agent marks an entity of the server-status agent: never selected.
	Agent bool `json:"agent,omitempty"`
}

// strs reads a string or a list of strings.
func strs(v any) ([]string, error) {
	switch x := v.(type) {
	case string:
		return []string{x}, nil
	case []string:
		return x, nil
	case []any:
		out := make([]string, 0, len(x))
		for _, e := range x {
			s, ok := e.(string)
			if !ok {
				return nil, errors.New("must be text or a list of text")
			}
			out = append(out, s)
		}
		return out, nil
	}
	return nil, errors.New("must be text or a list of text")
}

func parseRules(cfg integrations.Config, key string) ([]Rule, error) {
	raw, ok := cfg[key]
	if !ok || raw == nil {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		if m, isMap := raw.(map[string]any); isMap {
			list = []any{m}
		} else {
			return nil, fmt.Errorf("config.%s: a list of rules like {\"domain\": \"update\"}", key)
		}
	}
	out := make([]Rule, 0, len(list))
	for i, e := range list {
		m, ok := e.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("config.%s[%d]: a rule is an object like {\"domain\": \"update\"}", key, i)
		}
		var r Rule
		for k, v := range m {
			vals, err := strs(v)
			if err != nil {
				return nil, fmt.Errorf("config.%s[%d].%s: %v", key, i, k, err)
			}
			switch k {
			case "domain":
				r.Domain = vals
			case "platform":
				r.Platform = vals
			case "area":
				r.Area = vals
			case "device":
				r.Device = vals
			case "device_class":
				r.DeviceClass = vals
			case "entity_id":
				for _, g := range vals {
					if _, err := path.Match(strings.ToLower(g), ""); err != nil {
						return nil, fmt.Errorf("config.%s[%d].entity_id: %q is not a glob", key, i, g)
					}
				}
				r.EntityID = vals
			default:
				return nil, fmt.Errorf("config.%s[%d].%s: a rule takes domain, platform, area, device, device_class or entity_id", key, i, k)
			}
		}
		if r.empty() {
			return nil, fmt.Errorf("config.%s[%d]: an empty rule would match every entity; name at least one of domain, platform, area, device, device_class or entity_id", key, i)
		}
		out = append(out, r)
	}
	return out, nil
}

func (r Rule) empty() bool {
	return len(r.Domain)+len(r.Platform)+len(r.Area)+len(r.Device)+len(r.DeviceClass)+len(r.EntityID) == 0
}

func set(cfg integrations.Config, key string) (map[string]bool, error) {
	raw, ok := cfg[key]
	if !ok || raw == nil {
		return map[string]bool{}, nil
	}
	vals, err := strs(raw)
	if err != nil {
		return nil, fmt.Errorf("config.%s: %v", key, err)
	}
	out := make(map[string]bool, len(vals))
	for _, v := range vals {
		if !validEntityID(v) {
			return nil, fmt.Errorf("config.%s: %q is not an entity id like sensor.ups_load", key, v)
		}
		out[v] = true
	}
	return out, nil
}

func validEntityID(s string) bool {
	d, o, ok := strings.Cut(s, ".")
	return ok && d != "" && o != "" && !strings.ContainsAny(s, " \t\r\n/") && len(s) <= 255
}

// ParseSelection reads the selection fields of a config.
func ParseSelection(cfg integrations.Config) (Selection, error) {
	var sel Selection
	var err error
	if sel.Include, err = parseRules(cfg, "include"); err != nil {
		return sel, err
	}
	if sel.Exclude, err = parseRules(cfg, "exclude"); err != nil {
		return sel, err
	}
	if sel.Entities, err = set(cfg, "entities"); err != nil {
		return sel, err
	}
	if sel.Skip, err = set(cfg, "skip"); err != nil {
		return sel, err
	}
	sel.Hidden = cfg.Bool("include_hidden")
	sel.Map = map[string]Override{}
	if raw, ok := cfg["map"]; ok && raw != nil {
		m, ok := raw.(map[string]any)
		if !ok {
			return sel, errors.New(`config.map: an object of entity ids, like {"sensor.ups_load": {"node": "ups"}}`)
		}
		for id, v := range m {
			if !validEntityID(id) {
				return sel, fmt.Errorf("config.map: %q is not an entity id", id)
			}
			b, _ := json.Marshal(v)
			dec := json.NewDecoder(strings.NewReader(string(b)))
			dec.DisallowUnknownFields()
			var o Override
			if err := dec.Decode(&o); err != nil {
				return sel, fmt.Errorf("config.map.%s: node, key, name, unit, kind or availability: %v", id, err)
			}
			if o.Node != "" {
				if err := topo.ValidID(o.Node); err != nil {
					return sel, fmt.Errorf("config.map.%s.node: %v", id, err)
				}
			}
			if o.Key != "" && (len(o.Key) > 190 || strings.ContainsAny(o.Key, "\x00\r\n\t")) {
				return sel, fmt.Errorf("config.map.%s.key: at most 190 characters, no control characters", id)
			}
			if o.Kind != "" && o.Kind != "number" && o.Kind != "bool" && o.Kind != "text" {
				return sel, fmt.Errorf("config.map.%s.kind: number, bool or text", id)
			}
			sel.Map[id] = o
		}
	}
	return sel, nil
}

func anyEq(vals []string, v string) bool {
	for _, x := range vals {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}

// Match reports whether the rule matches the entry.
func (r Rule) Match(e Entry) bool {
	if len(r.Domain) > 0 && !anyEq(r.Domain, e.Domain) {
		return false
	}
	if len(r.Platform) > 0 && !anyEq(r.Platform, e.Platform) {
		return false
	}
	if len(r.Area) > 0 && (e.Area == "" || !(anyEq(r.Area, e.Area) || (e.AreaName != "" && anyEq(r.Area, e.AreaName)))) {
		return false
	}
	if len(r.Device) > 0 && (e.Device == "" || !anyEq(r.Device, e.Device)) {
		return false
	}
	if len(r.DeviceClass) > 0 && (e.DeviceClass == "" || !anyEq(r.DeviceClass, e.DeviceClass)) {
		return false
	}
	if len(r.EntityID) > 0 {
		ok := false
		for _, g := range r.EntityID {
			if m, _ := path.Match(strings.ToLower(g), strings.ToLower(e.ID)); m {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

// Selected decides one entity, in this order: an agent entity never; an
// explicit skip never; an explicit pick always; an exclude rule never; an
// include rule when the entity is visible, or hidden entities are
// included.
func (s Selection) Selected(e Entry) bool {
	if e.Agent || s.Skip[e.ID] {
		return false
	}
	if s.Entities[e.ID] {
		return true
	}
	for _, r := range s.Exclude {
		if r.Match(e) {
			return false
		}
	}
	if (e.Hidden || e.Disabled) && !s.Hidden {
		return false
	}
	for _, r := range s.Include {
		if r.Match(e) {
			return true
		}
	}
	return false
}
