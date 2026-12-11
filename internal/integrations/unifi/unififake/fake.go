// Package unififake is an invented UniFi Network Integration API for tests
// and -demo. It answers the endpoints the integration reads, checks the API
// key header and pages like the real one (offset, limit up to 200, count and
// totalCount).
package unififake

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// Prefix is where the Integration API sits on a UniFi OS console.
const Prefix = "/proxy/network/integration/v1"

// Entry is one JSON object of an answer; the fields are the API's.
type Entry map[string]any

// Fake is a UniFi Network Integration API.
type Fake struct {
	// Key is the API key a request must carry in X-API-KEY.
	Key     string
	Version string

	mu      sync.Mutex
	sites   []Entry
	devices map[string][]Entry          // site id -> device details
	stats   map[string]Entry            // device id -> latest statistics
	clients map[string]int              // site id -> client count
	wans    map[string][]Entry          // site id -> WAN overviews
	deny    map[string]int              // path -> status
	calls   map[string]int              // path -> requests
	pages   map[string][]map[string]int // path -> offset and limit of each request
	writes  int                         // requests with a method other than GET
}

// New is an empty fake that accepts one key.
func New(key string) *Fake {
	return &Fake{Key: key, Version: "10.0.162", devices: map[string][]Entry{}, stats: map[string]Entry{}, clients: map[string]int{},
		wans: map[string][]Entry{}, deny: map[string]int{}, calls: map[string]int{}, pages: map[string][]map[string]int{}}
}

// SetSites replaces the site list.
func (f *Fake) SetSites(list []Entry) {
	f.mu.Lock()
	f.sites = list
	f.mu.Unlock()
}

// SetDevices replaces the devices of a site; each is the answer of the
// device details endpoint (the list answer is cut from it).
func (f *Fake) SetDevices(site string, list []Entry) {
	f.mu.Lock()
	f.devices[site] = list
	f.mu.Unlock()
}

// SetStats sets the latest statistics of a device.
func (f *Fake) SetStats(device string, e Entry) {
	f.mu.Lock()
	f.stats[device] = e
	f.mu.Unlock()
}

// SetClients sets the number of clients a site reports.
func (f *Fake) SetClients(site string, n int) {
	f.mu.Lock()
	f.clients[site] = n
	f.mu.Unlock()
}

// SetWANs sets the WAN list of a site. The real list holds an id and a name
// per WAN and nothing about its state.
func (f *Fake) SetWANs(site string, list []Entry) {
	f.mu.Lock()
	f.wans[site] = list
	f.mu.Unlock()
}

// Update changes fields of the device with the id.
func (f *Fake) Update(id string, fields Entry) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, list := range f.devices {
		for _, e := range list {
			if e["id"] == id {
				for k, v := range fields {
					e[k] = v
				}
			}
		}
	}
}

// Deny answers path (as the client sees it, with Prefix) with status code;
// 0 lifts it.
func (f *Fake) Deny(path string, code int) {
	f.mu.Lock()
	if code == 0 {
		delete(f.deny, path)
	} else {
		f.deny[path] = code
	}
	f.mu.Unlock()
}

// Calls counts the requests a path has had.
func (f *Fake) Calls(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[path]
}

// Pages lists the offset and limit of each request a path had.
func (f *Fake) Pages(path string) []map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]int(nil), f.pages[path]...)
}

// overview cuts the list answer from a device's details: the features and
// interfaces are lists there and objects in the details.
func overview(d Entry) Entry {
	out := Entry{"features": d["_features"], "interfaces": d["_interfaces"]}
	for _, k := range []string{"id", "name", "model", "macAddress", "ipAddress", "state", "supported", "firmwareUpdatable"} {
		if v, ok := d[k]; ok {
			out[k] = v
		}
	}
	return out
}

// details drops the fake's own keys from a device.
func details(d Entry) Entry {
	out := Entry{}
	for k, v := range d {
		if len(k) > 0 && k[0] != '_' {
			out[k] = v
		}
	}
	return out
}

