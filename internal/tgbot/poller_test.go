package tgbot

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

// fakeClock is a clock whose waits end only when the test advances it.
type fakeClock struct {
	mu      sync.Mutex
	now     time.Time
	waits   []wait
	delays  []time.Duration
	changed chan struct{}
}

type wait struct {
	at time.Time
	ch chan time.Time
}

func newFakeClock() *fakeClock { return &fakeClock{now: t0, changed: make(chan struct{}, 64)} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan time.Time, 1)
	c.waits = append(c.waits, wait{at: c.now.Add(d), ch: ch})
	c.delays = append(c.delays, d)
	select {
	case c.changed <- struct{}{}:
	default:
	}
	return ch
}

// Advance moves the clock and ends the waits that are due.
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	var keep []wait
	for _, w := range c.waits {
		if !w.at.After(c.now) {
			w.ch <- c.now
			continue
		}
		keep = append(keep, w)
	}
	c.waits = keep
}

// waitFor blocks until the poller has asked for n waits in all.
func (c *fakeClock) waitFor(t *testing.T, n int) []time.Duration {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		c.mu.Lock()
		if len(c.delays) >= n {
			out := append([]time.Duration(nil), c.delays...)
			c.mu.Unlock()
			return out
		}
		c.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatalf("poller did not wait %d times", n)
		}
		select {
		case <-c.changed:
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// memMeta is a meta table in memory.
type memMeta struct {
	mu sync.Mutex
	m  map[string]string
}

func (s *memMeta) Meta(key string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[key]
	return v, ok, nil
}

func (s *memMeta) SetMeta(key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]string{}
	}
	s.m[key] = value
	return nil
}

func (s *memMeta) get(key string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m[key]
}

// fakeBotAPI answers getUpdates from a queue of replies per token; with
// none queued it holds the request until the client gives up, as Telegram
// does for a long poll. Other methods answer ok.
type fakeBotAPI struct {
	mu      sync.Mutex
	replies map[string][]reply
	gets    map[string][]map[string]any
	calls   []string
	arrived chan string
	toasts  []string
	edits   []map[string]any
}

type reply struct {
	status int
	body   string
}

func newFakeBotAPI() *fakeBotAPI {
	return &fakeBotAPI{replies: map[string][]reply{}, gets: map[string][]map[string]any{}, arrived: make(chan string, 256)}
}

func (f *fakeBotAPI) queue(token string, rs ...reply) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replies[token] = append(f.replies[token], rs...)
}

func (f *fakeBotAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/bot"), "/", 2)
	token, method := parts[0], parts[1]
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	f.mu.Lock()
	f.calls = append(f.calls, method)
	if method != "getUpdates" {
		switch method {
		case "answerCallbackQuery":
			txt, _ := body["text"].(string)
			f.toasts = append(f.toasts, txt)
		case "editMessageReplyMarkup":
			f.edits = append(f.edits, body)
		}
		f.mu.Unlock()
		io.WriteString(w, `{"ok":true,"result":true}`)
		return
	}
	f.gets[token] = append(f.gets[token], body)
	var rp *reply
	if q := f.replies[token]; len(q) > 0 {
		rp, f.replies[token] = &q[0], q[1:]
	}
	f.mu.Unlock()
	f.arrived <- token
	if rp == nil {
		<-r.Context().Done()
		return
	}
	if rp.status != 0 {
		w.WriteHeader(rp.status)
	}
	io.WriteString(w, rp.body)
}

func (f *fakeBotAPI) getCount(token string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.gets[token])
}

func (f *fakeBotAPI) get(token string, n int) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gets[token][n]
}

// awaitGets blocks until token has had n getUpdates requests.
func (f *fakeBotAPI) awaitGets(t *testing.T, token string, n int) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for f.getCount(token) < n {
		select {
		case <-f.arrived:
		case <-deadline:
			t.Fatalf("%d getUpdates for the token, want %d", f.getCount(token), n)
		}
	}
}

// quiet checks that no new getUpdates arrives for a moment.
func (f *fakeBotAPI) quiet(t *testing.T, token string, n int) {
	t.Helper()
	time.Sleep(50 * time.Millisecond)
	if got := f.getCount(token); got != n {
		t.Fatalf("%d getUpdates, want still %d", got, n)
	}
}

type pressLog struct {
	mu  sync.Mutex
	ups []Update
	bot []Bot
}

func (p *pressLog) handle(_ context.Context, b Bot, u Update) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ups = append(p.ups, u)
	p.bot = append(p.bot, b)
}

func (p *pressLog) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.ups)
}

func newRig(t *testing.T) (*fakeBotAPI, *httptest.Server, *fakeClock, *memMeta, *pressLog, *Manager) {
	t.Helper()
	api := newFakeBotAPI()
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	clk := newFakeClock()
	meta := &memMeta{}
	pl := &pressLog{}
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{Meta: meta, Handle: pl.handle, Now: clk.Now, After: clk.After}
	m.Start(ctx)
	t.Cleanup(func() { cancel(); m.Wait() })
	return api, srv, clk, meta, pl, m
}

