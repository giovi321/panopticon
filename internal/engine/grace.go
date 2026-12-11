package engine

import (
	"strconv"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

// observeBootsLocked records when a node came back: its state turned up
// after being down or stale, its uptime item dropped, or its agent reported
// a boot time. The boot grace
// counts from there.
func (e *Engine) observeBootsLocked(now time.Time, nodes []state.Node, items []state.Item) {
	for _, n := range nodes {
		ns := e.st.NodeState(n)
		prev, seen := e.nodeState[n.ID]
		e.nodeState[n.ID] = ns
		if seen && ns == "up" && (prev == "down" || prev == "stale") {
			e.markBootLocked(n.ID, now)
		}
		// The agent's own boot time (manifest or start event) is exact and
		// also covers a planned reboot, whose node reads unknown rather
		// than down, so the transition above does not happen.
		if b, ok := e.st.LastBoot(n.ID); ok && !b.After(now) {
			e.markBootLocked(n.ID, b)
		}
	}
	for _, it := range items {
		if it.Key != UptimeKey {
			continue
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(it.Value), 64)
		if err != nil || v < 0 {
			continue
		}
		prev, seen := e.uptime[it.Node]
		e.uptime[it.Node] = v
		if !seen || v >= prev {
			continue
		}
		// The uptime dropped: the node rebooted uptime seconds before the
		// value was seen.
		at := it.Seen
		if at.IsZero() || at.After(now) {
			at = now
		}
		e.markBootLocked(it.Node, at.Add(-time.Duration(v*float64(time.Second))))
	}
}

func (e *Engine) markBootLocked(node string, at time.Time) {
	if at.After(e.bootAt[node]) {
		e.bootAt[node] = at
	}
}

// graceLocked reports until when a due raise is held by a boot grace, and
// the node whose boot holds it; a zero time means it is not held.
//
//   - A threshold raise on an item marked delivery_failure waits out the
//     grace of its own node and of every failure-passing ancestor.
//   - An availability raise waits out the grace of its failure-passing
//     ancestors: a VM still coming up after its hypervisor booted.
func (e *Engine) graceLocked(now time.Time, r *compiled, n state.Node, s signal) (time.Time, string) {
	if e.bootGrace <= 0 {
		return time.Time{}, ""
	}
	var nodes []string
	switch {
	case r.Type == TypeAvailability:
	case s.class == state.ClassDeliveryFailure:
		nodes = append(nodes, n.ID)
	default:
		return time.Time{}, ""
	}
	if e.deps != nil {
		for _, a := range e.deps.FailureAncestors(n.ID) {
			nodes = append(nodes, a.Node)
		}
	}
	var until time.Time
	who := ""
	for _, id := range nodes {
		b, ok := e.bootAt[id]
		if !ok {
			continue
		}
		end := b.Add(e.bootGrace)
		if end.After(now) && end.After(until) {
			until, who = end, id
		}
	}
	if until.IsZero() {
		return until, ""
	}
	name := who
	if nd, ok := e.st.Node(who); ok && nd.Name != "" {
		name = nd.Name
	}
	return until, name + " (came back " + e.bootAt[who].UTC().Format("15:04:05 UTC") + ", held until " +
		until.UTC().Format("15:04:05 UTC") + ")"
}
