package integrations

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/topo"
)

// TypeInfo is a type as the catalogue serves it.
type TypeInfo struct {
	Manifest
	Schema Schema `json:"schema"`
	// IntervalSeconds is the default poll interval of a poll type.
	IntervalSeconds int `json:"intervalSeconds,omitempty"`
}

// TypeInfos lists the built types with their full schema.
func (m *Manager) TypeInfos() []TypeInfo {
	out := []TypeInfo{}
	for _, t := range Types() {
		mf := t.Manifest()
		out = append(out, TypeInfo{Manifest: mf, Schema: FullSchema(t), IntervalSeconds: int(mf.Interval.Seconds())})
	}
	return out
}

// View is an instance as the API serves it. Config holds secret
// references as saved, never their values.
type View struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	TypeName  string `json:"typeName"`
	Name      string `json:"name"`
	Enabled   bool   `json:"enabled"`
	ManagedBy string `json:"managedBy"`
	Config    Config `json:"config"`
	// SecretHosts is the host each secret field is bound to.
	SecretHosts map[string]string `json:"secretHosts"`
	// Reselect lists secret fields bound to another host than the URL's:
	// they must be selected again before the instance can start.
	Reselect      []string `json:"reselect,omitempty"`
	SchemaVersion int      `json:"schemaVersion"`
	Built         bool     `json:"built"`
	// KeyPrefix is the prefix of the item keys the instance writes ("ha/",
	// or "ha/<id>/" for a later instance of the type); empty when the type
	// is not built in.
	KeyPrefix string    `json:"keyPrefix"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	Health    Health    `json:"health"`
	// secretKeys are the config keys that hold secret references.
	secretKeys []string
}

// WithoutSecretRefs returns v with the values of its secret fields removed
// from Config, and those references replaced in the health texts, for a
// caller who may read the instance but not its secret references.
func (v View) WithoutSecretRefs() View {
	if len(v.secretKeys) == 0 {
		return v
	}
	v.Config = v.Config.clone()
	var refs []string
	for _, k := range v.secretKeys {
		if ref := v.Config.String(k); ref != "" {
			refs = append(refs, ref)
		}
		delete(v.Config, k)
	}
	hide := func(s string) string {
		for _, ref := range refs {
			s = strings.ReplaceAll(s, ref, "(secret reference)")
		}
		return s
	}
	v.Health.Detail, v.Health.LastError = hide(v.Health.Detail), hide(v.Health.LastError)
	if v.Health.Errors != nil {
		errs := make([]ErrorEntry, len(v.Health.Errors))
		for i, e := range v.Health.Errors {
			errs[i] = ErrorEntry{At: e.At, Error: hide(e.Error)}
		}
		v.Health.Errors = errs
	}
	return v
}

func (m *Manager) view(r *runner, withErrors bool) View {
	h := r.status()
	if !withErrors {
		h.Errors = nil
	}
	r.mu.Lock()
	rec := r.rec
	r.mu.Unlock()
	v := View{ID: rec.ID, Type: rec.Type, TypeName: rec.Type, Name: rec.Name, Enabled: rec.Enabled, ManagedBy: rec.ManagedBy,
		Config: rec.Config.clone(), SecretHosts: map[string]string{}, SchemaVersion: rec.SchemaVersion, Built: r.known,
		CreatedAt: rec.CreatedAt, UpdatedAt: rec.UpdatedAt, Health: h}
	for k, host := range rec.SecretHosts {
		v.SecretHosts[k] = host
		v.secretKeys = append(v.secretKeys, k)
	}
	if r.known {
		v.TypeName = r.typ.Manifest().Name
		v.KeyPrefix = ItemKeyPrefix(r.typ.Manifest().KeyPrefix, rec)
		s := FullSchema(r.typ)
		host := SecretHost(s, rec.Config)
		for _, k := range SecretFields(s) {
			if _, bound := rec.SecretHosts[k]; !bound {
				v.secretKeys = append(v.secretKeys, k)
			}
			if rec.Config.String(k) != "" && rec.SecretHosts[k] != host {
				v.Reselect = append(v.Reselect, k)
			}
		}
	}
	return v
}

// List lists the instances by name.
func (m *Manager) List() []View {
	m.mu.Lock()
	list := make([]*runner, 0, len(m.inst))
	for _, r := range m.inst {
		list = append(list, r)
	}
	m.mu.Unlock()
	out := make([]View, 0, len(list))
	for _, r := range list {
		out = append(out, m.view(r, false))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (m *Manager) get(id string) (*runner, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.inst[id]
	if !ok {
		return nil, fmt.Errorf("%w: no integration %q", ErrNotFound, id)
	}
	return r, nil
}

// Get returns one instance with its recent errors.
func (m *Manager) Get(id string) (View, error) {
	r, err := m.get(id)
	if err != nil {
		return View{}, err
	}
	return m.view(r, true), nil
}

// Input is the body of POST /api/integrations.
type Input struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Enabled *bool  `json:"enabled"`
	Config  Config `json:"config"`
}

// Patch is the body of PATCH /api/integrations/{id}. Config keys present
// replace the saved ones; a null value removes the key. A secret field
// sent again is bound to the current URL host.
type Patch struct {
	Name    *string `json:"name"`
	Enabled *bool   `json:"enabled"`
	Config  Config  `json:"config"`
}

func (m *Manager) freeID(base string) string {
	base = Slug(base)
	if len(base) > 28 {
		base = base[:28]
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	id := base
	for i := 2; ; i++ {
		if _, ok := m.inst[id]; !ok && instanceID.MatchString(id) {
			return id
		}
		id = base + "-" + strconv.Itoa(i)
	}
}

// Create adds an instance edited in the UI and starts it when enabled.
func (m *Manager) Create(in Input, who string) (View, error) {
	t, ok := Lookup(in.Type)
	if !ok {
		return View{}, fmt.Errorf("%w: type %q is not built into this Panopticon", ErrInvalid, in.Type)
	}
	if in.ID == "" {
		in.ID = m.freeID(in.Type)
	}
	if !instanceID.MatchString(in.ID) {
		return View{}, fmt.Errorf("%w: id %q: lower case letters, digits, - and _, at most 32", ErrInvalid, in.ID)
	}
	if in.Name == "" {
		in.Name = t.Manifest().Name
	}
	if len(in.Name) > 128 {
		return View{}, fmt.Errorf("%w: name: at most 128 characters", ErrInvalid)
	}
	cfg, err := m.checkConfig(t, in.Config)
	if err != nil {
		return View{}, err
	}
	if err := m.checkPeers(t, in.ID, cfg, true); err != nil {
		return View{}, err
	}
	m.mu.Lock()
	_, taken := m.inst[in.ID]
	m.mu.Unlock()
	if taken {
		return View{}, fmt.Errorf("%w: an integration with id %q exists already", ErrConflict, in.ID)
	}
	now := m.clock.Now()
	enabled := in.Enabled == nil || *in.Enabled
	scoped, err := m.scopedKeys(in.Type, in.ID)
	if err != nil {
		return View{}, err
	}
	cfg, claimed, err := m.claimSealed(t, in.ID, cfg, who)
	if err != nil {
		return View{}, err
	}
	rec := Record{ID: in.ID, Type: in.Type, Name: in.Name, Enabled: enabled, Config: cfg, SecretHosts: bindAll(FullSchema(t), cfg),
		SchemaVersion: t.Manifest().SchemaVersion, ManagedBy: ManagedUI, CreatedAt: now, UpdatedAt: now, ScopedKeys: scoped}
	if err := m.repo.PutIntegration(rec); err != nil {
		claimed.undo(m, who)
		return View{}, err
	}
	claimed.done(m, who)
	if err := m.load(rec); err != nil {
		return View{}, err
	}
	m.log.Info("integration created", "id", rec.ID, "type", rec.Type, "by", who, "fields", sortedKeys(in.Config))
	m.notify()
	return m.Get(rec.ID)
}

// merged applies a patch's config to a saved one and returns the secret
// fields the patch sent.
func merged(saved, patch Config) (Config, map[string]bool) {
	out := saved.clone()
	sent := map[string]bool{}
	for k, v := range patch {
		sent[k] = true
		if v == nil {
			delete(out, k)
			continue
		}
		out[k] = v
	}
	return out, sent
}

// rebind returns the secret hosts after an edit: a secret sent again is
// bound to the new host; one not sent keeps its host, and is refused when
// the URL's host changed.
func rebind(s Schema, cfg Config, old map[string]string, sent map[string]bool) (map[string]string, error) {
	host := SecretHost(s, cfg)
	out := map[string]string{}
	var errs []error
	for _, k := range SecretFields(s) {
		if cfg.String(k) == "" {
			continue
		}
		if sent[k] {
			out[k] = host
			continue
		}
		b, ok := old[k]
		if !ok || b != host {
			errs = append(errs, fmt.Errorf("%w: config.%s: the address is now %s; select the secret again so it is not sent to a new host by mistake", ErrInvalid, k, host))
			continue
		}
		out[k] = b
	}
	return out, errors.Join(errs...)
}

// Update edits an instance made in the UI and restarts it.
func (m *Manager) Update(id string, p Patch, who string) (View, error) {
	r, err := m.get(id)
	if err != nil {
		return View{}, err
	}
	r.mu.Lock()
	rec := r.rec
	r.mu.Unlock()
	old := rec.Config
	if !r.known {
		return View{}, fmt.Errorf("%w: type %q is not built into this Panopticon", ErrConflict, rec.Type)
	}
	if p.Name != nil {
		if *p.Name == "" || len(*p.Name) > 128 {
			return View{}, fmt.Errorf("%w: name: 1 to 128 characters", ErrInvalid)
		}
		rec.Name = *p.Name
	}
	if p.Enabled != nil {
		rec.Enabled = *p.Enabled
	}
	var fields []string
	if p.Config != nil {
		cfg, sent := merged(rec.Config, p.Config)
		cfg, err = m.checkConfig(r.typ, cfg)
		if err != nil {
			return View{}, err
		}
		if err := m.checkPeers(r.typ, id, cfg, true); err != nil {
			return View{}, err
		}
		hosts, err := rebind(FullSchema(r.typ), cfg, rec.SecretHosts, sent)
		if err != nil {
			return View{}, err
		}
		rec.Config, rec.SecretHosts = cfg, hosts
		fields = sortedKeys(p.Config)
	}
	var claimed claim
	if p.Config != nil {
		if rec.Config, claimed, err = m.claimSealed(r.typ, id, rec.Config, who); err != nil {
			return View{}, err
		}
	}
	rec.UpdatedAt = m.clock.Now()
	if err := m.repo.PutIntegration(rec); err != nil {
		claimed.undo(m, who)
		return View{}, err
	}
	claimed.done(m, who)
	m.dropReplacedSealed(r.typ, id, old, rec.Config, who)
	r.stop()
	r.mu.Lock()
	r.rec = rec
	ctx := m.ctx
	r.mu.Unlock()
	if ctx != nil {
		r.start(ctx)
	}
	m.log.Info("integration updated", "id", id, "by", who, "fields", fields, "enabled", rec.Enabled)
	m.notify()
	return m.Get(id)
}

// Reload restarts an instance, reading its file: secrets again.
func (m *Manager) Reload(id, who string) (View, error) {
	r, err := m.get(id)
	if err != nil {
		return View{}, err
	}
	r.stop()
	m.mu.Lock()
	ctx := m.ctx
	m.mu.Unlock()
	if ctx != nil {
		r.start(ctx)
	}
	m.log.Info("integration reloaded", "id", id, "by", who)
	m.notify()
	return m.Get(id)
}

// Delete removes an instance made in the UI. Its nodes are kept as manual
// nodes, or forgotten with forget (nodes with edits on the map are kept
// either way).
func (m *Manager) Delete(id string, forget bool, who string) error {
	defer m.hooks.drop(id)
	r, err := m.get(id)
	if err != nil {
		return err
	}
	r.stop()
	r.mu.Lock()
	cfg, name := r.rec.Config, r.rec.Name
	r.mu.Unlock()
	r.clearFailing(cfg, id, name)
	// The instance's own node goes with it; a node it was attached to stays.
	if n, ok := m.st.Node(InstanceNode(id)); ok && n.Source == state.SourceIntegrationPrefix+id && m.forget != nil {
		if err := m.forget(n.ID); err != nil && !errors.Is(err, topo.ErrNotFound) {
			m.log.Error("forget instance node", "node", n.ID, "err", err)
		}
	}
	if forget {
		for _, b := range r.sink.snapshot() {
			if b.NodeID != "" {
				m.forgetNode(id, b.NodeID, r.sink)
			}
		}
	} else {
		m.keepNodes(id, r.sink)
	}
	if err := m.repo.DeleteIntegration(id); err != nil {
		return err
	}
	if r.known {
		m.dropSealed(r.typ, id, cfg, who)
	}
	m.mu.Lock()
	delete(m.inst, id)
	m.mu.Unlock()
	m.log.Info("integration deleted", "id", id, "by", who, "forget", forget)
	m.notify()
	return nil
}

// keepNodes turns the nodes an instance reported into manual nodes.
func (m *Manager) keepNodes(id string, sink *coreSink) {
	var list []Binding
	if sink != nil {
		list = sink.snapshot()
	} else if bs, err := m.repo.Bindings(id); err == nil {
		list = bs
	}
	src := state.SourceIntegrationPrefix + id
	for _, b := range list {
		if b.NodeID == "" {
			continue
		}
		if n, ok := m.st.Node(b.NodeID); ok && n.Source == src && m.mp != nil {
			if err := m.mp.MakeManual(b.NodeID); err != nil {
				m.log.Warn("keep node", "node", b.NodeID, "err", err)
			}
		}
	}
}

// boundElsewhere reports whether another binding, of any instance, still
// holds node.
func (m *Manager) boundElsewhere(id, ext, node string) bool {
	m.mu.Lock()
	list := make([]*runner, 0, len(m.inst))
	for _, r := range m.inst {
		list = append(list, r)
	}
	m.mu.Unlock()
	for _, r := range list {
		for _, b := range r.sink.snapshot() {
			if b.NodeID == node && b.State != BindGone && (r.rec.ID != id || b.Ext != ext) {
				return true
			}
		}
	}
	return false
}

// forgetNode forgets a node an instance reported, unless another source
// reports it or it carries edits on the map, in which case it is kept (as
// a manual node when it was the instance's own).
func (m *Manager) forgetNode(id, node string, sink *coreSink) {
	n, ok := m.st.Node(node)
	if !ok || n.Source != state.SourceIntegrationPrefix+id {
		return
	}
	var keys []string
	for _, b := range sink.snapshot() {
		if b.NodeID == node {
			keys = append(keys, "int:"+id+":"+b.Ext+":")
		}
	}
	if m.mp != nil {
		edited, err := m.mp.HasManualEdits(node, id, keys)
		if err != nil {
			m.log.Error("check map edits", "node", node, "err", err)
			return
		}
		if edited {
			if err := m.mp.MakeManual(node); err != nil {
				m.log.Error("keep node", "node", node, "err", err)
			}
			m.log.Info("gone object's node kept as a manual node: it has edits on the map", "integration", id, "node", node)
			return
		}
	}
	if m.forget == nil {
		return
	}
	if err := m.forget(node); err != nil && !errors.Is(err, topo.ErrNotFound) {
		m.log.Error("forget node", "node", node, "err", err)
		return
	}
	m.log.Info("gone object's node forgotten", "integration", id, "node", node)
}

// Sweep forgets the objects gone for longer than their instance's
// forget_after. It runs every hour; tests call it after advancing the
// clock.
func (m *Manager) Sweep() {
	now := m.clock.Now()
	m.mu.Lock()
	list := make([]*runner, 0, len(m.inst))
	for _, r := range m.inst {
		list = append(list, r)
	}
	m.mu.Unlock()
	for _, r := range list {
		r.mu.Lock()
		after := r.rec.Config.Duration(FieldForgetAfter, DefaultForgetAfter)
		id := r.rec.ID
		r.mu.Unlock()
		if after <= 0 {
			continue
		}
		for _, b := range r.sink.snapshot() {
			if b.State != BindGone || b.GoneSince.IsZero() || now.Sub(b.GoneSince) < after {
				continue
			}
			if b.NodeID != "" && !m.boundElsewhere(id, b.Ext, b.NodeID) {
				m.forgetNode(id, b.NodeID, r.sink)
			}
			r.sink.drop(b.Ext)
		}
	}
	m.notify()
}

func (m *Manager) sweepLoop(ctx context.Context) {
	for {
		m.Sweep()
		select {
		case <-ctx.Done():
			return
		case <-m.clock.After(sweepEvery):
		}
	}
}

// rateKey limits "Test connection" to one per testEvery per key (the
// signed-in user, or the client address).
func (m *Manager) rateKey(key string) error {
	now := m.clock.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	if last, ok := m.lastTest[key]; ok && now.Sub(last) < testEvery {
		return fmt.Errorf("%w: one connection test every %d s; wait %s", ErrRateLimited, int(testEvery.Seconds()), Ago(testEvery-now.Sub(last)))
	}
	m.lastTest[key] = now
	return nil
}

// resolveInput reads an unsaved config: a new instance's, or with an id of
// an instance made in the UI, a patch over the saved one under the same
// secret rules as Update.
func (m *Manager) resolveInput(in Input) (Type, Config, map[string]string, error) {
	if in.ID != "" {
		r, err := m.get(in.ID)
		if err != nil {
			return nil, nil, nil, err
		}
		if !r.known {
			return nil, nil, nil, fmt.Errorf("%w: type %q is not built into this Panopticon", ErrConflict, r.rec.Type)
		}
		r.mu.Lock()
		rec := r.rec
		r.mu.Unlock()
		c, sent := merged(rec.Config, in.Config)
		c, err = m.checkConfig(r.typ, c)
		if err != nil {
			return nil, nil, nil, err
		}
		if err := m.checkPeers(r.typ, in.ID, c, true); err != nil {
			return nil, nil, nil, err
		}
		h, err := rebind(FullSchema(r.typ), c, rec.SecretHosts, sent)
		if err != nil {
			return nil, nil, nil, err
		}
		return r.typ, c, h, nil
	}
	t, ok := Lookup(in.Type)
	if !ok {
		return nil, nil, nil, fmt.Errorf("%w: type %q is not built into this Panopticon", ErrInvalid, in.Type)
	}
	c, err := m.checkConfig(t, in.Config)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := m.checkPeers(t, "", c, true); err != nil {
		return nil, nil, nil, err
	}
	return t, c, bindAll(FullSchema(t), c), nil
}

// Test tests a config that is not saved. With an id of an instance made in
// the UI, the config is a patch over the saved one, under the same secret
// rules as Update.
func (m *Manager) Test(ctx context.Context, in Input, key string) (TestResult, error) {
	t, cfg, hosts, err := m.resolveInput(in)
	if err != nil {
		return TestResult{}, err
	}
	if err := m.rateKey(key); err != nil {
		return TestResult{}, err
	}
	return m.runTest(ctx, t, in.ID, cfg, hosts), nil
}

// CatalogAnswer is the answer of POST /api/integrations/catalog.
type CatalogAnswer struct {
	Data any `json:"data"`
	// Nodes say where each object that would become a node goes.
	Nodes      []Suggestion `json:"nodes"`
	DurationMs int64        `json:"durationMs"`
}

// Suggestion is where an object would go: the node it is bound to, or the
// one the binding rules would pick, and why.
type Suggestion struct {
	Ext  string `json:"ext"`
	Name string `json:"name"`
	Kind string `json:"kind,omitempty"`
	Node string `json:"node,omitempty"`
	// Match is "bound" (an existing binding), "ignored", or the proposal
	// reason of a new binding: "nodeid", "name", "address" or "new".
	Match string `json:"match"`
	// Auto says the object would be bound without a decision in the inbox.
	Auto bool `json:"auto"`
}

// Catalog asks a source what it offers, for a type that has a picker. The
// config is read as Test reads it, and it is rate-limited like Test, on
// its own counter.
func (m *Manager) Catalog(ctx context.Context, in Input, key string) (CatalogAnswer, error) {
	t, cfg, hosts, err := m.resolveInput(in)
	if err != nil {
		return CatalogAnswer{}, err
	}
	cat, ok := t.(Cataloguer)
	if !ok {
		return CatalogAnswer{}, fmt.Errorf("%w: %s has no catalogue", ErrInvalid, t.Manifest().Name)
	}
	if err := m.rateKey("catalog|" + key); err != nil {
		return CatalogAnswer{}, err
	}
	id := in.ID
	if id == "" {
		id = "new"
	}
	env, err := m.env(id, t.Manifest().KeyPrefix+"/", FullSchema(t), cfg, hosts)
	if err != nil {
		return CatalogAnswer{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	start := time.Now()
	c, err := func() (c Catalog, err error) {
		defer func() {
			if p := recover(); p != nil {
				err = fmt.Errorf("the integration failed: %v", p)
			}
		}()
		return cat.Catalog(cctx, cfg, env)
	}()
	if err != nil {
		return CatalogAnswer{}, fmt.Errorf("%w: %s", ErrUnreachable, redact(err.Error(), env.Secrets))
	}
	return CatalogAnswer{Data: c.Data, Nodes: m.suggest(in.ID, cfg, c.Nodes), DurationMs: time.Since(start).Milliseconds()}, nil
}

// ErrUnreachable marks a source that could not be asked; the API answers
// 502.
var ErrUnreachable = errors.New("source not reachable")

// suggest says where each object goes: its binding when the instance has
// one, else what the binding rules (spec 5.1) would pick now.
func (m *Manager) suggest(id string, cfg Config, nodes []ExtNode) []Suggestion {
	var bound map[string]Binding
	if id != "" {
		if r, err := m.get(id); err == nil && r.sink != nil {
			bound = map[string]Binding{}
			for _, b := range r.sink.snapshot() {
				bound[b.Ext] = b
			}
		}
	}
	sid := id
	if sid == "" {
		sid = "new"
	}
	tmp := &coreSink{m: m, id: sid, autoAdd: cfg.String(FieldAutoAdd) == "all", merge: cfg.String(FieldMerge) == "auto"}
	out := make([]Suggestion, 0, len(nodes))
	for _, n := range nodes {
		s := Suggestion{Ext: n.Ext, Name: n.Name, Kind: n.Kind}
		if b, ok := bound[n.Ext]; ok {
			switch b.State {
			case BindActive:
				s.Node, s.Match, s.Auto = b.NodeID, "bound", true
			case BindIgnored:
				s.Match = "ignored"
			default:
				s.Node, s.Match = b.ProposedNode, b.Proposal
				if s.Node == "" {
					s.Node, s.Match = b.NodeID, "bound"
				}
			}
			out = append(out, s)
			continue
		}
		s.Node, s.Match, s.Auto = tmp.resolve(n)
		out = append(out, s)
	}
	return out
}

// Histories lists the running instances of a type that serve history, by
// id.
func (m *Manager) Histories(typeID string) []HistorySource {
	m.mu.Lock()
	ids := make([]string, 0, len(m.inst))
	for id, r := range m.inst {
		if r.rec.Type == typeID {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	sort.Strings(ids)
	var out []HistorySource
	for _, id := range ids {
		r, err := m.get(id)
		if err != nil {
			continue
		}
		r.mu.Lock()
		inst, enabled := r.inst, r.rec.Enabled
		r.mu.Unlock()
		if h, ok := inst.(HistorySource); ok && enabled {
			out = append(out, h)
		}
	}
	return out
}

// ServesHistory reports whether a type declares the history capability.
func ServesHistory(t Type) bool {
	return t != nil && slices.Contains(t.Manifest().Capabilities, CapHistory)
}

// HistoryOf returns the history source of the instance id, or why it
// serves none now ("is switched off"). It is called per request, so an
// instance added, changed or removed counts at once.
func (m *Manager) HistoryOf(id string) (HistorySource, string) {
	r, err := m.get(id)
	if err != nil {
		return nil, "is not an integration"
	}
	r.mu.Lock()
	inst, enabled := r.inst, r.rec.Enabled
	r.mu.Unlock()
	switch {
	case !r.known:
		return nil, "has a type that is not built into this Panopticon"
	case !ServesHistory(r.typ):
		return nil, "does not serve history"
	case !enabled:
		return nil, "is switched off"
	}
	h, ok := inst.(HistorySource)
	if !ok {
		return nil, "is not running; see Settings > Integrations"
	}
	return h, ""
}

// TestSaved tests a saved instance as it is.
func (m *Manager) TestSaved(ctx context.Context, id, key string) (TestResult, error) {
	r, err := m.get(id)
	if err != nil {
		return TestResult{}, err
	}
	if !r.known {
		return TestResult{}, fmt.Errorf("%w: type %q is not built into this Panopticon", ErrConflict, r.rec.Type)
	}
	if err := m.rateKey(key); err != nil {
		return TestResult{}, err
	}
	r.mu.Lock()
	rec := r.rec
	r.mu.Unlock()
	cfg, err := m.checkConfig(r.typ, rec.Config)
	if err != nil {
		return TestResult{OK: false, Summary: err.Error()}, nil
	}
	return m.runTest(ctx, r.typ, id, cfg, rec.SecretHosts), nil
}

func (m *Manager) runTest(ctx context.Context, t Type, id string, cfg Config, hosts map[string]string) TestResult {
	if id == "" {
		id = "test"
	}
	env, err := m.env(id, t.Manifest().KeyPrefix+"/", FullSchema(t), cfg, hosts)
	if err != nil {
		return TestResult{OK: false, Summary: err.Error()}
	}
	tctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	start := time.Now()
	res := func() (res TestResult) {
		defer func() {
			if p := recover(); p != nil {
				res = TestResult{OK: false, Summary: fmt.Sprintf("the integration failed: %v", p)}
			}
		}()
		return t.Test(tctx, cfg, env)
	}()
	res.DurationMs = time.Since(start).Milliseconds()
	res.Summary = redact(res.Summary, env.Secrets)
	res.Version = redact(res.Version, env.Secrets)
	return res
}

// SecretRefs lists the references the UI can offer, and those in use that
// are not set.
func (m *Manager) SecretRefs() []RefState {
	var used []string
	for _, v := range m.List() {
		t, ok := Lookup(v.Type)
		if !ok {
			continue
		}
		for _, k := range SecretFields(FullSchema(t)) {
			if ref := v.Config.String(k); ref != "" {
				used = append(used, ref)
			}
		}
	}
	return m.secrets.Available(used)
}

// Where StoreSecret keeps a pasted key.
const (
	StoreFile   = "file"
	StoreSealed = "sealed"
)

// StoreSecret keeps a pasted key and returns its reference: in
// secrets_dir/integrations/<name> (file:<name>) with store "file" or empty,
// or sealed in the database (secret:<name>) with store "sealed".
//
// An instance already running holds the key it resolved at its start, so
// every instance that uses the reference is restarted, and the new key
// serves its next poll without a restart of Panopticon.
func (m *Manager) StoreSecret(name, value, store, who string) (string, error) {
	var ref string
	var err error
	switch store {
	case "", StoreFile:
		ref, err = m.secrets.Store(name, value)
	case StoreSealed:
		ref, err = m.secrets.StoreSealed(name, value, who)
	default:
		return "", fmt.Errorf("%w: store must be file or sealed", ErrInvalid)
	}
	if errors.Is(err, ErrNoSecretsDir) {
		return "", fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if err != nil {
		return "", err
	}
	m.log.Info("integration secret stored", "ref", ref, "by", who)
	for _, v := range m.List() {
		t, ok := Lookup(v.Type)
		if !ok {
			continue
		}
		for _, k := range SecretFields(FullSchema(t)) {
			if v.Config.String(k) == ref {
				m.Reload(v.ID, who)
				break
			}
		}
	}
	return ref, nil
}

// SecretFileExists says whether the named secret file exists and is usable.
func (m *Manager) SecretFileExists(name string) bool { return m.secrets.FileExists(name) }

// SealedSecretExists says whether a sealed secret is stored under name.
func (m *Manager) SealedSecretExists(name string) bool { return m.secrets.SealedExists(name) }

// SealedOn reports whether secret: references can be stored and read.
func (m *Manager) SealedOn() bool { return m.secrets.SealedOn() }

// SealedPrefix is the start of the conventional name of an instance's
// sealed secrets: int.<instance id>.<field>. Deleting the instance deletes
// the sealed secrets its config names with this prefix.
func SealedPrefix(id string) string { return "int." + id + "." }

// dropSealed deletes the sealed secrets cfg names under the instance's
// conventional prefix; secrets shared under other names stay.
func (m *Manager) dropSealed(t Type, id string, cfg Config, who string) {
	if t == nil || m.secrets.Sealed == nil {
		return
	}
	for _, k := range SecretFields(FullSchema(t)) {
		r, err := ParseSecretRef(cfg.String(k))
		if err != nil || r.Kind != "secret" || !strings.HasPrefix(r.Name, SealedPrefix(id)) {
			continue
		}
		if err := m.secrets.Sealed.Delete(r.Name, who); err != nil {
			m.log.Warn("sealed secret of a deleted integration not removed", "id", id, "ref", r.String(), "err", err)
		}
	}
}

// tempSealed matches the name the editor gives a sealed secret entered for
// an instance not saved yet: int.new-<hex>.<field>.
var tempSealed = regexp.MustCompile(`^int\.new-[0-9a-f]{1,32}\.`)

// claim is the sealed secrets claimSealed copied to an instance's own
// names: from (temporary) -> to (int.<id>.<field>).
type claim []struct{ from, to string }

// done deletes the temporary names once the instance is saved.
func (c claim) done(m *Manager, who string) {
	for _, x := range c {
		if err := m.secrets.Sealed.Delete(x.from, who); err != nil {
			m.log.Warn("temporary sealed secret not removed", "ref", "secret:"+x.from, "err", err)
		}
	}
}

// undo deletes the copies when the instance was not saved.
func (c claim) undo(m *Manager, who string) {
	for _, x := range c {
		_ = m.secrets.Sealed.Delete(x.to, who)
	}
}

// claimSealed gives the instance id its own copy of every sealed secret
// its config names under a temporary editor name (int.new-<hex>.<field>):
// sealed again as int.<id>.<field>, and the reference rewritten. The caller
// saves the instance, then calls done (or undo when the save failed).
func (m *Manager) claimSealed(t Type, id string, cfg Config, who string) (Config, claim, error) {
	if m.secrets.Sealed == nil || !m.secrets.SealedOn() {
		return cfg, nil, nil
	}
	var c claim
	out := cfg
	for _, k := range SecretFields(FullSchema(t)) {
		r, err := ParseSecretRef(cfg.String(k))
		if err != nil || r.Kind != "secret" || !tempSealed.MatchString(r.Name) {
			continue
		}
		v, found, err := m.secrets.Sealed.Open(r.Name)
		if err != nil || !found || v == "" {
			continue // resolving it reports the problem
		}
		to := SealedPrefix(id) + k
		if !ValidSealedName(to) {
			continue
		}
		if err := m.secrets.Sealed.Put(to, v, who); err != nil {
			c.undo(m, who)
			return cfg, nil, fmt.Errorf("storing the secret of %s failed", k)
		}
		if len(c) == 0 {
			out = cfg.clone()
		}
		out[k] = "secret:" + to
		c = append(c, struct{ from, to string }{r.Name, to})
	}
	return out, c, nil
}

// dropReplacedSealed deletes the instance's own sealed secrets (under
// int.<id>.) that an edit stopped naming.
func (m *Manager) dropReplacedSealed(t Type, id string, before, after Config, who string) {
	if t == nil || m.secrets.Sealed == nil {
		return
	}
	for _, k := range SecretFields(FullSchema(t)) {
		was := before.String(k)
		if was == after.String(k) {
			continue
		}
		r, err := ParseSecretRef(was)
		if err != nil || r.Kind != "secret" || !strings.HasPrefix(r.Name, SealedPrefix(id)) {
			continue
		}
		if err := m.secrets.Sealed.Delete(r.Name, who); err != nil {
			m.log.Warn("replaced sealed secret not removed", "id", id, "ref", r.String(), "err", err)
		}
	}
}

// SealedLister is implemented by a SealedStore that can list the names it
// holds (never values), for the removal of abandoned editor secrets.
type SealedLister interface {
	SealedNames() ([]SealedName, error)
}

// SealedName is one stored sealed secret.
type SealedName struct {
	Name      string
	UpdatedAt time.Time
}

// abandonedAfter is the age after which a temporary editor secret no
// instance names is removed at start: the form it was entered in was
// cancelled.
const abandonedAfter = 24 * time.Hour

// dropAbandonedSealed deletes the temporary editor secrets
// (int.new-<hex>.<field>) older than abandonedAfter that no instance names.
func (m *Manager) dropAbandonedSealed() {
	l, ok := m.secrets.Sealed.(SealedLister)
	if !ok || !m.secrets.SealedOn() {
		return
	}
	names, err := l.SealedNames()
	if err != nil {
		m.log.Warn("sealed integration secrets not listed", "err", err)
		return
	}
	used := map[string]bool{}
	for _, v := range m.List() {
		for _, val := range v.Config {
			if s, ok := val.(string); ok {
				used[s] = true
			}
		}
	}
	cutoff := m.clock.Now().Add(-abandonedAfter)
	for _, n := range names {
		if !tempSealed.MatchString(n.Name) || used["secret:"+n.Name] || n.UpdatedAt.IsZero() || n.UpdatedAt.After(cutoff) {
			continue
		}
		if err := m.secrets.Sealed.Delete(n.Name, "cleanup"); err != nil {
			m.log.Warn("abandoned sealed secret not removed", "ref", "secret:"+n.Name, "err", err)
			continue
		}
		m.log.Info("abandoned sealed secret removed", "ref", "secret:"+n.Name)
	}
}

// SecretsDirSet reports whether file: references can be used.
func (m *Manager) SecretsDirSet() bool { return m.secrets.Dir != "" }

type yamlInstance struct {
	ID      string         `yaml:"id"`
	Type    string         `yaml:"type"`
	Name    string         `yaml:"name"`
	Enabled bool           `yaml:"enabled"`
	Config  map[string]any `yaml:"config"`
}

// ExportYAML writes instances as an integrations.instances block for the
// config file: all of them, or the one with id. Secrets stay references.
func (m *Manager) ExportYAML(id string) ([]byte, error) {
	var list []yamlInstance
	for _, v := range m.List() {
		if id != "" && v.ID != id {
			continue
		}
		cfg := map[string]any{}
		for k, val := range v.Config {
			if f, ok := val.(float64); ok && f == float64(int64(f)) {
				val = int64(f)
			}
			cfg[k] = val
		}
		list = append(list, yamlInstance{ID: v.ID, Type: v.Type, Name: v.Name, Enabled: v.Enabled, Config: cfg})
	}
	if id != "" && len(list) == 0 {
		return nil, fmt.Errorf("%w: no integration %q", ErrNotFound, id)
	}
	doc := map[string]any{"integrations": map[string]any{"instances": list}}
	return yaml.Marshal(doc)
}

// Bindings lists an instance's objects: the inbox (proposed), the bound,
// the ignored and the gone ones.
func (m *Manager) Bindings(id string) ([]Binding, error) {
	r, err := m.get(id)
	if err != nil {
		return nil, err
	}
	list := r.sink.snapshot()
	sort.Slice(list, func(i, j int) bool { return list[i].Ext < list[j].Ext })
	return list, nil
}

// MaxDecisions is the most decisions one call of Decide takes.
const MaxDecisions = 1000

// Decision is one inbox action: accept (bind to the proposed node), map
// (bind to Node), ignore (never proposed again) or reset (back to the
// inbox).
type Decision struct {
	Ext    string `json:"ext"`
	Action string `json:"action"`
	Node   string `json:"node,omitempty"`
}

// Decide applies inbox decisions. They take effect on the instance's next
// report of each object.
func (m *Manager) Decide(id string, ds []Decision, who string) ([]Binding, error) {
	r, err := m.get(id)
	if err != nil {
		return nil, err
	}
	for i, d := range ds {
		if err := r.sink.decide(d); err != nil {
			return nil, fmt.Errorf("decisions[%d]: %w", i, err)
		}
	}
	m.log.Info("integration bindings decided", "id", id, "by", who, "count", len(ds))
	m.notify()
	return m.Bindings(id)
}

// Object is one external object of any instance, for the map node binding
// picker: its binding with the instance it belongs to.
type Object struct {
	Binding
	Instance     string `json:"instance"`
	InstanceName string `json:"instanceName"`
	TypeName     string `json:"typeName"`
}

// Objects lists the objects of every instance, by instance then ext id.
func (m *Manager) Objects() []Object {
	m.mu.Lock()
	list := make([]*runner, 0, len(m.inst))
	for _, r := range m.inst {
		list = append(list, r)
	}
	m.mu.Unlock()
	var out []Object
	for _, r := range list {
		r.mu.Lock()
		rec := r.rec
		r.mu.Unlock()
		typeName := rec.Type
		if r.known {
			typeName = r.typ.Manifest().Name
		}
		for _, b := range r.sink.snapshot() {
			out = append(out, Object{Binding: b, Instance: rec.ID, InstanceName: rec.Name, TypeName: typeName})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Instance != out[j].Instance {
			return out[i].Instance < out[j].Instance
		}
		return out[i].Ext < out[j].Ext
	})
	return out
}

// RecordsOf lists the saved records of the instances of a type, by id,
// without computing their health; for callers that ask often.
func (m *Manager) RecordsOf(typeID string) []Record {
	m.mu.Lock()
	list := make([]*runner, 0, len(m.inst))
	for _, r := range m.inst {
		list = append(list, r)
	}
	m.mu.Unlock()
	var out []Record
	for _, r := range list {
		r.mu.Lock()
		rec := r.rec
		r.mu.Unlock()
		if rec.Type == typeID {
			rec.Config = rec.Config.clone()
			out = append(out, rec)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
