package integrations

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"regexp"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/topo"
)

// Errors the API maps to status codes.
var (
	ErrNotFound    = errors.New("not found")
	ErrConflict    = errors.New("conflict")
	ErrRateLimited = errors.New("rate limited")
)

// Health states.
const (
	StatusOK       = "ok"
	StatusDegraded = "degraded"
	StatusError    = "error"
	StatusDisabled = "disabled"
	StatusStarting = "starting"
)

const (
	backoffMin = 30 * time.Second
	backoffMax = 10 * time.Minute
	// pushGrace is how long a push connection may be down before the
	// instance is in error.
	pushGrace = 2 * time.Minute
	// healthEvery is how often the supervisor samples a push instance and
	// writes the health items of the attached node.
	healthEvery = 15 * time.Second
	// sweepEvery is how often gone objects are checked for forgetting.
	sweepEvery = time.Hour
	// maxErrors is how many errors an instance keeps in memory.
	maxErrors = 50
	// testEvery limits "Test connection" per session.
	testEvery = 5 * time.Second
	// okWriteEvery throttles writing the last success to the store.
	okWriteEvery = time.Minute
)

// FileInstance is an instance declared under integrations.instances in a
// config file. Start stores it as an instance like one made in the UI.
type FileInstance struct {
	ID      string
	Type    string
	Name    string
	Enabled bool
	Config  Config
}

// Options configure a Manager.
type Options struct {
	Repo  Repo
	State *state.State
	Map   *topo.Map
	// Forget forgets a node the way DELETE /api/nodes/{id} does (closes its
	// issues, deletes it and its links).
	Forget  func(id string) error
	Clock   Clock
	Log     *slog.Logger
	Secrets *Secrets
	Guard   *Guard
	// File are the instances of a config file that Start stores (the
	// one-time import, or a start that still reads the file): each is
	// created, or replaces the stored instance of the same id. Nothing is
	// deleted.
	File []FileInstance
	// FileKeepStored leaves a stored instance alone when a File instance
	// has its id: only new ids are created (a config file that is still
	// read must not overwrite an instance edited in Settings).
	FileKeepStored bool
	// Brokers owns the MQTT broker connections the mqtt type runs; nil
	// leaves that type unable to connect.
	Brokers BrokerHost
	// Jitter returns the random part added to a poll interval; up to a
	// tenth of the interval when nil.
	Jitter func(interval time.Duration) time.Duration
}

// Manager owns the instances: their records, their supervisors and their
// bindings.
type Manager struct {
	repo    Repo
	st      *state.State
	mp      *topo.Map
	forget  func(string) error
	clock   Clock
	log     *slog.Logger
	secrets *Secrets
	guard   *Guard
	file    []FileInstance
	keep    bool
	jitter  func(time.Duration) time.Duration
	brokers BrokerHost
	mqtt    atomic.Pointer[busHolder]
	notice  atomic.Pointer[noticeFunc]
	chanchk atomic.Pointer[channelCheckFunc]
	hooks   webhookLimiter

	mu       sync.Mutex
	ctx      context.Context
	inst     map[string]*runner
	subs     map[chan struct{}]struct{}
	lastTest map[string]time.Time
	wg       sync.WaitGroup
}

// New builds a Manager; Start loads and runs the instances.
func New(o Options) *Manager {
	if o.Clock == nil {
		o.Clock = RealClock{}
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.Secrets == nil {
		o.Secrets = &Secrets{}
	}
	if o.Guard == nil {
		allow, _ := ParsePrefixes(DefaultAllowNetworks)
		o.Guard = &Guard{Allow: allow, Own: OwnAddresses()}
	}
	if o.Jitter == nil {
		o.Jitter = func(iv time.Duration) time.Duration {
			if iv < 10 {
				return 0
			}
			return rand.N(iv / 10)
		}
	}
	return &Manager{repo: o.Repo, st: o.State, mp: o.Map, forget: o.Forget, clock: o.Clock, log: o.Log,
		secrets: o.Secrets, guard: o.Guard, file: o.File, keep: o.FileKeepStored, jitter: o.Jitter, brokers: o.Brokers,
		inst: map[string]*runner{}, subs: map[chan struct{}]struct{}{}, lastTest: map[string]time.Time{}}
}

var instanceID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// Start stores the config file's instances, loads every instance, starts
// the enabled ones and the forget sweep. It returns once they are started;
// they stop when ctx ends (Wait waits for them).
func (m *Manager) Start(ctx context.Context) error {
	m.mu.Lock()
	m.ctx = ctx
	m.mu.Unlock()
	if err := m.applyFile(); err != nil {
		return err
	}
	recs, err := m.repo.Integrations()
	if err != nil {
		return err
	}
	for _, rec := range recs {
		if err := m.load(rec); err != nil {
			return err
		}
	}
	m.dropAbandonedSealed()
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.sweepLoop(ctx)
	}()
	return nil
}

// Wait blocks until every supervisor has stopped after ctx ended.
func (m *Manager) Wait() {
	m.wg.Wait()
	m.mu.Lock()
	list := make([]*runner, 0, len(m.inst))
	for _, r := range m.inst {
		list = append(list, r)
	}
	m.mu.Unlock()
	for _, r := range list {
		r.stop()
	}
}

