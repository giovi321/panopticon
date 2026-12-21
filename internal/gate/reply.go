package gate

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/giovi321/panopticon/internal/channels"
)

// MaxReasonRunes bounds the reason of one answer.
const MaxReasonRunes = 300

// Answer is the gate's answer for one event. Err is set when the reply held
// no usable answer for the event; the caller fails open for that event only.
type Answer struct {
	Decision   string // channels.GateNotify or channels.GateHold
	Reason     string
	Confidence string // high, medium, low or empty
	AttachTo   int64
	RecheckIn  string
	Err        error
}

type rawAnswer struct {
	Event      *int64          `json:"event"`
	Decision   string          `json:"decision"`
	Reason     string          `json:"reason"`
	AttachTo   json.RawMessage `json:"attach_to"`
	Confidence json.RawMessage `json:"confidence"`
	RecheckIn  json.RawMessage `json:"recheck_in"`
}

// element is one object of the reply: its id when readable, and the decoded
// answer or the reason it could not be decoded.
type element struct {
	id  *int64
	raw rawAnswer
	err error
}

// stripFence returns the body of the first code fence in s, or s itself.
func stripFence(s string) string {
	s = strings.TrimSpace(s)
	i := strings.Index(s, "```")
	if i < 0 {
		return s
	}
	body := s[i+3:]
	if nl := strings.IndexByte(body, '\n'); nl >= 0 {
		body = body[nl+1:]
	} else {
		return ""
	}
	if j := strings.Index(body, "```"); j >= 0 {
		body = body[:j]
	}
	return strings.TrimSpace(body)
}

// arrayIn finds the first JSON array in s, which may have text around it.
// Its elements are decoded one by one, so one malformed element fails only
// itself.
func arrayIn(s string) ([]element, error) {
	for off := 0; off < len(s); {
		i := strings.IndexByte(s[off:], '[')
		if i < 0 {
			break
		}
		dec := json.NewDecoder(strings.NewReader(s[off+i:]))
		var raws []json.RawMessage
		if err := dec.Decode(&raws); err == nil {
			out := make([]element, 0, len(raws))
			for _, r := range raws {
				var e element
				var idOnly struct {
					Event *int64 `json:"event"`
				}
				if json.Unmarshal(r, &idOnly) == nil {
					e.id = idOnly.Event
				}
				if err := json.Unmarshal(r, &e.raw); err != nil {
					e.err = err
				}
				out = append(out, e)
			}
			return out, nil
		}
		off += i + 1
	}
	return nil, fmt.Errorf("the reply holds no JSON array of answers")
}

func clipReason(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > MaxReasonRunes {
		return string(r[:MaxReasonRunes])
	}
	return s
}

// ParseReply reads the reply of a batch: one JSON array with an object per
// event id, tolerating a code fence and text around the array. The result
// has an entry for every id in want. An event with no answer, an answer
// twice, an unknown decision or a hold without a reason is an error for that
// event only (Answer.Err); an answer for an id outside want is ignored. An
// error is returned only when the reply holds no array at all. A reason is
// cut to MaxReasonRunes. "attach" becomes "hold" in phase 1, the reason
// kept and attach_to dropped.
func ParseReply(text string, want []int64) (map[int64]Answer, error) {
	body := stripFence(text)
	if strings.TrimSpace(body) == "" {
		return nil, fmt.Errorf("the reply is empty")
	}
	items, err := arrayIn(body)
	if err != nil && body != text {
		items, err = arrayIn(text)
	}
	if err != nil {
		return nil, err
	}
	wanted := map[int64]bool{}
	for _, id := range want {
		wanted[id] = true
	}
	seen := map[int64]int{}
	for _, it := range items {
		if it.id != nil {
			seen[*it.id]++
		}
	}
	out := make(map[int64]Answer, len(want))
	for _, it := range items {
		if it.id == nil || !wanted[*it.id] || seen[*it.id] != 1 {
			continue
		}
		if it.err != nil {
			out[*it.id] = Answer{Err: fmt.Errorf("the answer is malformed: %v", it.err)}
			continue
		}
		out[*it.id] = answerOf(it.raw)
	}
	for _, id := range want {
		if _, ok := out[id]; ok {
			continue
		}
		switch n := seen[id]; {
		case n == 0:
			out[id] = Answer{Err: fmt.Errorf("the reply has no answer for event %d", id)}
		default:
			out[id] = Answer{Err: fmt.Errorf("the reply answers event %d twice", id)}
		}
	}
	return out, nil
}

func answerOf(it rawAnswer) Answer {
	a := Answer{Reason: clipReason(it.Reason)}
	switch strings.ToLower(strings.TrimSpace(it.Decision)) {
	case channels.GateNotify:
		a.Decision = channels.GateNotify
	case channels.GateHold:
		a.Decision = channels.GateHold
	case channels.GateAttach:
		// Attach is phase 2: it is held, with the reason kept.
		a.Decision = channels.GateHold
	default:
		return Answer{Err: fmt.Errorf("unknown decision %q", it.Decision)}
	}
	if a.Decision == channels.GateHold && a.Reason == "" {
		return Answer{Err: fmt.Errorf("a hold needs a reason")}
	}
	var c string
	if len(it.Confidence) > 0 && json.Unmarshal(it.Confidence, &c) == nil {
		switch c = strings.ToLower(strings.TrimSpace(c)); c {
		case "high", "medium", "low":
			a.Confidence = c
		}
	}
	var s string
	if len(it.RecheckIn) > 0 && json.Unmarshal(it.RecheckIn, &s) == nil {
		a.RecheckIn = strings.TrimSpace(s)
	}
	return a
}
