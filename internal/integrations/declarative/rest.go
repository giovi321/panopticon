package declarative

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/integrations"
)

// RestID is the type id of the REST poller.
const RestID = "rest"

type restType struct{}

func init() { integrations.Register(restType{}) }

func (restType) Manifest() integrations.Manifest {
	return integrations.Manifest{
		ID:            RestID,
		Name:          "REST JSON",
		Description:   "Poll a JSON API and map the answer to nodes and values, without code",
		Version:       "1.0",
		Docs:          "integrations/rest/",
		Mode:          integrations.ModePoll,
		Capabilities:  []string{integrations.CapDiscovery, integrations.CapAvailability, "catalog"},
		KeyPrefix:     "rest",
		SchemaVersion: 1,
		Interval:      time.Minute,
		AutoAdd:       true,
		Merge:         false,
		Icon:          "braces",
	}
}

// Field keys of rest.
const (
	fURL      = "url"
	fMethod   = "method"
	fHeaders  = "headers"
	fToken    = "token"
	fTokenHdr = "token_header"
	fTokenPre = "token_prefix"
	fBody     = "body"
	fTimeout  = "timeout"
	fNodes    = "nodes"
	fComplete = "complete"
	fCA       = "tls_ca"
	fPin      = "tls_pin_sha256"
	fInsecure = "tls_insecure"
)

func (restType) Schema() integrations.Schema {
	return integrations.Schema{
		URLField: fURL,
		Fields: []integrations.Field{
			{Key: fURL, Label: "Address", Type: integrations.FieldURL, Required: true, Placeholder: "https://nas.lan/api/pools"},
			{Key: fMethod, Label: "Method", Type: integrations.FieldEnum, Default: "GET",
				Options: []integrations.Option{{Value: "GET", Label: "GET"}, {Value: "POST", Label: "POST"}}},
			{Key: fToken, Label: "Token", Type: integrations.FieldSecret,
				Help: "A reference to a secret on the Panopticon host, sent in the header below"},
			{Key: fTokenHdr, Label: "Token header", Type: integrations.FieldString, Default: "Authorization", Advanced: true},
			{Key: fTokenPre, Label: "Token prefix", Type: integrations.FieldString, Default: "Bearer ", Advanced: true,
				Help: "Put before the token, then a space; empty for a bare key such as X-Api-Key"},
			{Key: fHeaders, Label: "Other headers", Type: integrations.FieldObject, Advanced: true,
				Help: `A JSON object of header names and values, never a secret: {"Accept": "application/json"}`},
			{Key: fBody, Label: "Request body", Type: integrations.FieldString, Advanced: true, Help: "Sent with POST"},
			{Key: fTimeout, Label: "Timeout", Type: integrations.FieldDuration, Default: "10s", Advanced: true, Help: "At most 30 s"},
			{Key: fNodes, Label: "Mapping", Type: integrations.FieldObject, Required: true, Group: "Mapping", Placeholder: `[{"for_each": "pools", "ext": "pool-{{ .name }}", "kind": "device", "items": [{"key": "pool/used_pct", "value": "used_percent", "unit": "%"}]}]`,
				Help: "A list of node blocks: for_each, ext, name, kind, parent, items. See the REST page of the docs"},
			{Key: fComplete, Label: "The answer lists everything", Type: integrations.FieldBool, Default: false, Group: "Mapping",
				Help: "Objects missing from an answer count as gone and are forgotten after the forget time. Leave off for a partial answer"},
			{Key: fCA, Label: "CA certificate", Type: integrations.FieldSecret, Group: "TLS", Advanced: true,
				Help: "A PEM file in secrets_dir/integrations, for an internal CA"},
			{Key: fPin, Label: "Pinned certificate SHA-256", Type: integrations.FieldString, Group: "TLS", Advanced: true},
			{Key: fInsecure, Label: "Do not verify TLS", Type: integrations.FieldBool, Default: false, Group: "TLS", Advanced: true,
				Help: "Shown as a warning. Prefer a CA or a pin"},
		},
	}
}

var headerName = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]{1,64}$")

var forbiddenHeaders = map[string]bool{"host": true, "content-length": true, "transfer-encoding": true, "connection": true}

func headersOf(cfg integrations.Config) (map[string]string, error) {
	out := map[string]string{}
	if v, ok := cfg[fHeaders]; ok && v != nil {
		m, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("config.%s: a JSON object of header names and values", fHeaders)
		}
		for k, x := range m {
			s, ok := x.(string)
			if !ok || !headerName.MatchString(k) || forbiddenHeaders[strings.ToLower(k)] || strings.ContainsAny(s, "\r\n") {
				return nil, fmt.Errorf("config.%s: %q is not a usable header", fHeaders, k)
			}
			out[k] = s
		}
	}
	return out, nil
}

func normPin(s string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), ":", ""))
}

