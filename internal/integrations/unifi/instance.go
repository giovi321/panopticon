package unifi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/integrations"
)

type instance struct {
	env integrations.Env
	c   *client

	mu       sync.Mutex
	last     []integrations.ExtNode
	degraded bool
	detail   string
}

// SiteExt is the ext id of a site.
func SiteExt(id string) string { return "site/" + id }

// DeviceExt is the ext id of a device: the id the API gives it, which does
// not change when the device is renamed.
func DeviceExt(id string) string { return "device/" + id }

// roles maps the features of a device to its role tags.
func roles(features []string) []string {
	var out []string
	for _, f := range features {
		switch f {
		case "gateway":
			out = append(out, "gateway")
		case "switching":
			out = append(out, "switch")
		case "accessPoint":
			out = append(out, "ap")
		}
	}
	return out
}

// availability maps a UniFi device state. known is false for a transitional
// state (adopting, updating, getting ready): the device reports nothing, so
// an upgrade does not read as an outage.
func availability(state string) (up, known bool) {
	switch state {
	case "ONLINE":
		return true, true
	case "OFFLINE", "CONNECTION_INTERRUPTED", "ISOLATED":
		return false, true
	}
	return false, false
}

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:6]
}

func round1(v float64) float64 { return float64(int64(v*10+0.5)) / 10 }

func num(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// plan is what one poll declares.
type plan struct {
	nodes  []integrations.ExtNode
	values []integrations.ExtValue
	up     map[string]bool
	// complete is false when a listing failed: objects not listed may still
	// exist, so nothing is declared gone.
	complete bool
	issues   []string
}

// collect reads UniFi and builds the plan of one poll.
func (i *instance) collect(ctx context.Context, now time.Time) (plan, error) {
	p := plan{up: map[string]bool{}, complete: true}
	sites, err := i.c.sites(ctx)
	if err != nil {
		return p, err
	}
	val := func(ext, key, name, unit, kind, raw string) {
		p.values = append(p.values, integrations.ExtValue{Node: ext, Key: key, Name: name, Unit: unit, Kind: kind, Raw: raw, At: now})
	}
	type dev struct {
		site string
		row  deviceRow
	}
	var devs []dev
	names := map[string]int{}
	for _, s := range sites {
		ext := SiteExt(s.ID)
		name := s.Name
		if name == "" {
			name = "site-" + shortHash(s.ID)
		}
		p.nodes = append(p.nodes, integrations.ExtNode{Ext: ext, Name: name, Kind: "site", Tags: []string{"unifi"}})
		rows, err := i.c.devices(ctx, s.ID)
		if err != nil {
			p.complete = false
			p.issues = append(p.issues, "devices of site "+name+": "+err.Error())
		}
		for _, r := range rows {
			devs = append(devs, dev{s.ID, r})
			names[integrations.Slug(deviceName(r))]++
		}
		if n, err := i.c.clients(ctx, s.ID); err != nil {
			p.issues = append(p.issues, "clients of site "+name+": "+err.Error())
		} else {
			val(ext, "clients", "Connected clients", "", "number", strconv.Itoa(n))
		}
	}
	for _, d := range devs {
		r := d.row
		ext := DeviceExt(r.ID)
		tags := append([]string{"unifi"}, roles(r.Features)...)
		n := integrations.ExtNode{Ext: ext, Name: deviceName(r), Kind: "device", Address: r.IP, Tags: tags}
		if names[integrations.Slug(deviceName(r))] > 1 {
			n.NodeID = integrations.Slug(deviceName(r) + "-" + shortHash(r.ID))
		}
		fw, upd := r.FWVersion, r.FWUpdate
		det, derr := i.c.details(ctx, d.site, r.ID)
		if derr != nil {
			p.issues = append(p.issues, "details of "+deviceName(r)+": "+derr.Error())
		} else {
			if det.FWVersion != "" {
				fw = det.FWVersion
			}
			if det.FWUpdate != nil {
				upd = det.FWUpdate
			}
			if det.Uplink != nil && det.Uplink.DeviceID != "" && det.Uplink.DeviceID != r.ID {
				n.Via = DeviceExt(det.Uplink.DeviceID)
			}
		}
		p.nodes = append(p.nodes, n)

		val(ext, "state", "UniFi state", "", "text", r.State)
		up, known := availability(r.State)
		if known {
			p.up[ext] = up
			val(ext, "online", "UniFi device online", "", "bool", strconv.FormatBool(up))
		}
		if fw != "" {
			val(ext, "firmware", "Firmware version", "", "text", fw)
		}
		if upd != nil {
			val(ext, "firmware_update_available", "Firmware update available", "", "bool", strconv.FormatBool(*upd))
		}
		if r.State != "ONLINE" {
			continue
		}
		st, err := i.c.stats(ctx, d.site, r.ID)
		if err != nil {
			p.issues = append(p.issues, "statistics of "+deviceName(r)+": "+err.Error())
			continue
		}
		if st.CPU != nil {
			val(ext, "cpu_pct", "CPU", "%", "number", num(round1(*st.CPU)))
		}
		if st.Mem != nil {
			val(ext, "mem_pct", "Memory used", "%", "number", num(round1(*st.Mem)))
		}
		if st.UptimeSec != nil {
			val(ext, "uptime", "Uptime", "s", "number", num(*st.UptimeSec))
		}
	}
	return p, nil
}

func deviceName(r deviceRow) string {
	switch {
	case r.Name != "":
		return r.Name
	case r.Model != "":
		return r.Model + "-" + shortHash(r.ID)
	}
	return "device-" + shortHash(r.ID)
}

func (i *instance) Run(ctx context.Context, sink integrations.Sink) error {
	now := i.env.Clock.Now()
	p, err := i.collect(ctx, now)
	if err != nil {
		return fmt.Errorf("%s", explain(err))
	}
	for _, n := range p.nodes {
		sink.Node(n)
	}
	i.mu.Lock()
	i.last = p.nodes
	i.degraded, i.detail = false, ""
	if len(p.issues) > 0 {
		i.degraded = true
		i.detail = strings.Join(p.issues, "; ")
		if len(i.detail) > 300 {
			i.detail = i.detail[:300] + "..."
		}
	}
	i.mu.Unlock()
	for _, v := range p.values {
		sink.Item(v)
	}
	exts := make([]string, 0, len(p.up))
	for e := range p.up {
		exts = append(exts, e)
	}
	sort.Strings(exts)
	for _, e := range exts {
		sink.Availability(e, p.up[e])
	}
	if p.complete {
		sink.Complete("", now)
	}
	return nil
}

func (i *instance) Discover(ctx context.Context) (integrations.Inventory, error) {
	i.mu.Lock()
	last := append([]integrations.ExtNode(nil), i.last...)
	i.mu.Unlock()
	if last == nil {
		p, err := i.collect(ctx, i.env.Clock.Now())
		if err != nil {
			return integrations.Inventory{}, fmt.Errorf("%s", explain(err))
		}
		last = p.nodes
	}
	return integrations.Inventory{Nodes: last}, nil
}

func (i *instance) Health() integrations.InstanceHealth {
	i.mu.Lock()
	defer i.mu.Unlock()
	return integrations.InstanceHealth{Degraded: i.degraded, Detail: i.detail}
}

func (i *instance) Close(context.Context) error { return nil }
