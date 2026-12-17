package ai

import (
	"strings"
	"testing"
)

func TestTriagePromptFollowsToolMode(t *testing.T) {
	rw := buildPrompt(Request{Kind: KindTriage}, ToolsReadWrite).system
	if !strings.Contains(rw, "snooze or unsnooze an issue") || !strings.Contains(rw, "every change you made") {
		t.Errorf("read-write prompt lost the change tools: %s", rw)
	}
	if rw != TriageSystemPrompt {
		t.Error("read-write prompt differs from TriageSystemPrompt")
	}
	read := buildPrompt(Request{Kind: KindTriage}, ToolsRead).system
	for _, bad := range []string{"snooze or unsnooze", "Destructive", "every change you made", "no change made"} {
		if strings.Contains(read, bad) {
			t.Errorf("read-only prompt mentions %q", bad)
		}
	}
	if !strings.Contains(read, "no tool that changes anything") || !strings.Contains(read, "read_doc") {
		t.Errorf("read-only prompt: %s", read)
	}
	off := buildPrompt(Request{Kind: KindTriage}, ToolsOff).system
	if strings.Contains(off, "read_doc") || strings.Contains(off, "snooze or unsnooze") || !strings.Contains(off, "no tools") {
		t.Errorf("off prompt: %s", off)
	}
	custom := buildPrompt(Request{Kind: KindTriage, Fields: map[string]any{"system": "own"}}, ToolsOff).system
	if custom != "own" {
		t.Errorf("a given system prompt was replaced: %q", custom)
	}
}
