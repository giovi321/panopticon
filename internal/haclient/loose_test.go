package haclient

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestTextAcceptsScalars(t *testing.T) {
	cases := map[string]string{
		`"Kitchen"`:            "Kitchen",
		`296`:                  "296",
		`12.0`:                 "12",
		`1.50`:                 "1.5",
		`0.1`:                  "0.1",
		`-3.25e2`:              "-325",
		`12345678901234567890`: "12345678901234567890",
		`true`:                 "true",
		`false`:                "false",
		`null`:                 "",
	}
	for in, want := range cases {
		var got Text
		if err := json.Unmarshal([]byte(in), &got); err != nil || string(got) != want {
			t.Errorf("%s: got %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{`{"a":1}`, `[1]`} {
		var got Text
		if err := json.Unmarshal([]byte(in), &got); err == nil {
			t.Errorf("%s: no error", in)
		}
	}
	if TextOf(float64(21)) != "21" || TextOf(21.5) != "21.5" || TextOf(true) != "true" || TextOf(nil) != "" || TextOf(map[string]any{}) != "" {
		t.Fatal("TextOf")
	}
}

// registries are the lists the fake answers: loosely typed fields, plus
// one structurally wrong entry each between readable neighbours.
var registries = map[string]string{
	"config/entity_registry/list": `[
		{"entity_id": "sensor.a", "original_name": "Alpha", "platform": "mqtt"},
		{"entity_id": "sensor.b", "original_name": 296, "name": null, "device_class": true, "original_device_class": 1.5},
		{"entity_id": {"not": "text"}},
		"not an entry",
		{"entity_id": "sensor.c", "name": false, "original_name": 12.0}
	]`,
	"config/device_registry/list": `[
		{"id": "d1", "name": 42, "name_by_user": null, "manufacturer": true, "model": 3.14, "identifiers": [["mqtt", 7]]},
		{"id": "d2", "name": "Broken", "config_entries": "x", "identifiers": "x"},
		{"id": "d3", "name": "Plain", "manufacturer": "Acme"}
	]`,
	"config/area_registry/list": `[
		{"area_id": "rack", "name": 1},
		{"area_id": ["x"], "name": "Bad"},
		{"area_id": "attic", "name": "Attic"}
	]`,
	"get_states": `[
		{"entity_id": "sensor.a", "state": "1", "attributes": {"friendly_name": 7}, "last_changed": "2026-12-08T10:00:00Z"},
		{"entity_id": "sensor.b", "state": 21.0, "attributes": {}, "last_changed": "not a time"},
		{"entity_id": "sensor.bad", "state": "1", "attributes": "x"},
		{"entity_id": "sensor.c", "state": true, "attributes": {"unit_of_measurement": null}}
	]`,
}

func TestRegistriesSkipOddEntries(t *testing.T) {
	srv := server(t, func(c *websocket.Conn, cmd map[string]any) {
		body, ok := registries[cmd["type"].(string)]
		if !ok {
			c.WriteJSON(map[string]any{"id": cmd["id"], "type": "result", "success": false, "error": map[string]string{"code": "unknown_command"}})
			return
		}
		c.WriteJSON(map[string]any{"id": cmd["id"], "type": "result", "success": true, "result": json.RawMessage(body)})
	})
	var logs bytes.Buffer
	cl, err := New(Options{URL: srv.URL, Token: token, Timeout: 2 * time.Second, Log: slog.New(slog.NewTextHandler(&logs, nil))})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	conn, err := cl.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	ents, err := conn.Entities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ents) != 3 || ents[0].OriginalName != "Alpha" || ents[2].EntityID != "sensor.c" {
		t.Fatalf("entities %+v", ents)
	}
	if b := ents[1]; b.OriginalName != "296" || b.Name != "" || b.DeviceClass != "true" || b.OriginalDeviceClass != "1.5" {
		t.Fatalf("entity b %+v", b)
	}
	if c := ents[2]; c.Name != "false" || c.OriginalName != "12" {
		t.Fatalf("entity c %+v", c)
	}

	devs, err := conn.Devices(ctx)
	if err != nil || len(devs) != 2 || devs[0].ID != "d1" || devs[1].ID != "d3" {
		t.Fatalf("devices %+v %v", devs, err)
	}
	if d := devs[0]; d.Name != "42" || d.NameByUser != "" || d.Manufacturer != "true" || d.Model != "3.14" {
		t.Fatalf("device d1 %+v", d)
	}
	if ids := devs[0].IdentifierValues(); len(ids) != 1 || ids[0] != "7" {
		t.Fatalf("identifiers %v", ids)
	}

	areas, err := conn.Areas(ctx)
	if err != nil || len(areas) != 2 || areas[0].Name != "1" || areas[1].AreaID != "attic" {
		t.Fatalf("areas %+v %v", areas, err)
	}

	states, err := conn.States(ctx)
	if err != nil || len(states) != 3 {
		t.Fatalf("states %+v %v", states, err)
	}
	if AttrText(states[0].Attributes, "friendly_name") != "7" || states[0].LastChanged.IsZero() {
		t.Fatalf("state a %+v", states[0])
	}
	if states[1].State != "21" || !states[1].LastChanged.IsZero() {
		t.Fatalf("state b %+v", states[1])
	}
	if states[2].EntityID != "sensor.c" || states[2].State != "true" {
		t.Fatalf("state c %+v", states[2])
	}

	// One warning per list call, not one per entry.
	out := logs.String()
	if n := strings.Count(out, "skipped unreadable entries"); n != 4 {
		t.Fatalf("want 4 warnings, got %d:\n%s", n, out)
	}
	if !strings.Contains(out, "call=config/entity_registry/list skipped=2 of=5") {
		t.Fatalf("entity warning:\n%s", out)
	}
}

// TestNumericOriginalName is the case Home Assistant 2026.12 sent: a
// registry entry with a number as original_name failed the whole list.
func TestNumericOriginalName(t *testing.T) {
	ents, sk, err := DecodeList[Entity]([]byte(`[{"entity_id":"sensor.x","original_name":"X"},{"entity_id":"sensor.y","original_name":296}]`))
	if err != nil || sk.Count != 0 || len(ents) != 2 || ents[1].OriginalName != "296" {
		t.Fatalf("%+v %+v %v", ents, sk, err)
	}
	if _, _, err := DecodeList[Entity]([]byte(`{"not":"a list"}`)); err == nil {
		t.Fatal("a result that is not a list must still fail")
	}
}

func TestHistorySkipsOddEntries(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[
			[{"entity_id": "sensor.a", "state": 21.0, "last_changed": "2026-12-08T10:00:00Z"},
			 {"state": {"bad": 1}, "last_changed": "2026-12-08T10:01:00Z"},
			 {"state": true, "last_changed": "2026-12-08T10:02:00Z"}],
			"not a group",
			[{"entity_id": "sensor.b", "state": null, "last_updated": "2026-12-08T10:00:00Z"}]
		]`))
	}))
	defer srv.Close()
	var logs bytes.Buffer
	cl, _ := New(Options{URL: srv.URL, Token: token, Timeout: 2 * time.Second, Log: slog.New(slog.NewTextHandler(&logs, nil))})
	at := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	got, err := cl.History(context.Background(), []string{"sensor.a", "sensor.b"}, at, at.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if a := got["sensor.a"]; len(a) != 2 || a[0].State != "21" || a[1].State != "true" {
		t.Fatalf("sensor.a %+v", a)
	}
	if b := got["sensor.b"]; len(b) != 1 || b[0].State != "" {
		t.Fatalf("sensor.b %+v", b)
	}
	if n := strings.Count(logs.String(), "history entries\" skipped=2"); n != 1 {
		t.Fatalf("history warning:\n%s", logs.String())
	}
}
