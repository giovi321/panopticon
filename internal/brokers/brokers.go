// Package brokers owns the live MQTT broker connections: one per enabled
// instance of the mqtt integration type. Consumers name a broker by
// instance id, empty meaning the default broker, and resolve it at every
// use, so a reconnect or a connection replaced by a save is picked up
// without restarting them. Watches are kept per broker id, not per
// connection: a new connection gets them on connect, and a watch made
// before its broker exists attaches when the broker appears.
package brokers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/giovi321/panopticon/internal/ingest"
	"github.com/giovi321/panopticon/internal/integrations"
)

// ErrNoBroker is wrapped by every error about a broker that cannot be used:
// it does not exist, it is disabled, or none is set up.
var ErrNoBroker = errors.New("no MQTT broker")

// Instance is one configured mqtt instance, enabled or not.
type Instance struct {
	ID        string
	Name      string
	Enabled   bool
	CreatedAt time.Time
	// Broker is the address, for the overview.
	Broker    string
	Agents    bool
	BaseTopic string
}

// AgentHandler builds the agent ingest of one broker: the topics to
// subscribe and the handler of their messages. It is called on every new
// connection of a broker with agents on.
type AgentHandler func(id string, c integrations.BrokerConfig) (topics []string, handle func(topic string, payload []byte, retained bool))

// Options configure a Manager.
type Options struct {
	Log *slog.Logger
	// Instances lists the configured mqtt instances, enabled or not.
	Instances func() []Instance
	// Default is the mqtt.default_broker setting; "" or a missing id means
	// the earliest-created instance.
	Default func() string
	// Agents, when set, serves the agent topics of brokers with agents on.
	Agents AgentHandler
	// RetryInterval is the pause between connect attempts, and between
	// attempts to subscribe a watch the broker did not grant; zero means
	// the connection's default for connects and 30 seconds for watches.
	// Tests set it short.
	RetryInterval time.Duration
	// SubscribeTimeout bounds the wait for a subscription's
	// acknowledgement; zero means the connection's default. Tests set it
	// short.
	SubscribeTimeout time.Duration
}

// Manager owns the connections.
type Manager struct {
	log        *slog.Logger
	instances  func() []Instance
	def        func() string
	agents     AgentHandler
	retry      time.Duration
	subTimeout time.Duration

	mu      sync.Mutex
	conns   map[string]*conn
	states  map[string]*state
	legacy  *Instance
	watches map[int]*mwatch
	nextID  int
	nodes   map[string]string // node -> broker id its agent messages came on
	extra   Extra

	// retryArmed is set while a retry of the watches not subscribed is
	// scheduled; there is at most one.
	retryArmed atomic.Bool
}

// watchRetryDefault is the pause between attempts to subscribe a watch the
// broker did not grant, when Options.RetryInterval is zero.
const watchRetryDefault = 30 * time.Second

// Extra is what the overview carries besides the brokers: old mqtt.* keys
// still set, and a notice for the user.
type Extra struct {
	LegacyKeys []LegacyKey
	Notice     string
}

// LegacyKey is an old mqtt.* setting still set somewhere.
type LegacyKey struct {
	Key    string `json:"key"`
	Source string `json:"source"`
}

type conn struct {
	id  string
	cfg integrations.BrokerConfig
	mq  *ingest.MQTT
}

type state struct {
	lastMessage time.Time
	lastError   string
	lastErrorAt time.Time
}

// mwatch is one watch. Its moves are serialised by its own mu, never by a
// lock shared with other watches, so a broker slow to acknowledge a
// subscription holds up only the watches being moved onto it.
type mwatch struct {
	ref    string
	filter string
	fn     func(topic string, payload []byte)
	closed atomic.Bool
	// dirty asks the goroutine holding mu to look at the watch again.
	dirty atomic.Bool

	mu       sync.Mutex
	attached string // broker id the watch is subscribed on, "" when none
	conn     *conn
	stop     func()
	lastErr  string // last subscribe error, logged once per change
}

// New builds a Manager.
func New(o Options) *Manager {
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.Instances == nil {
		o.Instances = func() []Instance { return nil }
	}
	if o.Default == nil {
		o.Default = func() string { return "" }
	}
	return &Manager{log: o.Log, instances: o.Instances, def: o.Default, agents: o.Agents, retry: o.RetryInterval, subTimeout: o.SubscribeTimeout,
		conns: map[string]*conn{}, states: map[string]*state{}, watches: map[int]*mwatch{}, nodes: map[string]string{}}
}

