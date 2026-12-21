package gate

import (
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/channels"
)

func TestParseReplyFence(t *testing.T) {
	text := "Here is my answer.\n```json\n[{\"event\": 11, \"decision\": \"hold\", \"reason\": \"runner failure\", \"attach_to\": null, \"confidence\": \"high\", \"recheck_in\": \"6h\"},\n" +
		"{\"event\": 12, \"decision\": \"notify\", \"reason\": \"first of the burst\", \"confidence\": \"medium\"}]\n```\nDone."
	got, err := ParseReply(text, []int64{11, 12})
	if err != nil {
		t.Fatal(err)
	}
	a, b := got[11], got[12]
	if a.Err != nil || a.Decision != channels.GateHold || a.Reason != "runner failure" || a.Confidence != "high" || a.RecheckIn != "6h" {
		t.Errorf("event 11: %+v", a)
	}
	if b.Err != nil || b.Decision != channels.GateNotify || b.Confidence != "medium" {
		t.Errorf("event 12: %+v", b)
	}
	// Text around one array, no fence.
	got, err = ParseReply(`Answer: [{"event": 5, "decision": "notify", "reason": "ok"}] end`, []int64{5})
	if err != nil || got[5].Err != nil {
		t.Errorf("bare array: %v %+v", err, got)
	}
}

func TestParseReplyMissingEventIsPerEventError(t *testing.T) {
	text := `[{"event": 1, "decision": "notify", "reason": "x"}, {"event": 3, "decision": "maybe", "reason": "y"},
		{"event": 4, "decision": "hold", "reason": "a"}, {"event": 4, "decision": "notify", "reason": "b"}, {"event": 5, "decision": "hold", "reason": ""}]`
	got, err := ParseReply(text, []int64{1, 2, 3, 4, 5})
	if err != nil {
		t.Fatal(err)
	}
	if got[1].Err != nil {
		t.Errorf("event 1 should be fine: %v", got[1].Err)
	}
	for _, id := range []int64{2, 3, 4, 5} {
		if got[id].Err == nil {
			t.Errorf("event %d should be an error: %+v", id, got[id])
		}
	}
	if !strings.Contains(got[2].Err.Error(), "no answer") || !strings.Contains(got[3].Err.Error(), "maybe") ||
		!strings.Contains(got[4].Err.Error(), "twice") || !strings.Contains(got[5].Err.Error(), "reason") {
		t.Errorf("errors: %v | %v | %v | %v", got[2].Err, got[3].Err, got[4].Err, got[5].Err)
	}
}

func TestParseReplyAttachBecomesHoldInPhase1(t *testing.T) {
	got, err := ParseReply(`[{"event": 9, "decision": "attach", "reason": "same cause as L12", "attach_to": 12, "confidence": "high"}]`, []int64{9})
	if err != nil {
		t.Fatal(err)
	}
	a := got[9]
	if a.Err != nil || a.Decision != channels.GateHold || a.Reason != "same cause as L12" || a.AttachTo != 0 {
		t.Errorf("attach: %+v", a)
	}
}

func TestParseReplyGarbageIsError(t *testing.T) {
	for _, text := range []string{"", "I think this should be held.", `{"event": 1}`, `[{"event": 1,`, "```\nnothing\n```"} {
		if _, err := ParseReply(text, []int64{1}); err == nil {
			t.Errorf("%q parsed without error", text)
		}
	}
}

func TestParseReplyCutsReasonAndIgnoresUnwantedEvents(t *testing.T) {
	long := strings.Repeat("é", 400)
	got, err := ParseReply(`[{"event": 1, "decision": "hold", "reason": "`+long+`"}, {"event": 99, "decision": "notify", "reason": "x"}]`, []int64{1})
	if err != nil {
		t.Fatal(err)
	}
	if n := len([]rune(got[1].Reason)); n != 300 {
		t.Errorf("reason is %d runes, want 300", n)
	}
	if _, ok := got[99]; ok {
		t.Errorf("an event outside the batch is kept")
	}
}

func TestParseReplyOneBadElementFailsOnlyThatEvent(t *testing.T) {
	text := `[{"event": 1, "decision": "notify", "reason": "ok"}, {"event": 2, "decision": "hold", "reason": 5, "confidence": 0.9}, {"event": 5, "decision": "hold", "reason": "r", "confidence": 0.9},
		{"event": "3", "decision": "notify", "reason": "x"}, {"event": 4, "decision": "hold", "reason": "r", "recheck_in": 6}]`
	got, err := ParseReply(text, []int64{1, 2, 3, 4, 5})
	if err != nil {
		t.Fatal(err)
	}
	if got[5].Err != nil || got[5].Confidence != "" {
		t.Errorf("event 5 (confidence of the wrong type is ignored): %+v", got[5])
	}
	if got[1].Err != nil {
		t.Errorf("event 1: %v", got[1].Err)
	}
	if got[2].Err == nil {
		t.Errorf("event 2 has a reason of the wrong type and should fail alone")
	}
	if got[3].Err == nil || !strings.Contains(got[3].Err.Error(), "no answer") {
		t.Errorf("event 3 (id as text) is unreadable, so it has no answer: %+v", got[3])
	}
	if got[4].Err != nil {
		t.Errorf("event 4 (recheck_in of the wrong type is ignored): %v", got[4].Err)
	}
}
