package syncthing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/topo"
)

type instance struct {
	env      integrations.Env
	c        *client
	host     string
	hostNode string

	mu       sync.Mutex
	myID     string
	last     []integrations.ExtNode
	degraded bool
	detail   string
}

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:6]
}

func num(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func boolText(b bool) string { return strconv.FormatBool(b) }

// age is the seconds from t to now, never negative. ok is false for a time
// that never happened: Syncthing sends year 1 for it.
func age(t, now time.Time) (float64, bool) {
	if t.IsZero() || t.Year() <= 1 {
		return 0, false
	}
	return math.Max(0, math.Floor(now.Sub(t).Seconds())), true
}

// plan is what one poll declares.
type plan struct {
	node   integrations.ExtNode
	links  []integrations.ExtLink
	values []integrations.ExtValue
	up     bool
	// complete is false when a listing failed.
	complete bool
	issues   []string
}

// collect reads the daemon and builds the plan of one poll. An error means
// the daemon is not reachable or not answering as Syncthing.
func (i *instance) collect(ctx context.Context, now time.Time) (plan, error) {
	p := plan{complete: true}
	ok, err := i.c.health(ctx)
	if err != nil {
		return p, err
	}
	if !ok {
		return p, fmt.Errorf("the health endpoint did not report status OK")
	}
	st, err := i.c.status(ctx)
	if err != nil {
		return p, err
	}
	i.mu.Lock()
	i.myID = st.MyID
	i.mu.Unlock()
	ext := st.MyID
	p.up = true
	p.node = integrations.ExtNode{Ext: ext, Name: "Syncthing " + i.host, Kind: "service", Tags: []string{"syncthing"}}
	if i.hostNode != "" {
		p.links = append(p.links, integrations.ExtLink{From: ext, ToNode: i.hostNode, Type: topo.RunsOn})
	}
	val := func(key, name, unit, kind, raw string) {
		p.values = append(p.values, integrations.ExtValue{Node: ext, Key: key, Name: name, Unit: unit, Kind: kind, Raw: raw, At: now})
	}
	issue := func(what string, err error) { p.issues = append(p.issues, what+": "+err.Error()) }

	val("system/uptime", "Syncthing uptime", "s", "number", num(math.Floor(st.Uptime)))
	if v, err := i.c.version(ctx); err != nil {
		issue("version", err)
	} else {
		val("system/version", "Syncthing version", "", "text", v)
	}
	if n, err := i.c.errorCount(ctx); err != nil {
		issue("errors", err)
	} else {
		val("system/errors", "Syncthing errors", "", "number", strconv.Itoa(n))
	}

	folders, ferr := i.c.folders(ctx)
	devices, derr := i.c.devices(ctx)
	if ferr != nil {
		p.complete = false
		issue("folders", ferr)
	}
	if derr != nil {
		p.complete = false
		issue("devices", derr)
	}
	fstats, err := i.c.folderStats(ctx)
	if err != nil {
		issue("folder statistics", err)
	}
	for _, f := range folders {
		i.folder(ctx, f, fstats, now, val, issue)
	}
	if derr == nil {
		i.peers(ctx, st.MyID, devices, now, val, issue)
	}
	return p, nil
}

func (i *instance) folder(ctx context.Context, f folderCfg, stats map[string]folderStats, now time.Time,
	val func(key, name, unit, kind, raw string), issue func(string, error)) {
	if f.ID == "" {
		return
	}
	k := "folder/" + integrations.Slug(f.ID) + "/"
	label := f.Label
	if label == "" {
		label = f.ID
	}
	n := "Folder " + label + " "
	val(k+"paused", n+"paused", "", "bool", boolText(f.Paused))
	s, err := i.c.dbStatus(ctx, f.ID)
	if err != nil {
		issue("status of folder "+label, err)
	} else {
		state := s.State
		if state == "" && f.Paused {
			state = "paused"
		}
		errs := max(s.Errors, s.PullErrors)
		if n, err := i.c.folderErrorCount(ctx, f.ID); err != nil {
			issue("errors of folder "+label, err)
		} else {
			errs = max(errs, n)
		}
		val(k+"state", n+"state", "", "text", state)
		val(k+"error", n+"in error", "", "bool", boolText(state == "error" || errs > 0))
		val(k+"need_files", n+"files needed", "", "number", strconv.Itoa(s.NeedFiles))
		val(k+"need_bytes", n+"bytes needed", "B", "number", strconv.FormatInt(s.NeedBytes, 10))
		val(k+"errors", n+"errors", "", "number", strconv.Itoa(errs))
	}
	fs, ok := stats[f.ID]
	if !ok {
		return
	}
	// A value that never happened is not written, so its item goes stale
	// instead of reading as a huge age.
	if a, ok := age(fs.LastScan, now); ok {
		val(k+"last_scan_age", n+"seconds since the last scan", "s", "number", num(a))
	}
	if a, ok := age(fs.LastFile.At, now); ok {
		val(k+"last_file_age", n+"seconds since the last received file", "s", "number", num(a))
	}
}

func (i *instance) peers(ctx context.Context, self string, devices []deviceCfg, now time.Time,
	val func(key, name, unit, kind, raw string), issue func(string, error)) {
	conns, err := i.c.connections(ctx)
	if err != nil {
		issue("connections", err)
	}
	dstats, err := i.c.deviceStats(ctx)
	if err != nil {
		issue("device statistics", err)
	}
	names := map[string]int{}
	for _, d := range devices {
		if d.DeviceID != self {
			names[integrations.Slug(peerName(d))]++
		}
	}
	for _, d := range devices {
		if d.DeviceID == self || d.DeviceID == "" {
			continue
		}
		slug := integrations.Slug(peerName(d))
		if names[slug] > 1 {
			slug = integrations.Slug(peerName(d) + "-" + shortHash(d.DeviceID))
		}
		k := "peer/" + slug + "/"
		n := "Peer " + peerName(d) + " "
		val(k+"paused", n+"paused", "", "bool", boolText(d.Paused))
		connected, known := conns[d.DeviceID]
		if known {
			val(k+"connected", n+"connected", "", "bool", boolText(connected))
		}
		if a, ok := age(dstats[d.DeviceID].LastSeen, now); ok {
			val(k+"last_seen_age", n+"seconds since last seen", "s", "number", num(a))
		}
		// Completion of a device that is not connected is the last known
		// value and says nothing about now: it is not asked for, so the
		// item goes stale.
		if known && connected && !d.Paused {
			c, err := i.c.completion(ctx, d.DeviceID)
			if err != nil {
				issue("completion of peer "+peerName(d), err)
			} else {
				val(k+"completion", n+"completion", "%", "number", num(math.Round(c*10)/10))
			}
		}
	}
}

func peerName(d deviceCfg) string {
	if d.Name != "" {
		return d.Name
	}
	id := d.DeviceID
	if len(id) > 7 {
		id = id[:7]
	}
	return "device-" + strings.ToLower(id)
}

func (i *instance) Run(ctx context.Context, sink integrations.Sink) error {
	now := i.env.Clock.Now()
	p, err := i.collect(ctx, now)
	if err != nil {
		i.mu.Lock()
		id := i.myID
		i.mu.Unlock()
		if id != "" {
			// The daemon is known from an earlier poll and does not answer.
			sink.Availability(id, false)
		}
		return fmt.Errorf("%s", explain(i.host, err))
	}
	sink.Node(p.node)
	for _, l := range p.links {
		sink.Link(l)
	}
	i.mu.Lock()
	i.last = []integrations.ExtNode{p.node}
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
	sink.Availability(p.node.Ext, p.up)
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
			return integrations.Inventory{}, fmt.Errorf("%s", explain(i.host, err))
		}
		last = []integrations.ExtNode{p.node}
	}
	return integrations.Inventory{Nodes: last}, nil
}

func (i *instance) Health() integrations.InstanceHealth {
	i.mu.Lock()
	defer i.mu.Unlock()
	return integrations.InstanceHealth{Degraded: i.degraded, Detail: i.detail}
}

func (i *instance) Close(context.Context) error { return nil }
