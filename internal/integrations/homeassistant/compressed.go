package homeassistant

import (
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/giovi321/panopticon/internal/haclient"
)

// compressed is one state in a subscribe_entities event: s state, a
// attributes, lc last changed, lu last updated (absent when equal to lc),
// lr last reported, all times as epoch seconds.
type compressed struct {
	S  *haclient.Text  `json:"s"`
	A  map[string]any  `json:"a"`
	LC *float64        `json:"lc"`
	LU *float64        `json:"lu"`
	LR *float64        `json:"lr"`
	C  json.RawMessage `json:"c"`
}

// entitiesEvent is a subscribe_entities event, each entity still raw so
// one unreadable entity does not lose the others.
type entitiesEvent struct {
	Add    map[string]json.RawMessage `json:"a"`
	Change map[string]json.RawMessage `json:"c"`
	Remove []json.RawMessage          `json:"r"`
}

type minus struct {
	A []haclient.Text `json:"a"`
}

type change struct {
	Plus *compressed `json:"+"`
	// "-," names the key "-" (encoding/json); a bare "-" would skip the field.
	//lint:ignore SA5008 the trailing comma is the documented way to name a key "-"
	Minus *minus `json:"-,"`
}

func epoch(f float64) time.Time {
	sec, frac := math.Modf(f)
	return time.Unix(int64(sec), int64(frac*1e9)).UTC()
}

func full(id string, c compressed) haclient.State {
	st := haclient.State{EntityID: id, Attributes: c.A}
	if st.Attributes == nil {
		st.Attributes = map[string]any{}
	}
	if c.S != nil {
		st.State = string(*c.S)
	}
	if c.LC != nil {
		st.LastChanged = epoch(*c.LC)
		st.LastUpdated = st.LastChanged
	}
	if c.LU != nil {
		st.LastUpdated = epoch(*c.LU)
	}
	if c.LR != nil {
		st.LastReported = epoch(*c.LR)
	}
	return st
}

// apply folds a subscribe_entities event into states and returns the ids
// that changed and those removed. An entity that cannot be read is left
// out and counted in skipped, with the first error; err is set only when
// the event itself is not readable.
func apply(states map[string]haclient.State, raw json.RawMessage) (changed, removed []string, skipped haclient.Skipped, err error) {
	var ev entitiesEvent
	if err := json.Unmarshal(raw, &ev); err != nil {
		return nil, nil, skipped, err
	}
	skip := func(id string, err error) {
		if skipped.Count == 0 {
			skipped.First = fmt.Errorf("entity %s: %w", id, err)
		}
		skipped.Count++
	}
	skipped.Total = len(ev.Add) + len(ev.Change) + len(ev.Remove)
	for id, r := range ev.Add {
		var c compressed
		if err := json.Unmarshal(r, &c); err != nil {
			skip(id, err)
			continue
		}
		states[id] = full(id, c)
		changed = append(changed, id)
	}
	for id, r := range ev.Change {
		var d change
		if err := json.Unmarshal(r, &d); err != nil {
			skip(id, err)
			continue
		}
		st, ok := states[id]
		if !ok {
			st = haclient.State{EntityID: id, Attributes: map[string]any{}}
		}
		attrs := make(map[string]any, len(st.Attributes))
		for k, v := range st.Attributes {
			attrs[k] = v
		}
		if p := d.Plus; p != nil {
			if p.S != nil {
				st.State = string(*p.S)
			}
			for k, v := range p.A {
				attrs[k] = v
			}
			if p.LC != nil {
				st.LastChanged = epoch(*p.LC)
				st.LastUpdated = st.LastChanged
			}
			if p.LU != nil {
				st.LastUpdated = epoch(*p.LU)
			}
			if p.LR != nil {
				st.LastReported = epoch(*p.LR)
			}
		}
		if d.Minus != nil {
			for _, k := range d.Minus.A {
				delete(attrs, string(k))
			}
		}
		st.Attributes = attrs
		states[id] = st
		changed = append(changed, id)
	}
	for _, r := range ev.Remove {
		var id haclient.Text
		if err := json.Unmarshal(r, &id); err != nil || id == "" {
			if err == nil {
				err = fmt.Errorf("empty id")
			}
			skip("in r", err)
			continue
		}
		delete(states, string(id))
		removed = append(removed, string(id))
	}
	return changed, removed, skipped, nil
}

// stateChanged is the data of a state_changed event, for the fallback on
// a Home Assistant without subscribe_entities.
type stateChanged struct {
	Data struct {
		EntityID haclient.Text   `json:"entity_id"`
		NewState *haclient.State `json:"new_state"`
	} `json:"data"`
}
