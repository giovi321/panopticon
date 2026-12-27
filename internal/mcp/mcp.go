// Package mcp serves Panopticon's tools to MCP clients over the
// streamable HTTP transport, stateless: each POST carries one JSON-RPC
// message or a batch and gets a JSON answer. It sits under /mcp behind the
// same sign-in as the API. The read-only tools always; the write tools only
// when a write toolset is set.
package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/giovi321/panopticon/internal/triage"
)

// ProtocolVersion is the newest MCP revision the server speaks.
const ProtocolVersion = "2025-06-18"

var supported = map[string]bool{"2025-06-18": true, "2025-03-26": true, "2024-11-05": true}

// Toolset is a set of tools besides the read-only toolbox.
type Toolset interface {
	Tools() []triage.Tool
	Find(name string) (triage.Tool, bool)
}

// Server answers MCP requests with the tools of a toolbox, and of a write
// toolset when there is one.
type Server struct {
	Tools *triage.Toolbox
	// Write holds the tools that change things (internal/mcpwrite); nil
	// serves the read-only tools alone.
	Write Toolset
	// Smart feeds the read-only SMART tools (list_smart_tests,
	// get_smart_review); nil leaves them out.
	Smart   SmartSource
	Version string
	// CallTimeout bounds one tool call. Default 30 s.
	CallTimeout time.Duration
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

const (
	codeParse          = -32700
	codeInvalidRequest = -32600
	codeNoMethod       = -32601
	codeInvalidParams  = -32602
)

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
	case http.MethodDelete:
		w.WriteHeader(http.StatusMethodNotAllowed) // stateless: no session to end
		return
	default:
		w.Header().Set("Allow", "POST")
		http.Error(w, "this MCP server answers POST only (no server-sent stream)", http.StatusMethodNotAllowed)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{codeInvalidRequest, "body too large"}})
		return
	}
	trimmed := []byte(string(raw))
	for len(trimmed) > 0 && (trimmed[0] == ' ' || trimmed[0] == '\n' || trimmed[0] == '\r' || trimmed[0] == '\t') {
		trimmed = trimmed[1:]
	}
	if len(trimmed) > 0 && trimmed[0] == '[' {
		var batch []rpcRequest
		if err := json.Unmarshal(trimmed, &batch); err != nil {
			writeJSON(w, http.StatusBadRequest, rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{codeParse, "parse error"}})
			return
		}
		var out []rpcResponse
		for _, req := range batch {
			if resp, ok := s.handle(r.Context(), req); ok {
				out = append(out, resp)
			}
		}
		if len(out) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	var req rpcRequest
	if err := json.Unmarshal(trimmed, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{codeParse, "parse error"}})
		return
	}
	resp, ok := s.handle(r.Context(), req)
	if !ok {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// handle answers one message; ok is false for a notification or a response,
// which get no answer.
func (s *Server) handle(ctx context.Context, req rpcRequest) (rpcResponse, bool) {
	if len(req.ID) == 0 || string(req.ID) == "null" {
		return rpcResponse{}, false
	}
	resp := rpcResponse{JSONRPC: "2.0", ID: req.ID}
	fail := func(code int, msg string) (rpcResponse, bool) {
		resp.Error = &rpcError{code, msg}
		return resp, true
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		return fail(codeInvalidRequest, "invalid request")
	}
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		v := ProtocolVersion
		if supported[p.ProtocolVersion] {
			v = p.ProtocolVersion
		}
		resp.Result = map[string]any{
			"protocolVersion": v,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "panopticon", "version": s.Version},
			"instructions":    s.instructions(),
		}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		tools := []map[string]any{}
		for _, t := range s.all() {
			tools = append(tools, map[string]any{
				"name":        t.Name,
				"description": t.Description,
				"inputSchema": t.Schema(),
				"annotations": annotations(t),
			})
		}
		resp.Result = map[string]any{"tools": tools}
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || p.Name == "" {
			return fail(codeInvalidParams, "params: name is required")
		}
		t, ok := s.find(p.Name)
		if !ok {
			return fail(codeInvalidParams, "unknown tool "+p.Name)
		}
		d := s.CallTimeout
		if d <= 0 {
			d = 30 * time.Second
		}
		cctx, cancel := context.WithTimeout(ctx, d)
		defer cancel()
		out, err := t.Run(cctx, p.Arguments)
		isErr := err != nil
		if isErr {
			out = err.Error()
		}
		resp.Result = map[string]any{"content": []map[string]any{{"type": "text", "text": out}}, "isError": isErr}
	default:
		return fail(codeNoMethod, "method not found: "+req.Method)
	}
	return resp, true
}

func (s *Server) all() []triage.Tool {
	var out []triage.Tool
	if s.Tools != nil {
		out = append(out, s.Tools.Tools()...)
	}
	if s.Smart != nil {
		out = append(out, smartTools{s.Smart}.Tools()...)
	}
	if s.Write != nil {
		out = append(out, s.Write.Tools()...)
	}
	return out
}

func (s *Server) find(name string) (triage.Tool, bool) {
	if s.Tools != nil {
		if t, ok := s.Tools.Find(name); ok {
			return t, true
		}
	}
	if s.Smart != nil {
		if t, ok := (smartTools{s.Smart}).Find(name); ok {
			return t, true
		}
	}
	if s.Write != nil {
		return s.Write.Find(name)
	}
	return triage.Tool{}, false
}

func (s *Server) instructions() string {
	const read = "Access to Panopticon, the homelab monitoring service: issues with their threads, the map of nodes and dependencies, last item values, and the homelab notes in the vault copy."
	if s.Write == nil {
		return read + " Nothing here changes anything."
	}
	return read + " Write tools change the dashboard pages, rules (create, edit, switch on and off, delete), mutes, snoozes and ignores, issue acknowledgements and notes, maintenance windows, the map (nodes, links and node bindings), the integration inbox, SMART self-tests and reviews, and probe checks (test, pause, resume). Every write is recorded with the name of the caller in the MCP activity log. A tool whose description starts with \"Destructive:\" deletes for good; ask the owner before calling one. Dashboard layouts are versioned: a bad layout can be rolled back."
}

// annotations are the MCP tool annotations: a read tool is readOnlyHint, a
// write tool says whether it destroys and whether a repeat is harmless.
func annotations(t triage.Tool) map[string]any {
	if !t.Write {
		return map[string]any{"readOnlyHint": true, "openWorldHint": false}
	}
	return map[string]any{"readOnlyHint": false, "destructiveHint": t.Destructive, "idempotentHint": t.Idempotent, "openWorldHint": false}
}
