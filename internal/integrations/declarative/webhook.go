package declarative

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"text/template"
	"time"

	"github.com/tidwall/gjson"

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
	fFwdText    = "forward_text"
	fFwdChans   = "forward_channels"
	fFwdNode    = "forward_node"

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
			Help: "Required in issue mode, ignored in forward mode. A list of node blocks as for MQTT JSON; an item may have a message, a template shown in the issue"},
		{Key: fFwdText, Label: "Notice text", Type: integrations.FieldString, Group: "Forward", Placeholder: "{{ .source }}: {{ .detail }}",
			Help: "Forward mode: a template over the body for the notice text. Empty: the body's detail, message or text, else the whole body. Cut at 1000 characters"},
		{Key: fFwdNode, Label: "Node", Type: integrations.FieldString, Group: "Forward", Placeholder: "{{ .host }}",
			Help: "Forward mode: a template over the body that names the node the post is about, lower-cased. A maintenance window or hold on that node keeps the notice from the paging channels. Empty: no node, the notice always goes out"},
		{Key: fFwdChans, Label: "Channels", Type: integrations.FieldList, Group: "Forward",
			Help: "Forward mode: channel ids that get the notice. Empty: the paging channels. A channel that does not exist fails the post"},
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
		// Forward mode needs no mapping; "nodes" is ignored.
	default:
		return fmt.Errorf("config.%s: issue or forward", fHookMode)
	}
	if _, err := compileForward(cfg); err != nil {
		return err
	}
	if cfg.Duration(fStaleAfter, 0) < 0 {
		return fmt.Errorf("config.%s: a duration like 24h", fStaleAfter)
	}
	return nil
}

// ChannelRefs names the channels a forward-mode instance sends to.
func (webhookType) ChannelRefs(cfg integrations.Config) map[string][]string {
	if cfg.String(fHookMode) != modeForward {
		return nil
	}
	return map[string][]string{fFwdChans: cfg.Strings(fFwdChans)}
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
	i := &webhookInstance{env: env, auth: cfg.String(fAuth), header: cfg.String(fAuthHeader), secret: []byte(secret),
		stale: cfg.Duration(fStaleAfter, 0)}
	if cfg.String(fHookMode) == modeForward {
		f, err := compileForward(cfg)
		if err != nil {
			return nil, err
		}
		i.fwd = f
		return i, nil
	}
	m, err := ParseMapping(cfg[fNodes])
	if err != nil {
		return nil, err
	}
	m.Quiet = true
	i.m = m
	return i, nil
}

// forward is the compiled forward settings of an instance.
type forward struct {
	text, node *template.Template
	channels   []string
}

// compileForward checks the forward fields: both templates parse. It is run in
// either mode, so a bad template is refused when saved.
func compileForward(cfg integrations.Config) (*forward, error) {
	var f forward
	var err error
	if f.text, err = tmpl(fFwdText, cfg.String(fFwdText)); err != nil {
		return nil, fmt.Errorf("config.%s: %v", fFwdText, trimExecErr(err))
	}
	if f.node, err = tmpl(fFwdNode, cfg.String(fFwdNode)); err != nil {
		return nil, fmt.Errorf("config.%s: %v", fFwdNode, trimExecErr(err))
	}
	f.channels = cfg.Strings(fFwdChans)
	return &f, nil
}

type webhookInstance struct {
	m      *Compiled
	fwd    *forward // set in forward mode
	seq    atomic.Uint64
	env    integrations.Env
	auth   string
	header string
	secret []byte

	stale time.Duration

	mu       sync.Mutex
	problems []string
}

// silentKey is the item key before the sink applies the type's key prefix.
// A later instance's prefix already carries its id.
func (i *webhookInstance) silentKey() string {
	if strings.HasSuffix(i.env.KeyPrefix, "/"+i.env.ID+"/") {
		return "silent"
	}
	return i.env.ID + "/silent"
}

// Run waits for the end of the instance. With stale_after set it also checks
// every min(stale_after/4, 1m) which nodes have been silent too long. The
// last post time of a node is the time of its stored silent item, which each
// post refreshes, so a restart or reload loses nothing.
func (i *webhookInstance) Run(ctx context.Context, sink integrations.Sink) error {
	if i.stale <= 0 || i.env.SeenItems == nil {
		<-ctx.Done()
		return ctx.Err()
	}
	every := min(i.stale/4, time.Minute)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-i.env.Clock.After(every):
			i.checkSilent(sink)
		}
	}
}

