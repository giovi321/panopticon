package history

import (
	"context"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/haclient"
	"github.com/giovi321/panopticon/internal/state"
)

// HAConfig configures the Home Assistant recorder source of
// history.home_assistant. Token is a long-lived access token, read from the
// environment; it never appears in a log line, an error or an API answer.
type HAConfig struct {
	URL             string
	Token           string
	Timeout         time.Duration
	RegistryRefresh time.Duration
	// Discovery is the index of MQTT discovery data the ingest fills; a
	// private one when nil.
	Discovery *Discovery
}

// Discovery records, per item, the MQTT discovery data Panopticon ingests:
// the unique_id and the entity id the config asks for. Both Home Assistant
// sources (history.home_assistant and the home_assistant integration) map
// agent items to entities with it.
type Discovery struct {
	mu   sync.Mutex
	refs map[string]DiscoveryRef // item id -> reference
}

// DiscoveryRef is the discovery data of one item.
type DiscoveryRef struct {
	UniqueID string
	// Entity is the entity id the discovery asks for (default_entity_id,
	// or component.object_id).
	Entity string
}

// Discovered records the discovery data of an item. The ingest calls it
// for every discovery config; the broker resends retained configs on each
// connect, so a restart fills it again.
func (d *Discovery) Discovered(node, key, uniqueID, entity string) {
	if uniqueID == "" && entity == "" {
		return
	}
	d.mu.Lock()
	if d.refs == nil {
		d.refs = map[string]DiscoveryRef{}
	}
	d.refs[state.ItemID(node, key)] = DiscoveryRef{UniqueID: uniqueID, Entity: entity}
	d.mu.Unlock()
}

// Lookup returns the discovery data of an item.
func (d *Discovery) Lookup(item string) (DiscoveryRef, bool) {
	if d == nil {
		return DiscoveryRef{}, false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	r, ok := d.refs[item]
	return r, ok
}

// HA reads history from Home Assistant's recorder. A Panopticon item is
// mapped to its Home Assistant entity through the MQTT discovery config
// Panopticon ingests: the discovery unique_id is looked up in Home
// Assistant's entity registry, which only the websocket API lists. The
// registry is cached for RegistryRefresh.
type HA struct {
	client  *haclient.Client
	refresh time.Duration
	now     func() time.Time
	disc    *Discovery

	mu       sync.Mutex
	byUID    map[string]string // mqtt unique_id -> entity_id
	entities map[string]bool
	regAt    time.Time
	regErr   error
}

// NewHA checks the config and returns a client. now is the clock of the
// registry cache.
func NewHA(c HAConfig, now func() time.Time) (*HA, error) {
	cl, err := haclient.New(haclient.Options{URL: c.URL, Token: c.Token, Timeout: c.Timeout})
	if err != nil {
		return nil, err
	}
	if c.RegistryRefresh <= 0 {
		c.RegistryRefresh = 10 * time.Minute
	}
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	if c.Discovery == nil {
		c.Discovery = &Discovery{}
	}
	return &HA{client: cl, refresh: c.RegistryRefresh, now: now, disc: c.Discovery}, nil
}

// Discovered records the discovery data of an item in the source's index.
func (h *HA) Discovered(node, key, uniqueID, entity string) {
	h.disc.Discovered(node, key, uniqueID, entity)
}

// Entities maps items to Home Assistant entity ids. Items without a match
// are left out. An error means Home Assistant could not be asked.
func (h *HA) Entities(ctx context.Context, items []string) (map[string]string, error) {
	if err := h.loadRegistry(ctx); err != nil {
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	out := map[string]string{}
	for _, id := range items {
		d, ok := h.disc.Lookup(id)
		if !ok {
			continue
		}
		if e := h.byUID[d.UniqueID]; d.UniqueID != "" && e != "" {
			out[id] = e
		} else if d.Entity != "" && h.entities[d.Entity] {
			out[id] = d.Entity
		}
	}
	return out, nil
}

// loadRegistry reads the entity registry when the cache is older than the
// refresh time. A failed read is remembered for a minute, so a Home
// Assistant that is down does not cost a timeout per test.
func (h *HA) loadRegistry(ctx context.Context) error {
	h.mu.Lock()
	fresh := h.byUID != nil && h.now().Sub(h.regAt) < h.refresh
	failed := h.regErr != nil && h.now().Sub(h.regAt) < time.Minute
	prevErr := h.regErr
	h.mu.Unlock()
	if fresh {
		return nil
	}
	if failed {
		return prevErr
	}
	byUID, entities, err := h.readRegistry(ctx)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.regAt = h.now()
	if err != nil {
		h.regErr = h.client.Redact(err)
		if h.byUID != nil {
			// Keep serving the last good registry.
			return nil
		}
		return h.regErr
	}
	h.byUID, h.entities, h.regErr = byUID, entities, nil
	return nil
}

func (h *HA) readRegistry(ctx context.Context) (map[string]string, map[string]bool, error) {
	conn, err := h.client.Connect(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer conn.Close()
	list, err := conn.Entities(ctx)
	if err != nil {
		return nil, nil, err
	}
	byUID, entities := MQTTUniqueIDs(list)
	return byUID, entities, nil
}

// MQTTUniqueIDs indexes an entity registry: the entity of each MQTT
// unique_id (only the mqtt platform counts, so a template entity that
// copies a unique_id does not win), and every entity id.
func MQTTUniqueIDs(list []haclient.Entity) (map[string]string, map[string]bool) {
	byUID := map[string]string{}
	entities := map[string]bool{}
	for _, e := range list {
		entities[e.EntityID] = true
		if e.Platform == "mqtt" && e.UniqueID != "" {
			byUID[e.UniqueID] = e.EntityID
		}
	}
	return byUID, entities
}

// History returns the recorded states of the entities from from to to,
// oldest first. A state that is not a number or on/off (unavailable,
// unknown) has a nil value.
func (h *HA) History(ctx context.Context, entities []string, from, to time.Time) (map[string][]Point, error) {
	raw, err := h.client.History(ctx, entities, from, to)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]Point, len(raw))
	for id, pts := range raw {
		out[id] = Points(pts)
	}
	return out, nil
}

// Points turns Home Assistant states into points.
func Points(pts []haclient.Point) []Point {
	out := make([]Point, len(pts))
	for i, p := range pts {
		_, num, _ := state.ParseValue(p.State, "")
		out[i] = Point{At: p.At, Num: num}
	}
	return out
}

// Name is the source's name in history.sources.
func (h *HA) Name() string { return SourceHA }

// Fetch reads the items that have a Home Assistant entity.
func (h *HA) Fetch(ctx context.Context, items []ItemRef, from, to time.Time) (map[string]Series, map[string]string, error) {
	ids := make([]string, len(items))
	for i, it := range items {
		ids[i] = it.ID
	}
	ents, err := h.Entities(ctx, ids)
	if err != nil {
		return nil, nil, err
	}
	reasons := map[string]string{}
	seen := map[string]bool{}
	var list []string
	for _, id := range ids {
		e, ok := ents[id]
		if !ok {
			reasons[id] = "has no entity for this item"
			continue
		}
		if !seen[e] {
			seen[e] = true
			list = append(list, e)
		}
	}
	out := map[string]Series{}
	if len(list) == 0 {
		return out, reasons, nil
	}
	hist, err := h.History(ctx, list, from, to)
	if err != nil {
		return nil, nil, err
	}
	for id, e := range ents {
		if len(hist[e]) == 0 {
			reasons[id] = "recorded nothing for " + e
			continue
		}
		out[id] = Series{Ref: e, Points: hist[e]}
	}
	return out, reasons, nil
}
