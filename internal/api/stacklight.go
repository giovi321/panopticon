package api

import (
	"io"
	"net/http"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/demo"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/stacklight"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/tracker"
)

// issueOut is an issue with its stack light tower.
type issueOut struct {
	engine.Issue
	Light *stacklight.Tower `json:"light,omitempty"`
	// NoteFields are read from the note on each request; left out without a
	// vault or a note.
	NoteFields *tracker.NoteFields `json:"noteFields,omitempty"`
	// Rule and NodeFacts are filled on the single-issue read for the Actions
	// section. NodeFacts is not called "node": the issue's own node id keeps
	// that name.
	Rule      any        `json:"rule,omitempty"`
	NodeFacts *NodeFacts `json:"nodeFacts,omitempty"`
	// Gate is the gate's newest decision on the issue, on the single-issue
	// read; left out before the gate decided anything.
	Gate *IssueGateInfo `json:"gate,omitempty"`
}

// noteLinked fills the issue's noteLink from the template.
func (s *Server) noteLinked(p engine.Issue) engine.Issue {
	if s.NoteLinkTemplate != "" && p.Note != "" {
		p.NoteLink = config.NoteLink(s.NoteLinkTemplate, p.Note)
	}
	return p
}

func (s *Server) withLight(p engine.Issue) issueOut {
	p = s.noteLinked(p)
	out := issueOut{Issue: p}
	if s.Light != nil {
		t := s.Light.IssueTower(p)
		out.Light = &t
	}
	return out
}

func (s *Server) withLights(ps []engine.Issue) []issueOut {
	out := make([]issueOut, 0, len(ps))
	for i := range ps {
		ps[i] = s.noteLinked(ps[i])
	}
	if s.Light == nil {
		for _, p := range ps {
			out = append(out, issueOut{Issue: p})
		}
		return out
	}
	set := s.Light.Settings()
	facts := s.Light.Facts(ps)
	for i, p := range ps {
		t := stacklight.ForIssue(set, facts[i])
		out = append(out, issueOut{Issue: p, Light: &t})
	}
	return out
}

// hostLights returns the node towers when host rows show the tower, nil
// otherwise, so the host list carries "light" only when it is wanted.
func (s *Server) hostLights() map[string]stacklight.Tower {
	if s.Light == nil || !s.Light.Settings().HostRows {
		return nil
	}
	snap, err := s.Light.Snapshot(nil)
	if err != nil {
		return nil
	}
	return snap.Nodes
}

type hostOut struct {
	state.Host
	Light *stacklight.Tower `json:"light,omitempty"`
}

type demoHostOut struct {
	demo.Host
	ID         string                 `json:"id"`
	Light      *stacklight.Tower      `json:"light,omitempty"`
	Containers *state.ContainerCounts `json:"containers,omitempty"`
}

func (s *Server) hostsWithLights() any {
	lights := s.hostLights()
	if s.Demo {
		hs := demo.Hosts()
		counts := map[string]*state.ContainerCounts{}
		for _, h := range s.State.Hosts() {
			counts[h.ID] = h.Containers
		}
		out := make([]demoHostOut, 0, len(hs))
		for _, h := range hs {
			o := demoHostOut{Host: h, ID: demo.HostID(h.Name), Containers: counts[demo.HostID(h.Name)]}
			if t, ok := lights[o.ID]; ok {
				o.Light = &t
			}
			out = append(out, o)
		}
		return out
	}
	hs := s.State.Hosts()
	out := make([]hostOut, 0, len(hs))
	for _, h := range hs {
		o := hostOut{Host: h}
		if t, ok := lights[h.ID]; ok {
			o.Light = &t
		}
		out = append(out, o)
	}
	return out
}

func (s *Server) noLight(w http.ResponseWriter) bool {
	if s.Light == nil {
		writeStatus(w, http.StatusServiceUnavailable, "stack light is off")
		return true
	}
	return false
}

// settingsOut is the stored settings plus what they leave without a lamp.
type settingsOut struct {
	stacklight.Settings
	Unlit []string `json:"unlit"`
}

func outSettings(set stacklight.Settings) settingsOut {
	u := set.Unlit()
	if u == nil {
		u = []string{}
	}
	return settingsOut{Settings: set, Unlit: u}
}

func (s *Server) getLightSettings(w http.ResponseWriter, r *http.Request) {
	if s.noLight(w) {
		return
	}
	writeJSON(w, outSettings(s.Light.Settings()))
}

