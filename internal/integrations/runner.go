package integrations

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

// Health is an instance's health as the API serves it.
type Health struct {
	Status string `json:"status"`
	// Detail says what is wrong, or what a degraded instance missed.
	Detail      string    `json:"detail,omitempty"`
	LastOKAt    time.Time `json:"lastOkAt,omitzero"`
	LastError   string    `json:"lastError,omitempty"`
	LastErrorAt time.Time `json:"lastErrorAt,omitzero"`
	// LastMessageAt is when a listening instance (an MQTT broker) last
	// received a message.
	LastMessageAt time.Time `json:"lastMessageAt,omitzero"`
	// LastRunMs is the duration of the last poll.
	LastRunMs int64 `json:"lastRunMs"`
	// Nodes counts the objects bound to nodes, Proposed those waiting in
	// the inbox, Items the items the instance writes.
	Nodes    int `json:"nodes"`
	Proposed int `json:"proposed"`
	Items    int `json:"items"`
	// Errors are the newest errors held in memory, newest first; only in
	// the single-instance answer.
	Errors []ErrorEntry `json:"errors,omitempty"`
}

// ErrorEntry is one error of an instance.
type ErrorEntry struct {
	At    time.Time `json:"at"`
	Error string    `json:"error"`
}

// runner supervises one instance.
type runner struct {
	m     *Manager
	typ   Type
	known bool
	sink  *coreSink

	mu       sync.Mutex
	rec      Record
	inst     Instance
	cancel   context.CancelFunc
	done     chan struct{}
	started  time.Time
	setupErr string
	running  bool // a push instance's Run is executing
	upInRun  bool // the current push Run has been connected
	downAt   time.Time
	failed   bool // the last poll failed
	health   Health
	errors   []ErrorEntry
	okSaved  time.Time
	secrets  map[string]string
	failNode string // node the failing flag was last written on
}

func (r *runner) interval() time.Duration {
	iv := r.rec.Config.Duration(FieldInterval, r.typ.Manifest().Interval)
	if iv < 10*time.Second {
		iv = time.Minute
	}
	return iv
}

// start sets the instance up and starts its supervisor. A setup failure (a
// missing secret, a refused config) leaves it in error with the reason.
func (r *runner) start(ctx context.Context) {
	r.startLocked(ctx)
	// A setup failure is a failing instance too: write the flag now, as no
	// poll will.
	r.writeHealthItems()
}

func (r *runner) startLocked(ctx context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.started = r.m.clock.Now()
	r.setupErr, r.failed, r.downAt, r.running = "", false, time.Time{}, false
	if !r.rec.Enabled {
		r.clearFailing(r.rec.Config, r.rec.ID, r.rec.Name)
		return
	}
	if !r.known {
		r.setupErr = fmt.Sprintf("type %q is not built into this Panopticon", r.rec.Type)
		return
	}
	cfg, err := r.m.checkConfig(r.typ, r.rec.Config)
	if err != nil {
		r.setupFailLocked(err)
		return
	}
	env, err := r.m.env(r.rec.ID, ItemKeyPrefix(r.typ.Manifest().KeyPrefix, r.rec), FullSchema(r.typ), cfg, r.rec.SecretHosts)
	if err != nil {
		r.setupFailLocked(err)
		return
	}
	env.Name = r.rec.Name
	r.secrets = env.Secrets
	inst, err := r.typ.New(cfg, env)
	if err != nil {
		r.setupFailLocked(err)
		return
	}
	r.sink.mu.Lock()
	r.sink.autoAdd = cfg.String(FieldAutoAdd) == "all"
	r.sink.merge = cfg.String(FieldMerge) == "auto"
	r.sink.name = r.rec.Name
	r.sink.mu.Unlock()
	r.inst = inst
	cctx, cancel := context.WithCancel(ctx)
	r.cancel = cancel
	r.done = make(chan struct{})
	go r.supervise(cctx, inst, r.done)
}

func (r *runner) setupFailLocked(err error) {
	msg := redact(err.Error(), r.secrets)
	r.setupErr = msg
	r.recordErrorLocked(msg)
}

// stop stops the supervisor and closes the instance.
func (r *runner) stop() {
	r.mu.Lock()
	cancel, done, inst := r.cancel, r.done, r.inst
	r.cancel, r.done, r.inst = nil, nil, nil
	r.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	<-done
	cctx, ccancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer ccancel()
	if err := inst.Close(cctx); err != nil {
		r.m.log.Warn("close integration", "id", r.rec.ID, "err", err)
	}
}

