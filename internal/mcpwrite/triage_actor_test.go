package mcpwrite_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/mcpwrite"
	"github.com/giovi321/panopticon/internal/ruleops"
	"github.com/giovi321/panopticon/internal/triage"
)

// TestClaudeAPITargetWritesAsTriage runs the Claude API target against a
// fake Messages API whose model calls mute_rule, with the real write toolset
// behind it: triage is refused mute_rule, and the refused call must leave an
// audit row with the actor "triage".
func TestClaudeAPITargetWritesAsTriage(t *testing.T) {
	r := newRig(t, true)
	out := r.ok("create_rule", `{"rule":{"name":"CPU high","selector":{"node":"*","key":"cpu_usage"},"raise":"[VALUE] > 90","raiseFor":"5m","clear":"[VALUE] < 80","clearFor":"5m","routes":{"raised":["telegram"]}}}`)
	var made struct{ ID int64 }
	if err := json.Unmarshal([]byte(out), &made); err != nil || made.ID == 0 {
		t.Fatalf("%s %v", out, err)
	}
	calls := 0
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(ev string, d any) {
			b, _ := json.Marshal(d)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev, b)
		}
		send("message_start", map[string]any{"type": "message_start", "message": map[string]any{
			"id": "m", "type": "message", "role": "assistant", "model": "x", "content": []any{},
			"usage": map[string]any{"input_tokens": 10, "output_tokens": 1}}})
		calls++
		block, delta, stop := map[string]any{"type": "text", "text": ""}, map[string]any{"type": "text_delta", "text": "Muted rule."}, "end_turn"
		if calls == 1 {
			block = map[string]any{"type": "tool_use", "id": "toolu_1", "name": "mute_rule", "input": map[string]any{}}
			delta = map[string]any{"type": "input_json_delta", "partial_json": fmt.Sprintf(`{"id":%d,"for":"3d"}`, made.ID)}
			stop = "tool_use"
		}
		send("content_block_start", map[string]any{"type": "content_block_start", "index": 0, "content_block": block})
		send("content_block_delta", map[string]any{"type": "content_block_delta", "index": 0, "delta": delta})
		send("content_block_stop", map[string]any{"type": "content_block_stop", "index": 0})
		send("message_delta", map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": stop}, "usage": map[string]any{"output_tokens": 5}})
		send("message_stop", map[string]any{"type": "message_stop"})
		io.Copy(io.Discard, req.Body)
	}))
	t.Cleanup(api.Close)

	ts := &mcpwrite.Toolset{Rules: &ruleops.Ops{Engine: r.eng, Now: func() time.Time { return r.now }, KnownChannel: func(id string) bool { return id == "telegram" }}, Engine: r.eng, Audit: r.db, Now: func() time.Time { return r.now }}
	c := &triage.ClaudeAPI{
		Client: triage.NewClaudeAPI("k", api.URL, option.WithMaxRetries(0)), Model: "m", Effort: "low",
		Tools: &triage.Toolbox{Src: triage.Sources{Issues: r.eng, State: r.st}}, Extra: ts,
	}
	ans, err := c.Run(context.Background(), triage.Request{Session: triage.NewSession(), Bundle: &triage.Bundle{Text: "bundle"}, Question: "q"})
	if err != nil || !strings.Contains(ans.Text, "Muted") {
		t.Fatalf("%q %v", ans.Text, err)
	}
	var found bool
	for _, row := range r.audit() {
		if row.Tool == "mute_rule" {
			found = true
			// Triage is refused mute_rule; the refusal is audited under its actor.
			if row.Actor != "triage" || row.Outcome != "error" {
				t.Errorf("audit row %+v", row)
			}
		}
	}
	if !found {
		t.Fatalf("no mute_rule audit row: %+v", r.audit())
	}
}

// TestTriageOverrideSource: a limit set under the actor "triage" stores the
// source "triage"; any other actor stores "mcp".
func TestTriageOverrideSource(t *testing.T) {
	r := newRig(t, true)
	out := r.ok("create_rule", `{"rule":{"name":"CPU high","selector":{"node":"*","key":"cpu_usage"},"raise":"[VALUE] > 90","raiseFor":"5m","clear":"[VALUE] < 80","clearFor":"5m"}}`)
	var made struct{ ID int64 }
	if err := json.Unmarshal([]byte(out), &made); err != nil || made.ID == 0 {
		t.Fatalf("%s %v", out, err)
	}
	ts := &mcpwrite.Toolset{Rules: &ruleops.Ops{Engine: r.eng, Now: func() time.Time { return r.now }}, Engine: r.eng, Audit: r.db, Now: func() time.Time { return r.now }}
	tool, ok := ts.Find("set_rule_override")
	if !ok {
		t.Fatal("no set_rule_override")
	}
	ctx := actor.With(context.Background(), "triage")
	if _, err := tool.Run(ctx, json.RawMessage(fmt.Sprintf(`{"id":%d,"node":"orion","raise":"[VALUE] > 95"}`, made.ID))); err != nil {
		t.Fatal(err)
	}
	rs, _ := r.eng.Rules()
	for _, ru := range rs {
		if ru.ID == made.ID && (len(ru.Overrides) != 1 || ru.Overrides[0].Source != "triage" || ru.Overrides[0].SetBy != "triage") {
			t.Errorf("%+v", ru.Overrides)
		}
	}
}
