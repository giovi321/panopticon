package proxmox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/integrations"
)

// statusEvery is how often cluster/status is read (quorum and node
// addresses); cluster/resources is read on every poll.
const statusEvery = 10 * time.Minute

// onbootEvery is how often a guest's config is read again, for the disk
// entries of every guest and the onboot option of a stopped one.
const onbootEvery = 10 * time.Minute

// onbootEntry is what is known of a guest's config: the last values that
// were read, and when a read was last tried.
type onbootEntry struct {
	value   bool
	known   bool
	at      time.Time
	disks   []GuestDisk
	hostpci []string
}

type instance struct {
	env       integrations.Env
	c         *client
	storage   bool
	templates bool
	ignore    []string

	mu       sync.Mutex
	last     []integrations.ExtNode
	ips      map[string]string
	quorate  *bool
	statusAt time.Time
	degraded bool
	detail   string
	onboot   map[string]onbootEntry
	warned   map[string]bool
}

// NodeExt is the ext id of a PVE node.
func NodeExt(name string) string { return "node/" + name }

// GuestExt is the ext id of a guest: the vmid is unique in a cluster and
// does not change when the guest migrates or is renamed.
func GuestExt(typ string, vmid int) string { return typ + "/" + strconv.Itoa(vmid) }

// plan is what one poll declares.
type plan struct {
	nodes  []integrations.ExtNode
	values []integrations.ExtValue
	up     map[string]bool
	// off marks guests that are stopped and do not start on boot: switched
	// off on purpose, so not down.
	off map[string]bool
	// complete is false when a PVE node is offline: its guests may be
	// missing from the list, so nothing is declared gone.
	complete bool
	offline  []string
}

func pct(v, max float64) (string, bool) {
	if max <= 0 {
		return "", false
	}
	return strconv.FormatFloat(v/max*100, 'f', 1, 64), true
}

func num(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:6]
}

// guestID picks the node id a guest asks for. A name that is unique in the
// cluster is left to the binding rules, which propose a match with a node of
// the same name (the agent's host, for example). A name that two guests, or
// a guest and a PVE node, share becomes <pve node>.<name>, with a hash of
// the ext id when that is taken too, so ids stay stable and distinct.
func guestID(r resource, names map[string]int, taken map[string]bool) string {
	name := integrations.Slug(guestName(r))
	if names[name] <= 1 {
		return ""
	}
	id := integrations.Slug(r.Node + "." + name)
	if taken[id] {
		id = integrations.Slug(id + "-" + shortHash(GuestExt(r.Type, r.VMID)))
	}
	taken[id] = true
	return id
}

func guestName(r resource) string {
	if r.Name != "" {
		return r.Name
	}
	if r.Type == "lxc" {
		return "ct" + strconv.Itoa(r.VMID)
	}
	return "vm" + strconv.Itoa(r.VMID)
}

