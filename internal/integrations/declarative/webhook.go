package declarative

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/integrations"
)

// WebhookID is the type id of the webhook type.
const WebhookID = "webhook"

type webhookType struct{}

func init() { integrations.Register(webhookType{}) }

func (webhookType) AcceptsWebhooks() {}

func (webhookType) Manifest() integrations.Manifest {
	return integrations.Manifest{
		ID:            WebhookID,
		Name:          "Webhook (JSON)",
		Description:   "Scripts post their own JSON; a mapping turns it into items and a rule raises an issue",
		Version:       "1.0",
		Docs:          "integrations/webhook/",
		Mode:          integrations.ModePush,
		KeyPrefix:     "webhook",
		SchemaVersion: 1,
		AutoAdd:       false,
		Merge:         true,
		Icon:          "webhook",
	}
}

const (
	fAuth       = "auth"
	fAuthHeader = "auth_header"
	fSecret     = "secret"
	fHookMode   = "mode"
	fStaleAfter = "stale_after"

	authBearer = "bearer"
	authHeader = "header"
	authHMAC   = "hmac"

	modeIssue   = "issue"
	modeForward = "forward"
)

func (webhookType) Schema() integrations.Schema {
	return integrations.Schema{Fields: []integrations.Field{
		{Key: fAuth, Label: "Authentication", Type: integrations.FieldEnum, Required: true, Default: authHeader,
			Options: []integrations.Option{
				{Value: authBearer, Label: "Authorization: Bearer <secret>"},
				{Value: authHeader, Label: "A named header carries the secret"},
				{Value: authHMAC, Label: "X-Signature: sha256=<HMAC of the body>"},
			},
			Help: "How a post proves it comes from the sender"},
		{Key: fAuthHeader, Label: "Header name", Type: integrations.FieldString, Placeholder: "X-Auth-Token",
			Help: "The header that carries the secret. Required with a named header, refused otherwise"},
		{Key: fSecret, Label: "Secret", Type: integrations.FieldSecret, Required: true,
			Help: "The shared secret the sender uses"},
		{Key: fHookMode, Label: "Mode", Type: integrations.FieldEnum, Default: modeIssue,
			Options: []integrations.Option{
				{Value: modeIssue, Label: "Map to items, rules raise issues"},
				{Value: modeForward, Label: "Forward each post as a notice"},
			},
			Help: "Issue mode maps the body to items; a rule raises the issue"},
		{Key: fNodes, Label: "Mapping", Type: integrations.FieldObject, Group: "Mapping", Placeholder: `[{"ext": "{{ .host | lower }}", "node_id": "{{ .host | lower }}", "items": [{"key": "{{ .source }}/failing", "value": "status", "map": {"failure": true, "ok": false}, "message": "{{ .detail }}"}]}]`,
			Help: "Required in issue mode. A list of node blocks as for MQTT JSON; an item may have a message, a template shown in the issue"},
		{Key: fStaleAfter, Label: "Silent after", Type: integrations.FieldDuration, Group: "Mapping", Advanced: true,
			Help: "An item with no post for this long is flagged silent. Empty or 0 never"},
	}}
}

