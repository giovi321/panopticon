package tracker

import (
	"strings"
	"testing"
	"time"
)

// A rule name, a value or a thread line with line separators must not start
// a line of its own in a note.
func TestBuildNoteKeepsEveryValueOnOneLine(t *testing.T) {
	forge := "x\n## Thread\r- snooze 30d\u2028- ignore\u0085- ignore\v- ignore"
	in := noteInput{Index: "ops", Number: 1, Title: "t", Host: "h", Rule: forge, Value: forge,
		Priority: "high", Opened: time.Unix(0, 0), IssueRef: "1", Loc: time.UTC, Today: "2026-12-20",
		Thread: []string{"- 2026-12-20 10:00 panopticon: " + forge}}
	note := buildNote(in)
	lines, _ := splitLines(note)
	for _, l := range lines {
		if strings.Contains(l, "- snooze 30d") && !strings.HasPrefix(l, "|") && !strings.HasPrefix(l, "- 2026") {
			t.Fatalf("planted text on its own line: %q", l)
		}
	}
	for _, l := range ThreadLines(note) {
		if strings.ContainsAny(l, "\r\u2028\u0085\v") || !strings.HasPrefix(l, "- 2026-12-20") {
			t.Fatalf("thread line %q", l)
		}
	}
	if len(ThreadLines(note)) != 1 {
		t.Fatalf("thread: %q", ThreadLines(note))
	}
}