func TestPollerAdvancesOffset(t *testing.T) {
	api, srv, _, meta, pl, m := newRig(t)
	meta.SetMeta("telegram_offset_tg", "10")
	api.queue("1:a", reply{body: `{"ok":true,"result":[{"update_id":10,"callback_query":{"id":"q1","from":{"id":7},"data":"p1:x"}},{"update_id":11,"callback_query":{"id":"q2","from":{"id":7},"data":"p1:y"}}]}`})
	m.Apply([]Bot{{APIURL: srv.URL, Token: "1:a", Channels: []BotChannel{{ID: "tg", ChatID: "100"}}}})
	api.awaitGets(t, "1:a", 2)
	first := api.get("1:a", 0)
	if first["offset"] != float64(10) || first["timeout"] != float64(50) {
		t.Errorf("first getUpdates %v", first)
	}
	if au, _ := json.Marshal(first["allowed_updates"]); string(au) != `["callback_query"]` {
		t.Errorf("allowed_updates %s", au)
	}
	if second := api.get("1:a", 1); second["offset"] != float64(12) {
		t.Errorf("second offset %v, want 12", second["offset"])
	}
	if pl.count() != 2 || pl.ups[0].CallbackQuery.ID != "q1" || pl.ups[1].CallbackQuery.ID != "q2" || pl.bot[0].Channels[0].ID != "tg" {
		t.Errorf("handled %+v", pl.ups)
	}
	if v := meta.get("telegram_offset_tg"); v != "12" {
		t.Errorf("stored offset %q, want 12", v)
	}
	if !strings.Contains(m.Status("tg"), "receiving") {
		t.Errorf("status %q", m.Status("tg"))
	}
}

func TestPollerBacksOffOnError(t *testing.T) {
	api, srv, clk, _, _, m := newRig(t)
	for i := 0; i < 8; i++ {
		api.queue("1:a", reply{status: 502, body: `{"ok":false,"error_code":502,"description":"Bad Gateway"}`})
	}
	api.queue("1:a", reply{body: `{"ok":true,"result":[]}`}, reply{status: 502, body: `{"ok":false,"description":"Bad Gateway"}`})
	m.Apply([]Bot{{APIURL: srv.URL, Token: "1:a", Channels: []BotChannel{{ID: "tg", ChatID: "100"}}}})
	want := []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second, 80 * time.Second, 2 * time.Minute, 2 * time.Minute, 2 * time.Minute}
	for i, d := range want {
		api.awaitGets(t, "1:a", i+1)
		delays := clk.waitFor(t, i+1)
		if delays[i] != d {
			t.Fatalf("wait %d is %s, want %s", i+1, delays[i], d)
		}
		if st := m.Status("tg"); !strings.Contains(st, "502") || strings.Contains(st, "1:a") {
			t.Errorf("status %q", st)
		}
		// One tick before the wait ends, no new request.
		clk.Advance(d - time.Millisecond)
		api.quiet(t, "1:a", i+1)
		clk.Advance(time.Millisecond)
	}
	// A success resets the backoff: the next failure waits 5 s again.
	api.awaitGets(t, "1:a", 10)
	delays := clk.waitFor(t, len(want)+1)
	if d := delays[len(want)]; d != 5*time.Second {
		t.Errorf("wait after a success %s, want 5s", d)
	}
}

func TestPoller409ShowsInStatus(t *testing.T) {
	api, srv, clk, _, _, m := newRig(t)
	conflict := reply{status: 409, body: `{"ok":false,"error_code":409,"description":"Conflict: terminated by other getUpdates request"}`}
	api.queue("1:a", conflict, conflict)
	m.Apply([]Bot{{APIURL: srv.URL, Token: "1:a", Channels: []BotChannel{{ID: "tg", ChatID: "100"}}}})
	api.awaitGets(t, "1:a", 1)
	if d := clk.waitFor(t, 1)[0]; d != 5*time.Minute {
		t.Errorf("wait after 409 %s, want 5m", d)
	}
	if st := m.Status("tg"); !strings.Contains(st, "409") || !strings.Contains(st, "another") {
		t.Errorf("status %q", st)
	}
	clk.Advance(5*time.Minute - time.Second)
	api.quiet(t, "1:a", 1)
	clk.Advance(time.Second)
	api.awaitGets(t, "1:a", 2)
	clk.waitFor(t, 2)
	api.mu.Lock()
	defer api.mu.Unlock()
	for _, c := range api.calls {
		if c != "getUpdates" {
			t.Errorf("called %s", c)
		}
	}
}

