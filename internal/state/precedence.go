package state

import (
	"strings"
	"time"
)

// SourceServerStatus is the source of the server-status-go agents.
const SourceServerStatus = "server-status"

// SourceIntegrationPrefix starts the source of an integration instance:
// "integration:<instance id>".
const SourceIntegrationPrefix = "integration:"

// Availability ranks, highest first (decision 2026-12-08): the agent, then
// Panopticon's probes, then an integration. Other sources have no rank.
const (
	RankAgent       = 0
	RankProbe       = 1
	RankIntegration = 2
	rankNone        = 3
)

// AvailabilityRank is the rank of a source.
func AvailabilityRank(source string) int {
	switch {
	case source == SourceServerStatus:
		return RankAgent
	case source == SourceProbe:
		return RankProbe
	case strings.HasPrefix(source, SourceIntegrationPrefix):
		return RankIntegration
	}
	return rankNone
}

// rankSeenLocked records that a ranked source reported on the node.
func (s *State) rankSeenLocked(node, source string) {
	r := AvailabilityRank(source)
	if r >= RankIntegration {
		return
	}
	if s.rankSeen == nil {
		s.rankSeen = map[string][RankIntegration]time.Time{}
	}
	seen := s.rankSeen[node]
	seen[r] = s.now()
	s.rankSeen[node] = seen
}

// SetAvailabilityRanked records availability from a source that ranks
// below the agent and the probes: it is refused, and false returned, while
// a higher-ranked source has reported on the node within the node's stale
// time. That source then owns the node's availability; the lower-ranked
// view belongs in an item instead.
func (s *State) SetAvailabilityRanked(id, source string, online bool) bool {
	v := AvailOffline
	if online {
		v = AvailOnline
	}
	return s.SetAvailabilityValueRanked(id, source, v)
}

// SetAvailabilityValueRanked is SetAvailabilityRanked for any availability
// value (online, offline, off).
func (s *State) SetAvailabilityValueRanked(id, source, v string) bool {
	rank := AvailabilityRank(source)
	s.mu.Lock()
	if seen, ok := s.rankSeen[id]; ok {
		window := s.staleForLocked(id)
		now := s.now()
		for r := 0; r < rank && r < RankIntegration; r++ {
			if !seen[r].IsZero() && now.Sub(seen[r]) < window {
				s.mu.Unlock()
				return false
			}
		}
	}
	s.mu.Unlock()
	s.SetAvailabilityValue(id, source, v)
	return true
}
