package api

import (
	"encoding/json"
	"github.com/giovi321/panopticon/internal/docker"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/giovi321/panopticon/internal/topo"
)

// mapNode is one node of GET /api/map: its map fields plus its current state.
type mapNode struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Kind     string    `json:"kind"`
	Origin   string    `json:"origin"`
	Source   string    `json:"source"`
	Doc      string    `json:"doc"`
	Tags     []string  `json:"tags"`
	Address  string    `json:"address"`
	X        *float64  `json:"x"`
	Y        *float64  `json:"y"`
	State    string    `json:"state"`
	LastSeen time.Time `json:"lastSeen,omitzero"`
	// Issues counts the node's open and snoozed issues.
	Issues int `json:"issues"`
	// FoldedInto is the issue this node's failure is folded into, or null.
	FoldedInto *int64 `json:"foldedInto"`
	// Bindings counts the source entities the node is bound to, and
	// BindingsMissing those that no longer exist. Unbound is set on a node
	// with no binding and no source of its own.
	Bindings        int  `json:"bindings"`
	BindingsMissing int  `json:"bindingsMissing"`
	Unbound         bool `json:"unbound"`
	// Detail is the short state phrase of a container or stack ("restarting",
	// "exited (137)", "3 of 4 running"); empty otherwise.
	Detail string `json:"detail,omitempty"`
	// GoneSince is when a container or stack left its host's list.
	GoneSince time.Time `json:"goneSince,omitzero"`
	// HeldUntil is the end of the node's hold; SnoozedUntil is the latest
	// snooze end when every counted issue of the node is snoozed.
	HeldUntil    time.Time `json:"heldUntil,omitzero"`
	SnoozedUntil time.Time `json:"snoozedUntil,omitzero"`
}

type mapView struct {
	Nodes []mapNode   `json:"nodes"`
	Links []topo.Link `json:"links"`
}

func (s *Server) noMap(w http.ResponseWriter) bool {
	if s.Map == nil {
		writeJSONCode(w, http.StatusServiceUnavailable, map[string]string{"error": "map is off"})
		return true
	}
	return false
}

func writeJSONCode(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func (s *Server) mapNodeView(id string, open map[string]int, folded map[string]int64) (mapNode, bool) {
	n, ok := s.State.Node(id)
	if !ok {
		return mapNode{}, false
	}
	v := mapNode{ID: n.ID, Name: n.Name, Kind: n.Kind, Origin: n.Origin, Source: n.Source, Doc: n.Doc,
		Tags: n.Tags, Address: n.Address, X: n.X, Y: n.Y, State: s.State.NodeState(n), LastSeen: n.LastSeen,
		Issues: open[n.ID], GoneSince: n.GoneSince}
	if n.Source == docker.Source {
		v.Detail = dockerDetail(n, itemsByKey(s.State.Items(n.ID)))
	}
	if v.Tags == nil {
		v.Tags = []string{}
	}
	if pid, ok := folded[n.ID]; ok {
		v.FoldedInto = &pid
	}
	return v, true
}

func (s *Server) pauses() (held, snoozed map[string]time.Time) {
	if s.Engine == nil {
		return nil, nil
	}
	return s.Engine.NodePauses()
}

func (s *Server) summary() (map[string]int, map[string]int64) {
	if s.Engine == nil {
		return map[string]int{}, map[string]int64{}
	}
	return s.Engine.NodeSummary()
}

func (s *Server) getMap(w http.ResponseWriter, r *http.Request) {
	if s.noMap(w) {
		return
	}
	open, folded := s.summary()
	out := mapView{Nodes: []mapNode{}, Links: s.Map.Links()}
	sm := s.bindingSummary()
	held, snoozed := s.pauses()
	for _, n := range s.State.Nodes() {
		if v, ok := s.mapNodeView(n.ID, open, folded); ok {
			v.HeldUntil, v.SnoozedUntil = held[n.ID], snoozed[n.ID]
			withBindings(&v, n, sm)
			out.Nodes = append(out.Nodes, v)
		}
	}
	writeJSON(w, out)
}

func (s *Server) writeNode(w http.ResponseWriter, code int, id string) {
	open, folded := s.summary()
	v, _ := s.mapNodeView(id, open, folded)
	held, snoozed := s.pauses()
	v.HeldUntil, v.SnoozedUntil = held[id], snoozed[id]
	if n, ok := s.State.Node(id); ok {
		withBindings(&v, n, s.bindingSummary())
	}
	writeJSONCode(w, code, v)
}

func (s *Server) createMapNode(w http.ResponseWriter, r *http.Request) {
	if s.noMap(w) {
		return
	}
	var in topo.NodeInput
	if !decodeBody(w, r, &in) {
		return
	}
	n, err := s.Map.CreateNode(in)
	if err != nil {
		writeErr(w, err)
		return
	}
	s.writeNode(w, http.StatusCreated, n.ID)
}

// decodeFields reads a PATCH body as a JSON object of fields; the map checks
// which fields it accepts.
func decodeFields(w http.ResponseWriter, r *http.Request) (map[string]json.RawMessage, bool) {
	var fields map[string]json.RawMessage
	if !decodeBody(w, r, &fields) {
		return nil, false
	}
	if fields == nil {
		badRequest(w, "body: a JSON object is required")
		return nil, false
	}
	return fields, true
}

func (s *Server) patchMapNode(w http.ResponseWriter, r *http.Request) {
	if s.noMap(w) {
		return
	}
	fields, ok := decodeFields(w, r)
	if !ok {
		return
	}
	n, err := s.Map.PatchNode(r.PathValue("id"), fields)
	if err != nil {
		writeErr(w, err)
		return
	}
	s.writeNode(w, http.StatusOK, n.ID)
}

func (s *Server) deleteMapNode(w http.ResponseWriter, r *http.Request) {
	if s.noMap(w) {
		return
	}
	if err := s.Map.DeleteNode(r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	s.forgetBindings(r.PathValue("id"))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) createMapLink(w http.ResponseWriter, r *http.Request) {
	if s.noMap(w) {
		return
	}
	var in topo.LinkInput
	if !decodeBody(w, r, &in) {
		return
	}
	l, err := s.Map.CreateLink(in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSONCode(w, http.StatusCreated, l)
}

func linkID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		badRequest(w, "id must be a positive number")
		return 0, false
	}
	return id, true
}

func (s *Server) patchMapLink(w http.ResponseWriter, r *http.Request) {
	if s.noMap(w) {
		return
	}
	id, ok := linkID(w, r)
	if !ok {
		return
	}
	fields, ok := decodeFields(w, r)
	if !ok {
		return
	}
	l, err := s.Map.PatchLink(id, fields)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, l)
}

func (s *Server) deleteMapLink(w http.ResponseWriter, r *http.Request) {
	if s.noMap(w) {
		return
	}
	id, ok := linkID(w, r)
	if !ok {
		return
	}
	if err := s.Map.DeleteLink(id); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// importMap takes the whole outage-dependencies.json file as the body.
func (s *Server) importMap(w http.ResponseWriter, r *http.Request) {
	if s.noMap(w) {
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		badRequest(w, "body: "+err.Error())
		return
	}
	res, err := s.Map.Import(body)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, res)
}
