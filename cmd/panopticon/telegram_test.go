package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/tgbot"
)

// fakeTelegramAPI counts getUpdates per token and holds each request until
// the client gives up.
type fakeTelegramAPI struct {
	mu   sync.Mutex
	gets map[string]int
}

func (f *fakeTelegramAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// The body is read first: the server notices a closed connection
	// only once it has read the request.
	_, _ = io.ReadAll(r.Body)
	tok := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/bot"), "/", 2)[0]
	f.mu.Lock()
	f.gets[tok]++
	f.mu.Unlock()
	<-r.Context().Done()
}

func (f *fakeTelegramAPI) count(tok string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gets[tok]
}

func TestTelegramButtonsWiredToChannelsAndPollers(t *testing.T) {
	fake := &fakeTelegramAPI{gets: map[string]int{}}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	live, _ := liveFrom(t, "public_url: https://panopticon.example\ntelegram: {allowed_user_ids: ['7001'], snooze_for: 2h}\n")
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(context.Background())
	tb := startTelegramButtons(ctx, live, db, &api.Server{}, func() *time.Location { return time.UTC }, time.Now, quietLog)
	defer func() { cancel(); tb.mgr.Wait() }()

	build := func(id, chat, token string) channels.Spec {
		s, err := channels.Build(config.Channel{ID: id, Type: "telegram", Events: []string{"raised"},
			Settings: map[string]any{"chat_id": chat, "api_url": srv.URL, "token_env": "X"}, Secrets: map[string]string{"token": token}}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	specs := []channels.Spec{build("tg-a", "100", "1:a"), build("tg-b", "200", "1:a"), build("tg-c", "300", "2:b")}
	tb.wire(specs)
	tb.apply(specs)
	tg := specs[0].Channel.(*channels.Telegram)
	if tg.Actions == nil || tg.Buttons == nil || tg.Inbound == nil {
		t.Fatalf("not wired: %+v", tg)
	}
	if c := tg.Buttons(); !c.On || !c.GateActions || c.SnoozeFor != 2*time.Hour || c.TTL != 168*time.Hour || c.PublicURL != "https://panopticon.example" {
		t.Errorf("button config %+v", c)
	}
	deadline := time.Now().Add(5 * time.Second)
	for (fake.count("1:a") == 0 || fake.count("2:b") == 0) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if tb.mgr.Running() != 2 || fake.count("1:a") != 1 || fake.count("2:b") != 1 {
		t.Errorf("pollers %d, gets %v", tb.mgr.Running(), fake.gets)
	}
	if st := tg.Status(); st == "" {
		t.Error("no inbound status on the channel")
	}

	// Buttons switched off: no keyboard, no poller.
	live2, _ := liveFrom(t, "telegram: {allowed_user_ids: ['7001'], buttons: false}\n")
	tb.live = live2
	specs = []channels.Spec{build("tg-a", "100", "1:a")}
	tb.wire(specs)
	tb.apply(specs)
	if tb.mgr.Running() != 0 {
		t.Errorf("%d pollers with buttons off", tb.mgr.Running())
	}
	if specs[0].Channel.(*channels.Telegram).Buttons().On {
		t.Error("buttons on after switching them off")
	}
}

// A verdict button, wired, reaches the API's gate feedback with via
// "telegram" and the pressing user as actor.
func TestWiredVerdictButtonReachesGateFeedback(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	p, err := db.InsertIssue(engine.Issue{Fingerprint: "fp", Node: "node-a", Root: "node-a", Title: "x", State: engine.StateOpen,
		Severity: "warning", Opened: t0}, engine.Event{At: t0, Kind: engine.EvRaised, Who: "core", Text: "r"})
	if err != nil {
		t.Fatal(err)
	}
	evs, err := db.EventsOf(p.ID, 1<<62)
	if err != nil || len(evs) == 0 {
		t.Fatalf("events %v %v", evs, err)
	}
	ev := evs[len(evs)-1].ID
	if err := db.CommitDispatch(ev, []channels.NewDelivery{{IssueID: p.ID, EventID: ev, Channel: "tg", Kind: engine.EvRaised}}, nil, nil,
		[]channels.NewGateDecision{{EventID: ev, IssueID: p.ID, Channels: []string{"tg"}, Decision: channels.GateNotify, Reason: "r", Source: channels.GateSourceAI}}, t0); err != nil {
		t.Fatal(err)
	}
	ds, err := db.GateDecisions(channels.GateFilter{IssueID: p.ID})
	if err != nil || len(ds) != 1 {
		t.Fatalf("decisions %v %v", ds, err)
	}
	tok, err := db.MintAction(channels.TelegramAction{Action: channels.ActionUseful, Channel: "tg", IssueID: p.ID, DecisionID: ds[0].ID,
		OneShot: true, Created: t0, Expires: t0.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	bot := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		io.WriteString(w, `{"ok":true,"result":true}`)
	}))
	defer bot.Close()
	live, _ := liveFrom(t, "telegram: {allowed_user_ids: ['7001']}\n")
	h := &tgbot.Handler{Actions: db, Effects: telegramEffects{srv: &api.Server{Gate: db, Now: func() time.Time { return t0 }}, db: db, log: quietLog},
		Buttons: func() config.TelegramButtons { return live.Get().Config.Telegram }, Now: func() time.Time { return t0 }, Log: quietLog}
	h.Handle(context.Background(), tgbot.Bot{APIURL: bot.URL, Token: "1:a", Channels: []tgbot.BotChannel{{ID: "tg", ChatID: "100"}}},
		tgbot.Update{UpdateID: 1, CallbackQuery: &tgbot.CallbackQuery{ID: "q", From: tgbot.User{ID: 7001}, Data: channels.CallbackPrefix + tok,
			Message: &tgbot.Message{MessageID: 1, Chat: tgbot.Chat{ID: 100}}}})
	fb, err := db.GateFeedbackOf(ds[0].ID)
	if err != nil || len(fb) != 1 {
		t.Fatalf("feedback %v %v", fb, err)
	}
	if f := fb[0]; f.Verdict != channels.VerdictUseful || f.Via != "telegram" || f.Actor != "telegram:7001" || f.Origin != channels.FeedbackOwner {
		t.Errorf("feedback %+v", f)
	}
}

// failNotices is the store with notices that cannot be queued.
type failNotices struct{ *store.Store }

func (failNotices) InsertNotices([]channels.NewNotice, time.Time) error {
	return errors.New("database is locked")
}

// A pause that was stored but whose notice failed still did what the button
// says: the press is not failed, and the log says the notice failed.
func TestGateOffWithFailedNoticeStillPauses(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	ob, err := channels.New(failNotices{db}, []channels.Spec{{ID: "hook", Type: "webhook", Enabled: true, Events: []string{"all"}, Channel: nopChannel{}}},
		"", channels.DefaultBackoff(), func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	live, _ := liveFrom(t, "")
	var buf bytes.Buffer
	e := telegramEffects{srv: &api.Server{Config: live, ConfigStore: db, Outbox: ob, Now: func() time.Time { return now }}, db: db,
		log: slog.New(slog.NewTextHandler(&buf, nil))}
	until := now.Add(24 * time.Hour)
	if err := e.PauseGate(actor.With(context.Background(), "telegram:7001"), until); err != nil {
		t.Fatalf("pause answered %v", err)
	}
	if got := live.Get().Config.Gate.PausedUntil; got != "2026-12-21T10:00:00Z" {
		t.Errorf("paused_until %q", got)
	}
	if !strings.Contains(buf.String(), "gate paused, notice failed") {
		t.Errorf("log %s", buf.String())
	}
	// Without settings nothing is stored and the press fails.
	e2 := telegramEffects{srv: &api.Server{}, db: db, log: quietLog}
	if err := e2.PauseGate(context.Background(), until); err == nil {
		t.Error("pause without settings answered ok")
	}
}

type nopChannel struct{}

func (nopChannel) Send(context.Context, channels.Delivery) error { return nil }

// A chat_id that is not the numeric chat id (an @name) can never match a
// press: such a channel gets no buttons and no poller, and its status says why.
func TestNonNumericChatHasNoButtons(t *testing.T) {
	fake := &fakeTelegramAPI{gets: map[string]int{}}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	live, _ := liveFrom(t, "telegram: {allowed_user_ids: ['7001']}\n")
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(context.Background())
	tb := startTelegramButtons(ctx, live, db, &api.Server{}, func() *time.Location { return time.UTC }, time.Now, quietLog)
	defer func() { cancel(); tb.mgr.Wait() }()
	s, err := channels.Build(config.Channel{ID: "tg", Type: "telegram", Events: []string{"raised"},
		Settings: map[string]any{"chat_id": "@somechannel", "api_url": srv.URL, "token_env": "X"}, Secrets: map[string]string{"token": "1:a"}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	specs := []channels.Spec{s}
	tb.wire(specs)
	tb.apply(specs)
	tg := s.Channel.(*channels.Telegram)
	if tg.Buttons().On {
		t.Error("buttons on for a non-numeric chat id")
	}
	if st := tg.Status(); !strings.Contains(st, "numeric") {
		t.Errorf("status %q", st)
	}
	if tb.mgr.Running() != 0 {
		t.Errorf("%d pollers", tb.mgr.Running())
	}
}
