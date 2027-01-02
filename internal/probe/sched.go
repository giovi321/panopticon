package probe

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"maps"
	"math/rand/v2"
	"net"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/state"
)

// Deps are what a Scheduler needs from outside. Only State and Now are
// required; the rest default to the real thing.
type Deps struct {
	State  *state.State
	Now    func() time.Time
	Dialer Dialer
	// TLSConfig is the base for HTTPS and TLS probes (root CAs for tests).
	TLSConfig *tls.Config
	// Jitter returns a duration in [0, max). Default: random.
	Jitter func(max time.Duration) time.Duration
	// After waits for d; default time.After.
	After func(d time.Duration) <-chan time.Time
	Log   *slog.Logger
	// Results gets every result; nil means no sink.
	Results ResultSink
}

// Beat is one result of one check, as Healthy reads it.
type Beat struct {
	Node, ID      string
	At            time.Time
	Result        Result
	Before, After string // thresholded state: "unknown", "up", "down"
}

// ResultSink receives every result from apply. Record must not block.
type ResultSink interface{ Record(Beat) }

// CheckStatus is one configured or map check as of the last tick.
type CheckStatus struct {
	Spec   Spec
	State  string // "unknown", "up", "down", "paused"
	Paused bool
}

type status int

const (
	unknown status = iota
	up
	down
)

func (st status) String() string {
	switch st {
	case up:
		return "up"
	case down:
		return "down"
	}
	return "unknown"
}

type probeState struct {
	spec     Spec
	next     time.Time
	state    status
	okRun    int
	failRun  int
	metaDone map[string]bool
}

// Scheduler runs the probes. Tick is not safe for concurrent use; Run calls
// it from one goroutine.
type Scheduler struct {
	// cfg is read by the goroutine that ticks only; SetConfig hands a new
	// one over through pending.
	cfg     config.Probes
	mu      sync.Mutex
	pending *config.Probes
	paused  map[string]bool // refs; replaced, never changed
	checks  []CheckStatus   // snapshot of the last tick
	d       Deps
	run     *runner

	probes map[string]*probeState // key node + "\x00" + id
	owned  map[string]bool        // nodes this scheduler set offline
	seeded bool
}

func New(cfg config.Probes, d Deps) *Scheduler {
	if d.Dialer == nil {
		d.Dialer = &net.Dialer{}
	}
	if d.Jitter == nil {
		d.Jitter = func(max time.Duration) time.Duration {
			if max <= 0 {
				return 0
			}
			return time.Duration(rand.Int64N(int64(max)))
		}
	}
	if d.After == nil {
		d.After = time.After
	}
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	return &Scheduler{
		cfg:    cfg,
		d:      d,
		run:    &runner{dialer: d.Dialer, tls: d.TLSConfig, now: d.Now},
		probes: map[string]*probeState{},
		owned:  map[string]bool{},
	}
}

// SetConfig makes cfg the config from the next tick on: new checks start, gone
// ones stop, a check that stays keeps its state. The concurrency is read once,
// at the start. Safe to call while Run is running.
func (s *Scheduler) SetConfig(cfg config.Probes) {
	s.mu.Lock()
	s.pending = &cfg
	s.mu.Unlock()
}

// adopt takes the config handed over by SetConfig.
func (s *Scheduler) adopt() {
	s.mu.Lock()
	p := s.pending
	s.pending = nil
	s.mu.Unlock()
	if p != nil {
		conc := s.cfg.Concurrency
		s.cfg = *p
		s.cfg.Concurrency = conc
	}
}

// SetPaused replaces the set of paused checks, keyed node/id. From the next
// tick a paused check does not run, holds no node offline and has no items.
// Safe to call while Run is running.
func (s *Scheduler) SetPaused(refs map[string]bool) {
	p := maps.Clone(refs)
	s.mu.Lock()
	s.paused = p
	s.mu.Unlock()
}

func (s *Scheduler) pausedRefs() map[string]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.paused
}

// Checks lists every configured and map check, paused ones included, sorted
// by node and id, as of the end of the last tick. Safe to call while Run is
// running.
func (s *Scheduler) Checks() []CheckStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.checks)
}

