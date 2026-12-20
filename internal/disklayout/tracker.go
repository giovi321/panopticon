package disklayout

import (
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/docker"
	"github.com/giovi321/panopticon/internal/state"
)

// Tracker keeps the latest storage layout of every node, writes it to the
// Repo when its content changes, and restores it on start.
type Tracker struct {
	Repo  Repo // nil keeps everything in memory
	State *state.State
	Now   func() time.Time
	Log   *slog.Logger
	// Acked returns when the owner acknowledged the active issue on
	// node/key; zero when none. Set by main.go from the engine.
	Acked func(node, key string) time.Time

	mu       sync.Mutex
	layouts  map[string]*entry
	warnedAt map[string]time.Time
	// cleared holds the derived items (node, key) already set to their
	// clear value because their payload stopped producing them.
	cleared map[string]bool
}

// Layout is what the tracker knows about one node. Callers must not mutate
// the returned payloads: they share slices with the tracker's state.
type Layout struct {
	Node           string
	Payload        Payload   // Merge(latest, lastComplete)
	Latest         Payload   // as received
	ReceivedAt     time.Time // last arrival, also on an unchanged republish
	AsOf           time.Time // payload "at" unless zero or over a minute ahead, else arrival
	LastCompleteAt time.Time
	Left           []Left
}

type entry struct {
	latest         Payload
	latestRaw      []byte
	key            string
	last           *Payload // last complete payload, nil when none
	lastRaw        []byte
	receivedAt     time.Time
	asOf           time.Time
	lastCompleteAt time.Time
	left           []Left
}

func (t *Tracker) init() {
	if t.layouts == nil {
		t.layouts = map[string]*entry{}
	}
	if t.warnedAt == nil {
		t.warnedAt = map[string]time.Time{}
	}
	if t.cleared == nil {
		t.cleared = map[string]bool{}
	}
}

func (t *Tracker) now() time.Time {
	if t.Now != nil {
		return t.Now()
	}
	return time.Now()
}

// stamp truncates to the second in UTC, the precision the store keeps.
func stamp(tm time.Time) time.Time { return tm.UTC().Truncate(time.Second) }

// Load restores every stored layout. A row whose payload no longer parses
// is skipped with a warning; a read error is returned.
func (t *Tracker) Load() error {
	if t.Repo == nil {
		return nil
	}
	recs, err := t.Repo.Layouts()
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.init()
	for _, r := range recs {
		p, err := Parse(r.Payload)
		if err != nil {
			t.warn("storage layout row skipped", "node", r.Node, "err", err)
			continue
		}
		e := &entry{
			latest:         p,
			latestRaw:      slices.Clone(r.Payload),
			key:            p.Key(),
			receivedAt:     stamp(r.ReceivedAt),
			asOf:           stamp(r.ReceivedAt),
			lastCompleteAt: stamp(r.LastCompleteAt),
			left:           slices.Clone(r.Left),
		}
		if !p.At.IsZero() && p.At.Before(e.receivedAt) {
			e.asOf = stamp(p.At)
		}
		if len(r.LastComplete) > 0 {
			if lp, err := Parse(r.LastComplete); err != nil {
				t.warn("storage layout last complete payload skipped", "node", r.Node, "err", err)
			} else {
				e.last = &lp
				e.lastRaw = slices.Clone(r.LastComplete)
			}
		}
		if e.last == nil {
			e.lastCompleteAt = time.Time{}
		}
		t.layouts[r.Node] = e
	}
	return nil
}

func (t *Tracker) warn(msg string, args ...any) {
	if t.Log != nil {
		t.Log.Warn(msg, args...)
	}
}

// Topic takes a node's storage payload. An empty payload (the retained
// topic cleared) is ignored; one Panopticon cannot read is ignored with a
// warning, at most one per node every docker.TopicWarnEvery.
func (t *Tracker) Topic(node string, payload []byte, retained bool) {
	if len(payload) == 0 {
		return
	}
	p, err := Parse(payload)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.init()
	now := stamp(t.now())
	if err != nil {
		if last, ok := t.warnedAt[node]; !ok || now.Sub(last) >= docker.TopicWarnEvery {
			t.warnedAt[node] = now
			t.warn("storage layout payload not readable", "node", node, "retained", retained, "err", err)
		}
		return
	}
	key := p.Key()
	prev := t.layouts[node]
	asOf := now
	if !p.At.IsZero() && !p.At.After(now.Add(time.Minute)) {
		asOf = stamp(p.At)
	}
	if prev != nil && prev.key == key {
		// Same content: nothing is written, the memory copy follows the
		// arrival. A complete republish counts as a fresh complete report.
		prev.latest, prev.latestRaw = p, slices.Clone(payload)
		prev.receivedAt, prev.asOf = now, asOf
		if p.Complete {
			pc := p
			prev.last, prev.lastRaw, prev.lastCompleteAt = &pc, prev.latestRaw, now
		}
		t.applyItems(node, prev)
		return
	}
	cur := &entry{latest: p, latestRaw: slices.Clone(payload), key: key, receivedAt: now, asOf: asOf}
	if prev != nil {
		cur.last, cur.lastRaw, cur.lastCompleteAt = prev.last, prev.lastRaw, prev.lastCompleteAt
		cur.left = prev.left
	}
	if p.Complete {
		pc := p
		cur.last, cur.lastRaw, cur.lastCompleteAt = &pc, cur.latestRaw, now
		// Only two complete reports tell that a member left.
		if prev != nil && prev.last != nil {
			cur.left = nextLeft(*prev.last, p, prev.left, now)
		}
	}
	t.layouts[node] = cur
	t.put(node, cur)
	t.applyItems(node, cur)
}

// put writes one entry; a failure is logged and the memory copy kept.
func (t *Tracker) put(node string, e *entry) {
	if t.Repo == nil {
		return
	}
	rec := Record{
		Node:           node,
		Payload:        e.latestRaw,
		ReceivedAt:     e.receivedAt,
		Complete:       e.latest.Complete,
		LastComplete:   e.lastRaw,
		LastCompleteAt: e.lastCompleteAt,
		Left:           e.left,
	}
	if err := t.Repo.PutLayout(rec); err != nil {
		if t.Log != nil {
			t.Log.Error("storage layout not saved", "node", node, "err", err)
		}
	}
}

// Layout returns a node's layout.
func (t *Tracker) Layout(node string) (Layout, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.layouts[node]
	if e == nil {
		return Layout{}, false
	}
	l := Layout{
		Node:           node,
		Payload:        e.latest,
		Latest:         e.latest,
		ReceivedAt:     e.receivedAt,
		AsOf:           e.asOf,
		LastCompleteAt: e.lastCompleteAt,
	}
	if len(e.left) > 0 {
		l.Left = slices.Clone(e.left)
	}
	if e.last != nil {
		l.Payload = Merge(e.latest, *e.last)
	}
	return l, true
}

// Nodes lists the nodes that have a layout, sorted.
func (t *Tracker) Nodes() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]string, 0, len(t.layouts))
	for n := range t.layouts {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Forget drops a node's layout from memory and the store.
func (t *Tracker) Forget(node string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.layouts, node)
	delete(t.warnedAt, node)
	delete(t.warnedAt, "chains:"+node)
	for k := range t.cleared {
		if strings.HasPrefix(k, node+"\x00") {
			delete(t.cleared, k)
		}
	}
	if t.Repo == nil {
		return
	}
	if err := t.Repo.DeleteLayout(node); err != nil && t.Log != nil {
		t.Log.Error("storage layout not deleted", "node", node, "err", err)
	}
}
