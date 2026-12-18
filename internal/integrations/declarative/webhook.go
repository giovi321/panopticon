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
	return &webhookInstance{m: m, env: env, auth: cfg.String(fAuth), header: cfg.String(fAuthHeader), secret: []byte(secret),
		stale: cfg.Duration(fStaleAfter, 0), last: map[string]time.Time{}, silent: map[string]bool{}}, nil
}

type webhookInstance struct {
	m      *Compiled
	env    integrations.Env
	auth   string
	header string
	secret []byte

	stale time.Duration

	mu       sync.Mutex
	problems []string
	// last is the time of the latest post per ext (or node id) it wrote to;
	// silent is the ext ids flagged silent now. sink is the sink of the
	// latest post, which knows the fallback node.
	last   map[string]time.Time
	silent map[string]bool
	sink   integrations.Sink
}

// silentKey is the item key before the sink applies the type's key prefix.
func (i *webhookInstance) silentKey() string { return i.env.ID + "/silent" }

// Run waits for the end of the instance. With stale_after set it also checks
// every min(stale_after/4, 1m) which nodes have been silent too long.
func (i *webhookInstance) Run(ctx context.Context, sink integrations.Sink) error {
	if i.stale <= 0 {
		<-ctx.Done()
		return ctx.Err()
	}
	every := min(i.stale/4, time.Minute)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-i.env.Clock.After(every):
			i.checkSilent()
		}
	}
}

func (i *webhookInstance) emitSilent(sink integrations.Sink, ext string, silent bool, now time.Time, quiet time.Duration) {
	v := integrations.ExtValue{Node: ext, Key: i.silentKey(), Name: i.env.ID + " silent", Kind: "bool", Raw: "false", At: now}
	if silent {
		v.Raw = "true"
		v.Attributes = []byte(fmt.Sprintf(`{"message":"no post for %s"}`, integrations.Ago(quiet)))
	}
	sink.Item(v)
}

func (i *webhookInstance) checkSilent() {
	now := i.env.Clock.Now()
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.sink == nil {
		return
	}
	for ext, at := range i.last {
		if d := now.Sub(at); d > i.stale && !i.silent[ext] {
			i.silent[ext] = true
			i.emitSilent(i.sink, ext, true, now, d)
		}
	}
}

// posted records a post for each ext it wrote to and clears their silent flag.
func (i *webhookInstance) posted(sink integrations.Sink, res Result, now time.Time) {
	exts := map[string]bool{}
	for _, n := range res.Nodes {
		exts[n.Ext] = true
	}
	for _, v := range res.Values {
		if v.NodeID != "" {
			exts[v.NodeID] = true
		} else {
			exts[v.Node] = true
		}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	i.sink = sink
	for ext := range exts {
		if ext == "" {
			continue
		}
		i.last[ext] = now
		delete(i.silent, ext)
		i.emitSilent(sink, ext, false, now, 0)
	}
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
	if i.stale > 0 {
		i.posted(sink, res, now)
	}
	i.mu.Lock()
	i.problems = res.Problems
	if len(res.Unmapped) > 0 {
		i.problems = []string{"not mapped: " + strings.Join(res.Unmapped, "; ")}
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
		h.Degraded, h.Detail = true, strings.Join(problems, "; ")
	}
	return h
}
