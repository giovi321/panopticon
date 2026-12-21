package channels_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	mochi "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/ingest"
)

// recorder is an HTTP endpoint that fails the first fail requests with 500.
type recorder struct {
	mu     sync.Mutex
	fail   int
	bodies [][]byte
	heads  []http.Header
	paths  []string
	answer string
}

func (rc *recorder) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	rc.mu.Lock()
	defer rc.mu.Unlock()
	rc.bodies = append(rc.bodies, b)
	rc.heads = append(rc.heads, r.Header.Clone())
	rc.paths = append(rc.paths, r.URL.Path)
	if rc.fail > 0 {
		rc.fail--
		w.WriteHeader(500)
		io.WriteString(w, `{"ok":false,"description":"Internal Server Error"}`)
		return
	}
	io.WriteString(w, rc.answer)
}

func TestTelegramPayloadFailureThenRetry(t *testing.T) {
	rc := &recorder{fail: 1, answer: `{"ok":true,"result":{}}`}
	srv := httptest.NewServer(rc)
	defer srv.Close()

	tg, err := channels.Build(config.Channel{ID: "telegram", Type: "telegram", Events: []string{"raised", "worse"},
		Settings: map[string]any{"chat_id": "-1001234", "message_thread_id": 42, "api_url": srv.URL, "token_env": "X"},
		Secrets:  map[string]string{"token": "123:abc"}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, leaked := tg.Settings["token_env"]; leaked {
		t.Fatal("settings shown with the secret's variable")
	}
	r := newRig(t)
	r.rule("disk", engine.SevCritical, engine.TrackNever, nil)
	o := r.outbox(tg)
	r.feed("orion", "disk", "95")
	r.advance(5 * time.Minute)
	step(t, o, "telegram")
	if len(rc.bodies) != 1 {
		t.Fatalf("requests %d", len(rc.bodies))
	}
	if rec := records(t, o, 1)[0]; rec.Status != channels.StatusPending || !strings.Contains(rec.LastError, "500") {
		t.Fatalf("%+v", rec)
	}
	r.advance(30 * time.Second)
	step(t, o, "telegram")
	if len(rc.bodies) != 2 || rc.paths[1] != "/bot123:abc/sendMessage" {
		t.Fatalf("requests %v", rc.paths)
	}
	var msg map[string]any
	if err := json.Unmarshal(rc.bodies[1], &msg); err != nil {
		t.Fatal(err)
	}
	text, _ := msg["text"].(string)
	if msg["chat_id"] != "-1001234" || msg["message_thread_id"] != float64(42) || msg["parse_mode"] != "HTML" {
		t.Fatalf("payload %v", msg)
	}
	for _, want := range []string{"<b>CRITICAL</b> ORION disk at 95 %", "Raised, age 5 min",
		`<a href="https://panopticon.example/#/issues/L1">issue L1</a>`} {
		if !strings.Contains(text, want) {
			t.Errorf("text %q lacks %q", text, want)
		}
	}
	if rec := records(t, o, 1)[0]; rec.Status != channels.StatusSent || len(rec.Attempts) != 2 {
		t.Fatalf("%+v", rec)
	}
}

func TestTelegramEscapesAndHidesToken(t *testing.T) {
	d := channels.TestDelivery("telegram", "", time.Now())
	d.Issue.Title = "<script> & co"
	if s := channels.TelegramText(d); !strings.Contains(s, "&lt;script&gt; &amp; co") {
		t.Fatalf("not escaped: %s", s)
	}
	tg := &channels.Telegram{APIURL: "http://127.0.0.1:1", Token: "123:secret", ChatID: "1"}
	err := tg.Send(context.Background(), d)
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("error %v", err)
	}
}

func TestTelegramBadRequestIsPermanent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		io.WriteString(w, `{"ok":false,"description":"Bad Request: chat not found"}`)
	}))
	defer srv.Close()
	tg := &channels.Telegram{APIURL: srv.URL, Token: "1:x", ChatID: "1"}
	err := tg.Send(context.Background(), channels.TestDelivery("t", "", time.Now()))
	if !channels.IsPermanent(err) || !strings.Contains(err.Error(), "chat not found") {
		t.Fatalf("%v", err)
	}
}

