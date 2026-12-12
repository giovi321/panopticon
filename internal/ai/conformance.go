package ai

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

//go:embed testdata/triage-fixture.json
var triageFixture []byte

// DefaultConformanceDeadline is the deadline_s a conformance run tells the
// runner: long enough for a real triage.
const DefaultConformanceDeadline = 300 * time.Second

// CheckReply checks one runner reply against runner contract v1 and returns
// the checks that failed, empty when the reply conforms. kind is the request
// kind the reply answers, a is the parsed answer and raw is the runner's
// stdout. The shape is read from raw, because an Answer cannot tell a missing
// field from an empty one.
func CheckReply(kind string, a Answer, raw []byte) []string {
	line := lastLine(raw)
	if len(line) == 0 {
		return []string{"runner printed nothing on stdout"}
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(line, &m); err != nil {
		return []string{"last non-empty line of stdout is not one JSON object"}
	}
	var fails []string
	if v, ok := m["v"]; !ok {
		fails = append(fails, "field v is missing")
	} else if string(bytes.TrimSpace(v)) != "1" {
		fails = append(fails, "field v is not 1")
	}
	statusOK := false
	if s, ok := m["status"]; !ok {
		fails = append(fails, "field status is missing")
	} else {
		var st string
		if json.Unmarshal(s, &st) != nil || !slices.Contains([]string{StatusOK, StatusFailed, StatusBusy, StatusRefused}, st) {
			fails = append(fails, "field status is not one of ok, error, busy, refused")
		} else if st != StatusOK {
			fails = append(fails, "status is "+st+", expected ok")
		} else {
			statusOK = true
		}
	}
	if r, ok := m["result"]; !ok && kind != KindProbe {
		fails = append(fails, "field result is missing")
	} else if ok && !isString(r) {
		fails = append(fails, "field result is not a string")
	} else if ok && statusOK && kind != KindProbe && a.Text == "" {
		fails = append(fails, "field result is empty")
	}
	if c, ok := m["cost_usd"]; ok && !isNonNegNumber(c) {
		fails = append(fails, "field cost_usd is not a number of at least 0")
	}
	if kind == KindProbe {
		fails = append(fails, checkProbe(m)...)
	}
	return fails
}

func checkProbe(m map[string]json.RawMessage) []string {
	var fails []string
	var name runnerName
	if r, ok := m["runner"]; !ok || json.Unmarshal(r, &name) != nil || name == "" {
		fails = append(fails, "probe reply has no runner name")
	}
	var kinds []string
	if k, ok := m["kinds"]; !ok || json.Unmarshal(k, &kinds) != nil {
		fails = append(fails, "probe reply has no kinds list")
	} else if !slices.Contains(kinds, KindTriage) {
		fails = append(fails, "probe kinds does not list "+KindTriage)
	}
	return fails
}

func isString(b json.RawMessage) bool {
	var s string
	return json.Unmarshal(b, &s) == nil
}

func isNonNegNumber(b json.RawMessage) bool {
	var f float64
	return json.Unmarshal(b, &f) == nil && f >= 0
}

// RunConformance sends a probe and the fixture triage payload through r and
// checks each reply with CheckReply. command is the command line sent over
// SSH, without the session id. It returns the failed checks, each prefixed
// with the kind it belongs to; an empty list means the runner conforms. deadline
// is the deadline_s sent to the runner and the time each request may take; 0
// means DefaultConformanceDeadline.
func RunConformance(ctx context.Context, r Runner, command string, deadline time.Duration) []string {
	if deadline <= 0 {
		deadline = DefaultConformanceDeadline
	}
	var fixture map[string]any
	if err := json.Unmarshal(triageFixture, &fixture); err != nil {
		return []string{"internal: fixture is not JSON: " + err.Error()}
	}
	var out []string
	for _, req := range []Request{
		{Kind: KindProbe},
		{Kind: KindTriage, Fields: fixture},
	} {
		req.Session = NewSessionID()
		req.Deadline = deadline
		body, err := req.payload("")
		if err != nil {
			return []string{"internal: " + err.Error()}
		}
		cctx, cancel := context.WithTimeout(ctx, deadline)
		stdout, stderr, err := r.Run(cctx, strings.TrimSpace(command+" "+req.Session), body)
		cancel()
		if err != nil {
			out = append(out, fmt.Sprintf("%s: ssh run failed: %v%s", req.Kind, err, stderrSuffix(stderr)))
			continue
		}
		a, _ := ParseRunnerOutput(stdout)
		for _, f := range CheckReply(req.Kind, a, stdout) {
			out = append(out, req.Kind+": "+f)
		}
	}
	return out
}