// readSettings reads a full or partial settings body over the current
// settings and validates it; a 400 names the field.
func (s *Server) readSettings(w http.ResponseWriter, r *http.Request) (stacklight.Settings, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	if err != nil {
		badRequest(w, "body: "+err.Error())
		return stacklight.Settings{}, false
	}
	set, err := stacklight.ParseOver(s.Light.Settings(), body)
	if err != nil {
		badRequest(w, err.Error())
		return stacklight.Settings{}, false
	}
	if err := set.CheckBroker(); err != nil {
		badRequest(w, err.Error())
		return stacklight.Settings{}, false
	}
	return set, true
}

func (s *Server) putLightSettings(w http.ResponseWriter, r *http.Request) {
	if s.noLight(w) {
		return
	}
	set, ok := s.readSettings(w, r)
	if !ok {
		return
	}
	saved, err := s.Light.Put(set)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, outSettings(saved))
}

// lightOut is the estate tower with the settings it was computed with.
type lightOut struct {
	Settings settingsOut      `json:"settings"`
	Estate   stacklight.Tower `json:"estate"`
	// Nodes are the towers of the fleet table's hosts by node id, for the
	// dashboard's stack light card set to one node. GET only.
	Nodes map[string]stacklight.Tower `json:"nodes,omitempty"`
}

func (s *Server) getLight(w http.ResponseWriter, r *http.Request) {
	out, err := s.StackLight()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, out)
}

// StackLight is the answer of GET /api/stacklight; the MCP tool
// get_stack_light calls it.
func (s *Server) StackLight() (any, error) {
	if s.Light == nil {
		return nil, unavailable("stack light is off")
	}
	snap, err := s.Light.Snapshot(nil)
	if err != nil {
		return nil, err
	}
	return lightOut{Settings: outSettings(snap.Settings), Estate: snap.Estate, Nodes: snap.Nodes}, nil
}

// previewLight computes the estate tower now with draft settings, without
// saving them: the Settings screen's live preview.
func (s *Server) previewLight(w http.ResponseWriter, r *http.Request) {
	if s.noLight(w) {
		return
	}
	set, ok := s.readSettings(w, r)
	if !ok {
		return
	}
	snap, err := s.Light.Snapshot(&set)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, lightOut{Settings: outSettings(set), Estate: snap.Estate})
}

// ackIssue is called by the issue page when it opens: the issue
// counts as seen and its lamps stop blinking. With ackOnOpen switched off
// it changes nothing and answers the issue as it is.
func (s *Server) ackIssue(w http.ResponseWriter, r *http.Request) {
	if s.noEngine(w) {
		return
	}
	id, ok := s.pathIssue(w, r)
	if !ok {
		return
	}
	p, err := s.AckIssue(id)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, s.withLight(p))
}

// AckIssue marks an issue as seen, as POST /api/issues/{ref}/ack does: with
// ackOnOpen switched off it changes nothing and returns the issue as it is.
// The MCP tool ack_issue calls it.
func (s *Server) AckIssue(id int64) (engine.Issue, error) {
	if s.Light == nil || s.Light.Settings().AckOnOpen {
		return s.Engine.Acknowledge(id)
	}
	return s.Engine.Issue(id)
}

// ackOnDecision acknowledges an issue after a decision, when the settings
// say a decision counts. A failure here does not undo the decision.
func (s *Server) ackOnDecision(id int64) (engine.Issue, bool) {
	if s.Engine == nil || (s.Light != nil && !s.Light.Settings().AckOnDecision) {
		return engine.Issue{}, false
	}
	p, err := s.Engine.Acknowledge(id)
	return p, err == nil
}

// DemoNodes lists the sample hosts of -demo for the stack light.
func DemoNodes() []stacklight.NodeFacts {
	hs := demo.Hosts()
	out := make([]stacklight.NodeFacts, 0, len(hs))
	for _, h := range hs {
		st := h.State
		if st == "warning" {
			st = "up"
		}
		out = append(out, stacklight.NodeFacts{ID: demo.HostID(h.Name), Name: h.Name, State: st})
	}
	return out
}

// LiveNodes lists the hosts of the fleet table for the stack light.
func LiveNodes(st *state.State) func() []stacklight.NodeFacts {
	return func() []stacklight.NodeFacts {
		hs := st.Hosts()
		out := make([]stacklight.NodeFacts, 0, len(hs))
		for _, h := range hs {
			out = append(out, stacklight.NodeFacts{ID: h.ID, Name: h.Name, State: h.State})
		}
		return out
	}
}
