package api

import (
	"net/http"

	"github.com/giovi321/panopticon/internal/state"
)

// agentView is GET /api/nodes/{id}/agent: what the node's server-status-go
// agent reported through the opt-in contract, plus the node's state.
type agentView struct {
	state.Agent
	State string `json:"state"`
}

func (s *Server) nodeAgent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	n, ok := s.State.Node(id)
	if !ok {
		writeJSONCode(w, http.StatusNotFound, map[string]string{"error": "no node " + id})
		return
	}
	a, ok := s.State.Agent(id)
	if !ok {
		writeJSONCode(w, http.StatusNotFound, map[string]string{"error": "node " + id + " has no agent record: its server-status-go agent does not send the Panopticon contract"})
		return
	}
	writeJSON(w, agentView{Agent: a, State: s.State.NodeState(n)})
}

// refreshNode asks a node's server-status-go agent to collect and publish at
// once, through its MQTT command topic. The answer is 202: the values arrive
// over MQTT, and the agent's reply shows up as lastCommand on
// GET /api/nodes/{id}/agent.
func (s *Server) refreshNode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	n, ok := s.State.Node(id)
	if !ok {
		writeJSONCode(w, http.StatusNotFound, map[string]string{"error": "no node " + id})
		return
	}
	if n.Source != "server-status" {
		writeJSONCode(w, http.StatusConflict, map[string]string{"error": "node " + id + " is not reported by server-status-go, so it has no agent to refresh"})
		return
	}
	if s.Refresh == nil {
		writeJSONCode(w, http.StatusServiceUnavailable, map[string]string{"error": "mqtt is off"})
		return
	}
	topic, err := s.Refresh(id)
	if err != nil {
		writeJSONCode(w, http.StatusServiceUnavailable, map[string]string{"error": "refresh not sent: " + err.Error()})
		return
	}
	writeJSONCode(w, http.StatusAccepted, map[string]string{"node": id, "command": "refresh", "topic": topic})
}
