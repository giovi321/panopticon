package integrations

import (
	"fmt"
	"regexp"
	"sort"
	"sync"
)

var (
	regMu sync.RWMutex
	types = map[string]Type{}
)

var typeID = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

// Register adds a type. A package calls it from init(); a duplicate or a
// bad manifest panics, as database/sql does, because it is a build error.
func Register(t Type) {
	m := t.Manifest()
	if !typeID.MatchString(m.ID) {
		panic(fmt.Sprintf("integrations: type id %q: lower case letters, digits and _", m.ID))
	}
	if m.Mode != ModePoll && m.Mode != ModePush {
		panic(fmt.Sprintf("integrations: type %s: mode must be poll or push", m.ID))
	}
	if m.KeyPrefix == "" || m.SchemaVersion < 1 {
		panic(fmt.Sprintf("integrations: type %s: key prefix and schema version are required", m.ID))
	}
	keys := map[string]bool{}
	for _, f := range FullSchema(t).Fields {
		if keys[f.Key] {
			panic(fmt.Sprintf("integrations: type %s: field %q twice (or it shadows a common field)", m.ID, f.Key))
		}
		keys[f.Key] = true
	}
	regMu.Lock()
	defer regMu.Unlock()
	if _, ok := types[m.ID]; ok {
		panic(fmt.Sprintf("integrations: type %s registered twice", m.ID))
	}
	types[m.ID] = t
}

// Unregister removes a type; for tests.
func Unregister(id string) {
	regMu.Lock()
	defer regMu.Unlock()
	delete(types, id)
}

// Lookup returns a registered type.
func Lookup(id string) (Type, bool) {
	regMu.RLock()
	defer regMu.RUnlock()
	t, ok := types[id]
	return t, ok
}

// Types lists the registered types by name. Only built types are
// registered, so the catalogue never offers one that is not there.
func Types() []Type {
	regMu.RLock()
	defer regMu.RUnlock()
	out := make([]Type, 0, len(types))
	for _, t := range types {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Manifest().Name < out[j].Manifest().Name })
	return out
}