// legacyManagedFile is how an instance declared in the config file was
// marked before the file was discontinued.
const legacyManagedFile = "file"

// applyFile stores the config file's instances as instances made in the UI:
// a new id is created, a stored id is replaced (left alone with keep). An instance stored as
// managed by the file in an earlier version becomes an ordinary one.
func (m *Manager) applyFile() error {
	recs, err := m.repo.Integrations()
	if err != nil {
		return err
	}
	byID := map[string]Record{}
	for _, r := range recs {
		byID[r.ID] = r
	}
	now := m.clock.Now()
	declared := map[string]bool{}
	for i, f := range m.file {
		if _, stored := byID[f.ID]; stored && m.keep {
			declared[f.ID] = true
			continue
		}
		where := fmt.Sprintf("integrations.instances[%d]", i)
		if !instanceID.MatchString(f.ID) {
			return fmt.Errorf("%s: id %q: lower case letters, digits, - and _, at most 32", where, f.ID)
		}
		if declared[f.ID] {
			return fmt.Errorf("%s: id %q appears twice", where, f.ID)
		}
		declared[f.ID] = true
		t, ok := Lookup(f.Type)
		if !ok {
			return fmt.Errorf("%s (%s): type %q is not built into this Panopticon", where, f.ID, f.Type)
		}
		cfg, err := m.checkConfig(t, f.Config)
		if err != nil {
			return fmt.Errorf("%s (%s): %w", where, f.ID, err)
		}
		if err := m.checkPeers(t, f.ID, cfg, false); err != nil {
			return fmt.Errorf("%s (%s): %w", where, f.ID, err)
		}
		name := f.Name
		if name == "" {
			name = t.Manifest().Name
		}
		rec := Record{ID: f.ID, Type: f.Type, Name: name, Enabled: f.Enabled, Config: cfg, ManagedBy: ManagedUI,
			SchemaVersion: t.Manifest().SchemaVersion, CreatedAt: now, UpdatedAt: now, SecretHosts: bindAll(FullSchema(t), cfg)}
		if old, ok := byID[f.ID]; ok {
			rec.CreatedAt, rec.ScopedKeys = old.CreatedAt, old.ScopedKeys
		} else if rec.ScopedKeys, err = m.scopedKeys(f.Type, f.ID); err != nil {
			return err
		}
		if err := m.repo.PutIntegration(rec); err != nil {
			return err
		}
	}
	for _, r := range recs {
		if r.ManagedBy == legacyManagedFile && !declared[r.ID] {
			r.ManagedBy = ManagedUI
			if err := m.repo.PutIntegration(r); err != nil {
				return err
			}
		}
	}
	return nil
}

// scopedKeys says whether a new instance id of type typ writes scoped item
// keys: yes when another stored instance of the type already writes the
// plain "<prefix>/" keys (ItemKeyPrefix).
func (m *Manager) scopedKeys(typ, id string) (bool, error) {
	recs, err := m.repo.Integrations()
	if err != nil {
		return false, err
	}
	for _, r := range recs {
		if r.Type == typ && r.ID != id && !r.ScopedKeys {
			return true, nil
		}
	}
	return false, nil
}

// bindAll binds every secret field of cfg to cfg's URL host.
func bindAll(s Schema, cfg Config) map[string]string {
	host := SecretHost(s, cfg)
	out := map[string]string{}
	for _, k := range SecretFields(s) {
		if cfg.String(k) != "" {
			out[k] = host
		}
	}
	return out
}

