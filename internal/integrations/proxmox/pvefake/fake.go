// Package pvefake is an invented Proxmox VE API for tests and -demo. It
// answers the three endpoints the integration reads and checks the token.
package pvefake

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Entry is one object of /cluster/resources; the fields are the API's.
type Entry map[string]any

// Fake is a Proxmox API.
type Fake struct {
	// TokenID and Secret are what a request must carry.
	TokenID, Secret string
	Version         string

	mu        sync.Mutex
	resources []Entry
	status    []Entry
	deny      map[string]int
	calls     map[string]int
	config    map[string]Entry
}

// New is an empty fake that accepts one token.
func New(tokenID, secret string) *Fake {
	return &Fake{TokenID: tokenID, Secret: secret, Version: "8.3.2", deny: map[string]int{}, calls: map[string]int{}, config: map[string]Entry{}}
}

// SetResources replaces the /cluster/resources list.
func (f *Fake) SetResources(list []Entry) {
	f.mu.Lock()
	f.resources = list
	f.mu.Unlock()
}

// SetStatus replaces the /cluster/status list.
func (f *Fake) SetStatus(list []Entry) {
	f.mu.Lock()
	f.status = list
	f.mu.Unlock()
}

// Deny answers path with status code (403 for a token without the role);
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

// SetConfig sets the guest config the fake answers for /nodes/{node}/{typ}/
// {vmid}/config, for example Entry{"onboot": 1}. A guest without one answers
// an empty config, as Proxmox does for a guest with no options set.
func (f *Fake) SetConfig(typ string, vmid int, cfg Entry) {
	f.mu.Lock()
	f.config[typ+"/"+itoa(vmid)] = cfg
	f.mu.Unlock()
}

// ConfigPath is the API path of a guest's config, for Calls and Deny.
func ConfigPath(node, typ string, vmid int) string {
	return "/api2/json/nodes/" + node + "/" + typ + "/" + itoa(vmid) + "/config"
}

// Calls counts the requests a path has had.
func (f *Fake) Calls(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[path]
}

// Update changes the fields of the resource with the id.
func (f *Fake) Update(id string, fields Entry) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, e := range f.resources {
		if e["id"] == id {
			for k, v := range fields {
				e[k] = v
			}
		}
	}
}

func (f *Fake) Handler() http.Handler {
	mux := http.NewServeMux()
	serve := func(path string, data func() any) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			f.calls[path]++
			code := f.deny[path]
			f.mu.Unlock()
			if r.Header.Get("Authorization") != "PVEAPIToken="+f.TokenID+"="+f.Secret {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if code != 0 {
				w.WriteHeader(code)
				return
			}
			f.mu.Lock()
			d := data()
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"data": d})
		})
	}
	serve("/api2/json/version", func() any { return map[string]any{"version": f.Version, "release": "8.3", "repoid": "fake"} })
	serve("/api2/json/cluster/resources", func() any { return f.resources })
	mux.HandleFunc("GET /api2/json/nodes/{node}/{typ}/{vmid}/config", func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		f.mu.Lock()
		f.calls[path]++
		code := f.deny[path]
		cfg := f.config[r.PathValue("typ")+"/"+r.PathValue("vmid")]
		f.mu.Unlock()
		if !f.IsToken(r.Header.Get("Authorization")) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if code != 0 {
			w.WriteHeader(code)
			return
		}
		if cfg == nil {
			cfg = Entry{}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"data": cfg})
	})
	serve("/api2/json/cluster/status", func() any { return f.status })
	return mux
}

// GB is a gibibyte, for memory and disk sizes.
const GB = 1 << 30

// NodeEntry, QemuEntry, LXCEntry and StorageEntry build resources.
func NodeEntry(name, status string, cpu float64, memGB, maxMemGB float64) Entry {
	e := Entry{"id": "node/" + name, "type": "node", "node": name, "status": status, "maxcpu": 8, "level": ""}
	if status == "online" {
		e["cpu"], e["mem"], e["maxmem"] = cpu, memGB*GB, maxMemGB*GB
		e["disk"], e["maxdisk"], e["uptime"] = 12*GB, 100*GB, 864000
	}
	return e
}

func guest(typ string, vmid int, name, node, status string, cpu, memGB, maxMemGB float64) Entry {
	e := Entry{"id": typ + "/" + itoa(vmid), "type": typ, "vmid": vmid, "name": name, "node": node, "status": status, "template": 0,
		"maxcpu": 2, "cpu": 0, "mem": 0, "maxmem": maxMemGB * GB, "disk": 0, "maxdisk": 32 * GB, "uptime": 0}
	if status == "running" {
		e["cpu"], e["mem"], e["uptime"] = cpu, memGB*GB, 86400
		if typ == "lxc" {
			e["disk"] = 3 * GB
		}
	}
	return e
}

func QemuEntry(vmid int, name, node, status string, cpu, memGB, maxMemGB float64) Entry {
	return guest("qemu", vmid, name, node, status, cpu, memGB, maxMemGB)
}

func LXCEntry(vmid int, name, node, status string, cpu, memGB, maxMemGB float64) Entry {
	return guest("lxc", vmid, name, node, status, cpu, memGB, maxMemGB)
}

func StorageEntry(node, id string, usedGB, sizeGB float64) Entry {
	return Entry{"id": "storage/" + node + "/" + id, "type": "storage", "storage": id, "node": node, "status": "available",
		"disk": usedGB * GB, "maxdisk": sizeGB * GB, "content": "images,rootdir"}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// Demo is a three node cluster with a handful of guests, two with the same
// name on different nodes.
func Demo(tokenID, secret string) *Fake {
	f := New(tokenID, secret)
	f.SetResources([]Entry{
		NodeEntry("pve1", "online", 0.12, 18, 64),
		NodeEntry("pve2", "online", 0.31, 41, 64),
		NodeEntry("pve3", "offline", 0, 0, 0),
		QemuEntry(100, "guest-a", "pve1", "running", 0.05, 3.1, 4),
		QemuEntry(101, "guest-b", "pve1", "running", 0.22, 6.4, 8),
		QemuEntry(102, "test", "pve1", "stopped", 0, 0, 2),
		QemuEntry(103, "test", "pve2", "running", 0.01, 0.4, 1),
		LXCEntry(200, "ct-a", "pve2", "running", 0.02, 0.2, 0.5),
		LXCEntry(201, "ct-b", "pve2", "running", 0.04, 0.3, 1),
		LXCEntry(202, "build-lxc", "pve3", "unknown", 0, 0, 2),
		StorageEntry("pve1", "local-zfs", 412, 900),
		StorageEntry("pve2", "local-zfs", 288, 900),
	})
	f.SetStatus([]Entry{
		{"type": "cluster", "name": "homelab", "quorate": 1, "nodes": 3, "version": 3},
		{"type": "node", "name": "pve1", "ip": "203.0.113.11", "online": 1, "local": 1, "nodeid": 1},
		{"type": "node", "name": "pve2", "ip": "203.0.113.12", "online": 1, "nodeid": 2},
		{"type": "node", "name": "pve3", "ip": "203.0.113.13", "online": 0, "nodeid": 3},
	})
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
			w := 0.1 + 0.08*math.Sin(float64(n)/3)
			f.Update("node/pve1", Entry{"cpu": w})
			f.Update("qemu/101", Entry{"cpu": 0.2 + w})
		}
	}
}

// IsToken reports whether the header is the fake's token.
func (f *Fake) IsToken(h string) bool {
	return strings.TrimPrefix(h, "PVEAPIToken=") == f.TokenID+"="+f.Secret
}
