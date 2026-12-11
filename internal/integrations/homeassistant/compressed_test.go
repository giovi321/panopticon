package homeassistant

import (
	"encoding/json"
	"testing"

	"github.com/giovi321/panopticon/internal/haclient"
)

// An entity that cannot be read is skipped; the others in the same
// subscribe_entities event are applied.
func TestApplySkipsOddEntities(t *testing.T) {
	states := map[string]haclient.State{
		"sensor.keep": {EntityID: "sensor.keep", State: "1", Attributes: map[string]any{"x": 1}},
		"sensor.gone": {EntityID: "sensor.gone", State: "1"},
	}
	raw := json.RawMessage(`{
		"a": {
			"sensor.num": {"s": 21.0, "a": {"friendly_name": 5}, "lc": 1765188000},
			"sensor.bad": {"s": "1", "a": "x"},
			"sensor.flag": {"s": true, "a": {}, "lc": 1765188000}
		},
		"c": {
			"sensor.keep": {"+": {"s": null}, "-": {"a": ["x"]}},
			"sensor.wrong": "x"
		},
		"r": ["sensor.gone", {"not": "an id"}]
	}`)
	changed, removed, sk, err := apply(states, raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) != 3 || len(removed) != 1 || removed[0] != "sensor.gone" {
		t.Fatalf("changed %v removed %v", changed, removed)
	}
	if sk.Count != 3 || sk.First == nil {
		t.Fatalf("skipped %+v", sk)
	}
	if s := states["sensor.num"]; s.State != "21" || haclient.AttrText(s.Attributes, "friendly_name") != "5" || s.LastChanged.IsZero() {
		t.Fatalf("sensor.num %+v", s)
	}
	if states["sensor.flag"].State != "true" {
		t.Fatalf("sensor.flag %+v", states["sensor.flag"])
	}
	if s := states["sensor.keep"]; s.State != "1" || len(s.Attributes) != 0 {
		t.Fatalf("sensor.keep %+v", s)
	}
	if _, ok := states["sensor.bad"]; ok {
		t.Fatal("sensor.bad applied")
	}
	if _, ok := states["sensor.gone"]; ok {
		t.Fatal("sensor.gone kept")
	}
	if _, _, _, err := apply(states, json.RawMessage(`"not an event"`)); err == nil {
		t.Fatal("an unreadable event must be an error")
	}
}

// A state_changed event with loosely typed fields still reads.
func TestStateChangedLoose(t *testing.T) {
	var ev stateChanged
	err := json.Unmarshal([]byte(`{"data": {"entity_id": "sensor.a", "new_state": {"entity_id": "sensor.a", "state": 3.0,
		"attributes": {"unit_of_measurement": 1}, "last_changed": "2026-12-08T10:00:00Z"}}}`), &ev)
	if err != nil || ev.Data.EntityID != "sensor.a" || ev.Data.NewState == nil || ev.Data.NewState.State != "3" {
		t.Fatalf("%+v %v", ev, err)
	}
	if attrString(*ev.Data.NewState, "unit_of_measurement") != "1" {
		t.Fatal("unit")
	}
}
