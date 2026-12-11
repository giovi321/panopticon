package triage

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/giovi321/panopticon/internal/actor"
)

// fakeMessagesAPI emulates POST /v1/messages with streaming: each request
// gets the next scripted turn. No real API is called.
type fakeMessagesAPI struct {
	mu     sync.Mutex
	bodies []map[string]any
	header []http.Header
	turns  []func(w io.Writer)
}

func sse(w io.Writer, event string, data any) {
	b, _ := json.Marshal(data)
	fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
}

func start(w io.Writer, in int) {
	sse(w, "message_start", map[string]any{"type": "message_start", "message": map[string]any{
		"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-opus-5-5", "content": []any{},
		"stop_reason": nil, "usage": map[string]any{"input_tokens": in, "output_tokens": 1, "cache_creation_input_tokens": 1000, "cache_read_input_tokens": 0}}})
}

func toolTurn(name, input string) func(w io.Writer) {
	return func(w io.Writer) {
		start(w, 100)
		sse(w, "content_block_start", map[string]any{"type": "content_block_start", "index": 0,
			"content_block": map[string]any{"type": "tool_use", "id": "toolu_1", "name": name, "input": map[string]any{}}})
		sse(w, "content_block_delta", map[string]any{"type": "content_block_delta", "index": 0,
			"delta": map[string]any{"type": "input_json_delta", "partial_json": input}})
		sse(w, "content_block_stop", map[string]any{"type": "content_block_stop", "index": 0})
		sse(w, "message_delta", map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": "tool_use"}, "usage": map[string]any{"output_tokens": 50}})
		sse(w, "message_stop", map[string]any{"type": "message_stop"})
	}
}

func textTurn(text, stop string) func(w io.Writer) {
	return func(w io.Writer) {
		start(w, 200)
		sse(w, "content_block_start", map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "text", "text": ""}})
		sse(w, "content_block_delta", map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": text}})
		sse(w, "content_block_stop", map[string]any{"type": "content_block_stop", "index": 0})
		sse(w, "message_delta", map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": stop}, "usage": map[string]any{"output_tokens": 80}})
		sse(w, "message_stop", map[string]any{"type": "message_stop"})
	}
}

func (f *fakeMessagesAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/v1/messages" {
		http.NotFound(w, r)
		return
	}
	var body map[string]any
	json.NewDecoder(r.Body).Decode(&body)
	f.mu.Lock()
	n := len(f.bodies)
	f.bodies = append(f.bodies, body)
	f.header = append(f.header, r.Header.Clone())
	f.mu.Unlock()
	if n >= len(f.turns) {
		http.Error(w, `{"type":"error","error":{"type":"api_error","message":"no more turns"}}`, 500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	f.turns[n](w)
}

func apiTarget(t *testing.T, f *fakeMessagesAPI) *ClaudeAPI {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	b, _, v := fixture(t)
	return &ClaudeAPI{
		Client: NewClaudeAPI("test-key", srv.URL, option.WithMaxRetries(0)), Model: "claude-opus-5-5", Effort: "high",
		TokensPerIssue: 100000, InputPrice: 4, OutputPrice: 20, Fallbacks: true,
		Tools: &Toolbox{Src: b.Src, Vault: v},
	}
}

func TestClaudeAPILoop(t *testing.T) {
	f := &fakeMessagesAPI{turns: []func(io.Writer){
		toolTurn("read_doc", `{"path":"ops-notes/ORION.md"}`),
		textTurn("Likely sdb, see ops-notes/ORION.md", "end_turn"),
	}}
	c := apiTarget(t, f)
	b, _, _ := fixture(t)
	bd, _ := b.Build(7, "why?")
	ans, err := c.Run(context.Background(), Request{Session: NewSession(), Bundle: bd, Question: "why?"})
	if err != nil {
		t.Fatal(err)
	}
	if ans.Text != "Likely sdb, see ops-notes/ORION.md" {
		t.Errorf("text %q", ans.Text)
	}
	// Two requests: 100+1000+50 and 200+1000+80 tokens.
	if ans.Tokens != 2430 {
		t.Errorf("tokens %d", ans.Tokens)
	}
	wantCost := (300*4.0 + 2000*4*1.25 + 130*20.0) / 1e6
	if d := ans.CostUSD - wantCost; d > 1e-9 || d < -1e-9 {
		t.Errorf("cost %f, want %f", ans.CostUSD, wantCost)
	}
	if len(f.bodies) != 2 {
		t.Fatalf("%d requests", len(f.bodies))
	}
	first := f.bodies[0]
	if first["model"] != "claude-opus-5-5" || first["stream"] != true || first["fallbacks"] != "default" {
		t.Errorf("model, stream, fallbacks: %v %v %v", first["model"], first["stream"], first["fallbacks"])
	}
	if th, _ := first["thinking"].(map[string]any); th["type"] != "adaptive" {
		t.Errorf("thinking %v", first["thinking"])
	}
	if oc, _ := first["output_config"].(map[string]any); oc["effort"] != "high" {
		t.Errorf("output_config %v", first["output_config"])
	}
	if !strings.Contains(f.header[0].Get("anthropic-beta"), "server-side-fallback-2026-07-01") {
		t.Errorf("beta header %q", f.header[0].Get("anthropic-beta"))
	}
	sys, _ := first["system"].([]any)
	if len(sys) != 2 || sys[1].(map[string]any)["cache_control"] == nil || !strings.Contains(sys[1].(map[string]any)["text"].(string), "# Panopticon issue L7") {
		t.Errorf("system %v", sys)
	}
	tools, _ := first["tools"].([]any)
	if len(tools) != 10 || tools[0].(map[string]any)["eager_input_streaming"] != true {
		t.Errorf("tools %v", tools)
	}
	raw, _ := json.Marshal(f.bodies[1]["messages"])
	if !strings.Contains(string(raw), `"tool_result"`) || !strings.Contains(string(raw), "md0 is RAID1") || strings.Contains(string(raw), "hunter2") {
		t.Errorf("second request lacks the stripped tool result: %s", raw)
	}
}

func TestClaudeAPITokenBudget(t *testing.T) {
	f := &fakeMessagesAPI{turns: []func(io.Writer){
		toolTurn("search_docs", `{"query":"md0"}`),
		toolTurn("search_docs", `{"query":"md0"}`),
	}}
	c := apiTarget(t, f)
	c.TokensPerIssue = 1000 // the first request uses 1151
	b, _, _ := fixture(t)
	bd, _ := b.Build(7, "")
	ans, err := c.Run(context.Background(), Request{Session: NewSession(), Bundle: bd})
	if err == nil || !strings.Contains(err.Error(), "token budget") {
		t.Fatalf("err %v", err)
	}
	if len(f.bodies) != 1 || ans.CostUSD == 0 {
		t.Errorf("requests %d, cost %f", len(f.bodies), ans.CostUSD)
	}
}

func TestClaudeAPIRefusalAndErrors(t *testing.T) {
	f := &fakeMessagesAPI{turns: []func(io.Writer){textTurn("", "refusal")}}
	c := apiTarget(t, f)
	b, _, _ := fixture(t)
	bd, _ := b.Build(7, "")
	if _, err := c.Run(context.Background(), Request{Bundle: bd}); err == nil || !strings.Contains(err.Error(), "declined") {
		t.Errorf("refusal: %v", err)
	}
	c2 := apiTarget(t, &fakeMessagesAPI{})
	if _, err := c2.Run(context.Background(), Request{Bundle: bd}); err == nil || !strings.Contains(err.Error(), "500") {
		t.Errorf("api error: %v", err)
	}
}

// writeSource is a stand-in for the MCP write toolset.
type writeSource struct {
	actors []string
}

func (w *writeSource) Tools() []Tool {
	return []Tool{{
		Name: "snooze_issue", Description: "Snooze an issue", Write: true,
		Properties: map[string]any{"id": map[string]any{"type": "integer"}}, Required: []string{"id"},
		Run: func(ctx context.Context, in json.RawMessage) (string, error) {
			w.actors = append(w.actors, actor.From(ctx))
			return "snoozed", nil
		},
	}}
}

func (w *writeSource) Find(name string) (Tool, bool) {
	for _, t := range w.Tools() {
		if t.Name == name {
			return t, true
		}
	}
	return Tool{}, false
}

func TestClaudeAPIWriteTools(t *testing.T) {
	f := &fakeMessagesAPI{turns: []func(io.Writer){
		toolTurn("snooze_issue", `{"id":7}`),
		toolTurn("read_doc", `{"path":"ops-notes/ORION.md"}`),
		textTurn("Snoozed issue 7.", "end_turn"),
	}}
	c := apiTarget(t, f)
	ws := &writeSource{}
	c.Extra = ws
	b, _, _ := fixture(t)
	bd, _ := b.Build(7, "why?")
	ans, err := c.Run(actor.With(context.Background(), "someone-else"), Request{Session: NewSession(), Bundle: bd, Question: "why?"})
	if err != nil {
		t.Fatal(err)
	}
	if ans.Text != "Snoozed issue 7." {
		t.Errorf("text %q", ans.Text)
	}
	tools, _ := f.bodies[0]["tools"].([]any)
	names := map[string]bool{}
	for _, x := range tools {
		names[x.(map[string]any)["name"].(string)] = true
	}
	if len(tools) != 11 || !names["snooze_issue"] || !names["read_doc"] {
		t.Errorf("tools offered: %v", names)
	}
	if len(ws.actors) != 1 || ws.actors[0] != "triage" {
		t.Errorf("write tool actors %v", ws.actors)
	}
	raw, _ := json.Marshal(f.bodies[1]["messages"])
	if !strings.Contains(string(raw), "snoozed") {
		t.Errorf("write result not returned: %s", raw)
	}
	raw, _ = json.Marshal(f.bodies[2]["messages"])
	if !strings.Contains(string(raw), "md0 is RAID1") {
		t.Errorf("read tool broke: %s", raw)
	}
	sys, _ := f.bodies[0]["system"].([]any)
	if p := sys[0].(map[string]any)["text"].(string); strings.Contains(p, "You are read-only") || !strings.Contains(p, "Destructive:") {
		t.Errorf("system prompt %q", p)
	}
}

func TestSystemPromptNamesHolds(t *testing.T) {
	for _, want := range []string{"on hold", "node holds included"} {
		if !strings.Contains(SystemPrompt, want) {
			t.Errorf("SystemPrompt lacks %q", want)
		}
	}
}

func TestSystemPromptOwnNote(t *testing.T) {
	if !strings.Contains(SystemPrompt, `never answer "known" with the issue's own note`) {
		t.Errorf("SystemPrompt lacks the own-note rule")
	}
	if strings.Contains(strings.ToLower(SystemPrompt), "problem") {
		t.Errorf("SystemPrompt names a problem")
	}
}