func TestWebhookSignatureFailureThenRetry(t *testing.T) {
	rc := &recorder{fail: 1}
	srv := httptest.NewServer(rc)
	defer srv.Close()
	wh, err := channels.Build(config.Channel{ID: "hook", Type: "webhook", Events: []string{"all"},
		Settings: map[string]any{"url": srv.URL + "/in", "secret_env": "S"}, Secrets: map[string]string{"secret": "s3cret"}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := newRig(t)
	r.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	o := r.outbox(wh)
	r.feed("orion", "disk", "95")
	step(t, o, "hook")
	r.advance(30 * time.Second)
	step(t, o, "hook")
	if len(rc.bodies) != 2 {
		t.Fatalf("requests %d", len(rc.bodies))
	}
	body, h := rc.bodies[1], rc.heads[1]
	if got, want := h.Get("X-Panopticon-Signature"), channels.Sign("s3cret", body); got != want || !strings.HasPrefix(got, "sha256=") {
		t.Fatalf("signature %q, want %q", got, want)
	}
	if h.Get("X-Panopticon-Event") != "raised" || h.Get("X-Panopticon-Delivery") != "1" || h.Get("Content-Type") != "application/json" {
		t.Fatalf("headers %v", h)
	}
	var p channels.Payload
	if err := json.Unmarshal(body, &p); err != nil {
		t.Fatal(err)
	}
	if p.Kind != "raised" || p.Issue.ID != 1 || p.Issue.Rule != "disk" || p.Issue.State != "open" ||
		p.Event.Kind != "raised" || p.Issue.Link != "https://panopticon.example/#/issues/L1" {
		t.Fatalf("payload %+v", p)
	}
	if _, err := channels.Build(config.Channel{ID: "hook", Type: "webhook", Settings: map[string]any{"url": "ftp://x"}}, nil, nil); err == nil {
		t.Fatal("a non-http URL was accepted")
	}
}

func TestMQTTPublishesRetainedStateAndEvents(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	b := mochi.New(&mochi.Options{InlineClient: true})
	if err := b.AddHook(new(auth.Hook), &auth.Options{Ledger: &auth.Ledger{
		Auth: auth.AuthRules{{Username: "panopticon", Password: "pw-for-tests", Allow: true}},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := b.AddListener(listeners.NewTCP(listeners.Config{ID: "t", Address: addr})); err != nil {
		t.Fatal(err)
	}
	go b.Serve()
	defer b.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	pubUp := make(chan struct{}, 1)
	pub := ingest.StartMQTT(ctx, ingest.MQTTOptions{Broker: "tcp://" + addr, Username: "panopticon", Password: "pw-for-tests", ClientID: "pub",
		RetryInterval: 50 * time.Millisecond, OnConnected: func() { signal(pubUp) }},
		func(string, []byte, bool) {}, log)
	awaitEvent(t, "publisher connect", pubUp)

	spec, err := channels.Build(config.Channel{ID: "mqtt", Type: "mqtt", Events: []string{"all"}, Settings: map[string]any{"prefix": "homelab"}}, channels.Fixed(pub), nil)
	if err != nil {
		t.Fatal(err)
	}
	r := newRig(t)
	r.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	o := r.outbox(spec)
	r.feed("orion", "disk", "95")
	step(t, o, "mqtt")
	if rec := records(t, o, 1)[0]; rec.Status != channels.StatusSent {
		t.Fatalf("%+v", rec)
	}

	// A subscriber that connects afterwards gets the retained state.
	type msg struct {
		topic    string
		body     string
		retained bool
	}
	var mu sync.Mutex
	var got []msg
	arrived := make(chan struct{}, 1)
	sub := ingest.StartMQTT(ctx, ingest.MQTTOptions{Broker: "tcp://" + addr, Username: "panopticon", Password: "pw-for-tests", ClientID: "sub",
		Topics: []string{"homelab/issues/#"}, RetryInterval: 50 * time.Millisecond}, func(topic string, p []byte, retained bool) {
		mu.Lock()
		got = append(got, msg{topic, string(p), retained})
		mu.Unlock()
		signal(arrived)
	}, log)
	waitMsg(t, "retained state", arrived, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(got) == 1
	})
	mu.Lock()
	m := got[0]
	mu.Unlock()
	var st channels.PayloadIssue
	if err := json.Unmarshal([]byte(m.body), &st); err != nil {
		t.Fatal(err)
	}
	if m.topic != "homelab/issues/1" || !m.retained || st.State != "open" || st.ID != 1 || st.Severity != "warning" {
		t.Fatalf("retained %+v %+v", m, st)
	}
	_ = sub

	// Recovery: an event, not retained, and the retained state is cleared.
	r.feed("orion", "disk", "50")
	step(t, o, "mqtt")
	waitMsg(t, "recovered event", arrived, func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, x := range got {
			if x.topic == "homelab/issues/events" && strings.Contains(x.body, `"kind":"recovered"`) && !x.retained {
				return true
			}
		}
		return false
	})
	waitMsg(t, "retained cleared", arrived, func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, x := range got {
			if x.topic == "homelab/issues/1" && x.body == "" {
				return true
			}
		}
		return false
	})

	// Without a connection the delivery fails and is retried.
	if err := (&channels.MQTT{Prefix: "homelab"}).Send(ctx, channels.TestDelivery("mqtt", "", time.Now())); err == nil {
		t.Fatal("no publisher accepted")
	}
}

// signal wakes a waiter without blocking the sender.
func signal(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// eventBound is the longest a test waits for something that normally takes
// milliseconds. It only fires on a hang; a slow runner does not reach it.
const eventBound = 60 * time.Second

func awaitEvent(t *testing.T, what string, c <-chan struct{}) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(eventBound):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// waitMsg re-checks ok each time the handler signals an arrival.
func waitMsg(t *testing.T, what string, arrived <-chan struct{}, ok func() bool) {
	t.Helper()
	deadline := time.After(eventBound)
	for !ok() {
		select {
		case <-arrived:
		case <-deadline:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func TestTelegramNamesRef(t *testing.T) {
	d := channels.Delivery{Kind: "raised", Issue: engine.Issue{ID: 27, Ref: "L27", Title: "disk", Severity: "critical", Opened: time.Now()},
		Link: channels.IssueLink("https://panopticon.example", "L27"), Now: time.Now()}
	want := `<a href="https://panopticon.example/#/issues/L27">issue L27</a>`
	if s := channels.TelegramText(d); !strings.Contains(s, want) {
		t.Fatalf("text %q lacks %q", s, want)
	}
	if got := channels.IssueLink("https://panopticon.example/", "#256"); got != "https://panopticon.example/#/issues/256" {
		t.Errorf("link %q", got)
	}
	if channels.IssueLink("", "L27") != "" {
		t.Error("link without public URL")
	}
}

type clearPub struct {
	topics   []string
	payloads [][]byte
	retained []bool
}

func (p *clearPub) Publish(topic string, payload []byte, retained bool) error {
	p.topics = append(p.topics, topic)
	p.payloads = append(p.payloads, payload)
	p.retained = append(p.retained, retained)
	return nil
}

func TestClearOldTopics(t *testing.T) {
	p := &clearPub{}
	if err := channels.ClearOldTopics(p, "homelab", []int64{4, 7}); err != nil {
		t.Fatal(err)
	}
	want := []string{"homelab/problems/4", "homelab/problems/7"}
	if len(p.topics) != 2 {
		t.Fatalf("topics %v", p.topics)
	}
	for i, w := range want {
		if p.topics[i] != w || p.payloads[i] != nil || !p.retained[i] {
			t.Fatalf("publish %d: %q %v %v", i, p.topics[i], p.payloads[i], p.retained[i])
		}
	}
}

func TestMQTTStateCarriesNumber(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	b := mochi.New(&mochi.Options{InlineClient: true})
	if err := b.AddHook(new(auth.Hook), &auth.Options{Ledger: &auth.Ledger{
		Auth: auth.AuthRules{{Username: "panopticon", Password: "pw-for-tests", Allow: true}},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := b.AddListener(listeners.NewTCP(listeners.Config{ID: "t", Address: addr})); err != nil {
		t.Fatal(err)
	}
	go b.Serve()
	defer b.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	pubUp := make(chan struct{}, 1)
	pub := ingest.StartMQTT(ctx, ingest.MQTTOptions{Broker: "tcp://" + addr, Username: "panopticon", Password: "pw-for-tests", ClientID: "pub",
		RetryInterval: 50 * time.Millisecond, OnConnected: func() { signal(pubUp) }},
		func(string, []byte, bool) {}, log)
	awaitEvent(t, "publisher connect", pubUp)

	spec, err := channels.Build(config.Channel{ID: "mqtt", Type: "mqtt", Events: []string{"all"}, Settings: map[string]any{"prefix": "homelab"}}, channels.Fixed(pub), nil)
	if err != nil {
		t.Fatal(err)
	}
	r := newRig(t)
	r.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	o := r.outbox(spec)
	r.feed("orion", "disk", "95")
	if err := r.db.SetNote(1, 246, "246 a.md"); err != nil {
		t.Fatal(err)
	}
	step(t, o, "mqtt")

	var mu sync.Mutex
	var bodies []string
	arrived := make(chan struct{}, 1)
	ingest.StartMQTT(ctx, ingest.MQTTOptions{Broker: "tcp://" + addr, Username: "panopticon", Password: "pw-for-tests", ClientID: "sub",
		Topics: []string{"homelab/issues/#"}, RetryInterval: 50 * time.Millisecond}, func(topic string, p []byte, retained bool) {
		mu.Lock()
		if retained {
			bodies = append(bodies, string(p))
		}
		mu.Unlock()
		signal(arrived)
	}, log)
	waitMsg(t, "retained state", arrived, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(bodies) == 1
	})
	mu.Lock()
	body := bodies[0]
	mu.Unlock()
	for _, want := range []string{`"ref":"#246"`, `"local":"L1"`, `"number":246`, `"note":"246 a.md"`} {
		if !strings.Contains(body, want) {
			t.Errorf("state %s lacks %s", body, want)
		}
	}
}

func burstNote(n int) *channels.BurstNote {
	b := &channels.BurstNote{More: n}
	for i := 1; i <= n && i <= 10; i++ {
		b.Lines = append(b.Lines, channels.BurstLine{DeliveryID: int64(i), IssueID: int64(i), Ref: fmt.Sprintf("L%d", i), Title: fmt.Sprintf("NODE-A core %d temperature", i)})
	}
	return b
}

func TestTelegramTextBurstLine(t *testing.T) {
	now := time.Now()
	d := channels.Delivery{Kind: "raised", Issue: engine.Issue{ID: 27, Ref: "L27", Title: "NODE-A package temperature", Severity: "warning", Opened: now},
		Gate: &channels.GateNote{Decision: channels.GateNotify, Source: channels.GateSourceAI, Reason: "hot"},
		Link: channels.IssueLink("https://panopticon.example", "L27"), Now: now, Burst: burstNote(4)}
	s := channels.TelegramText(d)
	want := "Gate: hot\nand 4 more from the same rule on this node: NODE-A core 1 temperature; NODE-A core 2 temperature; NODE-A core 3 temperature; NODE-A core 4 temperature\n<a href="
	if !strings.Contains(s, want) {
		t.Fatalf("text %q lacks the burst line after the gate line", s)
	}
	// Many siblings: ten named, then "...", the line cut at 600 characters.
	d.Burst = burstNote(30)
	for i := range d.Burst.Lines {
		d.Burst.Lines[i].Title = strings.Repeat("t", 80)
	}
	line := channels.BurstText(d.Burst)
	if n := len([]rune(line)); n > 600 || !strings.HasPrefix(line, "and 30 more from the same rule on this node: ") || !strings.HasSuffix(line, "...") {
		t.Errorf("line of %d characters: %q", n, line)
	}
	d.Burst = nil
	if s := channels.TelegramText(d); strings.Contains(s, "more from the same rule") {
		t.Errorf("text without a burst note: %q", s)
	}
}

func TestWebhookPayloadBurst(t *testing.T) {
	rc := &recorder{}
	srv := httptest.NewServer(rc)
	defer srv.Close()
	wh := &channels.Webhook{URL: srv.URL, Secret: "s"}
	d := channels.Delivery{ID: 1, Kind: "raised", Issue: engine.Issue{ID: 27, Ref: "L27", Title: "x", Severity: "warning"}, Burst: burstNote(4)}
	if err := wh.Send(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	d.Burst = nil
	if err := wh.Send(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	var p channels.Payload
	if err := json.Unmarshal(rc.bodies[0], &p); err != nil {
		t.Fatal(err)
	}
	if p.Burst == nil || p.Burst.More != 4 || len(p.Burst.Issues) != 4 || p.Burst.Issues[0].Ref != "L1" || p.Burst.Issues[3].Title != "NODE-A core 4 temperature" {
		t.Fatalf("burst %+v", p.Burst)
	}
	if strings.Contains(string(rc.bodies[1]), `"burst"`) {
		t.Errorf("a page without a burst note carries one: %s", rc.bodies[1])
	}
}
