package state

import (
	"sort"
	"time"
)

// FeatureConfig is the manifest feature that announces the config topic.
const FeatureConfig = "config"

// AgentConfig is the configuration an agent published: the JSON as received
// and when it arrived.
type AgentConfig struct {
	Node       string
	ReceivedAt time.Time
	Payload    []byte
}

// SetAgentConfig records a node's published configuration, replacing the
// previous one.
func (s *State) SetAgentConfig(node string, payload []byte, at time.Time) {
	s.mu.Lock()
	if s.agentConfigs == nil {
		s.agentConfigs = map[string]AgentConfig{}
	}
	s.agentConfigs[node] = AgentConfig{Node: node, ReceivedAt: at, Payload: append([]byte(nil), payload...)}
	s.mu.Unlock()
	s.notify()
}

// AgentConfigOf returns a node's published configuration; false when none.
func (s *State) AgentConfigOf(node string) (AgentConfig, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.agentConfigs[node]
	return c, ok
}

// Agents lists every node with an agent record, by node.
func (s *State) Agents() []Agent {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Agent, 0, len(s.agents))
	for node, a := range s.agents {
		c := a.clone()
		c.StaleAfterSeconds = int(s.staleForLocked(node) / time.Second)
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Node < out[j].Node })
	return out
}

// PublishesConfig says whether the agent's manifest names the config feature.
func (a Agent) PublishesConfig() bool {
	for _, f := range a.Features {
		if f == FeatureConfig {
			return true
		}
	}
	return false
}

// AgentConfigNodes lists the nodes with a stored config, by node.
func (s *State) AgentConfigNodes() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0, len(s.agentConfigs))
	for n := range s.agentConfigs {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}