// snapshot publishes what Checks returns.
func (s *Scheduler) snapshot(specs []Spec) {
	paused := s.pausedRefs()
	out := make([]CheckStatus, 0, len(specs))
	for _, sp := range specs {
		c := CheckStatus{Spec: sp, State: unknown.String()}
		if paused[sp.Ref()] {
			c.State, c.Paused = "paused", true
		} else if ps, ok := s.probes[key(sp.Node, sp.ID)]; ok {
			c.State = ps.state.String()
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		return key(out[i].Spec.Node, out[i].Spec.ID) < key(out[j].Spec.Node, out[j].Spec.ID)
	})
	s.mu.Lock()
	s.checks = out
	s.mu.Unlock()
}

// dropPaused unschedules the paused checks and removes their items. A check
// that resumes later starts anew.
func (s *Scheduler) dropPaused(specs []Spec, paused map[string]bool) {
	for _, sp := range specs {
		if paused[sp.Ref()] {
			delete(s.probes, key(sp.Node, sp.ID))
			s.forgetCheck(sp.Node, sp.ID)
		}
	}
}

func key(node, id string) string { return node + "\x00" + id }

// specs resolves the explicit checks and, with from_map, one TCP check per
// addressed map node that has no explicit check and no probe:none tag.
func (s *Scheduler) specs() []Spec {
	var out []Spec
	explicit := map[string]bool{}
	for _, c := range s.cfg.Checks {
		explicit[c.Node] = true
		out = append(out, specOf(c))
	}
	if s.cfg.FromMap {
		d := s.cfg.Defaults
		for _, n := range s.d.State.Nodes() {
			addr := strings.TrimSpace(n.Address)
			if addr == "" || explicit[n.ID] || hasTag(n.Tags, "probe:none") {
				continue
			}
			target := addr
			if _, _, err := net.SplitHostPort(addr); err != nil {
				target = net.JoinHostPort(strings.Trim(addr, "[]"), strconv.Itoa(s.cfg.FromMapPort))
			}
			out = append(out, Spec{
				ID: "tcp" + portOf(target), Node: n.ID, Type: typeTCP, Target: target,
				Interval: d.Interval.Duration, Timeout: d.Timeout.Duration,
				DownAfter: d.DownAfter, BackAfter: d.BackAfter, Affects: true, FromMap: true,
			})
		}
	}
	return out
}

// specOf resolves an explicit check.
func specOf(c config.ProbeCheck) Spec {
	sp := Spec{
		ID: c.ID, Node: c.Node, Type: checkType(c.Type), Target: c.Target,
		Interval: c.Interval.Duration, Timeout: c.Timeout.Duration,
		DownAfter: c.DownAfter, BackAfter: c.BackAfter,
		ExpectStatus: c.ExpectStatus, Keyword: c.Keyword, Insecure: c.Insecure,
		Record: c.Record, Resolver: c.Resolver, Expect: c.Expect,
		JSONPath: c.JSONPath, JSONExpect: c.JSONExpect, ExpectFailure: c.ExpectFailure,
		Affects: c.Type == "tcp" && !c.ExpectFailure,
	}
	if c.AffectsNode != nil {
		sp.Affects = *c.AffectsNode
	}
	return sp
}

func portOf(hostport string) string {
	_, p, _ := net.SplitHostPort(hostport)
	return p
}

func hasTag(tags []string, t string) bool {
	for _, x := range tags {
		if x == t {
			return true
		}
	}
	return false
}

// reconcile brings the set of scheduled probes in line with the config, the
// map and the pauses. A new probe gets a random first due time within its
// interval. It returns every check, the paused ones included.
func (s *Scheduler) reconcile(now time.Time) []Spec {
	want := map[string]bool{}
	specs := s.specs()
	paused := s.pausedRefs()
	s.dropPaused(specs, paused)
	for _, sp := range specs {
		if paused[sp.Ref()] {
			continue
		}
		k := key(sp.Node, sp.ID)
		want[k] = true
		ps, ok := s.probes[k]
		if !ok {
			s.probes[k] = &probeState{spec: sp, next: now.Add(s.d.Jitter(sp.Interval)), metaDone: map[string]bool{}}
			continue
		}
		// With ExpectFailure up means the opposite, so turning it starts anew.
		if ps.spec.Target != sp.Target || ps.spec.Type != sp.Type || ps.spec.ExpectFailure != sp.ExpectFailure {
			ps.okRun, ps.failRun, ps.state = 0, 0, unknown
		}
		ps.spec = sp
	}
	for k := range s.probes {
		if !want[k] {
			delete(s.probes, k)
		}
	}
	return specs
}