func (restType) Validate(cfg integrations.Config) error {
	if _, err := ParseMapping(cfg[fNodes]); err != nil {
		return err
	}
	h, err := headersOf(cfg)
	if err != nil {
		return err
	}
	if cfg.String(fToken) != "" {
		name := cfg.String(fTokenHdr)
		if !headerName.MatchString(name) || forbiddenHeaders[strings.ToLower(name)] {
			return fmt.Errorf("config.%s: %q is not a usable header", fTokenHdr, name)
		}
		for k := range h {
			if strings.EqualFold(k, name) {
				return fmt.Errorf("config.%s: %s is set by the token; remove it here", fHeaders, k)
			}
		}
	}
	if t := cfg.Duration(fTimeout, 10*time.Second); t < time.Second || t > 30*time.Second {
		return fmt.Errorf("config.%s: between 1s and 30s", fTimeout)
	}
	if pin := normPin(cfg.String(fPin)); pin != "" {
		if b, err := hex.DecodeString(pin); err != nil || len(b) != sha256.Size {
			return fmt.Errorf("config.%s: 64 hex digits, colons allowed", fPin)
		}
	}
	if cfg.String(fMethod) != "POST" && cfg.String(fBody) != "" {
		return fmt.Errorf("config.%s: only sent with POST", fBody)
	}
	return nil
}

// fetcher makes the request of one instance.
type fetcher struct {
	cfg     integrations.Config
	env     integrations.Env
	http    *http.Client
	headers map[string]string
}

func newFetcher(cfg integrations.Config, env integrations.Env) (*fetcher, error) {
	o := integrations.TLSOptions{Insecure: cfg.Bool(fInsecure), PinSHA256: normPin(cfg.String(fPin))}
	if ca := env.Secrets[fCA]; ca != "" {
		o.CAPEM = []byte(ca)
	}
	if _, err := o.Config(); err != nil {
		return nil, err
	}
	hc := env.HTTP
	if env.NewHTTP != nil {
		hc = env.NewHTTP(o)
	}
	h, err := headersOf(cfg)
	if err != nil {
		return nil, err
	}
	return &fetcher{cfg: cfg, env: env, http: hc, headers: h}, nil
}

// StatusError is an answer outside 2xx.
type StatusError struct{ Status int }

func (e *StatusError) Error() string { return fmt.Sprintf("the server answered %d", e.Status) }

func (f *fetcher) get(ctx context.Context) ([]byte, int, error) {
	ctx, cancel := context.WithTimeout(ctx, f.cfg.Duration(fTimeout, 10*time.Second))
	defer cancel()
	method := f.cfg.String(fMethod)
	if method == "" {
		method = http.MethodGet
	}
	var body io.Reader
	if method == http.MethodPost && f.cfg.String(fBody) != "" {
		body = strings.NewReader(f.cfg.String(fBody))
	}
	req, err := http.NewRequestWithContext(ctx, method, f.cfg.String(fURL), body)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/json")
	for k, v := range f.headers {
		req.Header.Set(k, v)
	}
	if tok := f.env.Secrets[fToken]; tok != "" {
		name := f.cfg.String(fTokenHdr)
		if name == "" {
			name = "Authorization"
		}
		pre, ok := f.cfg[fTokenPre].(string)
		if !ok {
			pre = "Bearer "
		}
		if pre != "" && !strings.HasSuffix(pre, " ") {
			pre += " " // forms trim the space of "Bearer "
		}
		req.Header.Set(name, pre+tok)
	}
	resp, err := f.http.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return b, resp.StatusCode, &StatusError{Status: resp.StatusCode}
	}
	return b, resp.StatusCode, nil
}

// explain turns a request error into a sentence with the fix.
func explain(err error) string {
	var se *StatusError
	switch {
	case errors.As(err, &se) && (se.Status == 401 || se.Status == 403):
		return fmt.Sprintf("The server answered %d. Check the token, the header it goes in and the prefix.", se.Status)
	case errors.As(err, &se):
		return fmt.Sprintf("The server answered %d. Check the address and the method.", se.Status)
	case errors.Is(err, integrations.ErrRefused):
		return err.Error() + "."
	case strings.Contains(err.Error(), "does not match the pinned"):
		return "The certificate does not match the pinned SHA-256."
	case strings.Contains(err.Error(), "certificate") || strings.Contains(err.Error(), "x509"):
		return "Panopticon does not trust the certificate (" + err.Error() + "). Set a CA certificate or pin its SHA-256."
	case errors.Is(err, context.DeadlineExceeded):
		return "The server did not answer in time. Raise the timeout or check the address."
	}
	return "The request failed: " + err.Error() + "."
}