func page(w http.ResponseWriter, r *http.Request, all []Entry, f *Fake) {
	offset, limit := 0, 25
	if v := r.URL.Query().Get("offset"); v != "" {
		offset, _ = strconv.Atoi(v)
	}
	if v := r.URL.Query().Get("limit"); v != "" {
		limit, _ = strconv.Atoi(v)
	}
	f.mu.Lock()
	f.pages[r.URL.Path] = append(f.pages[r.URL.Path], map[string]int{"offset": offset, "limit": limit})
	f.mu.Unlock()
	if offset < 0 || limit < 0 || limit > 200 {
		fail(w, http.StatusBadRequest, "BAD_REQUEST", "limit must be between 0 and 200")
		return
	}
	end := min(offset+limit, len(all))
	var data []Entry
	if offset < len(all) {
		data = all[offset:end]
	}
	if data == nil {
		data = []Entry{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(Entry{"offset": offset, "limit": limit, "count": len(data), "totalCount": len(all), "data": data})
}

func fail(w http.ResponseWriter, code int, name, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(Entry{"statusCode": code, "statusName": name, "message": msg})
}

// NonGET counts the requests with a method other than GET. The integration
// only reads, so it stays 0.
func (f *Fake) NonGET() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.writes
}

// Handler serves the API under Prefix.
func (f *Fake) Handler() http.Handler {
	inner := f.handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			f.mu.Lock()
			f.writes++
			f.mu.Unlock()
		}
		inner.ServeHTTP(w, r)
	})
}

func (f *Fake) handler() http.Handler {
	mux := http.NewServeMux()
	serve := func(pattern string, h func(w http.ResponseWriter, r *http.Request)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			f.calls[r.URL.Path]++
			code := f.deny[r.URL.Path]
			f.mu.Unlock()
			if r.Header.Get("X-API-KEY") != f.Key {
				fail(w, http.StatusUnauthorized, "UNAUTHORIZED", "Unauthorized")
				return
			}
			if code != 0 {
				fail(w, code, "DENIED", "denied")
				return
			}
			h(w, r)
		})
	}
	serve("GET "+Prefix+"/info", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(Entry{"applicationVersion": f.Version})
	})
	serve("GET "+Prefix+"/sites", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		all := append([]Entry(nil), f.sites...)
		f.mu.Unlock()
		page(w, r, all, f)
	})
	serve("GET "+Prefix+"/sites/{siteId}/devices", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		var all []Entry
		for _, d := range f.devices[r.PathValue("siteId")] {
			all = append(all, overview(d))
		}
		f.mu.Unlock()
		page(w, r, all, f)
	})
	serve("GET "+Prefix+"/sites/{siteId}/devices/{deviceId}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		var found Entry
		for _, d := range f.devices[r.PathValue("siteId")] {
			if d["id"] == r.PathValue("deviceId") {
				found = d
			}
		}
		f.mu.Unlock()
		if found == nil {
			fail(w, http.StatusNotFound, "NOT_FOUND", "Device not found")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(details(found))
	})
	serve("GET "+Prefix+"/sites/{siteId}/devices/{deviceId}/statistics/latest", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		st, ok := f.stats[r.PathValue("deviceId")]
		f.mu.Unlock()
		if !ok {
			fail(w, http.StatusNotFound, "NOT_FOUND", "Device not found")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(st)
	})
	serve("GET "+Prefix+"/sites/{siteId}/clients", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		n := f.clients[r.PathValue("siteId")]
		f.mu.Unlock()
		all := make([]Entry, n)
		for i := range all {
			all[i] = Entry{"id": "c" + strconv.Itoa(i), "name": "client" + strconv.Itoa(i), "type": "WIRED", "access": Entry{"type": "DEFAULT"}}
		}
		page(w, r, all, f)
	})
	serve("GET "+Prefix+"/sites/{siteId}/wans", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		all := append([]Entry(nil), f.wans[r.PathValue("siteId")]...)
		f.mu.Unlock()
		page(w, r, all, f)
	})
	return mux
}

// SiteEntry builds a site.
func SiteEntry(id, name string) Entry {
	return Entry{"id": id, "internalReference": name, "name": name}
}

