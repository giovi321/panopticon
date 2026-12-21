package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/giovi321/panopticon/internal/integrations"
)

const (
	// defaultMaxTurns bounds the requests of one run.
	defaultMaxTurns = 20
	// maxAnswer bounds the text of an answer.
	maxAnswer = 8000
	// maxErrorBody bounds the part of a provider's error body that is kept.
	maxErrorBody = 400
	// defaultHeaderWait is how long a provider has to start its answer when
	// the target sets no timeout.
	defaultHeaderWait = 5 * time.Minute
	// DefaultRunBound ends a run of a target that sets no timeout, so a
	// stalled stream cannot hold the run (and the task that waits for it)
	// for ever.
	DefaultRunBound = 10 * time.Minute
)

// APIOption changes how an API target is built.
type APIOption func(*apiBase)

// WithTools gives the target the tools of Panopticon; the target's tool mode
// decides which of them the model sees.
func WithTools(ts ToolSet) APIOption { return func(b *apiBase) { b.tools = ts } }

// withSDKOptions passes request options to the Anthropic client (tests turn
// retries off).
func withSDKOptions(o ...option.RequestOption) APIOption {
	return func(b *apiBase) { b.sdk = append(b.sdk, o...) }
}

// WithLogger sets the logger for the notes a target makes about a provider
// (slog.Default when not set).
func WithLogger(l *slog.Logger) APIOption { return func(b *apiBase) { b.log = l } }

// withRunBound replaces DefaultRunBound (tests).
func withRunBound(d time.Duration) APIOption { return func(b *apiBase) { b.bound = d } }

type apiBase struct {
	cfg      TargetConfig
	key      Secret
	client   *http.Client
	endpoint string
	tools    ToolSet
	sdk      []option.RequestOption
	log      *slog.Logger
	bound    time.Duration
	// noCost makes the "provider reported no cost" note appear once.
	noCost sync.Once
}

// APITarget is a target that calls a model API: Anthropic, an OpenAI style
// chat endpoint (OpenAI, OpenRouter or any compatible server) or Ollama.
type APITarget struct {
	*apiBase
	run func(ctx context.Context, b *apiBase, req Request) (Answer, error)
}

// NewAPITarget builds the target of an API type. Every connection goes
// through guard, so the endpoint's host must be in network.allow (a provider's
// own host is proposed in Settings and added only when the user confirms it).
// key may be nil for ollama and for a local endpoint that takes none.
func NewAPITarget(t TargetConfig, key Secret, guard *integrations.Guard, opts ...APIOption) (Target, error) {
	if guard == nil {
		return nil, errors.New("ai: an API target needs the network guard")
	}
	if t.API == nil {
		return nil, fmt.Errorf("target %s: no api section", t.ID)
	}
	if t.Type == TypeAnthropic && (key == nil || strings.TrimSpace(key.Reveal()) == "") {
		return nil, fmt.Errorf("target %s: an API key is required", t.ID)
	}
	b := apiBase{cfg: t, key: key, bound: DefaultRunBound, log: slog.Default()}
	for _, o := range opts {
		o(&b)
	}
	b.endpoint = strings.TrimRight(strings.TrimSpace(t.API.Endpoint), "/")
	if b.endpoint == "" {
		b.endpoint = defaultEndpoint(t.Type)
	}
	if b.endpoint == "" {
		return nil, fmt.Errorf("target %s: endpoint is required for %s", t.ID, t.Type)
	}
	if u, err := url.Parse(b.endpoint); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("target %s: endpoint must be an http or https URL with a host", t.ID)
	}
	wait := t.Timeout
	if wait <= 0 {
		wait = defaultHeaderWait
	}
	b.client = integrations.SlowHTTPClient(guard.DialFuncExplicit(), integrations.TLSOptions{}, wait)
	at := &APITarget{apiBase: &b}
	switch t.Type {
	case TypeAnthropic:
		at.run = runAnthropic
	case TypeOpenAI, TypeOpenRouter, TypeOpenAICompatible:
		at.run = runOpenAI
	case TypeOllama:
		at.run = runOllama
	default:
		return nil, fmt.Errorf("target %s: %q is not an API type", t.ID, t.Type)
	}
	return at, nil
}

func (t *APITarget) ID() string          { return t.cfg.ID }
func (t *APITarget) Type() string        { return t.cfg.Type }
func (t *APITarget) AnswersInCall() bool { return true }

// redactedError carries a message with the secrets taken out. It does not
// unwrap to the raw error (whose text may hold the key or URL credentials);
// errors.Is answers for the sentinels callers test, and errors.As gives a
// copy of the StatusError with its text redacted.
type redactedError struct {
	msg    string
	err    error
	status *StatusError
}

func (e *redactedError) Error() string { return e.msg }

func (e *redactedError) Is(target error) bool {
	for _, s := range []error{ErrNoAnswer, integrations.ErrRefused, context.DeadlineExceeded, context.Canceled} {
		if target == s {
			return errors.Is(e.err, s)
		}
	}
	return false
}

func (e *redactedError) As(target any) bool {
	if p, ok := target.(**StatusError); ok && e.status != nil {
		*p = e.status
		return true
	}
	return false
}