func (restType) Test(ctx context.Context, cfg integrations.Config, env integrations.Env) integrations.TestResult {
	f, err := newFetcher(cfg, env)
	if err != nil {
		return integrations.TestResult{Summary: err.Error()}
	}
	m, err := ParseMapping(cfg[fNodes])
	if err != nil {
		return integrations.TestResult{Summary: err.Error()}
	}
	doc, status, err := f.get(ctx)
	if err != nil {
		return integrations.TestResult{Summary: explain(err)}
	}
	res := m.Apply(doc, nil, env.Clock.Now())
	sum := fmt.Sprintf("HTTP %d, %d bytes: %d nodes, %d values, %d links", status, len(doc), len(res.Nodes), len(res.Values), len(res.Links))
	counts := map[string]int{"nodes": len(res.Nodes), "items": len(res.Values), "links": len(res.Links)}
	if len(res.Problems) > 0 {
		return integrations.TestResult{Summary: sum + ". Not mapped: " + strings.Join(res.Problems, "; ") + ".", Counts: counts}
	}
	if len(res.Nodes) == 0 {
		return integrations.TestResult{Summary: sum + ". The mapping found no node in the answer; check for_each and the paths.", Counts: counts}
	}
	return integrations.TestResult{OK: true, Summary: sum + ".", Counts: counts}
}

// Preview is the catalogue answer of rest and mqtt_json: the response next
// to what the mapping made of it.
type Preview struct {
	Status   int       `json:"status,omitempty"`
	Bytes    int       `json:"bytes"`
	Response string    `json:"response"`
	Items    []Entry   `json:"items"`
	Problems []string  `json:"problems,omitempty"`
	Links    []LinkRow `json:"links,omitempty"`
}

// Entry is one extracted value.
type Entry struct {
	Node  string `json:"node"`
	Key   string `json:"key"`
	Value string `json:"value"`
	Unit  string `json:"unit,omitempty"`
}

// LinkRow is one extracted link.
type LinkRow struct {
	From string `json:"from"`
	To   string `json:"to"`
	Type string `json:"type"`
}

const previewChars = 4000

func previewOf(doc []byte, status int, res Result) Preview {
	var pretty bytes.Buffer
	text := string(doc)
	if err := jsonIndent(&pretty, doc); err == nil {
		text = pretty.String()
	}
	if len(text) > previewChars {
		text = text[:previewChars] + "\n..."
	}
	p := Preview{Status: status, Bytes: len(doc), Response: text, Problems: res.Problems, Items: []Entry{}}
	for k, v := range res.Values {
		if k >= 100 {
			break
		}
		p.Items = append(p.Items, Entry{Node: v.Node, Key: v.Key, Value: v.Raw, Unit: v.Unit})
	}
	for _, l := range res.Links {
		to := l.To
		if to == "" {
			to = "node " + l.ToNode
		}
		p.Links = append(p.Links, LinkRow{From: l.From, To: to, Type: l.Type})
	}
	return p
}

func (restType) Catalog(ctx context.Context, cfg integrations.Config, env integrations.Env) (integrations.Catalog, error) {
	f, err := newFetcher(cfg, env)
	if err != nil {
		return integrations.Catalog{}, err
	}
	m, err := ParseMapping(cfg[fNodes])
	if err != nil {
		return integrations.Catalog{}, err
	}
	doc, status, err := f.get(ctx)
	if err != nil {
		return integrations.Catalog{}, errors.New(explain(err))
	}
	res := m.Apply(doc, nil, env.Clock.Now())
	return integrations.Catalog{Nodes: res.Nodes, Data: previewOf(doc, status, res)}, nil
}

func (restType) New(cfg integrations.Config, env integrations.Env) (integrations.Instance, error) {
	f, err := newFetcher(cfg, env)
	if err != nil {
		return nil, err
	}
	m, err := ParseMapping(cfg[fNodes])
	if err != nil {
		return nil, err
	}
	return &restInstance{f: f, m: m, env: env, complete: cfg.Bool(fComplete)}, nil
}

type restInstance struct {
	f        *fetcher
	m        *Compiled
	env      integrations.Env
	complete bool

	mu       sync.Mutex
	last     []integrations.ExtNode
	problems []string
}

func (i *restInstance) Run(ctx context.Context, sink integrations.Sink) error {
	doc, _, err := i.f.get(ctx)
	if err != nil {
		return errors.New(explain(err))
	}
	now := i.env.Clock.Now()
	res := i.m.Apply(doc, nil, now)
	res.Emit(sink, i.complete, now)
	i.mu.Lock()
	i.last, i.problems = res.Nodes, res.Problems
	i.mu.Unlock()
	return nil
}

func (i *restInstance) Discover(ctx context.Context) (integrations.Inventory, error) {
	i.mu.Lock()
	last := append([]integrations.ExtNode(nil), i.last...)
	i.mu.Unlock()
	if last == nil {
		doc, _, err := i.f.get(ctx)
		if err != nil {
			return integrations.Inventory{}, errors.New(explain(err))
		}
		last = i.m.Apply(doc, nil, i.env.Clock.Now()).Nodes
	}
	return integrations.Inventory{Nodes: last}, nil
}

func (i *restInstance) Health() integrations.InstanceHealth {
	i.mu.Lock()
	defer i.mu.Unlock()
	if len(i.problems) > 0 {
		return integrations.InstanceHealth{Degraded: true, Detail: "not mapped: " + strings.Join(i.problems, "; ")}
	}
	return integrations.InstanceHealth{}
}

func (i *restInstance) Close(context.Context) error { return nil }