// checkConfig normalizes cfg against the type's full schema and runs the
// type's own checks.
func (m *Manager) checkConfig(t Type, cfg Config) (Config, error) {
	if cfg == nil {
		cfg = Config{}
	}
	out, err := FullSchema(t).Normalize(cfg)
	if err != nil {
		return nil, err
	}
	if err := t.Validate(out); err != nil {
		if errors.Is(err, ErrInvalid) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return out, nil
}

// checkPeers runs a type's checks against the other instances of the type
// (PeerValidator); id is the instance being saved, "" for a test. A broker
// field is checked only when checkBroker is set: an imported instance may
// name a broker that is declared later or gone, and reports it in its health.
func (m *Manager) checkPeers(t Type, id string, cfg Config, checkBroker bool) error {
	if cr, ok := t.(ChannelRefs); ok && checkBroker {
		if f := m.chanchk.Load(); f != nil {
			refs := cr.ChannelRefs(cfg)
			keys := make([]string, 0, len(refs))
			for k := range refs {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if len(refs[k]) == 0 {
					continue
				}
				if err := (*f)(refs[k]); err != nil {
					return fmt.Errorf("%w: config.%s: %v", ErrInvalid, k, err)
				}
			}
		}
	}
	pv, isPeer := t.(PeerValidator)
	broker := brokerFields(t)
	if !checkBroker {
		broker = nil
	}
	if !isPeer && len(broker) == 0 {
		return nil
	}
	recs, err := m.repo.Integrations()
	if err != nil {
		return err
	}
	for _, k := range broker {
		if err := checkBrokerRef(cfg.String(k), recs); err != nil {
			return fmt.Errorf("%w: config.%s: %v", ErrInvalid, k, err)
		}
	}
	if !isPeer {
		return nil
	}
	var peers []Record
	for _, r := range recs {
		if r.Type == t.Manifest().ID && r.ID != id {
			peers = append(peers, r)
		}
	}
	if err := pv.ValidatePeers(id, cfg, peers); err != nil {
		if errors.Is(err, ErrInvalid) {
			return err
		}
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return nil
}

// MQTTBrokerType is the type id of the MQTT broker integration, and
// BrokerWidget the schema widget of a field that names one.
const (
	MQTTBrokerType = "mqtt"
	BrokerWidget   = "mqtt-broker"
)

// brokerFields are the keys of the fields of t that name an MQTT broker.
func brokerFields(t Type) []string {
	var keys []string
	for _, f := range t.Schema().Fields {
		if f.Widget == BrokerWidget {
			keys = append(keys, f.Key)
		}
	}
	return keys
}

// checkBrokerRef refuses an id that is not an MQTT broker integration; the
// empty id is the default broker.
func checkBrokerRef(id string, recs []Record) error {
	if id == "" {
		return nil
	}
	for _, r := range recs {
		if r.Type == MQTTBrokerType && r.ID == id {
			return nil
		}
	}
	return fmt.Errorf("broker %q is not an MQTT broker integration", id)
}

// load registers a stored instance and starts it when enabled.
func (m *Manager) load(rec Record) error {
	t, known := Lookup(rec.Type)
	if known && rec.SchemaVersion < t.Manifest().SchemaVersion {
		if up, ok := t.(Upgrader); ok {
			cfg, err := up.Upgrade(rec.SchemaVersion, rec.Config)
			if err != nil {
				m.log.Error("upgrade integration config", "id", rec.ID, "err", err)
			} else {
				rec.Config, rec.SchemaVersion = cfg, t.Manifest().SchemaVersion
				if err := m.repo.PutIntegration(rec); err != nil {
					return err
				}
			}
		}
	}
	list, err := m.repo.Bindings(rec.ID)
	if err != nil {
		return err
	}
	r := &runner{m: m, rec: rec, typ: t, known: known}
	if known {
		r.sink = newCoreSink(m, rec, t, list)
	} else {
		r.sink = &coreSink{m: m, id: rec.ID, bind: map[string]*Binding{}}
		for i := range list {
			b := list[i]
			r.sink.bind[b.Ext] = &b
		}
	}
	r.health = Health{LastOKAt: rec.LastOKAt, LastError: rec.LastError, LastErrorAt: rec.LastErrorAt}
	m.mu.Lock()
	m.inst[rec.ID] = r
	ctx := m.ctx
	m.mu.Unlock()
	if ctx != nil {
		r.start(ctx)
	}
	return nil
}

// Subscribe returns a channel signalled after an instance or its health
// changed.
func (m *Manager) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	m.mu.Lock()
	m.subs[ch] = struct{}{}
	m.mu.Unlock()
	return ch, func() {
		m.mu.Lock()
		delete(m.subs, ch)
		m.mu.Unlock()
	}
}

func (m *Manager) notify() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for ch := range m.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Guard is the outbound guard every instance's connections go through; its
// allowlist (network.allow) can be replaced while instances run.
func (m *Manager) Guard() *Guard { return m.guard }

// env builds the Env of an instance: its resolved secrets and guarded
// clients. keyPrefix is the instance's item key prefix (ItemKeyPrefix).
func (m *Manager) env(id, keyPrefix string, s Schema, cfg Config, bound map[string]string) (Env, error) {
	extra, err := ParsePrefixes(cfg.Strings(FieldAllowNetworks))
	if err != nil {
		return Env{}, err
	}
	sec, err := resolveSecrets(m.secrets, s, cfg, bound)
	if err != nil {
		return Env{}, err
	}
	dial := m.guard.DialFunc(extra)
	return Env{
		ID:         id,
		KeyPrefix:  keyPrefix,
		Clock:      m.clock,
		Log:        m.log.With("integration", id),
		Secrets:    sec,
		HTTP:       HTTPClient(dial, TLSOptions{}),
		NewHTTP:    func(o TLSOptions) *http.Client { return HTTPClient(dial, o) },
		Dial:       dial,
		MQTT:       m.currentMQTT,
		MQTTBroker: m.currentMQTTFor,
		Brokers:    m.brokers,
		SeenItems:  m.seenItems,
		Notify:     m.sendNotice,
	}, nil
}

// sortedKeys lists a config's keys.
func sortedKeys(c Config) []string {
	out := make([]string, 0, len(c))
	for k := range c {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// seenItems lists the stored items with key, for Env.SeenItems.
func (m *Manager) seenItems(key string) []SeenItem {
	var out []SeenItem
	for _, it := range m.st.Items("") {
		if it.Key == key {
			out = append(out, SeenItem{Node: it.Node, Value: it.Value, Seen: it.Seen})
		}
	}
	return out
}
