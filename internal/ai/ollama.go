package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/giovi321/panopticon/internal/actor"
)

type ollamaResponse struct {
	Message struct {
		Content   string `json:"content"`
		ToolCalls []struct {
			Function struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			} `json:"function"`
		} `json:"tool_calls"`
	} `json:"message"`
	DoneReason      string `json:"done_reason"`
	PromptEvalCount int64  `json:"prompt_eval_count"`
	EvalCount       int64  `json:"eval_count"`
	Model           string `json:"model"`
}

// runOllama talks to Ollama's native chat endpoint, without streaming. The
// cost is zero: the model runs on a host of your own.
func runOllama(ctx context.Context, b *apiBase, req Request) (Answer, error) {
	p := buildPrompt(req, toolMode(b.cfg.API))
	var tools toolRunner
	if p.tools {
		tools = newToolRunner(b.tools, toolMode(b.cfg.API))
	}
	msgs := []any{
		map[string]any{"role": "system", "content": p.systemText()},
		map[string]any{"role": "user", "content": p.user},
	}
	zero := 0.0
	ans := Answer{CostUSD: &zero}
	ctx = actor.With(ctx, ToolActor)
	for turn := 0; turn < b.maxTurns(); turn++ {
		if err := b.budgetErr(ans.TokensIn+ans.TokensOut, turn); err != nil {
			return ans, err
		}
		body := map[string]any{"model": b.modelFor(req), "messages": msgs, "stream": false}
		if len(tools.defs) > 0 {
			body["tools"] = oaiTools(tools.defs)
		}
		data, err := b.post(ctx, b.endpoint+"/api/chat", body, b.bearer())
		if err != nil {
			return ans, err
		}
		var resp ollamaResponse
		if err := json.Unmarshal(data, &resp); err != nil {
			return ans, fmt.Errorf("ollama: the answer is not JSON")
		}
		ans.TokensIn += resp.PromptEvalCount
		ans.TokensOut += resp.EvalCount
		ans.Model = resp.Model
		if calls := resp.Message.ToolCalls; len(calls) > 0 {
			msgs = append(msgs, map[string]any{"role": "assistant", "content": resp.Message.Content, "tool_calls": toolCallsRaw(data)})
			for _, c := range calls {
				out, _ := tools.call(ctx, c.Function.Name, c.Function.Arguments)
				msgs = append(msgs, map[string]any{"role": "tool", "tool_name": c.Function.Name, "content": out})
			}
			continue
		}
		if resp.DoneReason == "length" {
			return ans, fmt.Errorf("ollama hit the output limit")
		}
		ans.Text = clipText(strings.TrimSpace(resp.Message.Content), maxAnswer)
		if ans.Text == "" {
			return ans, noText("ollama", resp.DoneReason)
		}
		return ans, nil
	}
	return ans, fmt.Errorf("no answer after %d requests", b.maxTurns())
}

// toolCallsRaw returns the tool_calls of the message as the server sent them,
// to be sent back unchanged.
func toolCallsRaw(data []byte) json.RawMessage {
	var m struct {
		Message struct {
			ToolCalls json.RawMessage `json:"tool_calls"`
		} `json:"message"`
	}
	json.Unmarshal(data, &m)
	return m.Message.ToolCalls
}