// Run sends the request and runs the tool loop. An error text is redacted
// (the key and URL credentials a provider echoes are taken out) before it
// leaves the target.
func (t *APITarget) Run(ctx context.Context, req Request) (Answer, error) {
	if t.cfg.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, t.cfg.Timeout)
		defer cancel()
	}
	if req.Deadline > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Deadline)
		defer cancel()
	}
	if t.cfg.Timeout <= 0 && req.Deadline <= 0 && t.bound > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, t.bound)
		defer cancel()
	}
	start := time.Now()
	ans, err := t.run(ctx, t.apiBase, req)
	ans.Duration = time.Since(start)
	ans.Session = req.Session
	ans.Runner = t.cfg.Type
	if ans.Model == "" {
		ans.Model = t.modelFor(req)
	}
	if err == nil {
		ans.Status = StatusOK
		return ans, nil
	}
	ans.Status = StatusFailed
	var se *StatusError
	if errors.As(err, &se) {
		ans.Status = se.Status
	}
	if ctx.Err() != nil && !errors.Is(err, ErrNoAnswer) {
		err = fmt.Errorf("%w: %v", ErrNoAnswer, ctx.Err())
	}
	re := &redactedError{msg: Redact(err.Error(), t.key, t.endpoint), err: err}
	if se != nil {
		re.status = &StatusError{Status: se.Status, Text: Redact(se.Text, t.key, t.endpoint)}
	}
	return ans, re
}

func (b *apiBase) modelFor(req Request) string {
	// A review's or the gate's hint names a runner model; an API target uses
	// its own.
	if req.Model != "" && req.Kind != KindSmartReview && req.Kind != KindNotifyGate {
		return req.Model
	}
	return b.cfg.API.Model
}

func (b *apiBase) maxTurns() int { return defaultMaxTurns }

// NotifyGateQuestion opens the user turn of a notify-gate request; the bundle
// follows it.
const NotifyGateQuestion = "Decide for each event in this batch. Reply with the JSON array only.\n\n"

// prompt is what a request becomes for a model: the system text, the context
// to read, the question, and whether tools are offered.
type prompt struct {
	system, bundle, user string
	tools                bool
}

func str(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return strings.TrimSpace(s)
}

func buildPrompt(req Request, toolMode string) prompt {
	p := prompt{bundle: str(req.Fields, "bundle"), system: str(req.Fields, "system")}
	switch req.Kind {
	case KindProbe:
		p.system, p.user, p.bundle = "Answer with the single word ok.", "ping", ""
		return p
	case KindTriage:
		if p.system == "" {
			p.system = TriagePrompt(toolMode)
		}
		p.user = str(req.Fields, "question")
		if p.user == "" {
			p.user = "Triage this issue."
		}
	case KindSmartReview:
		// A review is read-only: the instructions are the system text, the
		// bundle rides in the user turn, and no tools are offered.
		p.system = str(req.Fields, "instructions")
		p.user = "Review the drive in this report. Reply with the JSON object only.\n\n" + p.bundle
		p.bundle = ""
		return p
	case KindNotifyGate:
		// The gate's decision is read-only too: instructions as system text,
		// the batch in the user turn, no tools.
		p.system = str(req.Fields, "instructions")
		p.user = NotifyGateQuestion + p.bundle
		p.bundle = ""
		return p
	default:
		if p.system == "" {
			p.system = "You are an assistant of Panopticon, a monitoring service. Answer in plain text."
		}
		p.user = str(req.Fields, "prompt")
		if p.user == "" {
			p.user = str(req.Fields, "question")
		}
	}
	p.tools = true
	return p
}

// systemText is the system prompt with the context bundle after it.
func (p prompt) systemText() string {
	if p.bundle == "" {
		return p.system
	}
	return p.system + "\n\nContext bundle:\n\n" + p.bundle
}

// errAnswerNoText is returned when a model finishes without text.
func noText(typ, reason string) error {
	return fmt.Errorf("%s answered without text (%s)", typ, reason)
}

// post sends a JSON body and returns the response body. A status outside 2xx
// becomes an error carrying the provider's (clipped) error body.
func (b *apiBase) post(ctx context.Context, url string, body any, headers map[string]string) ([]byte, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	r.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	resp, err := b.client.Do(r)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, b.httpFailure(resp.StatusCode, string(data))
	}
	return data, nil
}

// httpFailure turns a failed provider response into an error. Rate limits
// and overload are busy; the body is redacted first and clipped after, so a
// key cut at the clip boundary cannot escape the redaction.
func (b *apiBase) httpFailure(code int, body string) error {
	typ := b.cfg.Type
	text := fmt.Sprintf("%s: status %d: %s", typ, code, clipText(Redact(strings.TrimSpace(body), b.key, b.endpoint), maxErrorBody))
	switch code {
	case http.StatusTooManyRequests, http.StatusServiceUnavailable, 529:
		return &StatusError{Status: StatusBusy, Text: text}
	}
	return errors.New(text)
}

// bearer is the Authorization header of a key, if there is one.
func (b *apiBase) bearer() map[string]string {
	if b.key == nil || b.key.Reveal() == "" {
		return nil
	}
	return map[string]string{"Authorization": "Bearer " + b.key.Reveal()}
}

// budgetLeft reports whether the tokens of the run so far are within the
// target's bound.
func (b *apiBase) budgetErr(tokens int64, turn int) error {
	if n := b.cfg.API.TokensPerRun; n > 0 && tokens >= n {
		return fmt.Errorf("token budget of %d used up after %d requests", n, turn)
	}
	return nil
}

func jsonRawOrEmpty(s string) json.RawMessage {
	if strings.TrimSpace(s) == "" {
		return json.RawMessage("{}")
	}
	return json.RawMessage(s)
}
