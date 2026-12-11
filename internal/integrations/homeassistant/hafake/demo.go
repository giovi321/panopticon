package hafake

import (
	"context"
	"math"
	"strconv"
	"time"

	"github.com/giovi321/panopticon/internal/haclient"
)

// Demo is a small invented home: a rack with a UPS, a sensor hub with
// sensors, the storage server, Home Assistant's own updates, entities
// without a device, and one host of the server-status agent, which the
// integration never ingests.
func Demo(token string, now func() time.Time) *Fake {
	f := New(token)
	if now != nil {
		f.SetNow(now)
	}
	f.AddArea("rack", "Rack")
	f.AddArea("living_room", "Living room")
	f.AddArea("garage", "Garage")

	f.AddDevice(Device{ID: "dev-ups", Name: "ups-rack", Area: "rack", Manufacturer: "Eaton", Model: "5P 1550"})
	f.AddDevice(Device{ID: "dev-rack", Name: "Rack sensor", Area: "rack", Manufacturer: "Aqara", Model: "WSDCGQ11LM", Via: "dev-hub"})
	f.AddDevice(Device{ID: "dev-hub", Name: "Sensor hub", Area: "rack", Manufacturer: "Aqara", Model: "Hub E1", EntryType: "service"})
	f.AddDevice(Device{ID: "dev-living", Name: "Living room climate", Area: "living_room", Manufacturer: "Aqara", Model: "WSDCGQ11LM", Via: "dev-hub"})
	f.AddDevice(Device{ID: "dev-garage", Name: "Garage door", Area: "garage", Manufacturer: "Aqara", Model: "MCCGQ11LM", Via: "dev-hub"})
	f.AddDevice(Device{ID: "dev-orion", Name: "orion", Area: "rack", Manufacturer: "Proxmox", Model: "Node"})
	f.AddDevice(Device{ID: "dev-core", Name: "Home Assistant Core", EntryType: "service", Manufacturer: "Home Assistant"})
	f.AddDevice(Device{ID: "dev-agent", Name: "nimbus", Area: "rack", Manufacturer: "server-status-go", Identifier: "server-status-nimbus"})

	f.AddEntity(Entity{ID: "sensor.ups_battery_charge", Platform: "nut", Device: "dev-ups", Name: "UPS battery charge", DeviceClass: "battery",
		State: "100", Attributes: map[string]any{"unit_of_measurement": "%", "state_class": "measurement"}})
	f.AddEntity(Entity{ID: "sensor.ups_load", Platform: "nut", Device: "dev-ups", Name: "UPS load", DeviceClass: "power_factor",
		State: "23", Attributes: map[string]any{"unit_of_measurement": "%", "state_class": "measurement"}})
	f.AddEntity(Entity{ID: "binary_sensor.ups_on_battery", Platform: "nut", Device: "dev-ups", Name: "UPS on battery", DeviceClass: "power", State: "off"})
	f.AddEntity(Entity{ID: "sensor.ups_runtime", Platform: "nut", Device: "dev-ups", Name: "UPS runtime", DeviceClass: "duration",
		State: "2460", Attributes: map[string]any{"unit_of_measurement": "s"}})
	f.AddEntity(Entity{ID: "sensor.rack_temperature", Platform: "mqtt", Device: "dev-rack", Name: "Rack temperature", DeviceClass: "temperature",
		State: "27.4", Attributes: map[string]any{"unit_of_measurement": "°C", "state_class": "measurement"}})
	f.AddEntity(Entity{ID: "sensor.rack_humidity", Platform: "mqtt", Device: "dev-rack", Name: "Rack humidity", DeviceClass: "humidity",
		State: "41", Attributes: map[string]any{"unit_of_measurement": "%"}})
	f.AddEntity(Entity{ID: "sensor.rack_battery", Platform: "mqtt", Device: "dev-rack", Name: "Rack sensor battery", DeviceClass: "battery",
		State: "87", Attributes: map[string]any{"unit_of_measurement": "%"}, Hidden: true})
	f.AddEntity(Entity{ID: "switch.rack_fan", Platform: "mqtt", Device: "dev-rack", Name: "Rack fan", State: "on"})
	f.AddEntity(Entity{ID: "binary_sensor.sensor_hub_connection_state", Platform: "mqtt", Device: "dev-hub", Name: "Sensor hub",
		DeviceClass: "connectivity", State: "on"})
	f.AddEntity(Entity{ID: "sensor.living_room_temperature", Platform: "mqtt", Device: "dev-living", Name: "Living room temperature",
		DeviceClass: "temperature", State: "21.2", Attributes: map[string]any{"unit_of_measurement": "°C"}})
	f.AddEntity(Entity{ID: "binary_sensor.garage_door", Platform: "mqtt", Device: "dev-garage", Name: "Garage door", DeviceClass: "door", State: "off"})
	f.AddEntity(Entity{ID: "binary_sensor.orion_status", Platform: "proxmoxve", Device: "dev-orion", Name: "orion status", DeviceClass: "running", State: "on"})
	f.AddEntity(Entity{ID: "sensor.orion_cpu_used", Platform: "proxmoxve", Device: "dev-orion", Name: "orion CPU used", State: "12.5",
		Attributes: map[string]any{"unit_of_measurement": "%"}})
	f.AddEntity(Entity{ID: "update.home_assistant_core_update", Platform: "hassio", Device: "dev-core", Name: "Home Assistant Core update",
		State: "on", Attributes: map[string]any{"installed_version": "2026.12.0", "latest_version": "2026.12.1", "title": "Home Assistant Core"}})
	f.AddEntity(Entity{ID: "update.sensor_hub_update", Platform: "hassio", Device: "dev-hub", Name: "Sensor hub update",
		State: "off", Attributes: map[string]any{"installed_version": "2.7.1", "latest_version": "2.7.1"}})
	f.AddEntity(Entity{ID: "sensor.speedtest_ping", Platform: "speedtestdotnet", Name: "Internet latency", State: "11",
		Attributes: map[string]any{"unit_of_measurement": "ms"}})
	f.AddEntity(Entity{ID: "sun.sun", Platform: "sun", Name: "Sun", State: "above_horizon"})
	f.AddEntity(Entity{ID: "light.living_room", Platform: "hue", Device: "dev-living", Name: "Living room light", State: "off"})
	f.AddEntity(Entity{ID: "sensor.old_power_meter", Platform: "mqtt", Name: "Old power meter", Disabled: true})
	f.AddEntity(Entity{ID: "sensor.nimbus_cpu_usage", UniqueID: "server-status-nimbus-cpu_usage", Platform: "mqtt", Device: "dev-agent",
		Name: "nimbus CPU usage", State: "7", Attributes: map[string]any{"unit_of_measurement": "%"}})
	f.AddEntity(Entity{ID: "sensor.nimbus_filesystem_usage", UniqueID: "server-status-nimbus-fs_usage-root", Platform: "mqtt",
		Device: "dev-agent", Name: "nimbus filesystem usage", State: "61", Attributes: map[string]any{"unit_of_measurement": "%"}})

	t := f.now()
	var pts []haclient.Point
	for h := 7 * 24; h >= 0; h -= 2 {
		v := 26 + 2*math.Sin(float64(h)/12*math.Pi)
		pts = append(pts, haclient.Point{At: t.Add(-time.Duration(h) * time.Hour), State: strconv.FormatFloat(math.Round(v*10)/10, 'f', 1, 64)})
	}
	f.SetHistory("sensor.rack_temperature", pts)
	return f
}

// Animate moves a few values every interval until ctx ends, so the demo
// looks alive.
func (f *Fake) Animate(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	n := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		n++
		ph := float64(n) / 10
		f.SetState("sensor.rack_temperature", strconv.FormatFloat(math.Round((27+math.Sin(ph))*10)/10, 'f', 1, 64), nil)
		f.SetState("sensor.ups_load", strconv.Itoa(20+int(6*math.Abs(math.Sin(ph*1.7)))), nil)
		f.SetState("sensor.speedtest_ping", strconv.Itoa(9+n%5), nil)
	}
}
