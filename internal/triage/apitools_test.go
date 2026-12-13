package triage

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/giovi321/panopticon/internal/ai"
)

func TestAPIToolsMarkExtraAsWrite(t *testing.T) {
	b, _, v := fixture(t)
	at := APITools{Box: &Toolbox{Src: b.Src, Vault: v}, Extra: &writeSource{}}
	var read, write int
	var wname string
	for _, d := range at.Tools() {
		if d.Write {
			write++
			wname = d.Name
		} else {
			read++
		}
	}
	if read == 0 || write != 1 {
		t.Fatalf("read %d write %d", read, write)
	}
	if _, err := at.Call(context.Background(), "nope", json.RawMessage("{}")); err == nil {
		t.Error("unknown tool ran")
	}
	if _, err := at.Call(context.Background(), wname, json.RawMessage(`{}`)); err != nil {
		t.Errorf("write tool: %v", err)
	}
	var _ ai.ToolSet = at
}