// call runs inst.Run and turns a panic into an error.
func (r *runner) call(ctx context.Context, inst Instance) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("integration panicked: %v", p)
		}
	}()
	return inst.Run(ctx, r.sink)
}

func (r *runner) supervise(ctx context.Context, inst Instance, done chan struct{}) {
	defer close(done)
	mode := r.typ.Manifest().Mode
	backoff := time.Duration(0)
	for {
		var wait time.Duration
		if mode == ModePoll {
			iv := r.interval()
			start := r.m.clock.Now()
			rctx, cancel := context.WithTimeout(ctx, min(iv, 2*time.Minute))
			r.sink.NewRun()
			err := r.call(rctx, inst)
			cancel()
			if ctx.Err() != nil {
				return
			}
			r.pollDone(start, err)
			if err != nil {
				backoff = nextBackoff(backoff)
				wait = backoff
			} else {
				backoff = 0
				wait = iv + r.m.jitter(iv)
			}
		} else {
			r.setRunning(true)
			stopSample := r.sampleWhileRunning(ctx, inst)
			err := r.call(ctx, inst)
			stopSample()
			r.setRunning(false)
			if ctx.Err() != nil {
				return
			}
			if err == nil {
				err = fmt.Errorf("connection ended")
			}
			r.pushDown(err)
			backoff = nextBackoff(backoff)
			wait = backoff
		}
		r.m.notify()
		select {
		case <-ctx.Done():
			return
		case <-r.m.clock.After(wait):
		}
	}
}

func nextBackoff(cur time.Duration) time.Duration {
	if cur < backoffMin {
		return backoffMin
	}
	return min(cur*2, backoffMax)
}

// sampleWhileRunning samples a push instance's connection every
// healthEvery while Run executes, so the health does not depend on someone
// asking.
func (r *runner) sampleWhileRunning(ctx context.Context, inst Instance) func() {
	sctx, cancel := context.WithCancel(ctx)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			r.sample(inst)
			select {
			case <-sctx.Done():
				return
			case <-r.m.clock.After(healthEvery):
			}
		}
	}()
	return func() {
		cancel()
		<-stopped
	}
}

// sample reads a push instance's connection state.
func (r *runner) sample(inst Instance) {
	h := inst.Health()
	now := r.m.clock.Now()
	r.mu.Lock()
	changed := false
	if h.Connected {
		if !r.downAt.IsZero() || r.health.LastOKAt.IsZero() || now.Sub(r.health.LastOKAt) >= healthEvery {
			changed = true
		}
		r.downAt = time.Time{}
		r.health.LastOKAt = now
		r.upInRun = true
	} else if r.downAt.IsZero() && r.upInRun {
		// A connection that has not come up yet is starting, not down.
		r.downAt, changed = now, true
	}
	r.saveOKLocked(now)
	r.mu.Unlock()
	r.writeHealthItems()
	if changed {
		r.m.notify()
	}
}

func (r *runner) setRunning(on bool) {
	r.mu.Lock()
	r.running = on
	if on {
		r.upInRun = false
	}
	r.mu.Unlock()
}

func (r *runner) pushDown(err error) {
	now := r.m.clock.Now()
	r.mu.Lock()
	if r.downAt.IsZero() {
		r.downAt = now
	}
	r.recordErrorLocked(redact(err.Error(), r.secrets))
	r.mu.Unlock()
	r.writeHealthItems()
}

func (r *runner) pollDone(start time.Time, err error) {
	now := r.m.clock.Now()
	r.mu.Lock()
	r.health.LastRunMs = now.Sub(start).Milliseconds()
	if err != nil {
		r.failed = true
		r.recordErrorLocked(redact(err.Error(), r.secrets))
	} else {
		r.failed = false
		r.health.LastOKAt = now
		r.saveOKLocked(now)
	}
	r.mu.Unlock()
	r.writeHealthItems()
}

// recordErrorLocked keeps the error in memory and in the store.
func (r *runner) recordErrorLocked(msg string) {
	now := r.m.clock.Now()
	r.health.LastError, r.health.LastErrorAt = msg, now
	r.errors = append([]ErrorEntry{{At: now, Error: msg}}, r.errors...)
	if len(r.errors) > maxErrors {
		r.errors = r.errors[:maxErrors]
	}
	if err := r.m.repo.SetIntegrationHealth(r.rec.ID, r.health.LastOKAt, msg, now); err != nil {
		r.m.log.Error("save integration health", "id", r.rec.ID, "err", err)
	}
	r.m.log.Warn("integration error", "id", r.rec.ID, "err", msg)
}