// seed marks nodes that are offline with a probe item saying false as ours, so
// a restart does not leave a node offline for good.
func (s *Scheduler) seed() {
	s.seeded = true
	for _, n := range s.d.State.Nodes() {
		if n.Availability != "offline" {
			continue
		}
		for _, it := range s.d.State.Items(n.ID) {
			if it.Source == state.SourceProbe && strings.HasPrefix(it.Key, "probe/") && strings.HasSuffix(it.Key, "/up") && it.Value == "false" {
				s.owned[n.ID] = true
			}
		}
	}
}

// Tick runs every probe that is due, with at most Concurrency at a time,
// applies the results and updates node availability.
func (s *Scheduler) Tick(ctx context.Context) {
	s.adopt()
	now := s.d.Now()
	if !s.seeded {
		s.seed()
	}
	specs := s.reconcile(now)

	var due []*probeState
	for _, ps := range s.probes {
		if now.Before(ps.next) {
			continue
		}
		if _, ok := s.d.State.Node(ps.spec.Node); !ok {
			ps.next = now.Add(ps.spec.Interval)
			continue
		}
		due = append(due, ps)
	}
	sort.Slice(due, func(i, j int) bool {
		return key(due[i].spec.Node, due[i].spec.ID) < key(due[j].spec.Node, due[j].spec.ID)
	})

	results := make([]Result, len(due))
	sem := make(chan struct{}, s.cfg.Concurrency)
	var wg sync.WaitGroup
	for i, ps := range due {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			if ctx.Err() != nil {
				return
			}
			results[i] = s.run.run(ctx, ps.spec)
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return
	}
	at := s.d.Now()
	// A check paused while it ran: its result is dropped.
	paused := s.pausedRefs()
	s.dropPaused(specs, paused)
	for i, ps := range due {
		if paused[ps.spec.Ref()] {
			continue
		}
		s.apply(ps, Healthy(results[i], ps.spec.ExpectFailure), at)
		ps.next = at.Add(ps.spec.Interval + s.d.Jitter(ps.spec.Interval/10))
	}
	s.updateNodes(at)
	s.snapshot(specs)
}

func (s *Scheduler) meta(ps *probeState, key, name, unit string, kind state.Kind) {
	if ps.metaDone[key] {
		return
	}
	ps.metaDone[key] = true
	s.d.State.SetItemMeta(ps.spec.Node, key, state.SourceProbe, state.Meta{Name: name, Unit: unit, Kind: kind})
}

func (s *Scheduler) put(ps *probeState, suffix, name, unit string, kind state.Kind, raw string, at time.Time) {
	k := "probe/" + ps.spec.ID + "/" + suffix
	s.meta(ps, k, name, unit, kind)
	s.d.State.Observe(state.Observation{Node: ps.spec.Node, Key: k, Source: state.SourceProbe, Raw: raw, Kind: kind, At: at})
}

