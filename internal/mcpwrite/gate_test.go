package mcpwrite_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/mcpwrite"
)

// gateCall is one call of the Toolset's GateFeedback.
type gateCall struct {
	id                 int64
	verdict, note, via string
	actor              string
}

func gateRig(t *testing.T, calls *[]gateCall, fail error) *rig {
	t.Helper()
	return newRigWith(t, true, func(r *rig, ts *mcpwrite.Toolset) {
		ts.GateFeedback = func(ctx context.Context, id int64, verdict, note, via string) (any, error) {
			*calls = append(*calls, gateCall{id, verdict, note, via, actor.From(ctx)})
			if fail != nil {
				return nil, fail
			}
			return map[string]any{"id": 5, "decisionId": id, "verdict": verdict, "released": 1}, nil
		}
	})
}

func TestGateFeedbackAudited(t *testing.T) {
	var calls []gateCall
	r := gateRig(t, &calls, nil)
	tl := toolMap(r)["gate_feedback"]
	if tl == nil || tl["annotations"].(map[string]any)["readOnlyHint"] != false {
		t.Fatalf("gate_feedback is not a write tool: %v", tl)
	}
	out := r.ok("gate_feedback", `{"decision":12,"verdict":"missed","note":"real disk"}`)
	if !strings.Contains(out, `"released": 1`) {
		t.Fatalf("answer %s", out)
	}
	if len(calls) != 1 || calls[0].id != 12 || calls[0].verdict != "missed" || calls[0].note != "real disk" || calls[0].via != "mcp" || calls[0].actor != r.user {
		t.Fatalf("calls %+v", calls)
	}
	var ok bool
	for _, row := range r.audit() {
		if row.Tool == "gate_feedback" && row.Outcome == "ok" && row.Actor == r.user && strings.Contains(row.Arguments, `"verdict":"missed"`) {
			ok = true
		}
	}
	if !ok {
		t.Fatalf("no ok audit row: %+v", r.audit())
	}
	for _, bad := range []string{`{}`, `{"decision":0,"verdict":"missed"}`, `{"decision":1}`, `{"decision":1,"verdict":"missed","x":1}`} {
		r.refused("gate_feedback", bad, "")
	}
	if len(calls) != 1 {
		t.Fatalf("a bad call reached the gate: %+v", calls)
	}
}

func TestGateFeedbackErrorIsAudited(t *testing.T) {
	var calls []gateCall
	r := gateRig(t, &calls, errors.New("noise applies to a page that was sent"))
	r.refused("gate_feedback", `{"decision":3,"verdict":"noise"}`, "noise applies")
	var found bool
	for _, row := range r.audit() {
		if row.Tool == "gate_feedback" && row.Outcome == "error" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no error audit row: %+v", r.audit())
	}
}

func TestGateFeedbackRefusedForTriage(t *testing.T) {
	var calls []gateCall
	r := gateRig(t, &calls, nil)
	ts := &mcpwrite.Toolset{Audit: r.db, Now: r.clock, GateFeedback: func(context.Context, int64, string, string, string) (any, error) {
		calls = append(calls, gateCall{})
		return nil, nil
	}}
	tool, ok := ts.Find("gate_feedback")
	if !ok {
		t.Fatal("no gate_feedback")
	}
	for _, name := range []string{"triage", "Triage"} {
		_, err := tool.Run(actor.With(context.Background(), name), json.RawMessage(`{"decision":1,"verdict":"missed"}`))
		if err == nil || !strings.Contains(err.Error(), "triage does not") {
			t.Fatalf("%s: err %v", name, err)
		}
	}
	if len(calls) != 0 {
		t.Fatal("triage reached the gate")
	}
	rows := r.audit()
	if len(rows) != 2 || rows[0].Actor != "Triage" && rows[0].Actor != "triage" || rows[0].Outcome != "error" {
		t.Fatalf("audit %+v", rows)
	}
	// No GateFeedback function: the tool is left out.
	if _, ok := (&mcpwrite.Toolset{}).Find("gate_feedback"); ok {
		t.Fatal("tool offered without the gate")
	}
}
