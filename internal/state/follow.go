package state

import (
	"encoding/json"
	"sort"
)

// Follow is what a map node bound to a source entity reads its state from
// (map node bindings, docs/DECISIONS.md 2026-12-08). The bound node keeps
// its own items; the entity's items stay on the entity's node, so a rule
// never sees a value twice.
type Follow struct {
	// Node is the node that holds the entity.
	Node string
	// Key is the item the state is read from; empty for the node's own
	// state.
	Key string
	// Unit is a systemd unit name: the state is read from the unit list in
	// the attributes of Key ({"units": [...]}): down while the unit is in
	// the list.
	Unit string
	// Rank is the availability rank of the entity; RankFromSource takes it
	// from the source that reports the node or the item.
	Rank int
}

// RankFromSource asks the state to rank a follow by its source.
const RankFromSource = -1

// SetFollows replaces every node's follows. A node without follows reads
// its own state as before.
func (s *State) SetFollows(m map[string][]Follow) {
	cp := make(map[string][]Follow, len(m))
	for k, v := range m {
		if len(v) > 0 {
			cp[k] = append([]Follow(nil), v...)
		}
	}
	s.mu.Lock()
	s.follows = cp
	s.mu.Unlock()
	s.notify()
}

// FollowState is the state one follow reads now (up, down, stale or
// unknown), and its rank.
func (s *State) FollowState(f Follow) (string, int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.followLocked(f)
}

// stateOfLocked is the node's state: its own, or with follows the highest
// availability rank (agent, probe, integration) that reads up or down;
// stale when none does and one is stale, else unknown.
func (s *State) stateOfLocked(n Node) string {
	fs := s.follows[n.ID]
	if len(fs) == 0 {
		return s.nodeStateLocked(n)
	}
	type cand struct {
		rank  int
		state string
	}
	var cs []cand
	// The node's own reports take part when it has any: a manual node with
	// no source has nothing to say.
	if n.Availability != "" || !n.LastSeen.IsZero() {
		cs = append(cs, cand{AvailabilityRank(n.Source), s.nodeStateLocked(n)})
	}
	for _, f := range fs {
		st, r := s.followLocked(f)
		cs = append(cs, cand{r, st})
	}
	// Within one rank a down beats an up: two entities of the same owner
	// that disagree mean something of that node is failing.
	sort.SliceStable(cs, func(i, j int) bool { return cs[i].rank < cs[j].rank })
	stale, off := false, false
	for i := 0; i < len(cs); {
		j, up, down := i, false, false
		for ; j < len(cs) && cs[j].rank == cs[i].rank; j++ {
			switch cs[j].state {
			case "up":
				up = true
			case "down":
				down = true
			case "stale":
				stale = true
			case "off":
				off = true
			}
		}
		if down {
			return "down"
		}
		if up {
			return "up"
		}
		i = j
	}
	if stale {
		return "stale"
	}
	if off {
		return "off"
	}
	return "unknown"
}

func (s *State) followLocked(f Follow) (string, int) {
	n, ok := s.nodes[f.Node]
	if !ok {
		return "unknown", rankOf(f.Rank, rankNone)
	}
	if f.Key == "" {
		return s.nodeStateLocked(*n), rankOf(f.Rank, AvailabilityRank(n.Source))
	}
	it, ok := s.items[ItemID(f.Node, f.Key)]
	if !ok {
		return "unknown", rankOf(f.Rank, rankNone)
	}
	return s.itemStateLocked(it, f.Unit), rankOf(f.Rank, AvailabilityRank(it.Source))
}

func rankOf(set, fromSource int) int {
	if set == RankFromSource {
		return fromSource
	}
	return set
}

// itemStateLocked reads an item as a state: unknown before its first timed
// value, stale past its node's stale time; a unit is down while it is in
// the item's unit list; a bool is up when true and down when false; any
// other value is up while it is fresh.
func (s *State) itemStateLocked(it *Item, unit string) string {
	if it.Seen.IsZero() {
		return "unknown"
	}
	if s.now().Sub(it.Seen) > s.staleForLocked(it.Node) {
		return "stale"
	}
	if unit != "" {
		for _, u := range UnitsOf(it.Attributes) {
			if u == unit {
				return "down"
			}
		}
		if !s.unitsSeen[it.Node][unit] {
			return "unknown"
		}
		return "up"
	}
	if it.Kind == KindBool && it.Num != nil {
		if *it.Num != 0 {
			return "up"
		}
		return "down"
	}
	return "up"
}

// FailedListKey is the server-status-go item whose attributes list the
// failed systemd units.
const FailedListKey = "systemd_failed_list"

// noteUnitsLocked remembers the units a failed-unit list names. The agent
// reports only failed units, so a unit that left the list after being in it
// is known to be up, and one that was never in it is not reported: it may be
// healthy or may not exist.
func (s *State) noteUnitsLocked(node string, attrs json.RawMessage) {
	units := UnitsOf(attrs)
	if len(units) == 0 {
		return
	}
	if s.unitsSeen == nil {
		s.unitsSeen = map[string]map[string]bool{}
	}
	m := s.unitsSeen[node]
	if m == nil {
		m = map[string]bool{}
		s.unitsSeen[node] = m
	}
	for _, u := range units {
		m[u] = true
	}
}

// UnitReported says whether the agent of node has ever listed the unit as
// failed since the start: only then does the unit's absence from the list
// read as up.
func (s *State) UnitReported(node, unit string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.unitsSeen[node][unit]
}

// UnitsOf reads the unit list of server-status-go's systemd_failed_list
// attributes ({"units": ["backup.service"]}); nil when there is none.
func UnitsOf(attrs json.RawMessage) []string {
	if len(attrs) == 0 {
		return nil
	}
	var a struct {
		Units []string `json:"units"`
	}
	if json.Unmarshal(attrs, &a) != nil {
		return nil
	}
	return a.Units
}
