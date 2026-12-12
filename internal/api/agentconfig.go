package api

import (
	"encoding/json"
	"net/http"
	"sort"
	"time"
)

// agentConfigRow is one agent of the Agents section: what it is, whether it
// can publish its config, and the config when it has.
type agentConfigRow struct {
	Node            string          `json:"node"`
	Version         string          `json:"version,omitempty"`
	PublishesConfig bool            `json:"publishesConfig"`
	ReceivedAt      *time.Time      `json:"receivedAt,omitempty"`
	Config          json.RawMessage `json:"config,omitempty"`
}

// merged is a stored payload with receivedAt added; a payload that is not a
// JSON object is withheld.
func merged(payload []byte, at time.Time) (json.RawMessage, bool) {
	var m map[string]json.RawMessage
	if json.Unmarshal(payload, &m) != nil || m == nil {
		return nil, false
	}
	t, _ := json.Marshal(at)
	m["receivedAt"] = t
	out, err := json.Marshal(m)
	return out, err == nil
}

// GET /api/agents/configs lists every node that has an agent or a stored
// config, by node: the payload as received plus receivedAt.
func (s *Server) agentConfigs(w http.ResponseWriter, r *http.Request) {
	rows := map[string]*agentConfigRow{}
	var order []string
	get := func(node string) *agentConfigRow {
		if row, ok := rows[node]; ok {
			return row
		}
		row := &agentConfigRow{Node: node}
		rows[node] = row
		order = append(order, node)
		return row
	}
	for _, a := range s.State.Agents() {
		row := get(a.Node)
		row.Version = a.Version
		row.PublishesConfig = a.PublishesConfig()
	}
	for _, node := range s.State.AgentConfigNodes() {
		c, _ := s.State.AgentConfigOf(node)
		_, hasAgent := rows[node]
		row := get(node)
		if out, ok := merged(c.Payload, c.ReceivedAt); ok {
			at := c.ReceivedAt
			row.ReceivedAt, row.Config = &at, out
			// The manifest decides while there is one: a host downgraded
			// to an agent without the feature keeps its last config shown
			// as old, not as published.
			if !hasAgent {
				row.PublishesConfig = true
			}
		}
	}
	out := make([]agentConfigRow, 0, len(order))
	sort.Strings(order)
	for _, n := range order {
		out = append(out, *rows[n])
	}
	writeJSON(w, out)
}

// GET /api/agents/{node}/config is the payload the agent published plus
// receivedAt; 404 when the node never published one.
func (s *Server) agentConfig(w http.ResponseWriter, r *http.Request) {
	c, ok := s.State.AgentConfigOf(r.PathValue("node"))
	if ok {
		if out, good := merged(c.Payload, c.ReceivedAt); good {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(out)
			return
		}
	}
	writeJSONCode(w, http.StatusNotFound, map[string]string{"error": "no config published"})
}
