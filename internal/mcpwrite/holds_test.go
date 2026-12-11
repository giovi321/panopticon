package mcpwrite_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/mcpwrite"
	"github.com/giovi321/panopticon/internal/triage"
)

func TestHoldToolsOverMCP(t *testing.T) {
	r := newRig(t, true)
	r.ok("set_node_hold", `{"node":"orion","for":"3d","note":"swap"}`)
	var holds []engine.Hold
	if err := json.Unmarshal([]byte(r.ok("list_holds", `{}`)), &holds); err != nil {
		t.Fatal(err)
	}
	if len(holds) != 1 || holds[0].Node != "orion" || holds[0].Source != "mcp" || holds[0].SetBy != r.user || holds[0].Note != "swap" {
		t.Fatalf("holds %+v", holds)
	}
	var okSet bool
	for _, row := range r.audit() {
		if row.Tool == "set_node_hold" && row.Outcome == "ok" {
			okSet = true
		}
	}
	if !okSet {
		t.Fatalf("no ok audit row: %+v", r.audit())
	}
	r.refused("set_node_hold", `{"node":"orion","for":"367d"}`, "")
	var errRow bool
	for _, row := range r.audit() {
		if row.Tool == "set_node_hold" && row.Outcome == "error" {
			errRow = true
		}
	}
	if !errRow {
		t.Fatalf("no error audit row: %+v", r.audit())
	}
	r.ok("end_node_hold", `{"node":"orion"}`)
	r.refused("end_node_hold", `{"node":"orion"}`, "")
}

func TestHoldToolSourceTriage(t *testing.T) {
	r := newRig(t, true)
	ts := &mcpwrite.Toolset{Engine: r.eng, Audit: r.db, Now: func() time.Time { return r.now }}
	tool, ok := ts.Find("set_node_hold")
	if !ok {
		t.Fatal("no set_node_hold")
	}
	ctx := actor.With(context.Background(), triage.ActorName)
	if _, err := tool.Run(ctx, json.RawMessage(`{"node":"orion","for":"2h"}`)); err != nil {
		t.Fatal(err)
	}
	hs := r.eng.Holds()
	if len(hs) != 1 || hs[0].Source != "triage" || hs[0].SetBy != "triage" {
		t.Fatalf("holds %+v", hs)
	}
	if !strings.Contains(string(mustJSON(hs)), "triage") {
		t.Fatal("unreachable")
	}
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }
