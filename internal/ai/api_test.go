package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/giovi321/panopticon/internal/integrations"
)

type keyText string

func (k keyText) Reveal() string { return string(k) }

type fixedResolver struct{ addr netip.Addr }

func (r fixedResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{r.addr}, nil
}

// provider serves h and returns a guard that reaches it for the host name
// provider.example.net only.
func provider(t *testing.T, h http.Handler) (*integrations.Guard, string) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	g := &integrations.Guard{
		AllowHosts: []string{"provider.example.net"},
		Resolver:   fixedResolver{netip.MustParseAddr("203.0.113.10")},
		Dialer: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, srv.Listener.Addr().String())
		},
	}
	return g, "http://provider.example.net"
}

type recorder struct {
	mu     sync.Mutex
	bodies []map[string]any
	header []http.Header
	paths  []string
}

func (r *recorder) record(req *http.Request) {
	var b map[string]any
	json.NewDecoder(req.Body).Decode(&b)
	r.mu.Lock()
	r.bodies = append(r.bodies, b)
	r.header = append(r.header, req.Header.Clone())
	r.paths = append(r.paths, req.URL.Path)
	r.mu.Unlock()
}

func (r *recorder) count() int { r.mu.Lock(); defer r.mu.Unlock(); return len(r.bodies) }

type fakeTools struct {
	defs  []ToolDef
	calls []string
}

func (f *fakeTools) Tools() []ToolDef { return f.defs }
func (f *fakeTools) Call(_ context.Context, name string, _ json.RawMessage) (string, error) {
	f.calls = append(f.calls, name)
	return "result of " + name, nil
}

func toolsRW() *fakeTools {
	obj := map[string]any{"type": "object", "properties": map[string]any{}, "required": []string{}}
	return &fakeTools{defs: []ToolDef{
		{Name: "get_issue", Description: "read", Schema: obj},
		{Name: "mute_rule", Description: "write", Schema: obj, Write: true},
	}}
}

func apiCfg(typ, endpoint string) TargetConfig {
	return TargetConfig{ID: "t1", Type: typ, Enabled: true, API: &APIConfig{Endpoint: endpoint, Model: "m1", Tools: "read"}}
}

func apiReq() Request {
	return Request{Kind: KindTriage, Session: "s1", Fields: map[string]any{"bundle": "bundle text", "question": "why?"}}
}

func openaiAnswer(content string, in, out int, extra string) string {
	return `{"choices":[{"message":{"role":"assistant","content":` + jsonStr(content) + `},"finish_reason":"stop"}],"usage":{"prompt_tokens":` +
		itoa(in) + `,"completion_tokens":` + itoa(out) + extra + `}}`
}

func jsonStr(s string) string { b, _ := json.Marshal(s); return string(b) }
func itoa(n int) string       { b, _ := json.Marshal(n); return string(b) }

func TestOpenAICompatibleCost(t *testing.T) {
	var rec recorder
	g, ep := provider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r)
		io.WriteString(w, openaiAnswer("done", 1_000_000, 500_000, ""))
	}))
	cfg := apiCfg(TypeOpenAICompatible, ep+"/v1")
	cfg.API.InUSDPerMTok, cfg.API.OutUSDPerMTok = 3, 15
	tg, err := NewAPITarget(cfg, keyText("k-1"), g)
	if err != nil {
		t.Fatal(err)
	}
	a, err := tg.Run(context.Background(), apiReq())
	if err != nil {
		t.Fatal(err)
	}
	if a.CostUSD == nil || *a.CostUSD != 10.5 {
		t.Errorf("cost %v, want 10.5", a.CostUSD)
	}
	if a.Text != "done" || a.TokensIn != 1_000_000 || a.TokensOut != 500_000 || a.Status != StatusOK {
		t.Errorf("answer %+v", a)
	}
	if rec.paths[0] != "/v1/chat/completions" || rec.header[0].Get("Authorization") != "Bearer k-1" {
		t.Errorf("request %v %v", rec.paths, rec.header[0])
	}
}

func TestOpenAIUnpricedCostUnknown(t *testing.T) {
	g, ep := provider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, openaiAnswer("done", 10, 5, ""))
	}))
	tg, _ := NewAPITarget(apiCfg(TypeOpenAICompatible, ep+"/v1"), nil, g)
	a, err := tg.Run(context.Background(), apiReq())
	if err != nil || a.CostUSD != nil {
		t.Errorf("cost %v err %v", a.CostUSD, err)
	}
}