// DeviceEntry builds the details of a device. uplink is the id of the device
// it hangs off, or "" for none. features are "gateway", "switching" or
// "accessPoint".
func DeviceEntry(id, name, model, ip, state string, features []string, uplink string, fw string, updatable bool) Entry {
	feat := Entry{}
	ifaces := []string{}
	for _, f := range features {
		feat[f] = nil
		switch f {
		case "switching", "gateway":
			ifaces = append(ifaces, "ports")
		case "accessPoint":
			ifaces = append(ifaces, "radios")
		}
	}
	e := Entry{"id": id, "name": name, "model": model, "supported": true, "macAddress": "94:2a:6f:26:c6:" + id[len(id)-2:],
		"ipAddress": ip, "state": state, "firmwareVersion": fw, "firmwareUpdatable": updatable, "configurationId": "7596498d2f367dc2",
		"features": feat, "interfaces": Entry{}}
	e["_features"] = append([]string{}, features...)
	e["_interfaces"] = ifaces
	if uplink != "" {
		e["uplink"] = Entry{"deviceId": uplink}
	}
	return e
}

// StatsEntry builds the latest statistics of a device.
func StatsEntry(uptime int, cpu, mem float64) Entry {
	return Entry{"uptimeSec": uptime, "lastHeartbeatAt": "2026-12-09T10:00:00Z", "nextHeartbeatAt": "2026-12-09T10:00:30Z",
		"loadAverage1Min": 0.1, "loadAverage5Min": 0.1, "loadAverage15Min": 0.1, "cpuUtilizationPct": cpu, "memoryUtilizationPct": mem,
		"uplink": Entry{"txRateBps": 1000, "rxRateBps": 2000}, "interfaces": Entry{"radios": []Entry{}}}
}

// Demo is one site with a gateway, a core and an attic switch and two access points, a
// few clients and a firmware update waiting on one switch.
func Demo(key string) *Fake {
	f := New(key)
	const site = "88f7af54-98f8-306a-a1c7-c9349722b1f6"
	f.SetSites([]Entry{SiteEntry(site, "Harbour Lane")})
	gw, sw1, sw2, ap1, ap2 := "0a000000-0000-4000-8000-000000000001", "0a000000-0000-4000-8000-000000000002", "0a000000-0000-4000-8000-000000000003",
		"0a000000-0000-4000-8000-000000000004", "0a000000-0000-4000-8000-000000000005"
	f.SetDevices(site, []Entry{
		DeviceEntry(gw, "gw", "UDMPRO", "10.0.0.1", "ONLINE", []string{"gateway", "switching"}, "", "4.1.13", false),
		DeviceEntry(sw1, "sw-core", "USW-24-POE", "10.0.0.2", "ONLINE", []string{"switching"}, gw, "7.1.26", true),
		DeviceEntry(sw2, "sw-attic", "USW-Lite-8-PoE", "10.0.0.3", "OFFLINE", []string{"switching"}, sw1, "7.1.26", false),
		DeviceEntry(ap1, "ap-garden", "U6-Pro", "10.0.0.4", "ONLINE", []string{"accessPoint"}, sw1, "6.7.10", false),
		DeviceEntry(ap2, "ap-loft", "U6-Lite", "10.0.0.5", "OFFLINE", []string{"accessPoint"}, sw2, "6.7.10", false),
	})
	f.SetStats(gw, StatsEntry(2592000, 12.5, 61.2))
	f.SetStats(sw1, StatsEntry(1296000, 4.1, 38.7))
	f.SetStats(sw2, StatsEntry(864000, 2.2, 31.4))
	f.SetStats(ap1, StatsEntry(432000, 8.3, 55.9))
	f.SetClients(site, 37)
	f.SetWANs(site, []Entry{{"id": "5ab4c4b7-0000-4000-8000-000000000001", "name": "Internet 1"}})
	return f
}

// Animate moves the demo's load now and then, until ctx ends.
func (f *Fake) Animate(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for n := 0; ; n++ {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			w := 10 + 6*math.Sin(float64(n)/3)
			f.SetStats("0a000000-0000-4000-8000-000000000001", StatsEntry(2592000+n*5, w, 61.2))
			f.SetClients("88f7af54-98f8-306a-a1c7-c9349722b1f6", 35+n%6)
		}
	}
}
