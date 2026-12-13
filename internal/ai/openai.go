package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/giovi321/panopticon/internal/actor"
)

type oaiToolCall struct {
	ID       string `json:"id"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type oaiResponse struct {
	Choices []struct {
		Message      json.RawMessage `json:"message"`
		FinishReason string          `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int64    `json:"prompt_tokens"`
		CompletionTokens int64    `json:"completion_tokens"`
		Cost             *float64 `json:"cost"`
	} `json:"usage"`
	Model string `json:"model"`
}

type oaiMessage struct {
	Content   string        `json:"content"`
	ToolCalls []oaiToolCall `json:"tool_calls"`
}

func oaiTools(defs []ToolDef) []any {
	var out []any
	for _, d := range defs {
		out = append(out, map[string]any{"type": "function", "function": map[string]any{
			"name": d.Name, "description": d.Description, "parameters": toolSchema(d)}})
	}
	return out
}

// toolSchema is a tool's input schema with the object fields filled in.
func toolSchema(d ToolDef) map[string]any {
	return map[string]any{"type": "object", "properties": schemaProps(d.Schema),
		"required": append([]string{}, schemaRequired(d.Schema)...), "additionalProperties": false}
}

// runOpenAI serves openai, openrouter and openai-compatible: a chat
// completions endpoint with function calling.
func runOpenAI(ctx context.Context, b *apiBase, req Request) (Answer, error) {
	p := buildPrompt(req, toolMode(b.cfg.API))
	var tools toolRunner
	if p.tools {
		tools = newToolRunner(b.tools, toolMode(b.cfg.API))
	}
	msgs := []any{
		map[string]any{"role": "system", "content": p.systemText()},
		map[string]any{"role": "user", "content": p.user},
	}
	inPrice, outPrice, priced := b.cfg.API.prices(b.cfg.Type)
	var ans Answer
	var cost float64
	costKnown := true
	ctx = actor.With(ctx, ToolActor)
	for turn := 0; turn < b.maxTurns(); turn++ {
		if err := b.budgetErr(ans.TokensIn+ans.TokensOut, turn); err != nil {
			return ans, err
		}
		body := map[string]any{"model": b.modelFor(req), "messages": msgs}
		if len(tools.defs) > 0 {
			body["tools"] = oaiTools(tools.defs)
		}
		if b.cfg.Type == TypeOpenRouter {
			body["usage"] = map[string]any{"include": true}
		}
		data, err := b.post(ctx, b.endpoint+"/chat/completions", body, b.bearer())
		if err != nil {
			setCost(&ans, cost, costKnown)
			return ans, err
		}
		var resp oaiResponse
		if err := json.Unmarshal(data, &resp); err != nil || len(resp.Choices) == 0 {
			setCost(&ans, cost, costKnown)
			return ans, fmt.Errorf("%s: the answer has no choices", b.cfg.Type)
		}
		ans.TokensIn += resp.Usage.PromptTokens
		ans.TokensOut += resp.Usage.CompletionTokens
		ans.Model = resp.Model
		switch {
		case resp.Usage.Cost != nil:
			cost += *resp.Usage.Cost
		case priced:
			cost += (float64(resp.Usage.PromptTokens)*inPrice + float64(resp.Usage.CompletionTokens)*outPrice) / 1e6
		default:
			costKnown = false
			if b.cfg.Type == TypeOpenRouter {
				b.noCost.Do(func() {
					b.log.Warn("openrouter reported no cost and the target has no prices; the run counts but its cost is unknown, so the daily cap does not see it", "target", b.cfg.ID)
				})
			}
		}
		var msg oaiMessage
		json.Unmarshal(resp.Choices[0].Message, &msg)
		if len(msg.ToolCalls) > 0 {
			msgs = append(msgs, resp.Choices[0].Message)
			for _, c := range msg.ToolCalls {
				out, _ := tools.call(ctx, c.Function.Name, jsonRawOrEmpty(c.Function.Arguments))
				msgs = append(msgs, map[string]any{"role": "tool", "tool_call_id": c.ID, "content": out})
			}
			continue
		}
		setCost(&ans, cost, costKnown)
		switch resp.Choices[0].FinishReason {
		case "length":
			return ans, fmt.Errorf("%s hit the output limit", b.cfg.Type)
		case "content_filter":
			return ans, fmt.Errorf("%s declined the request", b.cfg.Type)
		}
		ans.Text = clipText(strings.TrimSpace(msg.Content), maxAnswer)
		if ans.Text == "" {
			return ans, noText(b.cfg.Type, resp.Choices[0].FinishReason)
		}
		return ans, nil
	}
	setCost(&ans, cost, costKnown)
	return ans, fmt.Errorf("no answer after %d requests", b.maxTurns())
}

func setCost(a *Answer, cost float64, known bool) {
	if known {
		c := cost
		a.CostUSD = &c
	}
}