func TestOpenRouterReportedCost(t *testing.T) {
	g, ep := provider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, openaiAnswer("done", 1_000_000, 500_000, `,"cost":0.0123`))
	}))
	cfg := apiCfg(TypeOpenRouter, ep+"/api/v1")
	cfg.API.InUSDPerMTok, cfg.API.OutUSDPerMTok = 3, 15
	tg, _ := NewAPITarget(cfg, keyText("k"), g)
	a, err := tg.Run(context.Background(), apiReq())
	if err != nil || a.CostUSD == nil || *a.CostUSD != 0.0123 {
		t.Errorf("cost %v err %v", a.CostUSD, err)
	}
}

func TestOllamaCostZero(t *testing.T) {
	var rec recorder
	g, ep := provider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r)
		io.WriteString(w, `{"message":{"role":"assistant","content":"hi"},"done":true,"prompt_eval_count":12,"eval_count":3}`)
	}))
	tg, err := NewAPITarget(apiCfg(TypeOllama, ep), nil, g)
	if err != nil {
		t.Fatal(err)
	}
	a, err := tg.Run(context.Background(), apiReq())
	if err != nil {
		t.Fatal(err)
	}
	if a.CostUSD == nil || *a.CostUSD != 0 || a.TokensIn != 12 || a.TokensOut != 3 || a.Text != "hi" {
		t.Errorf("answer %+v", a)
	}
	if rec.paths[0] != "/api/chat" || rec.bodies[0]["stream"] != false {
		t.Errorf("request %v %v", rec.paths, rec.bodies[0])
	}
}

func toolNames(body map[string]any) []string {
	var out []string
	list, _ := body["tools"].([]any)
	for _, x := range list {
		m, _ := x.(map[string]any)
		if fn, ok := m["function"].(map[string]any); ok {
			out = append(out, fn["name"].(string))
		} else if n, ok := m["name"].(string); ok {
			out = append(out, n)
		}
	}
	return out
}

func TestToolsReadOnlyDefault(t *testing.T) {
	for _, typ := range []string{TypeOpenAI, TypeOllama, TypeAnthropic} {
		t.Run(typ, func(t *testing.T) {
			var rec recorder
			g, ep := provider(t, answerFor(typ, &rec))
			cfg := apiCfg(typ, ep)
			cfg.DailyCapUSD = 5
			cfg.API.Tools = "" // the default
			tg, err := NewAPITarget(cfg, keyText("k"), g, withSDKOptions(option.WithMaxRetries(0)), WithTools(toolsRW()))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tg.Run(context.Background(), apiReq()); err != nil {
				t.Fatal(err)
			}
			names := toolNames(rec.bodies[0])
			if len(names) != 1 || names[0] != "get_issue" {
				t.Errorf("tools sent: %v", names)
			}
		})
	}
}

func TestToolsModes(t *testing.T) {
	for _, c := range []struct {
		mode string
		want []string
	}{{"off", nil}, {"read", []string{"get_issue"}}, {"read-write", []string{"get_issue", "mute_rule"}}} {
		var rec recorder
		g, ep := provider(t, answerFor(TypeOpenAI, &rec))
		cfg := apiCfg(TypeOpenAI, ep)
		cfg.API.Tools = c.mode
		tg, _ := NewAPITarget(cfg, keyText("k"), g, WithTools(toolsRW()))
		if _, err := tg.Run(context.Background(), apiReq()); err != nil {
			t.Fatal(err)
		}
		if got := toolNames(rec.bodies[0]); strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("%s: tools %v, want %v", c.mode, got, c.want)
		}
	}
}

// A model that calls a tool it was not offered gets an error result; the tool
// does not run.
func TestUnofferedToolNotRun(t *testing.T) {
	var rec recorder
	n := 0
	g, ep := provider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r)
		n++
		if n == 1 {
			io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"","tool_calls":[{"id":"c1","type":"function","function":{"name":"mute_rule","arguments":"{}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
			return
		}
		io.WriteString(w, openaiAnswer("ok", 1, 1, ""))
	}))
	ts := toolsRW()
	tg, _ := NewAPITarget(apiCfg(TypeOpenAI, ep), keyText("k"), g, WithTools(ts))
	if _, err := tg.Run(context.Background(), apiReq()); err != nil {
		t.Fatal(err)
	}
	if len(ts.calls) != 0 {
		t.Errorf("ran %v", ts.calls)
	}
	msgs := rec.bodies[1]["messages"].([]any)
	last := msgs[len(msgs)-1].(map[string]any)
	if last["role"] != "tool" || !strings.Contains(last["content"].(string), "unknown tool") {
		t.Errorf("tool result %v", last)
	}
}

func TestToolLoopRuns(t *testing.T) {
	n := 0
	g, ep := provider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		if n == 1 {
			io.WriteString(w, `{"message":{"role":"assistant","content":"","tool_calls":[{"function":{"name":"get_issue","arguments":{"issue":"1"}}}]},"done":true,"prompt_eval_count":5,"eval_count":2}`)
			return
		}
		io.WriteString(w, `{"message":{"role":"assistant","content":"final"},"done":true,"prompt_eval_count":6,"eval_count":3}`)
	}))
	ts := toolsRW()
	tg, _ := NewAPITarget(apiCfg(TypeOllama, ep), nil, g, WithTools(ts))
	a, err := tg.Run(context.Background(), apiReq())
	if err != nil || a.Text != "final" || len(ts.calls) != 1 || ts.calls[0] != "get_issue" || a.TokensIn != 11 {
		t.Errorf("answer %+v err %v calls %v", a, err, ts.calls)
	}
}

func TestRedactErrorBody(t *testing.T) {
	const key = "sk-test-0123456789abcdef"
	for _, typ := range []string{TypeOpenAI, TypeOllama, TypeAnthropic} {
		t.Run(typ, func(t *testing.T) {
			g, ep := provider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(401)
				io.WriteString(w, `{"error":{"type":"authentication_error","message":"Incorrect API key `+key+` for https://u:p@example.net/v1"}}`)
			}))
			tg, err := NewAPITarget(apiCfg(typ, ep), keyText(key), g, withSDKOptions(option.WithMaxRetries(0)))
			if err != nil {
				t.Fatal(err)
			}
			_, err = tg.Run(context.Background(), apiReq())
			if err == nil {
				t.Fatal("no error")
			}
			if s := err.Error(); strings.Contains(s, key) || strings.Contains(s, "u:p") || strings.Contains(s, "p@example") {
				t.Errorf("error leaks: %s", s)
			}
		})
	}
}

func TestStatusErrorTextRedacted(t *testing.T) {
	const key = "sk-test-0123456789abcdef"
	for _, typ := range []string{TypeOpenAI, TypeOllama, TypeAnthropic} {
		for _, code := range []int{429, 529} {
			g, ep := provider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(code)
				io.WriteString(w, `{"error":"rate limited for key `+key+` at https://u:p@example.net/v1"}`)
			}))
			tg, _ := NewAPITarget(apiCfg(typ, ep), keyText(key), g, withSDKOptions(option.WithMaxRetries(0)))
			_, err := tg.Run(context.Background(), apiReq())
			var se *StatusError
			if !errors.As(err, &se) || se.Status != StatusBusy {
				t.Fatalf("%s %d: %v", typ, code, err)
			}
			if strings.Contains(se.Text, key) || strings.Contains(se.Text, "u:p") {
				t.Errorf("%s %d: StatusError.Text leaks: %s", typ, code, se.Text)
			}
		}
	}
}

func TestAnthropicIgnoresEnvironment(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "sk-env-leak-0123456789")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "tok-env-leak-0123456789")
	t.Setenv("ANTHROPIC_CUSTOM_HEADERS", "X-Review: injected")
	var rec recorder
	g, ep := provider(t, answerFor(TypeAnthropic, &rec))
	tg, err := NewAPITarget(apiCfg(TypeAnthropic, ep), keyText("sk-target-key-0123"), g, withSDKOptions(option.WithMaxRetries(0)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tg.Run(context.Background(), apiReq()); err != nil {
		t.Fatal(err)
	}
	h := rec.header[0]
	got := h.Get("X-Api-Key") + h.Get("Authorization")
	if !strings.Contains(got, "sk-target-key-0123") || strings.Contains(got, "leak") || h.Get("X-Review") != "" {
		t.Errorf("headers %v", h)
	}
	if _, err := NewAPITarget(apiCfg(TypeAnthropic, ep), nil, g); err == nil {
		t.Error("anthropic target without a key accepted")
	}
}

// A target with no timeout still ends: the default bound cuts a stalled body.
func TestRunBoundWithoutTimeout(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	g, ep := provider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	tg, _ := NewAPITarget(apiCfg(TypeOpenAI, ep), keyText("k"), g, withRunBound(300*time.Millisecond))
	done := make(chan error, 1)
	go func() { _, err := tg.Run(context.Background(), apiReq()); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, ErrNoAnswer) {
			t.Errorf("err %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a run without timeout did not end")
	}
}

func TestOpenRouterNoCostFlagged(t *testing.T) {
	var buf bytes.Buffer
	g, ep := provider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, openaiAnswer("done", 10, 5, ""))
	}))
	tg, _ := NewAPITarget(apiCfg(TypeOpenRouter, ep), keyText("k"), g, WithLogger(slog.New(slog.NewTextHandler(&buf, nil))))
	for i := 0; i < 2; i++ {
		a, err := tg.Run(context.Background(), apiReq())
		if err != nil || a.CostUSD != nil {
			t.Fatalf("cost %v err %v", a.CostUSD, err)
		}
	}
	if n := strings.Count(buf.String(), "reported no cost"); n != 1 {
		t.Errorf("logged %d times: %s", n, buf.String())
	}
}

func TestDefaultPriceEnablesTarget(t *testing.T) {
	cfg := TargetConfig{ID: "a", Type: TypeAnthropic, Enabled: true, DailyCapUSD: 5,
		API: &APIConfig{Model: "claude-opus-5-5", KeyRef: "env:PANOPTICON_INT_K", TokensPerRun: 50000}}
	if err := Validate(cfg); err != nil {
		t.Errorf("known default price: %v", err)
	}
	cfg.API.Model = "unlisted-model"
	if err := Validate(cfg); err == nil {
		t.Error("unlisted model without prices accepted")
	}
}

func TestRedactFunction(t *testing.T) {
	const key = "abc123SECRETvalue"
	out := Redact("bad key "+key+" at https://u:p@example.net/x?api_key=zzz9 and https://user2:pw2@example.net", keyText(key), "https://root:rootpw@example.net/v1?token=qq77")
	for _, s := range []string{key, "u:p", "pw2", "rootpw", "qq77", "zzz9"} {
		if strings.Contains(out, s) {
			t.Errorf("%q still in %q", s, out)
		}
	}
	if !strings.Contains(Redact("plain", nil, ""), "plain") {
		t.Error("plain text changed")
	}
	// A short key is not replaced inside ordinary words.
	if Redact("an apple", keyText("ap"), "") != "an apple" {
		t.Error("short key replaced")
	}
}

func TestGuardRefusesUnlisted(t *testing.T) {
	g := &integrations.Guard{Resolver: fixedResolver{netip.MustParseAddr("203.0.113.5")}}
	for _, typ := range []string{TypeOpenAI, TypeOllama, TypeAnthropic} {
		tg, err := NewAPITarget(apiCfg(typ, "http://203.0.113.5:8080"), keyText("k"), g, withSDKOptions(option.WithMaxRetries(0)))
		if err != nil {
			t.Fatal(err)
		}
		_, err = tg.Run(context.Background(), apiReq())
		if err == nil || !errors.Is(err, integrations.ErrRefused) || !strings.Contains(err.Error(), "network.allow") {
			t.Errorf("%s: %v", typ, err)
		}
	}
	if _, err := NewAPITarget(apiCfg(TypeOpenAI, ""), keyText("k"), nil); err == nil {
		t.Error("nil guard accepted")
	}
}

func TestProviderHostAndDefaults(t *testing.T) {
	for typ, want := range map[string]string{TypeAnthropic: "api.anthropic.com", TypeOpenAI: "api.openai.com", TypeOpenRouter: "openrouter.ai", TypeOllama: "", TypeOpenAICompatible: ""} {
		if got := ProviderHost(typ); got != want {
			t.Errorf("%s: %q", typ, got)
		}
	}
	if _, _, ok := DefaultPrices(TypeOpenAI, "no-such-model"); ok {
		t.Error("price for an unknown model")
	}
	if in, out, ok := DefaultPrices(TypeAnthropic, "claude-opus-5-5"); !ok || in != 4 || out != 20 {
		t.Errorf("%v %v %v", in, out, ok)
	}
}

func TestProbeSendsNoTools(t *testing.T) {
	var rec recorder
	g, ep := provider(t, answerFor(TypeOpenAI, &rec))
	tg, _ := NewAPITarget(apiCfg(TypeOpenAI, ep), keyText("k"), g, WithTools(toolsRW()))
	if _, err := TestConnection(context.Background(), tg); err != nil {
		t.Fatal(err)
	}
	if len(toolNames(rec.bodies[0])) != 0 {
		t.Errorf("probe sent tools: %v", rec.bodies[0]["tools"])
	}
}

// answerFor answers a plain text turn in the wire format of the type.
func answerFor(typ string, rec *recorder) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r)
		switch typ {
		case TypeOllama:
			io.WriteString(w, `{"message":{"role":"assistant","content":"ok"},"done":true,"prompt_eval_count":1,"eval_count":1}`)
		case TypeAnthropic:
			w.Header().Set("Content-Type", "text/event-stream")
			sse := func(ev, data string) { io.WriteString(w, "event: "+ev+"\ndata: "+data+"\n\n") }
			sse("message_start", `{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"m1","content":[],"stop_reason":null,"usage":{"input_tokens":10,"output_tokens":1}}}`)
			sse("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`)
			sse("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ok"}}`)
			sse("content_block_stop", `{"type":"content_block_stop","index":0}`)
			sse("message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`)
			sse("message_stop", `{"type":"message_stop"}`)
		default:
			io.WriteString(w, openaiAnswer("ok", 1, 1, ""))
		}
	})
}

// A key that would straddle the clip boundary of the error body is redacted
// before the body is cut.
func TestRedactBeforeClip(t *testing.T) {
	const key = "sk-test-0123456789abcdef"
	for _, typ := range []string{TypeOpenAI, TypeOllama} {
		g, ep := provider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(500)
			io.WriteString(w, strings.Repeat("x", maxErrorBody-5)+key)
		}))
		tg, _ := NewAPITarget(apiCfg(typ, ep), keyText(key), g)
		_, err := tg.Run(context.Background(), apiReq())
		if err == nil || strings.Contains(err.Error(), "sk-te") {
			t.Errorf("%s: error leaks the start of the key: %v", typ, err)
		}
	}
}

// A drive review sent to an API target carries its instructions as system
// text, the bundle in the user turn, no tools, and the target's own model: the
// request's hint names a runner model and is not a provider model id.
func TestSmartReviewOnAPITarget(t *testing.T) {
	var rec recorder
	g, ep := provider(t, answerFor(TypeOpenAI, &rec))
	tg, err := NewAPITarget(apiCfg(TypeOpenAI, ep), keyText("k"), g, WithTools(toolsRW()))
	if err != nil {
		t.Fatal(err)
	}
	req := Request{Kind: KindSmartReview, Session: "s1", Model: "sonnet",
		Fields: map[string]any{"instructions": "Judge the drive.", "bundle": "disk report text"}}
	if _, err := tg.Run(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if len(rec.bodies) != 1 {
		t.Fatalf("%d requests", len(rec.bodies))
	}
	b := rec.bodies[0]
	if len(toolNames(b)) != 0 {
		t.Errorf("tools sent: %v", b["tools"])
	}
	if b["model"] != "m1" {
		t.Errorf("model %v, want the target's own", b["model"])
	}
	msgs, _ := b["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("messages: %v", msgs)
	}
	sys, _ := msgs[0].(map[string]any)["content"].(string)
	user, _ := msgs[1].(map[string]any)["content"].(string)
	if !strings.HasPrefix(sys, "Judge the drive.") {
		t.Errorf("system: %q", sys)
	}
	if !strings.Contains(user, "disk report text") || strings.Contains(sys, "disk report text") {
		t.Errorf("bundle must be in the user turn only: system %q user %q", sys, user)
	}
	if strings.TrimSpace(user) == "" {
		t.Error("empty user turn")
	}
}

// The model hint of a triage request still reaches an API target.
func TestTriageHintStillUsed(t *testing.T) {
	var rec recorder
	g, ep := provider(t, answerFor(TypeOpenAI, &rec))
	tg, _ := NewAPITarget(apiCfg(TypeOpenAI, ep), keyText("k"), g, WithTools(toolsRW()))
	req := apiReq()
	req.Model = "hint-model"
	if _, err := tg.Run(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if rec.bodies[0]["model"] != "hint-model" {
		t.Errorf("model %v", rec.bodies[0]["model"])
	}
}