// apply feeds one result through the thresholds and publishes the items. The
// up item shows the thresholded state, so a single lost packet does not flip
// it; it is not published before the state is known.
func (s *Scheduler) apply(ps *probeState, r Result, at time.Time) {
	prev := ps.state
	if r.OK {
		ps.okRun++
		ps.failRun = 0
		if ps.state == unknown || (ps.state == down && ps.okRun >= ps.spec.BackAfter) {
			ps.state = up
		}
	} else {
		ps.failRun++
		ps.okRun = 0
		if ps.state != down && ps.failRun >= ps.spec.DownAfter {
			ps.state = down
		}
	}
	if ps.state != prev {
		msg := "up"
		if ps.state == down {
			msg = "down: " + r.Err
		}
		s.d.Log.Info("probe state", "node", ps.spec.Node, "probe", ps.spec.ID, "state", msg)
	}
	if s.d.Results != nil {
		s.d.Results.Record(Beat{Node: ps.spec.Node, ID: ps.spec.ID, At: at, Result: r, Before: prev.String(), After: ps.state.String()})
	}
	name := ps.spec.ID
	if ps.state != unknown {
		s.put(ps, "up", name+" up", "", state.KindBool, strconv.FormatBool(ps.state == up), at)
	}
	if r.OK {
		ms := float64(r.Latency.Microseconds()) / 1000
		s.put(ps, "latency_ms", name+" latency", "ms", state.KindNumber, strconv.FormatFloat(ms, 'f', 1, 64), at)
	}
	// A reading that stops being a number is removed rather than kept at its
	// last number. A run that reached nothing keeps it: the up item carries
	// that outage.
	switch {
	case r.CertDays != nil:
		s.put(ps, "cert_days", name+" certificate days left", "d", state.KindNumber, strconv.FormatFloat(*r.CertDays, 'f', 1, 64), at)
	case ps.spec.Type == typeTLS && answered(r):
		s.d.State.ForgetItem(ps.spec.Node, "probe/"+ps.spec.ID+"/cert_days")
	}
	switch {
	case r.JSONValue != nil:
		s.put(ps, "json_value", name+" JSON value", "", state.KindNumber, strconv.FormatFloat(*r.JSONValue, 'f', -1, 64), at)
	case r.jsonRead:
		s.d.State.ForgetItem(ps.spec.Node, "probe/"+ps.spec.ID+"/json_value")
	}
}

// answered reports whether the target replied, before Healthy turned the
// result round for expect_failure.
func answered(r Result) bool {
	if r.Raw != nil {
		r = *r.Raw
	}
	return r.Class == Answered
}

type verdict int

const (
	none verdict = iota
	online
	offline
)

// nodeVerdicts reads the probes that decide availability: a node is online
// when one of them is up, offline when none is up and at least one is down.
func (s *Scheduler) nodeVerdicts() map[string]verdict {
	v := map[string]verdict{}
	for _, ps := range s.probes {
		if !ps.spec.Affects || ps.state == unknown {
			continue
		}
		n := ps.spec.Node
		switch {
		case ps.state == up:
			v[n] = online
		case v[n] == none:
			v[n] = offline
		}
	}
	return v
}

// groupVerdicts applies the groups: a group node is offline when at least
// MinDown member nodes have an offline verdict.
func (s *Scheduler) groupVerdicts(direct map[string]verdict, at time.Time) map[string]verdict {
	out := map[string]verdict{}
	for _, g := range s.cfg.Groups {
		members := g.Members
		if len(members) == 0 {
			for _, n := range s.d.State.Nodes() {
				if hasTag(n.Tags, "group:"+g.Node) {
					members = append(members, n.ID)
				}
			}
		}
		var downN, known int
		for _, m := range members {
			switch direct[m] {
			case offline:
				downN++
				known++
			case online:
				known++
			}
		}
		if _, ok := s.d.State.Node(g.Node); !ok {
			continue
		}
		var gv verdict
		switch {
		case downN >= g.MinDown:
			gv = offline
		case known > 0:
			gv = online
		}
		out[g.Node] = gv
		if gv != none {
			s.putGroup(g.Node, gv == online, downN, at)
		}
	}
	return out
}

func (s *Scheduler) putGroup(node string, isUp bool, downN int, at time.Time) {
	for _, it := range []struct {
		key, name, unit string
		kind            state.Kind
		raw             string
	}{
		{"probe/group/up", "group up", "", state.KindBool, strconv.FormatBool(isUp)},
		{"probe/group/down_members", "group members down", "", state.KindNumber, strconv.Itoa(downN)},
	} {
		s.d.State.SetItemMeta(node, it.key, state.SourceProbe, state.Meta{Name: it.name, Unit: it.unit, Kind: it.kind})
		s.d.State.Observe(state.Observation{Node: node, Key: it.key, Source: state.SourceProbe, Raw: it.raw, Kind: it.kind, At: at})
	}
}

