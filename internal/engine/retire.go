package engine

import (
	"fmt"
	"sort"
	"strings"
)

// RetireItems resolves the issues of a part of a host that was taken out, such
// as a removed disk (prefix "disk-abc/"): ResolveItems with the reason "disk
// removed".
func (e *Engine) RetireItems(node, prefix, who, note string, forget func()) ([]int64, error) {
	return e.ResolveItems(node, prefix, who, note, "disk removed", forget)
}

// ResolveItems resolves the active issues (open, snoozed or ignored) of the
// items on node whose key starts with prefix, for items that stop being
// watched. Each issue gets the note as a comment by who and then recovers
// ("Recovered: <reason>"), so the channels route it as any other recovery.
// forget, when set, runs under
// the engine's lock after the issues are resolved: it removes the items, so
// no evaluation sees them still raising in between. It returns the ids of the
// resolved issues, lowest first.
func (e *Engine) ResolveItems(node, prefix, who, note, reason string, forget func()) ([]int64, error) {
	if strings.TrimSpace(node) == "" || strings.TrimSpace(prefix) == "" {
		return nil, fmt.Errorf("%w: node and prefix are required", ErrInvalid)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.now()
	ids := []int64{}
	fps := make([]string, 0)
	for fp, p := range e.active {
		if p.Node == node && strings.HasPrefix(p.ItemKey, prefix) {
			fps = append(fps, fp)
		}
	}
	sort.Slice(fps, func(i, j int) bool { return e.active[fps[i]].ID < e.active[fps[j]].ID })
	for _, fp := range fps {
		p := e.active[fp]
		if note != "" {
			e.eventLocked(p, Event{At: now, Kind: EvComment, Who: who, Text: note})
		}
		e.closeLocked(p, now, who, reason)
		ids = append(ids, p.ID)
	}
	if forget != nil {
		forget()
	}
	if len(ids) > 0 {
		e.notifyLocked()
	}
	return ids, nil
}