// SetAgents sets the agent handler; call it before any broker starts.
func (m *Manager) SetAgents(h AgentHandler) {
	m.mu.Lock()
	m.agents = h
	m.mu.Unlock()
}

// SetLegacy serves a broker that is not an integration instance (the old
// mqtt.* keys, without PANOPTICON_SECRETS_KEY) as instance in.ID. Its
// connection is opened with ServeBroker like any other.
func (m *Manager) SetLegacy(in Instance) {
	m.mu.Lock()
	m.legacy = &in
	m.mu.Unlock()
}

// ClearLegacy stops serving the legacy broker (its connection is stopped
// by ending the ServeBroker context).
func (m *Manager) ClearLegacy() {
	m.mu.Lock()
	m.legacy = nil
	m.mu.Unlock()
}

// DisplayAddress is a broker address fit to show and log: without any
// user name or password in it.
func DisplayAddress(s string) string {
	u, err := url.Parse(s)
	if err != nil {
		return "(unreadable address)"
	}
	if u.User == nil {
		return s
	}
	u.User = nil
	return u.String()
}

// SetExtra sets the legacy keys and the notice of the overview.
func (m *Manager) SetExtra(e Extra) {
	m.mu.Lock()
	m.extra = e
	m.mu.Unlock()
}

// list is every instance: the configured ones and the legacy broker, by
// creation then id.
func (m *Manager) list() []Instance {
	out := m.instances()
	m.mu.Lock()
	legacy := m.legacy
	m.mu.Unlock()
	if legacy != nil {
		dup := false
		for _, in := range out {
			dup = dup || in.ID == legacy.ID
		}
		if !dup {
			out = append(out, *legacy)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// IsInstance reports whether id is a configured mqtt instance (the legacy
// broker is not one).
func (m *Manager) IsInstance(id string) bool {
	for _, in := range m.instances() {
		if in.ID == id {
			return true
		}
	}
	return false
}

// DefaultID is the id of the default broker: the setting when it names an
// instance, else the earliest-created instance; "" when there is none.
func (m *Manager) DefaultID() string {
	return defaultOf(m.list(), m.def())
}

func defaultOf(list []Instance, setting string) string {
	if setting != "" {
		for _, in := range list {
			if in.ID == setting {
				return setting
			}
		}
	}
	if len(list) > 0 {
		return list[0].ID
	}
	return ""
}

// Resolve returns the broker id ref stands for ("" is the default broker)
// and an error wrapping ErrNoBroker when it does not exist or is disabled.
func (m *Manager) Resolve(ref string) (string, error) {
	list := m.list()
	id := ref
	if id == "" {
		id = defaultOf(list, m.def())
		if id == "" {
			return "", fmt.Errorf("%w: no MQTT broker is set up; add one in Settings > Integrations", ErrNoBroker)
		}
	}
	for _, in := range list {
		if in.ID == id {
			if !in.Enabled {
				return id, fmt.Errorf("%w: MQTT broker %q is disabled", ErrNoBroker, id)
			}
			return id, nil
		}
	}
	return id, fmt.Errorf("%w: MQTT broker %q does not exist", ErrNoBroker, id)
}

// connFor resolves ref to its live connection.
func (m *Manager) connFor(ref string) (*conn, error) {
	id, err := m.Resolve(ref)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	c := m.conns[id]
	m.mu.Unlock()
	if c == nil {
		return nil, fmt.Errorf("MQTT broker %q is not running yet", id)
	}
	return c, nil
}

func (m *Manager) stateLocked(id string) *state {
	s := m.states[id]
	if s == nil {
		s = &state{}
		m.states[id] = s
	}
	return s
}

func (m *Manager) noteError(id string, err error) {
	m.mu.Lock()
	s := m.stateLocked(id)
	s.lastError, s.lastErrorAt = err.Error(), time.Now().UTC()
	m.mu.Unlock()
}

func (m *Manager) noteMessage(id string) {
	now := time.Now().UTC()
	m.mu.Lock()
	m.stateLocked(id).lastMessage = now
	m.mu.Unlock()
}

// ServeBroker opens the connection of instance id with c and keeps it
// until ctx ends; it then detaches the watches, closes the connection and
// returns nil. A second ServeBroker for the same id replaces the first's
// registration.
func (m *Manager) ServeBroker(ctx context.Context, id string, c integrations.BrokerConfig) error {
	cctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	o := ingest.MQTTOptions{Broker: c.Broker, Username: c.Username, Password: c.Password, ClientID: c.ClientID,
		RetryInterval: m.retry, Dial: c.Dial, SubscribeTimeout: m.subTimeout,
		OnError:           func(err error) { m.noteError(id, err) },
		OnMessage:         func() { m.noteMessage(id) },
		OnSubscribeFailed: m.armRetry,
	}
	handle := func(string, []byte, bool) {}
	m.mu.Lock()
	agents := m.agents
	m.mu.Unlock()
	if c.Agents && agents != nil {
		topics, h := agents(id, c)
		o.Topics, handle = topics, h
	}
	cn := &conn{id: id, cfg: c}
	o.OnConnected = func() {
		m.mu.Lock()
		s := m.stateLocked(id)
		s.lastError, s.lastErrorAt = "", time.Time{}
		m.mu.Unlock()
		// A watch whose subscribe failed while this broker was slow or
		// away is tried again now.
		m.reconcile()
	}
	cn.mq = ingest.StartMQTT(cctx, o, handle, m.log.With("broker", id))
	m.mu.Lock()
	m.conns[id] = cn
	m.mu.Unlock()
	m.log.Info("mqtt broker started", "broker", id, "address", DisplayAddress(c.Broker), "agents", c.Agents)
	m.reconcile()

	<-ctx.Done()

	m.mu.Lock()
	if m.conns[id] == cn {
		delete(m.conns, id)
	}
	m.mu.Unlock()
	// Close first: the watches on this connection are then dropped without
	// waiting for the broker to acknowledge an unsubscribe.
	cancel()
	cn.mq.Close()
	m.reconcile()
	m.log.Info("mqtt broker stopped", "broker", id)
	return nil
}

// Changed re-reads the instances and the default broker and moves the
// watches to the broker each now stands for. Call it after the default
// setting or the instances changed.
func (m *Manager) Changed() {
	m.forgetGoneNodes()
	m.reconcile()
}

// forgetGoneNodes drops the node -> broker entries of brokers that no
// longer exist, so those nodes' commands go to the default broker.
func (m *Manager) forgetGoneNodes() {
	ids := map[string]bool{}
	for _, in := range m.list() {
		ids[in.ID] = true
	}
	m.mu.Lock()
	for node, id := range m.nodes {
		if !ids[id] {
			delete(m.nodes, node)
		}
	}
	m.mu.Unlock()
}

// reconcile moves every watch to the connection its broker reference
// resolves to now, each on its own goroutine, and returns without waiting:
// one broker slow to acknowledge never holds up the watches of the others,
// a save or a shutdown.
func (m *Manager) reconcile() {
	m.mu.Lock()
	list := make([]*mwatch, 0, len(m.watches))
	for _, w := range m.watches {
		list = append(list, w)
	}
	m.mu.Unlock()
	for _, w := range list {
		go m.kick(w)
	}
}

// kick moves w unless another goroutine is moving it; that one then looks
// at w again when it is done, so no change is lost.
func (m *Manager) kick(w *mwatch) {
	w.dirty.Store(true)
	for w.mu.TryLock() {
		w.dirty.Store(false)
		m.attach(w)
		w.mu.Unlock()
		if !w.dirty.Load() {
			return
		}
	}
}

// attach moves one watch; the caller holds w.mu. A subscribe the broker
// does not grant leaves the watch detached and schedules a retry; the next
// connect of the broker tries it too.
func (m *Manager) attach(w *mwatch) {
	var target *conn
	if id, err := m.Resolve(w.ref); err == nil {
		m.mu.Lock()
		target = m.conns[id]
		m.mu.Unlock()
	}
	if w.closed.Load() {
		target = nil
	}
	if w.conn == target {
		return
	}
	if w.stop != nil {
		w.stop()
		w.stop = nil
	}
	w.conn, w.attached = nil, ""
	if target == nil {
		return
	}
	stop, err := target.mq.Watch(w.filter, w.fn)
	if err != nil {
		m.noteError(target.id, fmt.Errorf("subscribe %s: %w", w.filter, err))
		if msg := err.Error(); msg != w.lastErr {
			w.lastErr = msg
			m.log.Warn("mqtt watch not subscribed; retrying", "broker", target.id, "filter", w.filter, "err", err)
		}
		m.armRetry()
		return
	}
	if w.lastErr != "" {
		m.log.Info("mqtt watch subscribed", "broker", target.id, "filter", w.filter)
		w.lastErr = ""
	}
	w.conn, w.attached, w.stop = target, target.id, stop
}

// armRetry schedules one more attempt for the watches not subscribed: the
// detached ones and those a connection could not subscribe again after a
// reconnect. At most one attempt is scheduled at a time.
func (m *Manager) armRetry() {
	if !m.retryArmed.CompareAndSwap(false, true) {
		return
	}
	d := m.retry
	if d <= 0 {
		d = watchRetryDefault
	}
	time.AfterFunc(d, func() {
		m.retryArmed.Store(false)
		m.reconcile()
		m.mu.Lock()
		conns := make([]*conn, 0, len(m.conns))
		for _, c := range m.conns {
			conns = append(conns, c)
		}
		m.mu.Unlock()
		for _, c := range conns {
			go func() {
				if c.mq.RetryFailed() > 0 {
					m.armRetry()
				}
			}()
		}
	})
}

// Watch subscribes filter on broker ref ("" = default) and keeps the
// subscription across reconnects, replaced connections and a change of the
// default broker; fn gets every message in order. A watch on a broker
// that does not exist yet attaches when it appears, and one the broker did
// not grant is retried. It fails only for a bad filter; the returned
// function unsubscribes.
func (m *Manager) Watch(ref, filter string, fn func(topic string, payload []byte)) (func(), error) {
	if filter == "" {
		return nil, errors.New("mqtt: empty topic filter")
	}
	w := &mwatch{ref: ref, filter: filter, fn: fn}
	m.mu.Lock()
	m.nextID++
	n := m.nextID
	m.watches[n] = w
	m.mu.Unlock()
	m.kick(w)
	return func() {
		m.mu.Lock()
		delete(m.watches, n)
		m.mu.Unlock()
		w.closed.Store(true)
		m.kick(w)
	}, nil
}

// watchAttached lists the broker ids the watches on filter are attached
// to ("" for one not attached); for tests.
func (m *Manager) watchAttached(filter string) []string {
	m.mu.Lock()
	var list []*mwatch
	for _, w := range m.watches {
		if w.filter == filter {
			list = append(list, w)
		}
	}
	m.mu.Unlock()
	var out []string
	for _, w := range list {
		w.mu.Lock()
		out = append(out, w.attached)
		w.mu.Unlock()
	}
	sort.Strings(out)
	return out
}

// Publish sends one message on broker ref (QoS 1).
func (m *Manager) Publish(ref, topic string, payload []byte, retained bool) error {
	c, err := m.connFor(ref)
	if err != nil {
		return err
	}
	return c.mq.Publish(topic, payload, retained)
}

// Connected reports whether broker ref is connected now.
func (m *Manager) Connected(ref string) bool {
	c, err := m.connFor(ref)
	return err == nil && c.mq.Connected()
}

// Subscribe adds a subscription on the running connection of broker ref;
// it does not survive a reconnect (see Watch).
func (m *Manager) Subscribe(ref, topic string, fn func(payload []byte)) (func(), error) {
	c, err := m.connFor(ref)
	if err != nil {
		return nil, err
	}
	return c.mq.Subscribe(topic, fn)
}

// WaitReplayed waits for the retained replay of broker ref's agent topics
// after its last connect (ingest.MQTT.WaitReplayed). It waits for the
// broker to appear, until ctx ends.
func (m *Manager) WaitReplayed(ctx context.Context, ref string, quiet, max time.Duration) bool {
	for ctx.Err() == nil {
		if c, err := m.connFor(ref); err == nil {
			return c.mq.WaitReplayed(ctx, quiet, max)
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
	return false
}

// BrokerState is the connection state of broker id.
func (m *Manager) BrokerState(id string) integrations.BrokerState {
	m.mu.Lock()
	c := m.conns[id]
	s := m.stateLocked(id)
	out := integrations.BrokerState{LastMessageAt: s.lastMessage, LastError: s.lastError, LastErrorAt: s.lastErrorAt}
	m.mu.Unlock()
	out.Connected = c != nil && c.mq.Connected()
	return out
}

// exists reports whether id is an instance or the legacy broker.
func (m *Manager) exists(id string) bool {
	for _, in := range m.list() {
		if in.ID == id {
			return true
		}
	}
	return false
}

// NoteNode records that node's agent messages arrive on broker id, so its
// commands go there.
func (m *Manager) NoteNode(node, id string) {
	m.mu.Lock()
	if m.nodes[node] != id {
		m.nodes[node] = id
	}
	m.mu.Unlock()
}

// NodeBroker is the broker node's agent messages came on; "" (the default
// broker) for a node never seen.
func (m *Manager) NodeBroker(node string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.nodes[node]
}

// Command publishes a command for node's agent, payload not retained, on
// the broker the node's messages came from (the default broker for a node
// never seen, or whose broker was deleted), under that broker's base topic.
// It returns the topic.
func (m *Manager) Command(node, name string, payload []byte) (string, error) {
	ref := m.NodeBroker(node)
	if ref != "" && !m.exists(ref) {
		ref = "" // the node's broker was deleted: the default broker
	}
	c, err := m.connFor(ref)
	if err != nil {
		return "", err
	}
	if !c.cfg.Agents {
		return "", fmt.Errorf("%w: MQTT broker %q does not listen to server-status agents", ErrNoBroker, c.id)
	}
	topic := (&ingest.ServerStatus{Base: c.cfg.BaseTopic}).CommandTopic(node, name)
	return topic, c.mq.Publish(topic, payload, false)
}

// Status is one broker in the overview.
type Status struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Enabled       bool      `json:"enabled"`
	Default       bool      `json:"default"`
	Broker        string    `json:"broker"`
	Agents        bool      `json:"agents"`
	BaseTopic     string    `json:"baseTopic"`
	Connected     bool      `json:"connected"`
	LastMessageAt time.Time `json:"lastMessageAt,omitzero"`
	LastError     string    `json:"lastError"`
	// Legacy marks the broker of the old mqtt.* keys, which is not an
	// integration instance.
	Legacy bool `json:"legacy,omitempty"`
}

// Overview is the answer of GET /api/brokers.
type Overview struct {
	Default    string      `json:"default"`
	Brokers    []Status    `json:"brokers"`
	LegacyKeys []LegacyKey `json:"legacyKeys"`
	Notice     string      `json:"notice"`
}

// Overview lists every broker with its state, the default first by
// creation order.
func (m *Manager) Overview() Overview {
	list := m.list()
	def := defaultOf(list, m.def())
	m.mu.Lock()
	legacy := m.legacy
	extra := m.extra
	m.mu.Unlock()
	out := Overview{Default: def, Brokers: []Status{}, LegacyKeys: append([]LegacyKey{}, extra.LegacyKeys...), Notice: extra.Notice}
	for _, in := range list {
		st := m.BrokerState(in.ID)
		out.Brokers = append(out.Brokers, Status{ID: in.ID, Name: in.Name, Enabled: in.Enabled, Default: in.ID == def,
			Broker: in.Broker, Agents: in.Agents, BaseTopic: in.BaseTopic, Connected: in.Enabled && st.Connected,
			LastMessageAt: st.LastMessageAt, LastError: st.LastError, Legacy: legacy != nil && legacy.ID == in.ID && !m.IsInstance(in.ID)})
	}
	return out
}

// Ref names a broker for a consumer: ID is an instance id, "" the default
// broker. Every call resolves it again.
type Ref struct {
	M  *Manager
	ID string
}

// Publish sends one message (QoS 1).
func (r Ref) Publish(topic string, payload []byte, retained bool) error {
	if r.M == nil {
		return fmt.Errorf("%w: no MQTT broker is set up", ErrNoBroker)
	}
	return r.M.Publish(r.ID, topic, payload, retained)
}

// Connected reports whether the broker is connected now.
func (r Ref) Connected() bool { return r.M != nil && r.M.Connected(r.ID) }

// Subscribe subscribes on the running connection.
func (r Ref) Subscribe(topic string, fn func(payload []byte)) (func(), error) {
	if r.M == nil {
		return nil, fmt.Errorf("%w: no MQTT broker is set up", ErrNoBroker)
	}
	return r.M.Subscribe(r.ID, topic, fn)
}

// Watch subscribes a filter and keeps it across connections.
func (r Ref) Watch(filter string, fn func(topic string, payload []byte)) (func(), error) {
	if r.M == nil {
		return nil, fmt.Errorf("%w: no MQTT broker is set up", ErrNoBroker)
	}
	return r.M.Watch(r.ID, filter, fn)
}

// WaitReplayed waits for the retained replay after the last connect.
func (r Ref) WaitReplayed(ctx context.Context, quiet, max time.Duration) bool {
	if r.M == nil {
		return true
	}
	return r.M.WaitReplayed(ctx, r.ID, quiet, max)
}

// Problem is the error of the reference now, nil when its broker exists
// and is enabled; for health details.
func (r Ref) Problem() error {
	if r.M == nil {
		return fmt.Errorf("%w: no MQTT broker is set up", ErrNoBroker)
	}
	_, err := r.M.Resolve(r.ID)
	return err
}