func tagsOf(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, t := range strings.FieldsFunc(s, func(r rune) bool { return r == ';' || r == ',' || r == ' ' }) {
		t = strings.ToLower(t)
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

func (i *instance) build(res []resource, now time.Time) plan {
	p := plan{up: map[string]bool{}, off: map[string]bool{}, complete: true}
	i.mu.Lock()
	ips := map[string]string{}
	for k, v := range i.ips {
		ips[k] = v
	}
	onboot := map[string]onbootEntry{}
	for k, v := range i.onboot {
		onboot[k] = v
	}
	i.mu.Unlock()

	// Names in use, for the id rule.
	names := map[string]int{}
	pveNodes := map[string]bool{}
	for _, r := range res {
		if r.Type == "node" {
			pveNodes[r.Node] = true
			names[integrations.Slug(r.Node)]++
		}
	}
	for _, r := range res {
		if (r.Type == "qemu" || r.Type == "lxc") && (r.Template == 0 || i.templates) && !i.ignored(r) {
			names[integrations.Slug(guestName(r))]++
		}
	}
	taken := map[string]bool{}
	online := map[string]bool{}
	for _, r := range res {
		if r.Type != "node" {
			continue
		}
		on := r.Status == "online"
		online[r.Node] = on
		if !on {
			p.complete = false
			p.offline = append(p.offline, r.Node)
		}
	}
	sort.Strings(p.offline)

	val := func(ext, key, name, unit, kind, raw string) {
		p.values = append(p.values, integrations.ExtValue{Node: ext, Key: key, Name: name, Unit: unit, Kind: kind, Raw: raw, At: now})
	}
	usage := func(ext string, r resource) {
		val(ext, "cpu_pct", "CPU", "%", "number", num(round1(r.CPU*100)))
		if v, ok := pct(r.Mem, r.MaxMem); ok {
			val(ext, "mem_pct", "Memory used", "%", "number", v)
		}
		if v, ok := pct(r.Disk, r.MaxDisk); ok {
			val(ext, "disk_pct", "Disk used", "%", "number", v)
		}
		val(ext, "uptime", "Uptime", "s", "number", num(r.Uptime))
	}

	for _, r := range res {
		switch r.Type {
		case "node":
			ext := NodeExt(r.Node)
			n := integrations.ExtNode{Ext: ext, Name: r.Node, Kind: "host", Address: ips[r.Node], Tags: []string{"proxmox"}}
			p.nodes = append(p.nodes, n)
			on := online[r.Node]
			p.up[ext] = on
			val(ext, "status", "Proxmox status", "", "text", r.Status)
			val(ext, "online", "Proxmox node online", "", "bool", strconv.FormatBool(on))
			if on {
				usage(ext, r)
			}
		case "qemu", "lxc":
			if (r.Template != 0 && !i.templates) || i.ignored(r) {
				continue
			}
			ext := GuestExt(r.Type, r.VMID)
			kind := "vm"
			if r.Type == "lxc" {
				kind = "lxc"
			}
			tags := append([]string{"proxmox"}, tagsOf(r.Tags)...)
			if r.Template != 0 {
				tags = append(tags, "template")
			}
			p.nodes = append(p.nodes, integrations.ExtNode{Ext: ext, Name: guestName(r), Kind: kind, Parent: NodeExt(r.Node),
				Tags: tags, NodeID: guestID(r, names, taken)})
			// A guest on a node that does not answer, or one Proxmox does
			// not know the state of, reports nothing: its items go stale
			// and it is not declared stopped.
			if !online[r.Node] || r.Status == "unknown" || r.Status == "" {
				continue
			}
			val(ext, "status", "Proxmox status", "", "text", r.Status)
			running := r.Status == "running"
			val(ext, "running", "Running", "", "bool", strconv.FormatBool(running))
			switch r.Status {
			case "running":
				p.up[ext] = true
			case "stopped":
				// A guest that does not start on boot is off on purpose.
				// With no onboot value known it is down, as before.
				if ob := onboot[ext]; ob.known && !ob.value {
					p.off[ext] = true
				} else {
					p.up[ext] = false
				}
			}
			if running {
				usage(ext, r)
			} else {
				val(ext, "uptime", "Uptime", "s", "number", "0")
			}
			lock := r.Lock
			if lock == "" {
				lock = "none"
			}
			val(ext, "lock", "Proxmox lock", "", "text", lock)
			if ob := onboot[ext]; ob.known {
				p.values = append(p.values, integrations.ExtValue{Node: ext, Key: KeyGuestDisks, Name: "Proxmox disks", Kind: "number",
					Raw: strconv.Itoa(len(ob.disks)), At: now, Attributes: guestDisksJSON(r.Type, r.Node, r.VMID, ob.disks, ob.hostpci)})
			}
			if r.HAState != "" {
				val(ext, "ha_state", "HA state", "", "text", r.HAState)
			}
		case "storage":
			if !i.storage || !online[r.Node] {
				continue
			}
			ext := NodeExt(r.Node)
			id := r.Storage
			if id == "" {
				id = strings.TrimPrefix(r.ID, "storage/"+r.Node+"/")
			}
			if v, ok := pct(r.Disk, r.MaxDisk); ok {
				val(ext, "storage/"+id+"/used_pct", "Storage "+id+" used", "%", "number", v)
			}
			val(ext, "storage/"+id+"/active", "Storage "+id+" active", "", "bool", strconv.FormatBool(r.Status == "available"))
		}
	}
	return p
}

// ignored reports whether ignore_guests names the guest: a pattern matches
// its name or its vmid, case-insensitively.
func (i *instance) ignored(r resource) bool {
	if len(i.ignore) == 0 {
		return false
	}
	name, vmid := strings.ToLower(guestName(r)), strconv.Itoa(r.VMID)
	for _, pat := range i.ignore {
		pat = strings.ToLower(strings.TrimSpace(pat))
		if ok, _ := path.Match(pat, vmid); ok {
			return true
		}
		if ok, _ := path.Match(pat, name); ok {
			return true
		}
	}
	return false
}

// refreshConfigs reads the config of every guest on an online PVE node,
// running or stopped, whose values are unknown or older than onbootEvery.
// The disk entries are kept for every guest; the onboot option is used only
// for a stopped guest, where it decides whether it is off on purpose or
// down. A failed read keeps the last values; with none known a stopped guest
// stays down and the failure is logged once.
func (i *instance) refreshConfigs(ctx context.Context, res []resource) {
	now := i.env.Clock.Now()
	online := map[string]bool{}
	for _, r := range res {
		if r.Type == "node" {
			online[r.Node] = r.Status == "online"
		}
	}
	seen := map[string]bool{}
	for _, r := range res {
		if (r.Type != "qemu" && r.Type != "lxc") || (r.Template != 0 && !i.templates) || i.ignored(r) {
			continue
		}
		ext := GuestExt(r.Type, r.VMID)
		seen[ext] = true
		if !online[r.Node] {
			continue
		}
		i.mu.Lock()
		e := i.onboot[ext]
		due := e.at.IsZero() || now.Sub(e.at) >= onbootEvery
		i.mu.Unlock()
		if !due {
			continue
		}
		gc, err := i.c.guestConfig(ctx, r.Node, r.Type, r.VMID)
		i.mu.Lock()
		e.at = now
		if err == nil {
			e.value, e.known = gc.Onboot, true
			e.disks, e.hostpci = gc.Disks, gc.HostPCI
			delete(i.warned, ext)
		} else if !e.known && !i.warned[ext] {
			i.warned[ext] = true
			if r.Status == "stopped" {
				i.env.Log.Warn("proxmox: guest config not read, a stopped guest counts as down until it is", "guest", ext, "err", err)
			} else {
				i.env.Log.Warn("proxmox: guest config not read; disks unknown", "guest", ext, "err", err)
			}
		}
		i.onboot[ext] = e
		i.mu.Unlock()
	}
	i.mu.Lock()
	for ext := range i.onboot {
		if !seen[ext] {
			delete(i.onboot, ext)
			delete(i.warned, ext)
		}
	}
	i.mu.Unlock()
}

func round1(v float64) float64 { return float64(int64(v*10+0.5)) / 10 }

// refreshStatus reads cluster/status when it is due: the node addresses and
// the quorum. A failure is not fatal; the poll goes on without them.
func (i *instance) refreshStatus(ctx context.Context) {
	now := i.env.Clock.Now()
	i.mu.Lock()
	due := i.statusAt.IsZero() || now.Sub(i.statusAt) >= statusEvery
	i.mu.Unlock()
	if !due {
		return
	}
	st, err := i.c.clusterStatus(ctx)
	i.mu.Lock()
	defer i.mu.Unlock()
	i.statusAt = now
	if err != nil {
		i.env.Log.Warn("proxmox: cluster status not read", "err", err)
		return
	}
	i.quorate = nil
	for _, e := range st {
		switch e.Type {
		case "node":
			if e.IP != "" {
				i.ips[e.Name] = e.IP
			}
		case "cluster":
			q := e.Quorate != 0
			i.quorate = &q
		}
	}
}

func (i *instance) Run(ctx context.Context, sink integrations.Sink) error {
	i.refreshStatus(ctx)
	res, err := i.c.resources(ctx)
	if err != nil {
		return fmt.Errorf("%s", explain(err))
	}
	i.refreshConfigs(ctx, res)
	now := i.env.Clock.Now()
	p := i.build(res, now)
	for _, n := range p.nodes {
		sink.Node(n)
	}
	i.mu.Lock()
	i.last = p.nodes
	q := i.quorate
	i.degraded, i.detail = false, ""
	if !p.complete {
		i.degraded = true
		i.detail = "node " + strings.Join(p.offline, ", ") + " offline: its guests are not checked for removal"
	}
	i.mu.Unlock()
	for _, v := range p.values {
		sink.Item(v)
	}
	if q != nil {
		for _, n := range p.nodes {
			if n.Kind == "host" {
				sink.Item(integrations.ExtValue{Node: n.Ext, Key: "quorate", Name: "Cluster quorum", Kind: "bool", Raw: strconv.FormatBool(*q), At: now})
			}
		}
	}
	exts := make([]string, 0, len(p.up))
	for e := range p.up {
		exts = append(exts, e)
	}
	sort.Strings(exts)
	for _, e := range exts {
		sink.Availability(e, p.up[e])
	}
	offs := make([]string, 0, len(p.off))
	for e := range p.off {
		offs = append(offs, e)
	}
	sort.Strings(offs)
	for _, e := range offs {
		sink.Off(e)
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
		res, err := i.c.resources(ctx)
		if err != nil {
			return integrations.Inventory{}, fmt.Errorf("%s", explain(err))
		}
		last = i.build(res, i.env.Clock.Now()).nodes
	}
	return integrations.Inventory{Nodes: last}, nil
}

func (i *instance) Health() integrations.InstanceHealth {
	i.mu.Lock()
	defer i.mu.Unlock()
	return integrations.InstanceHealth{Degraded: i.degraded, Detail: i.detail}
}

func (i *instance) Close(context.Context) error { return nil }
