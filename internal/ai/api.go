package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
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

type apiBase struct {
	cfg      TargetConfig
	key      Secret
	client   *http.Client
	endpoint string
	tools    ToolSet
	sdk      []option.RequestOption
}

// APITarget is a target that calls a model API: Anthropic, an OpenAI style
// chat endpoint (OpenAI, OpenRouter or any compatible server) or Ollama.
type APITarget struct {
	apiBase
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
	b := apiBase{cfg: t, key: key}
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
	at := &APITarget{apiBase: b}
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

// redactedError carries a message with the secrets taken out and the error
// it came from, so errors.Is and errors.As still work.
type redactedError struct {
	msg string
	err error
}

func (e *redactedError) Error() string { return e.msg }
func (e *redactedError) Unwrap() error { return e.err }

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
	start := time.Now()
	ans, err := t.run(ctx, &t.apiBase, req)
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
	return ans, &redactedError{msg: Redact(err.Error(), t.key, t.endpoint), err: err}
}

func (b *apiBase) modelFor(req Request) string {
	if req.Model != "" {
		return req.Model
	}
	return b.cfg.API.Model
}

func (b *apiBase) maxTurns() int { return defaultMaxTurns }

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

func buildPrompt(req Request) prompt {
	p := prompt{bundle: str(req.Fields, "bundle"), system: str(req.Fields, "system")}
	switch req.Kind {
	case KindProbe:
		p.system, p.user, p.bundle = "Answer with the single word ok.", "ping", ""
		return p
	case KindTriage:
		if p.system == "" {
			p.system = TriageSystemPrompt
		}
		p.user = str(req.Fields, "question")
		if p.user == "" {
			p.user = "Triage this issue."
		}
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
		return nil, httpFailure(b.cfg.Type, resp.StatusCode, string(data))
	}
	return data, nil
}

// httpFailure turns a failed provider response into an error. Rate limits
// and overload are busy; the body is clipped (the caller redacts it).
func httpFailure(typ string, code int, body string) error {
	text := fmt.Sprintf("%s: status %d: %s", typ, code, clipText(strings.TrimSpace(body), maxErrorBody))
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