// saveOKLocked writes the last success at most once a minute.
func (r *runner) saveOKLocked(now time.Time) {
	if now.Sub(r.okSaved) < okWriteEvery {
		return
	}
	r.okSaved = now
	if err := r.m.repo.SetIntegrationHealth(r.rec.ID, r.health.LastOKAt, r.health.LastError, r.health.LastErrorAt); err != nil {
		r.m.log.Error("save integration health", "id", r.rec.ID, "err", err)
	}
}

// status computes the health now.
func (r *runner) status() Health {
	now := r.m.clock.Now()
	r.mu.Lock()
	h := r.health
	h.Errors = append([]ErrorEntry(nil), r.errors...)
	inst := r.inst
	running, downAt, failed, setupErr, started := r.running, r.downAt, r.failed, r.setupErr, r.started
	rec := r.rec
	r.mu.Unlock()
	var note string
	h.Nodes, h.Proposed, note = r.sink.counts()
	h.Items = r.items()
	switch {
	case !rec.Enabled:
		h.Status = StatusDisabled
	case setupErr != "":
		h.Status, h.Detail = StatusError, setupErr
	case r.typ.Manifest().Mode == ModePoll:
		iv := r.interval()
		last := h.LastOKAt
		if last.Before(started) {
			last = started
		}
		switch {
		case h.LastOKAt.IsZero() && now.Sub(started) < 3*iv:
			h.Status = StatusStarting
			if failed {
				h.Status, h.Detail = StatusDegraded, "first poll failed, retrying"
			}
		case now.Sub(last) >= 3*iv:
			h.Status, h.Detail = StatusError, "no successful poll in "+Ago(now.Sub(last))
		case failed:
			h.Status, h.Detail = StatusDegraded, "last poll failed, retrying"
		default:
			h.Status = StatusOK
		}
	default:
		switch {
		case running && downAt.IsZero() && !h.LastOKAt.IsZero():
			h.Status = StatusOK
		case downAt.IsZero():
			h.Status = StatusStarting
		case now.Sub(downAt) >= pushGrace:
			h.Status, h.Detail = StatusError, "disconnected for "+Ago(now.Sub(downAt))
		default:
			h.Status, h.Detail = StatusDegraded, "reconnecting"
		}
	}
	if inst != nil && rec.Enabled && setupErr == "" {
		ih := inst.Health()
		if !ih.LastMessageAt.IsZero() {
			h.LastMessageAt = ih.LastMessageAt
		}
		if ih.LastError != "" && ih.LastErrorAt.After(h.LastErrorAt) {
			h.LastError, h.LastErrorAt = redact(ih.LastError, r.secretsCopy()), ih.LastErrorAt
		}
		switch {
		case h.Status == StatusOK && ih.Degraded:
			h.Status, h.Detail = StatusDegraded, ih.Detail
		case !ih.Connected && ih.Degraded && ih.Detail != "" && h.Status != StatusOK:
			// A listener whose broker is gone says so, whatever state the
			// connection logic is in.
			h.Detail = ih.Detail
			if h.Status == StatusStarting {
				h.Status = StatusDegraded
			}
		case h.Status == StatusStarting && !ih.Connected && ih.LastError != "":
			// A connection that keeps failing before it was ever up says
			// why instead of starting forever.
			h.Status, h.Detail = StatusError, redact(ih.LastError, r.secretsCopy())
			if now.Sub(started) < pushGrace {
				h.Status = StatusDegraded
			}
		}
	}
	if h.Status == StatusOK && note != "" {
		h.Detail = note
	}
	return h
}

func (r *runner) secretsCopy() map[string]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.secrets
}

// items counts the items the instance writes.
func (r *runner) items() int {
	src := state.SourceIntegrationPrefix + r.rec.ID
	n := 0
	for _, it := range r.m.st.Items("") {
		if it.Source == src && it.Key != FailingKey(r.rec.ID) {
			n++
		}
	}
	return n
}

