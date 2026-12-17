package nut

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/topo"
)

type instance struct {
	env integrations.Env
	t   *target

	mu       sync.Mutex
	last     []integrations.ExtNode
	degraded bool
	detail   string
}

// UPSExt is the ext id of a UPS: "<host>:<port>/<ups>", stable across
// renames of its description.
func UPSExt(addr, ups string) string { return addr + "/" + ups }

func (i *instance) ext(ups string) string { return UPSExt(i.t.addr, ups) }

// numeric variables: NUT name, item key, label, unit.
var numeric = []struct{ v, key, name, unit string }{
	{"battery.charge", "battery_charge", "Battery charge", "%"},
	{"battery.runtime", "battery_runtime", "Battery runtime", "s"},
	{"ups.load", "ups_load", "UPS load", "%"},
	{"input.voltage", "input_voltage", "Input voltage", "V"},
	{"output.voltage", "output_voltage", "Output voltage", "V"},
	{"battery.voltage", "battery_voltage", "Battery voltage", "V"},
	{"ups.temperature", "ups_temperature", "UPS temperature", "°C"},
}

// flags maps the tokens of ups.status to bool items.
var flags = []struct{ tok, key, name string }{
	{"OB", "on_battery", "On battery"},
	{"LB", "low_battery", "Low battery"},
	{"RB", "replace_battery", "Replace battery"},
	{"OVER", "overload", "Overload"},
}

// plan is what one poll declares.
type plan struct {
	nodes  []integrations.ExtNode
	links  []integrations.ExtLink
	values []integrations.ExtValue
	up     map[string]bool
	// complete is false when a requested UPS is missing or one answer was
	// cut short: nothing is declared gone then.
	complete bool
	issues   []string
}

func hasToken(status, tok string) bool {
	for _, f := range strings.Fields(status) {
		if f == tok {
			return true
		}
	}
	return false
}

// valuesOf maps the variables of one UPS to items. A variable the UPS does
// not report is not written.
func valuesOf(ext string, vars map[string]string, now time.Time) []integrations.ExtValue {
	var out []integrations.ExtValue
	add := func(key, name, unit, kind, raw string) {
		out = append(out, integrations.ExtValue{Node: ext, Key: key, Name: name, Unit: unit, Kind: kind, Raw: raw, At: now})
	}
	if st, ok := vars["ups.status"]; ok {
		add("status", "UPS status", "", "text", st)
		for _, f := range flags {
			add(f.key, f.name, "", "bool", strconv.FormatBool(hasToken(st, f.tok)))
		}
	}
	for _, n := range numeric {
		raw, ok := vars[n.v]
		if !ok {
			continue
		}
		raw = strings.TrimSpace(raw)
		if _, err := strconv.ParseFloat(raw, 64); err != nil {
			continue
		}
		add(n.key, n.name, n.unit, "number", raw)
	}
	if v := strings.TrimSpace(vars["device.model"]); v != "" {
		add("model", "Model", "", "text", v)
	}
	if v := strings.TrimSpace(vars["device.mfr"]); v != "" {
		add("manufacturer", "Manufacturer", "", "text", v)
	}
	return out
}

// collect reads upsd and builds the plan of one poll.
func (i *instance) collect(ctx context.Context, now time.Time) (plan, error) {
	p := plan{up: map[string]bool{}, complete: true}
	s, err := i.t.session(ctx)
	if err != nil {
		return p, err
	}
	defer s.close()
	rows, err := s.listUPS()
	if err != nil {
		return p, err
	}
	rows, missing := i.t.filter(rows)
	for _, m := range missing {
		p.complete = false
		p.issues = append(p.issues, "UPS "+m+" is not listed by upsd")
	}
	count := map[string]int{}
	for _, r := range rows {
		count[nodeName(r)]++
	}
	for _, r := range rows {
		ext := i.ext(r.Name)
		name := nodeName(r)
		if count[name] > 1 {
			name = r.Name
		}
		p.nodes = append(p.nodes, integrations.ExtNode{Ext: ext, Name: name, Kind: "device", Tags: []string{"nut", "ups"}})
		if i.t.hostRef != "" {
			p.links = append(p.links, integrations.ExtLink{From: ext, ToNode: i.t.hostRef, Type: topo.RunsOn})
		}
		vars, err := s.listVars(r.Name)
		var se *ServerError
		switch {
		case errors.As(err, &se) && (se.Code == "DATA-STALE" || se.Code == "DRIVER-NOT-CONNECTED"):
			// upsd is up but the driver lost the UPS: the UPS is down.
			p.up[ext] = false
			p.issues = append(p.issues, r.Name+": "+Describe(i.t.addr, err))
			continue
		case errors.As(err, &se) && se.Code == "UNKNOWN-UPS":
			p.complete = false
			p.issues = append(p.issues, r.Name+": upsd does not know it any more")
			continue
		case err != nil:
			return p, err
		}
		p.up[ext] = true
		p.values = append(p.values, valuesOf(ext, vars, now)...)
	}
	return p, nil
}

func nodeName(r upsRow) string {
	d := strings.TrimSpace(r.Desc)
	if d == "" || strings.EqualFold(d, "Unavailable") {
		return r.Name
	}
	return d
}

func (i *instance) Run(ctx context.Context, sink integrations.Sink) error {
	now := i.env.Clock.Now()
	p, err := i.collect(ctx, now)
	if err != nil {
		return fmt.Errorf("%s", Describe(i.t.addr, err))
	}
	for _, n := range p.nodes {
		sink.Node(n)
	}
	for _, l := range p.links {
		sink.Link(l)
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
			return integrations.Inventory{}, fmt.Errorf("%s", Describe(i.t.addr, err))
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
