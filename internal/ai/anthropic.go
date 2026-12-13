package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/anthropics/anthropic-sdk-go/v2/packages/param"

	"github.com/giovi321/panopticon/internal/actor"
)

// runAnthropic runs the tool loop against the Messages API with the Anthropic
// Go SDK: streaming, adaptive thinking, the bundle cached in the system
// prompt. The connections go through the guarded client.
func runAnthropic(ctx context.Context, b *apiBase, req Request) (Answer, error) {
	// The credentials and headers come from the target only, never from the
	// process environment (ANTHROPIC_API_KEY, ANTHROPIC_CUSTOM_HEADERS).
	opts := []option.RequestOption{option.WithoutEnvironmentDefaults(), option.WithHTTPClient(b.client), option.WithBaseURL(b.endpoint)}
	if b.key != nil {
		opts = append(opts, option.WithAPIKey(b.key.Reveal()))
	}
	client := anthropic.NewClient(append(opts, b.sdk...)...)

	p := buildPrompt(req, toolMode(b.cfg.API))
	var tools toolRunner
	if p.tools {
		tools = newToolRunner(b.tools, toolMode(b.cfg.API))
	}
	var toolParams []anthropic.BetaToolUnionParam
	for _, d := range tools.defs {
		tp := anthropic.BetaToolParam{
			Name:                d.Name,
			Description:         anthropic.String(d.Description),
			EagerInputStreaming: param.NewOpt(true),
			InputSchema:         anthropic.BetaToolInputSchemaParam{Properties: schemaProps(d.Schema), Required: schemaRequired(d.Schema)},
		}
		toolParams = append(toolParams, anthropic.BetaToolUnionParam{OfTool: &tp})
	}
	system := []anthropic.BetaTextBlockParam{{Text: p.system}}
	if p.bundle != "" {
		system = append(system, anthropic.BetaTextBlockParam{Text: "Context bundle:\n\n" + p.bundle, CacheControl: anthropic.NewBetaCacheControlEphemeralParam()})
	}
	msgs := []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(p.user))}
	inPrice, outPrice, priced := b.cfg.API.prices(b.cfg.Type)
	var cost float64
	var ans Answer
	finish := func() {
		if priced {
			c := cost
			ans.CostUSD = &c
		}
	}
	ctx = actor.With(ctx, ToolActor)
	for turn := 0; turn < b.maxTurns(); turn++ {
		if err := b.budgetErr(ans.TokensIn+ans.TokensOut, turn); err != nil {
			finish()
			return ans, err
		}
		params := anthropic.BetaMessageNewParams{
			Model:     b.modelFor(req),
			MaxTokens: 32000,
			System:    system,
			Messages:  msgs,
			Tools:     toolParams,
		}
		if req.Kind == KindProbe {
			params.MaxTokens = 256
		} else {
			params.Thinking = anthropic.BetaThinkingConfigParamUnion{OfAdaptive: &anthropic.BetaThinkingConfigAdaptiveParam{}}
			if e := b.cfg.API.Effort; e != "" {
				params.OutputConfig = anthropic.BetaOutputConfigParam{Effort: anthropic.BetaOutputConfigEffort(e)}
			}
		}
		stream := client.Beta.Messages.NewStreaming(ctx, params)
		msg := anthropic.BetaMessage{}
		for stream.Next() {
			if err := msg.Accumulate(stream.Current()); err != nil {
				stream.Close()
				finish()
				return ans, fmt.Errorf("anthropic stream: %w", err)
			}
		}
		err := stream.Err()
		stream.Close()
		u := msg.Usage
		ans.TokensIn += u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens
		ans.TokensOut += u.OutputTokens
		cost += (float64(u.InputTokens)*inPrice + float64(u.CacheCreationInputTokens)*inPrice*1.25 +
			float64(u.CacheReadInputTokens)*inPrice*0.1 + float64(u.OutputTokens)*outPrice) / 1e6
		if err != nil {
			finish()
			var apierr *anthropic.Error
			if errors.As(err, &apierr) {
				return ans, httpFailure(b.cfg.Type, apierr.StatusCode, apierr.Error())
			}
			return ans, fmt.Errorf("anthropic: %w", err)
		}
		var text []string
		var uses []anthropic.BetaToolUseBlock
		for _, blk := range msg.Content {
			switch v := blk.AsAny().(type) {
			case anthropic.BetaTextBlock:
				if s := strings.TrimSpace(v.Text); s != "" {
					text = append(text, s)
				}
			case anthropic.BetaToolUseBlock:
				uses = append(uses, v)
			}
		}
		switch msg.StopReason {
		case anthropic.BetaStopReasonRefusal:
			finish()
			return ans, errors.New("anthropic declined the request")
		case anthropic.BetaStopReasonMaxTokens:
			finish()
			return ans, errors.New("anthropic hit max_tokens")
		case anthropic.BetaStopReasonToolUse:
		default:
			finish()
			ans.Text = clipText(strings.Join(text, "\n\n"), maxAnswer)
			if ans.Text == "" {
				return ans, noText(b.cfg.Type, string(msg.StopReason))
			}
			return ans, nil
		}
		msgs = append(msgs, msg.ToParam())
		var results []anthropic.BetaContentBlockParamUnion
		for _, tu := range uses {
			out, isErr := tools.call(ctx, tu.Name, json.RawMessage(tu.JSON.Input.Raw()))
			results = append(results, anthropic.NewBetaToolResultBlock(tu.ID, out, isErr))
		}
		msgs = append(msgs, anthropic.NewBetaUserMessage(results...))
	}
	finish()
	return ans, fmt.Errorf("no answer after %d requests", b.maxTurns())
}