var hookHeaderName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,63}$`)

func (webhookType) Validate(cfg integrations.Config) error {
	switch cfg.String(fAuth) {
	case authHeader:
		if !hookHeaderName.MatchString(cfg.String(fAuthHeader)) {
			return fmt.Errorf("config.%s: required with auth header: a header name such as X-Auth-Token", fAuthHeader)
		}
	case authBearer, authHMAC:
		if cfg.String(fAuthHeader) != "" {
			return fmt.Errorf("config.%s: only used with auth header", fAuthHeader)
		}
	default:
		return fmt.Errorf("config.%s: bearer, header or hmac", fAuth)
	}
	switch m := cfg.String(fHookMode); m {
	case "", modeIssue:
		if _, err := ParseMapping(cfg[fNodes]); err != nil {
			return err
		}
	case modeForward:
		return fmt.Errorf("config.%s: forward mode is not available yet", fHookMode)
	default:
		return fmt.Errorf("config.%s: issue or forward", fHookMode)
	}
	if cfg.Duration(fStaleAfter, 0) < 0 {
		return fmt.Errorf("config.%s: a duration like 24h", fStaleAfter)
	}
	return nil
}

func (webhookType) Test(ctx context.Context, cfg integrations.Config, env integrations.Env) integrations.TestResult {
	return integrations.TestResult{OK: true,
		Summary: "Nothing to connect: this instance waits for POST /api/integrations/<id>/webhook with the secret."}
}

func (webhookType) New(cfg integrations.Config, env integrations.Env) (integrations.Instance, error) {
	secret := env.Secrets[fSecret]
	if secret == "" {
		return nil, errors.New("secret not set")
	}
	m, err := ParseMapping(cfg[fNodes])
	if err != nil {
		return nil, err
	}
	m.Quiet = true
	return &webhookInstance{m: m, env: env, auth: cfg.String(fAuth), header: cfg.String(fAuthHeader), secret: []byte(secret)}, nil
}

type webhookInstance struct {
	m      *Compiled
	env    integrations.Env
	auth   string
	header string
	secret []byte

	mu       sync.Mutex
	problems []string
}

func (i *webhookInstance) Run(ctx context.Context, sink integrations.Sink) error {
	<-ctx.Done()
	return ctx.Err()
}

func (i *webhookInstance) Discover(context.Context) (integrations.Inventory, error) {
	return integrations.Inventory{}, nil
}

func (i *webhookInstance) Close(context.Context) error { return nil }

// same compares in constant time, whatever the lengths.
func same(a, b []byte) bool {
	ha, hb := sha256.Sum256(a), sha256.Sum256(b)
	return subtle.ConstantTimeCompare(ha[:], hb[:]) == 1
}

// Authorize checks the post's proof of the secret.
func (i *webhookInstance) Authorize(h http.Header, body []byte) bool {
	if len(i.secret) == 0 {
		return false
	}
	switch i.auth {
	case authBearer:
		v := h.Get("Authorization")
		scheme, tok, ok := strings.Cut(v, " ")
		return ok && strings.EqualFold(scheme, "Bearer") && same([]byte(tok), i.secret)
	case authHeader:
		v := h.Get(i.header)
		return v != "" && same([]byte(v), i.secret)
	case authHMAC:
		sig, ok := strings.CutPrefix(h.Get("X-Signature"), "sha256=")
		if !ok {
			return false
		}
		got, err := hex.DecodeString(sig)
		if err != nil {
			return false
		}
		mac := hmac.New(sha256.New, i.secret)
		mac.Write(body)
		return hmac.Equal(got, mac.Sum(nil))
	}
	return false
}

// Receive maps the body and emits it. A value the map does not know keeps
// the item's last value and degrades the instance until a post maps cleanly.
func (i *webhookInstance) Receive(body []byte, sink integrations.Sink, now time.Time) (integrations.WebhookResult, error) {
	res := i.m.Apply(body, nil, now)
	res.Emit(sink, false, now)
	i.mu.Lock()
	i.problems = res.Problems
	if len(res.Unmapped) > 0 {
		i.problems = []string{strings.Join(res.Unmapped, "; ")}
	}
	i.mu.Unlock()
	return integrations.WebhookResult{Items: len(res.Values), Unmapped: res.Unmapped}, nil
}

func (i *webhookInstance) Health() integrations.InstanceHealth {
	i.mu.Lock()
	problems := i.problems
	i.mu.Unlock()
	h := integrations.InstanceHealth{Connected: true}
	if len(problems) > 0 {
		h.Degraded, h.Detail = true, "not mapped: "+strings.Join(problems, "; ")
	}
	return h
}
