package ingest

import (
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

func newSS() (*ServerStatus, *state.State, time.Time) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	st := state.New(func() time.Time { return now }, 5*time.Minute)
	return &ServerStatus{Base: "server-status", Discovery: "homeassistant", State: st, Now: func() time.Time { return now }}, st, now
}

// Payloads below copy the shapes server-status publishes
// (internal/ha/topics.go and discovery.go in that repository).

func TestServerStatusTopics(t *testing.T) {
	ss, st, now := newSS()
	ss.Handle("server-status/orion/availability", []byte("online"), true)
	ss.Handle("server-status/orion/cpu_usage", []byte("12.5"), false)
	ss.Handle("server-status/orion/fs_usage/root", []byte("61.2"), false)
	ss.Handle("server-status/orion/md0/raid_failed_devices", []byte("0"), false)
	ss.Handle("server-status/orion/systemd_failed_list/attributes", []byte(`{"units":[]}`), false)
	ss.Handle("server-status/orion/cmd/update", []byte(""), false)
	ss.Handle("server-status/orion/agent/update", []byte(`{}`), false)
	ss.Handle("server-status/orion", []byte("x"), false)
	ss.Handle("zigbee2mqtt/lamp", []byte("ON"), false)

	items := st.Items("orion")
	keys := map[string]state.Item{}
	for _, it := range items {
		keys[it.Key] = it
	}
	if len(items) != 3 {
		t.Fatalf("items %v, want cpu_usage, fs_usage/root, md0/raid_failed_devices", keys)
	}
	if it := keys["fs_usage/root"]; it.Num == nil || *it.Num != 61.2 || !it.Seen.Equal(now) {
		t.Fatalf("fs_usage/root: %+v", it)
	}
	h := st.Hosts()
	if len(h) != 1 || h[0].State != "up" {
		t.Fatalf("hosts %+v", h)
	}
	if n := st.Nodes(); len(n) != 1 || n[0].Availability != "online" || n[0].Kind != "host" {
		t.Fatalf("nodes %+v", n)
	}
}

func TestServerStatusDiscovery(t *testing.T) {
	ss, st, _ := newSS()
	host := `{"name":"Filesystem / usage","state_topic":"server-status/wren/fs_usage/root","unique_id":"server-status-wren-fs_usage-root","unit_of_measurement":"%","state_class":"measurement",
	  "device":{"identifiers":["server-status-wren"],"name":"WREN","via_device":"server-status-orion"}}`
	comp := `{"name":"Failed devices","state_topic":"server-status/wren/md0/raid_failed_devices","state_class":"measurement",
	  "device":{"identifiers":["server-status-wren-md0"],"name":"WREN md0","via_device":"server-status-wren"}}`
	bin := `{"name":"Reboot required","state_topic":"server-status/wren/reboot_required","device_class":"update","payload_on":"ON",
	  "device":{"identifiers":["server-status-wren"],"name":"WREN"}}`
	stamp := `{"name":"Last seen","state_topic":"server-status/wren/last_seen","device_class":"timestamp",
	  "device":{"identifiers":["server-status-wren"],"name":"WREN"}}`
	other := `{"name":"Lamp","state_topic":"zigbee2mqtt/lamp","device":{"identifiers":["z"],"name":"Lamp"}}`

	ss.Handle("homeassistant/sensor/wren/wren_fs_usage_root/config", []byte(host), true)
	ss.Handle("homeassistant/sensor/wren/wren_md0_raid_failed_devices/config", []byte(comp), true)
	ss.Handle("homeassistant/binary_sensor/wren/wren_reboot_required/config", []byte(bin), true)
	ss.Handle("homeassistant/sensor/wren/wren_last_seen/config", []byte(stamp), true)
	ss.Handle("homeassistant/sensor/lamp/lamp/config", []byte(other), true)
	ss.Handle("homeassistant/sensor/wren/gone/config", nil, true)

	// Values arrive after discovery; the 2026 timestamp is the agent's own.
	ss.Handle("server-status/wren/reboot_required", []byte("OFF"), true)
	ss.Handle("server-status/wren/last_seen", []byte("2026-12-07T09:59:30Z"), true)

	byKey := map[string]state.Item{}
	for _, it := range st.Items("") {
		byKey[it.Key] = it
	}
	if len(byKey) != 4 {
		t.Fatalf("items %v", byKey)
	}
	if it := byKey["fs_usage/root"]; it.Name != "Filesystem / usage" || it.Unit != "%" || it.Kind != state.KindNumber {
		t.Fatalf("host metric: %+v", it)
	}
	if it := byKey["md0/raid_failed_devices"]; it.Name != "WREN md0 Failed devices" {
		t.Fatalf("component metric name: %q", it.Name)
	}
	if it := byKey["reboot_required"]; it.Kind != state.KindBool || it.Num == nil || *it.Num != 0 {
		t.Fatalf("binary sensor: %+v", it)
	}
	if it := byKey["last_seen"]; it.Kind != state.KindText {
		t.Fatalf("timestamp kind: %+v", it)
	}
	n := st.Nodes()
	if len(n) != 1 || n[0].Name != "WREN" || n[0].Parent != "orion" {
		t.Fatalf("node %+v", n)
	}
	// Only retained messages so far, but last_seen dates the host.
	if h := st.Hosts()[0]; h.State != "up" || h.LastSeen.Format(time.RFC3339) != "2026-12-07T09:59:30Z" {
		t.Fatalf("host %+v", h)
	}
}

func TestServerStatusDiscoveryReportsEntityRefs(t *testing.T) {
	ss, _, _ := newSS()
	type ref struct{ node, key, uid, entity string }
	var got []ref
	ss.Discovered = func(node, key, uid, entity string) { got = append(got, ref{node, key, uid, entity}) }
	ss.Handle("homeassistant/sensor/orion/fs/config", []byte(`{"name":"Root","state_topic":"server-status/orion/fs_usage/root","unique_id":"server-status-orion-fs_usage-root","device":{"identifiers":["server-status-orion"]}}`), true)
	ss.Handle("homeassistant/binary_sensor/orion/rb/config", []byte(`{"name":"Reboot","state_topic":"server-status/orion/reboot_required","object_id":"orion_reboot","device":{"identifiers":["server-status-orion"]}}`), true)
	ss.Handle("homeassistant/sensor/lamp/lamp/config", []byte(`{"name":"Lamp","state_topic":"zigbee2mqtt/lamp","unique_id":"lamp"}`), true)
	want := []ref{{"orion", "fs_usage/root", "server-status-orion-fs_usage-root", ""}, {"orion", "reboot_required", "", "binary_sensor.orion_reboot"}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got %+v", got)
	}
}

// A node segment with glob characters is dropped: no node, no item, no
// maintenance request.
func TestServerStatusDropsGlobNodeIDs(t *testing.T) {
	ss, st, _ := newSS()
	for _, node := range []string{"*", "node-*", "no?de", "no[de"} {
		ss.Handle("server-status/"+node+"/availability", []byte("online"), false)
		ss.Handle("server-status/"+node+"/cpu_usage", []byte("1"), false)
		ss.Handle("server-status/"+node+"/panopticon/maintenance", []byte(`{"v":1,"on":true}`), true)
	}
	if n := st.Nodes(); len(n) != 0 {
		t.Errorf("nodes %+v", n)
	}
	if r := st.AgentMaintenanceRequests(); len(r) != 0 {
		t.Errorf("requests %+v", r)
	}
}