func (i *webhookInstance) emitSilent(sink integrations.Sink, node, ext string, silent bool, now time.Time, quiet time.Duration) {
	v := integrations.ExtValue{Node: ext, NodeID: node, Key: i.silentKey(), Name: i.env.ID + " silent", Kind: "bool", Raw: "false", At: now}
	v.Attributes = []byte("{}")
	if silent {
		v.Raw = "true"
		v.Attributes = []byte(fmt.Sprintf(`{"message":"no post for %s"}`, integrations.Ago(quiet)))
	}
	sink.Item(v)
}

func (i *webhookInstance) checkSilent(sink integrations.Sink) {
	now := i.env.Clock.Now()
	for _, it := range i.env.SeenItems(i.env.KeyPrefix + i.silentKey()) {
		if d := now.Sub(it.Seen); it.Value == "false" && !it.Seen.IsZero() && d > i.stale {
			i.emitSilent(sink, it.Node, "", true, now, d)
		}
	}
}

// posted writes silent=false for each ext the post wrote to.
func (i *webhookInstance) posted(sink integrations.Sink, res Result, now time.Time) {
	exts := map[string]bool{}
	for _, n := range res.Nodes {
		exts[n.Ext] = true
	}
	for _, v := range res.Values {
		exts[v.Node] = true
	}
	for ext := range exts {
		if ext != "" {
			i.emitSilent(sink, "", ext, false, now, 0)
		}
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

// AuthorizeHeaders checks the secret from the headers alone. decided is false
// for a signature, which needs the body.
func (i *webhookInstance) AuthorizeHeaders(h http.Header) (ok, decided bool) {
	if i.auth == authHMAC {
		return false, false
	}
	return i.Authorize(h, nil), true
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
	if i.fwd != nil {
		return i.forward(body, now)
	}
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

// forward turns one post into a notice. It writes no item and opens no issue.
func (i *webhookInstance) forward(body []byte, now time.Time) (integrations.WebhookResult, error) {
	if i.env.Notify == nil {
		return integrations.WebhookResult{}, errors.New("notices are not available")
	}
	if !jsonDepthOK(body) {
		return integrations.WebhookResult{}, integrations.ErrBadBody
	}
	root := gjson.ParseBytes(body)
	data := element{res: root}.data(nil)
	var problems []string
	render := func(t *template.Template, what string) string {
		var b bytes.Buffer
		if err := t.Execute(&b, data); err != nil {
			problems = append(problems, what+": "+trimExecErr(err))
			return ""
		}
		return strings.TrimSpace(b.String())
	}
	text := ""
	if i.fwd.text != nil {
		text = render(i.fwd.text, fFwdText)
	}
	if text == "" {
		text = defaultForwardText(root, body)
	}
	if rs := []rune(text); len(rs) > maxMessage {
		text = string(rs[:maxMessage])
	}
	node := ""
	if i.fwd.node != nil {
		node = strings.ToLower(render(i.fwd.node, fFwdNode))
	}
	title := i.env.Name
	if title == "" {
		title = i.env.ID
	}
	ref := fmt.Sprintf("%s:%d.%d", i.env.ID, now.UnixNano(), i.seq.Add(1))
	var res integrations.WebhookResult
	err := i.env.Notify(node, i.fwd.channels, title, text, ref)
	switch {
	case errors.Is(err, integrations.ErrNoticeHeld):
		res.Note = "held: node " + node + " is in maintenance or held, paging channels not notified"
	case err != nil:
		return integrations.WebhookResult{}, err
	}
	i.mu.Lock()
	i.problems = problems
	i.mu.Unlock()
	return res, nil
}

// defaultForwardText is the first non-empty of the body's detail, message and
// text, else the compact body.
func defaultForwardText(root gjson.Result, body []byte) string {
	for _, k := range []string{"detail", "message", "text"} {
		if v := root.Get(k); v.Exists() && v.Type != gjson.Null {
			if s := strings.TrimSpace(v.String()); s != "" {
				return s
			}
		}
	}
	var b bytes.Buffer
	if err := json.Compact(&b, body); err != nil {
		return string(body)
	}
	return b.String()
}
