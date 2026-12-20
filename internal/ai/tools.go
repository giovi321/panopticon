package ai

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/giovi321/panopticon/internal/actor"
)

// ToolActor is the actor the tool calls of an API target run as, so the audit
// rows of the write tools name it.
const ToolActor = actor.Triage

// Tool modes of an API target.
const (
	ToolsOff       = "off"
	ToolsRead      = "read"
	ToolsReadWrite = "read-write"
)

// ToolDef describes one tool an API target may offer the model. Schema is
// the JSON schema of the input object; Write marks a tool that changes
// something.
type ToolDef struct {
	Name, Description string
	Schema            map[string]any
	Write             bool
}

// ToolSet is the tools of Panopticon, as the process wires them in. The
// target offers only the ones its tool mode allows and refuses a call to any
// other name.
type ToolSet interface {
	Tools() []ToolDef
	Call(ctx context.Context, name string, input json.RawMessage) (string, error)
}

// visibleTools is the tools of ts a target in mode may offer.
func visibleTools(ts ToolSet, mode string) []ToolDef {
	if ts == nil || mode == ToolsOff {
		return nil
	}
	var out []ToolDef
	for _, d := range ts.Tools() {
		if d.Write && mode != ToolsReadWrite {
			continue
		}
		out = append(out, d)
	}
	return out
}

func toolMode(c *APIConfig) string {
	if c == nil || c.Tools == "" {
		return ToolsRead
	}
	return c.Tools
}

// toolRunner runs the calls of one Run.
type toolRunner struct {
	ts   ToolSet
	defs []ToolDef
}

func newToolRunner(ts ToolSet, mode string) toolRunner {
	return toolRunner{ts: ts, defs: visibleTools(ts, mode)}
}

// call runs one tool call. A name that was not offered, bad JSON and a
// failing tool become an error result for the model, never a failed run.
func (r toolRunner) call(ctx context.Context, name string, input json.RawMessage) (string, bool) {
	if !slices.ContainsFunc(r.defs, func(d ToolDef) bool { return d.Name == name }) {
		return "unknown tool " + name, true
	}
	if len(input) == 0 {
		input = json.RawMessage("{}")
	}
	if !json.Valid(input) {
		return "INVALID_JSON: the tool input was not valid JSON; send it again", true
	}
	out, err := r.ts.Call(ctx, name, input)
	if err != nil {
		return "error: " + err.Error(), true
	}
	return out, false
}

// schemaProps and schemaRequired read the parts of a tool's input schema.
func schemaProps(s map[string]any) map[string]any {
	p, _ := s["properties"].(map[string]any)
	if p == nil {
		p = map[string]any{}
	}
	return p
}

func schemaRequired(s map[string]any) []string {
	switch v := s["required"].(type) {
	case []string:
		return v
	case []any:
		var out []string
		for _, x := range v {
			if str, ok := x.(string); ok {
				out = append(out, str)
			}
		}
		return out
	}
	return nil
}