func TestOnePollerPerToken(t *testing.T) {
	api, srv, _, _, _, m := newRig(t)
	m.Apply([]Bot{
		{APIURL: srv.URL, Token: "1:a", Channels: []BotChannel{{ID: "tg-a", ChatID: "100"}, {ID: "tg-b", ChatID: "200"}}},
		{APIURL: srv.URL, Token: "2:b", Channels: []BotChannel{{ID: "tg-c", ChatID: "300"}}},
	})
	api.awaitGets(t, "1:a", 1)
	api.awaitGets(t, "2:b", 1)
	api.quiet(t, "1:a", 1)
	api.quiet(t, "2:b", 1)
	if m.Running() != 2 {
		t.Errorf("%d pollers, want 2", m.Running())
	}
	for _, id := range []string{"tg-a", "tg-b", "tg-c"} {
		if m.Status(id) == "" {
			t.Errorf("no status for %s", id)
		}
	}
	// The same set again changes nothing: no poller restarts.
	m.Apply([]Bot{
		{APIURL: srv.URL, Token: "1:a", Channels: []BotChannel{{ID: "tg-a", ChatID: "100"}, {ID: "tg-b", ChatID: "200"}}},
		{APIURL: srv.URL, Token: "2:b", Channels: []BotChannel{{ID: "tg-c", ChatID: "300"}}},
	})
	api.quiet(t, "1:a", 1)
	api.quiet(t, "2:b", 1)
}

func TestPollerStopsOnReload(t *testing.T) {
	api, srv, _, _, pl, m := newRig(t)
	m.Apply([]Bot{{APIURL: srv.URL, Token: "1:a", Channels: []BotChannel{{ID: "tg", ChatID: "100"}}}})
	api.awaitGets(t, "1:a", 1)
	// The channel moves to another chat: the poller stays and hands later
	// presses the new chat.
	api.queue("1:a", reply{body: `{"ok":true,"result":[{"update_id":1,"callback_query":{"id":"q1","from":{"id":7},"data":"p1:x"}}]}`})
	m.Apply([]Bot{{APIURL: srv.URL, Token: "1:a", Channels: []BotChannel{{ID: "tg", ChatID: "999"}}}})
	// The held request ends only when the client gives up; the next request
	// gets the queued update.
	m.Apply(nil)
	if m.Running() != 0 {
		t.Errorf("%d pollers after the channel is gone", m.Running())
	}
	// The poller's goroutine has ended, not only left the map.
	deadline := time.Now().Add(5 * time.Second)
	for m.Live() != 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if m.Live() != 0 {
		t.Fatalf("%d poller goroutines still running", m.Live())
	}
	n := api.getCount("1:a")
	api.quiet(t, "1:a", n)
	if m.Status("tg") != "" {
		t.Errorf("status of a removed channel %q", m.Status("tg"))
	}
	// Back again: a fresh poller starts.
	m.Apply([]Bot{{APIURL: srv.URL, Token: "1:a", Channels: []BotChannel{{ID: "tg", ChatID: "999"}}}})
	api.awaitGets(t, "1:a", n+1)
	deadline = time.Now().Add(5 * time.Second)
	for pl.count() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if pl.count() != 1 || pl.bot[0].Channels[0].ChatID != "999" {
		t.Errorf("handled %+v with %+v", pl.ups, pl.bot)
	}
}

// A poller stopped and started again for the same token waits for the old
// one to end, so two never read the same offset at once.
func TestRestartedPollerWaitsForTheOldOne(t *testing.T) {
	api, srv, _, _, pl, m := newRig(t)
	release := make(chan struct{})
	entered := make(chan struct{}, 1)
	m.Handle = func(ctx context.Context, b Bot, u Update) {
		entered <- struct{}{}
		<-release
		pl.handle(ctx, b, u)
	}
	api.queue("1:a", reply{body: `{"ok":true,"result":[{"update_id":1,"callback_query":{"id":"q1","from":{"id":7},"data":"p1:x"}}]}`})
	bot := []Bot{{APIURL: srv.URL, Token: "1:a", Channels: []BotChannel{{ID: "tg", ChatID: "100"}}}}
	m.Apply(bot)
	<-entered
	m.Apply(nil)
	started := make(chan struct{})
	go func() { m.Apply(bot); close(started) }()
	select {
	case <-started:
		t.Fatal("successor started while the old poller was inside Handle")
	case <-time.After(50 * time.Millisecond):
	}
	// The wait does not hold the manager's lock: status still answers.
	status := make(chan string, 1)
	go func() { status <- m.Status("tg") }()
	select {
	case <-status:
	case <-time.After(time.Second):
		t.Fatal("Status blocked while Apply waits for the old poller")
	}
	if n := api.getCount("1:a"); n != 1 {
		t.Errorf("%d getUpdates while the old poller runs", n)
	}
	close(release)
	<-started
	api.awaitGets(t, "1:a", 2)
	if second := api.get("1:a", 1); second["offset"] != float64(2) {
		t.Errorf("successor offset %v, want 2", second["offset"])
	}
}
