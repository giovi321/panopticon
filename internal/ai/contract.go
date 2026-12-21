package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/redact"
)

// Request kinds of runner contract v1.
const (
	KindTriage      = "panopticon.triage"
	KindSmartReview = "panopticon.smart-review"
	KindProbe       = "panopticon.probe"
	// KindNotifyGate asks whether each event of a batch should page now.
	// Fields: instructions (system text), bundle (the batch, markdown) and
	// events (the event ids); the answer is a JSON array, one object per
	// event.
	KindNotifyGate = "panopticon.notify-gate"
)

// ContractVersion is the version of the runner contract and of the payload.
const ContractVersion = 1

const (
	// MaxRunnerOutput bounds the stdout a runner may print; more is cut from
	// the front, so the last line survives.
	MaxRunnerOutput = 1 << 20
	// MaxStderr bounds the runner's stderr in an error message.
	MaxStderr = 2 << 10
)

// Answer statuses.
const (
	StatusOK      = "ok"
	StatusFailed  = "error"
	StatusBusy    = "busy"
	StatusRefused = "refused"
)

// Request is one run as a target gets it.
type Request struct {
	Kind string
	// Session is a fresh lowercase UUID per run.
	Session string
	// Model is a hint; empty uses the target's own.
	Model string
	// Deadline is the time the runner has; 0 is no deadline.
	Deadline time.Duration
	// Fields are the kind's own fields; triage has issue, question, bundle
	// and files.
	Fields map[string]any
	// Data is in-process context for targets that post structured data (a
	// webhook, an MQTT topic). It is never sent to a runner or a model.
	Data any
}

// Answer is what a target answered. CostUSD is nil when the runner did not
// report a cost.
type Answer struct {
	Status, Text, Session, Model, Runner string
	// Kinds lists the request kinds a probe answer says the runner handles.
	Kinds               []string
	CostUSD             *float64
	TokensIn, TokensOut int64
	Duration            time.Duration
}

// Target runs requests.
type Target interface {
	ID() string
	Type() string
	// AnswersInCall is false for a target that accepts a request and
	// answers later.
	AnswersInCall() bool
	Run(ctx context.Context, req Request) (Answer, error)
}

// ErrNoAnswer is wrapped by the error of a run that ended at its deadline or
// its context without an answer.
var ErrNoAnswer = errors.New("no answer from the runner")

// StatusError is returned with the Answer when the runner did not answer ok.
type StatusError struct {
	// Status is the mapped status: error, busy or refused.
	Status, Text string
}

func (e *StatusError) Error() string {
	if e.Text == "" {
		return "runner status " + e.Status
	}
	return "runner status " + e.Status + ": " + e.Text
}

type runnerLine struct {
	Status       string     `json:"status"`
	Result       string     `json:"result"`
	SessionID    string     `json:"session_id"`
	CostUSD      *float64   `json:"cost_usd"`
	TotalCostUSD *float64   `json:"total_cost_usd"`
	TokensIn     int64      `json:"tokens_in"`
	TokensOut    int64      `json:"tokens_out"`
	Model        string     `json:"model"`
	DurationMS   int64      `json:"duration_ms"`
	Runner       runnerName `json:"runner"`
	Kinds        []string   `json:"kinds"`
}

// ParseRunnerOutput reads the last non-empty line of a runner's stdout as the
// answer. Statuses map as the contract says: rejected is refused (the live
// gate answers an unknown kind that way), and timeout, usage-limit, auth and
// bad-output are errors with the status kept in the text. The error is for
// output that is not an answer.
func ParseRunnerOutput(stdout []byte) (Answer, error) {
	if len(stdout) > MaxRunnerOutput {
		stdout = stdout[len(stdout)-MaxRunnerOutput:]
	}
	line := lastLine(stdout)
	if len(line) == 0 {
		return Answer{}, fmt.Errorf("runner printed nothing")
	}
	var r runnerLine
	if err := json.Unmarshal(line, &r); err != nil {
		return Answer{}, fmt.Errorf("runner output is not JSON: %s", clipText(redact.StripSecrets(string(line)), 200))
	}
	a := Answer{Session: r.SessionID, Model: r.Model, Runner: string(r.Runner), TokensIn: r.TokensIn, TokensOut: r.TokensOut,
		Duration: time.Duration(r.DurationMS) * time.Millisecond, CostUSD: r.CostUSD, Kinds: r.Kinds, Text: strings.TrimSpace(r.Result)}
	if a.CostUSD == nil {
		a.CostUSD = r.TotalCostUSD
	}
	switch r.Status {
	case "ok", "error", "busy", "refused":
		a.Status = r.Status
	case "rejected":
		a.Status = StatusRefused
	default:
		// timeout, usage-limit, auth, bad-output and anything the contract
		// does not know.
		a.Status = StatusFailed
		a.Text = strings.TrimSpace(r.Status + ": " + a.Text)
	}
	return a, nil
}

func lastLine(b []byte) []byte {
	b = bytes.TrimSpace(b)
	if i := bytes.LastIndexByte(b, '\n'); i >= 0 {
		b = bytes.TrimSpace(b[i+1:])
	}
	return b
}

func clipText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n] + " [...]"
}

// payload builds the JSON object sent on stdin: the kind's fields, then the
// envelope, which the fields cannot override.
func (r Request) payload(modelHint string) ([]byte, error) {
	p := make(map[string]any, len(r.Fields)+5)
	for k, v := range r.Fields {
		p[k] = v
	}
	model := r.Model
	if model == "" {
		model = modelHint
	}
	p["v"] = ContractVersion
	p["kind"] = r.Kind
	p["session"] = r.Session
	if model != "" {
		p["model"] = model
	} else {
		delete(p, "model")
	}
	if r.Deadline > 0 {
		// Whole seconds, rounded down, so the runner never believes it has
		// more time than Panopticon waits for.
		p["deadline_s"] = max(1, int64(r.Deadline/time.Second))
	} else {
		delete(p, "deadline_s")
	}
	return json.Marshal(p)
}

// ProbeResult is what "Test connection" shows.
type ProbeResult struct {
	// Reachable is true when the runner answered at all.
	Reachable bool
	// Runner names the runner and its version when it answered the probe.
	Runner string
	// Kinds lists the request kinds the runner says it handles.
	Kinds []string
	// Message is set when the runner is usable but the probe says less than
	// it could.
	Message string
}

// TestConnection sends the probe. A runner that answers an unknown kind with
// refused (or the live gate's rejected) is reachable and predates the probe.
func TestConnection(ctx context.Context, t Target) (ProbeResult, error) {
	ans, err := t.Run(ctx, Request{Kind: KindProbe, Session: NewSessionID(), Deadline: 15 * time.Second})
	var se *StatusError
	switch {
	case err == nil:
		return ProbeResult{Reachable: true, Runner: ans.Runner, Kinds: ans.Kinds}, nil
	case asStatus(err, &se) && se.Status == StatusRefused:
		return ProbeResult{Reachable: true, Message: "runner predates the probe"}, nil
	}
	return ProbeResult{}, err
}

// runnerName is the runner's name and version. A runner prints it as a string
// ("name/1") or as an object ({"name": "name", "version": "1"}); the object
// reads as "name version".
type runnerName string

func (n *runnerName) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*n = runnerName(s)
		return nil
	}
	var o struct{ Name, Version string }
	if err := json.Unmarshal(b, &o); err != nil {
		return fmt.Errorf("runner is neither a string nor an object with a name")
	}
	*n = runnerName(strings.TrimSpace(o.Name + " " + o.Version))
	return nil
}
