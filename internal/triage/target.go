package triage

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
)

// Request is one triage run as a target gets it.
type Request struct {
	// Session is a fresh lowercase UUID per run.
	Session  string
	Bundle   *Bundle
	Question string
}

// Answer is what a target answered. CostUSD is what the run cost, as far
// as the target knows it; a target returns it with an error too.
type Answer struct {
	Text    string
	CostUSD float64
	Tokens  int64
	// Session names the run on the target, for example the Claude Code
	// session id to resume on the triage host.
	Session string
}

// Target runs triage for one issue.
type Target interface {
	Name() string
	Run(ctx context.Context, req Request) (Answer, error)
}

// ErrDeferred is returned by a target that accepted the request and will
// answer later, through POST /api/issues/{ref}/notes.
var ErrDeferred = errors.New("accepted; the answer comes later")

// NewSession returns a random lowercase UUID (version 4).
func NewSession() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// PayloadVersion is the version of the JSON shape sent to the targets.
const PayloadVersion = 1

// PayloadKind names the shape.
const PayloadKind = "panopticon.triage"

// IssueRef is the issue in a payload.
type IssueRef struct {
	ID       int64  `json:"id"`
	Ref      string `json:"ref"`
	Number   int    `json:"number"`
	Note     string `json:"note"`
	Title    string `json:"title"`
	Node     string `json:"node"`
	Severity string `json:"severity"`
	State    string `json:"state"`
	Link     string `json:"link,omitempty"`
}

// FileRef is a file in a payload's list.
type FileRef struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}

// Payload is the versioned JSON shape a target receives: the triage host's gate
// (triage-run.py --panopticon), the webhook and MQTT receivers.
type Payload struct {
	V        int      `json:"v"`
	Kind     string   `json:"kind"`
	Session  string   `json:"session"`
	Model    string   `json:"model,omitempty"`
	Issue    IssueRef `json:"issue"`
	Question string   `json:"question,omitempty"`
	// Bundle is the context bundle as markdown.
	Bundle string    `json:"bundle"`
	Files  []FileRef `json:"files"`
	// Context is the bundle as data; only webhook and MQTT receivers get it.
	Context *Bundle `json:"context,omitempty"`
}

// NewPayload builds the payload of a request.
func NewPayload(req Request, model string, withContext bool) Payload {
	b := req.Bundle
	p := Payload{V: PayloadVersion, Kind: PayloadKind, Session: req.Session, Model: model, Question: req.Question,
		Bundle: b.Text, Files: []FileRef{}}
	p.Issue = IssueRef{ID: b.Issue.ID, Ref: b.Issue.Ref, Number: b.Issue.Number, Note: b.Issue.Note, Title: StripSecrets(b.Issue.Title), Node: b.Issue.Node,
		Severity: b.Issue.Severity, State: b.Issue.State, Link: b.Link}
	for _, f := range b.Files {
		p.Files = append(p.Files, FileRef{Path: f.Path, Status: f.Status})
	}
	if withContext {
		p.Context = b
	}
	return p
}