// updateNodes writes node availability. Offline is asserted on every tick
// while the verdict holds. Online is written only for a node this scheduler
// set offline, so a host that another source reports offline is left alone.
// A node with an online verdict gets a heartbeat, which keeps it "up" for the
// availability rule when it has no probe item of its own (a group node).
func (s *Scheduler) updateNodes(at time.Time) {
	direct := s.nodeVerdicts()
	group := s.groupVerdicts(direct, at)
	final := map[string]verdict{}
	for n, v := range direct {
		final[n] = v
	}
	for n, gv := range group {
		switch {
		case gv == offline || final[n] == offline:
			final[n] = offline
		case gv == online || final[n] == online:
			final[n] = online
		}
	}
	ids := make([]string, 0, len(final))
	for n := range final {
		ids = append(ids, n)
	}
	sort.Strings(ids)
	for _, n := range ids {
		switch final[n] {
		case offline:
			if !s.owned[n] {
				s.d.Log.Warn("node offline by probe", "node", n)
			}
			s.d.State.SetAvailability(n, state.SourceProbe, false)
			s.owned[n] = true
		case online:
			if s.owned[n] {
				s.d.State.SetAvailability(n, state.SourceProbe, true)
				s.owned[n] = false
				s.d.Log.Info("node back online by probe", "node", n)
			}
			s.d.State.Heartbeat(n, at)
		}
	}
	s.releaseUncovered()
}

// covered reports whether a check that decides about the node, or a group
// for it, is configured.
func (s *Scheduler) covered(node string) bool {
	for _, ps := range s.probes {
		if ps.spec.Node == node && ps.spec.Affects {
			return true
		}
	}
	for _, g := range s.cfg.Groups {
		if g.Node == node {
			return true
		}
	}
	return false
}

// releaseUncovered sets a node back online when this scheduler holds it
// offline and no check or group decides about it any more (the one that did
// was removed), and drops the items of removed checks that still say down.
func (s *Scheduler) releaseUncovered() {
	nodes := make([]string, 0, len(s.owned))
	for n, owned := range s.owned {
		if owned {
			nodes = append(nodes, n)
		}
	}
	sort.Strings(nodes)
	for _, n := range nodes {
		if s.covered(n) {
			continue
		}
		s.d.State.SetAvailability(n, state.SourceProbe, true)
		s.owned[n] = false
		s.d.Log.Info("node back online by probe: no check decides about it any more", "node", n)
		s.dropStaleItems(n)
	}
}

// dropStaleItems removes the probe items of checks (and of a group) that are
// no longer configured for the node and say down.
func (s *Scheduler) dropStaleItems(node string) {
	for _, it := range s.d.State.Items(node) {
		if it.Source != state.SourceProbe || !strings.HasPrefix(it.Key, "probe/") || !strings.HasSuffix(it.Key, "/up") || it.Value != "false" {
			continue
		}
		id := strings.TrimSuffix(strings.TrimPrefix(it.Key, "probe/"), "/up")
		if _, scheduled := s.probes[key(node, id)]; scheduled {
			continue
		}
		s.forgetCheck(node, id)
	}
}

// forgetCheck removes every item of the check, whatever its value.
func (s *Scheduler) forgetCheck(node, id string) {
	prefix := "probe/" + id + "/"
	for _, it := range s.d.State.Items(node) {
		if it.Source == state.SourceProbe && strings.HasPrefix(it.Key, prefix) {
			s.d.State.ForgetItem(node, it.Key)
		}
	}
}

// Run ticks until ctx ends, sleeping until the next probe is due (at most 5 s,
// so map and config changes are picked up).
func (s *Scheduler) Run(ctx context.Context) {
	s.adopt()
	s.d.Log.Info("probes started", "from_map", s.cfg.FromMap, "checks", len(s.cfg.Checks), "groups", len(s.cfg.Groups))
	for {
		s.Tick(ctx)
		if ctx.Err() != nil {
			return
		}
		wait := 5 * time.Second
		now := s.d.Now()
		for _, ps := range s.probes {
			if d := ps.next.Sub(now); d < wait {
				wait = d
			}
		}
		if wait < 200*time.Millisecond {
			wait = 200 * time.Millisecond
		}
		select {
		case <-ctx.Done():
			return
		case <-s.d.After(wait):
		}
	}
}

// String lists the scheduled probes, for tests and logs.
func (s *Scheduler) String() string {
	var out []string
	for _, ps := range s.probes {
		out = append(out, fmt.Sprintf("%s/%s", ps.spec.Node, ps.spec.ID))
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}