// writeHealthItems writes integration/<id>/up and last_success_age on the
// attached node, when there is one, and integration/<id>/failing on the
// node the "Integration failing" rule raises on: the attached node, else the
// instance's own node integration.<id>.
func (r *runner) writeHealthItems() {
	r.mu.Lock()
	attach := r.rec.Config.String(FieldAttachNode)
	id := r.rec.ID
	name := r.rec.Name
	r.mu.Unlock()
	h := r.status()
	now := r.m.clock.Now()
	src := state.SourceIntegrationPrefix + id
	base := "integration/" + id + "/"
	if attach != "" {
		if _, ok := r.m.st.Node(attach); !ok {
			attach = ""
		}
	}
	if attach != "" {
		up := "false"
		if h.Status == StatusOK || h.Status == StatusDegraded {
			up = "true"
		}
		r.m.st.SetItemMeta(attach, base+"up", src, state.Meta{Name: "Integration " + id + " up", Kind: state.KindBool})
		r.m.st.Observe(state.Observation{Node: attach, Key: base + "up", Source: src, Raw: up, Kind: state.KindBool, At: now})
		if !h.LastOKAt.IsZero() {
			age := now.Sub(h.LastOKAt).Seconds()
			r.m.st.SetItemMeta(attach, base+"last_success_age", src, state.Meta{Name: "Integration " + id + " last success", Unit: "s", Kind: state.KindNumber})
			r.m.st.Observe(state.Observation{Node: attach, Key: base + "last_success_age", Source: src,
				Raw: strconv.FormatFloat(age, 'f', 0, 64), Kind: state.KindNumber, At: now})
		}
	}
	r.writeFailing(attach, id, name, h.Status == StatusError, now)
}

// FailingKey is the item key of an instance's failing flag.
func FailingKey(id string) string { return "integration/" + id + "/failing" }

// InstanceNode is the id of an instance's own node.
func InstanceNode(id string) string { return "integration." + id }

// ensureInstanceNode creates the instance's own node and names it
// "Integration <name>", or "Integration <id>" when the name is empty. The
// failing flag and the fallback sink share it so they never rename the node.
func ensureInstanceNode(st *state.State, node, id, name, src string) {
	st.EnsureNode(node, "service", src)
	if name == "" {
		name = id
	}
	st.SetNodeInfo(node, "Integration "+name, "", src)
}

// writeFailing writes the failing flag (true when the instance is in error) on node, or on the instance's own node when node is empty. A flag
// left on the other node by an earlier choice is set to false.
func (r *runner) writeFailing(node, id, name string, failing bool, now time.Time) {
	src := state.SourceIntegrationPrefix + id
	if node == "" {
		node = InstanceNode(id)
		ensureInstanceNode(r.m.st, node, id, name, src)
	}
	r.mu.Lock()
	prev := r.failNode
	r.failNode = node
	r.mu.Unlock()
	if prev != "" && prev != node {
		r.observeFailing(prev, id, src, false, now)
	}
	r.observeFailing(node, id, src, failing, now)
}

func (r *runner) observeFailing(node, id, src string, failing bool, now time.Time) {
	raw := "false"
	if failing {
		raw = "true"
	}
	key := FailingKey(id)
	r.m.st.SetItemMeta(node, key, src, state.Meta{Name: "Integration " + id + " failing", Kind: state.KindBool})
	r.m.st.Observe(state.Observation{Node: node, Key: key, Source: src, Raw: raw, Kind: state.KindBool, At: now})
}

// clearFailing sets the failing flag to false once the instance stops or is
// switched off, so an open issue closes. It takes the record's values, not
// the runner's lock, so start can call it.
func (r *runner) clearFailing(cfg Config, id, name string) {
	node := cfg.String(FieldAttachNode)
	if _, ok := r.m.st.Node(node); node == "" || !ok {
		node = InstanceNode(id)
		if _, ok := r.m.st.Node(node); !ok {
			return
		}
	}
	r.observeFailing(node, id, state.SourceIntegrationPrefix+id, false, r.m.clock.Now())
}

// Ago writes a duration the trail-sign way: "45 s", "12 min", "2 h 15 min",
// "3 d".
func Ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 24*time.Hour:
		h := int(d.Hours())
		m := int(d.Minutes()) - h*60
		if m == 0 {
			return fmt.Sprintf("%d h", h)
		}
		return fmt.Sprintf("%d h %d min", h, m)
	}
	return fmt.Sprintf("%d d", int(d.Hours()/24))
}
