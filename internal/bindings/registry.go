// Package bindings binds map nodes to the source entities they stand for:
// an agent host, an item of a host, a systemd unit, a probe, a Docker
// container or stack, or any integration object (a Home Assistant device, a
// Proxmox VM). A bound node's state follows its entities, with the
// availability precedence agent, then probe, then integration
// (docs/DECISIONS.md 2026-12-08).
//
// Each source registers a Provider in a Registry. A provider lists its
// entities for the picker and resolves a reference to the entity's live
// state and items. A reference is "<provider>:<id>", for example
// "agent:orion" or "integration:ha-main/0a1b2c".
package bindings

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/giovi321/panopticon/internal/state"
)

// Errors the API maps to status codes.
var (
	ErrNotFound = errors.New("not found")
	ErrInvalid  = errors.New("invalid")
)

// Entity is one source entity as the picker and the node panel show it.
type Entity struct {
	// Ref is "<provider>:<id>".
	Ref      string `json:"ref"`
	Provider string `json:"provider"`
	// Kind is what the entity is: host, vm, item, unit, probe, container,
	// stack, device and so on.
	Kind  string `json:"kind"`
	Label string `json:"label"`
	// Group is what the picker groups the entity under inside its
	// provider: the host or the integration instance.
	Group string `json:"group,omitempty"`
	// State is up, down, stale or unknown.
	State string `json:"state"`
	// Detail is a short line: the value of an item, the binding of an
	// integration object.
	Detail string `json:"detail,omitempty"`
	// Node is the node that holds the entity, when it has one.
	Node string `json:"node,omitempty"`
	// NotReported is set on a systemd unit the agent has never reported
	// (it lists only failed units, so a healthy or a non-existent unit is
	// never named): the unit reads unknown and the UI warns.
	NotReported bool `json:"notReported,omitempty"`
	// BoundTo lists the map nodes bound to the entity.
	BoundTo []string `json:"boundTo,omitempty"`
	// Match holds the names an exact-match suggestion compares with a map
	// node's id and the slug of its name. Empty: never suggested by name.
	Match []string `json:"-"`
}

// Resolved is an entity with its items.
type Resolved struct {
	Entity
	Items []state.Item `json:"items"`
}

// Provider is one source of entities. Implementations must be safe for
// concurrent use.
type Provider interface {
	// ID is the provider part of a reference ("agent", "integration").
	ID() string
	// Label heads the provider's group in the picker.
	Label() string
	// List lists the entities whose label, group, kind or id contains q
	// (case-insensitive); every entity when q is empty.
	List(q string) []Entity
	// Resolve returns the entity with its live state and items, and
	// whether it exists now. An entity that no longer exists may still
	// come back filled from what is known, so the panel can name it.
	Resolve(id string) (Resolved, bool)
	// Follow says what a bound node's state reads from the entity; nil
	// when the source writes onto the bound node itself (integration
	// objects).
	Follow(id string) *state.Follow
}

// Binder is implemented by a provider whose source keeps the binding
// itself, as the integrations do in integration_bindings. The service then
// never stores those references in node_bindings.
type Binder interface {
	// Bind binds the entity to node; it moves from any node it was on.
	Bind(id, node, who string) error
	// Unbind releases the entity from node.
	Unbind(id, node, who string) error
	// Bound maps each node to the ids bound to it in the source's own
	// record.
	Bound() map[string][]string
}

// Proposer is implemented by a provider whose source proposes bindings on
// its own, as an integration's discovery inbox does. Proposals show as
// suggestions on the node; nothing is bound until the owner confirms.
type Proposer interface {
	// Proposals maps a node id to the entity ids proposed for it.
	Proposals() map[string][]string
}

// Registry holds the providers by id.
type Registry struct {
	mu   sync.RWMutex
	byID map[string]Provider
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry { return &Registry{byID: map[string]Provider{}} }

var providerID = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// Register adds a provider. A second provider with the same id is refused.
func (r *Registry) Register(p Provider) error {
	id := p.ID()
	if !providerID.MatchString(id) {
		return fmt.Errorf("%w: provider id %q", ErrInvalid, id)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.byID[id]; ok {
		return fmt.Errorf("%w: provider %q is registered twice", ErrInvalid, id)
	}
	r.byID[id] = p
	return nil
}

// Provider returns the provider with id.
func (r *Registry) Provider(id string) (Provider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.byID[id]
	return p, ok
}

// Order of the groups in the picker: the availability precedence first,
// then the rest by id.
var order = map[string]int{"agent": 0, "unit": 1, "item": 2, "docker": 3, "probe": 4, "integration": 5}

// Providers lists the providers in picker order.
func (r *Registry) Providers() []Provider {
	r.mu.RLock()
	out := make([]Provider, 0, len(r.byID))
	for _, p := range r.byID {
		out = append(out, p)
	}
	r.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		oi, okI := order[out[i].ID()]
		oj, okJ := order[out[j].ID()]
		switch {
		case okI && okJ:
			return oi < oj
		case okI != okJ:
			return okI
		}
		return out[i].ID() < out[j].ID()
	})
	return out
}

var ctrl = regexp.MustCompile(`[\x00-\x1f\x7f]`)

// MaxRef is the longest reference accepted.
const MaxRef = 320

// ParseRef splits a reference into provider and id.
func ParseRef(ref string) (provider, id string, err error) {
	p, i, ok := strings.Cut(ref, ":")
	switch {
	case !ok || !providerID.MatchString(p):
		return "", "", fmt.Errorf("%w: ref %q: expected <provider>:<id>", ErrInvalid, ref)
	case i == "" || len(ref) > MaxRef || ctrl.MatchString(i):
		return "", "", fmt.Errorf("%w: ref %q: the id is empty, longer than %d characters or has control characters", ErrInvalid, ref, MaxRef)
	}
	return p, i, nil
}

// contains reports whether any of the fields contains q, case-insensitive;
// q is already lower case.
func contains(q string, fields ...string) bool {
	if q == "" {
		return true
	}
	for _, f := range fields {
		if strings.Contains(strings.ToLower(f), q) {
			return true
		}
	}
	return false
}
