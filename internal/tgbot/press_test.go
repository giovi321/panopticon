package tgbot

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/store"
)

const (
	ownerID = int64(7001)
	chatID  = int64(100)
)

// fakeEffects records every effect with the actor of its context.
type fakeEffects struct {
	mu    sync.Mutex
	calls []string
	fail  error
	// ackOff makes AckIssue report that nothing was acknowledged.
	ackOff bool
	// holds are the open holds of each issue.
	holds map[int64][]int64
	// missed are the decisions that already carry an owner missed.
	missed map[int64]bool
	panic  bool
}

func (f *fakeEffects) rec(ctx context.Context, s string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, actor.From(ctx)+" "+s)
	return f.fail
}

func (f *fakeEffects) AckIssue(ctx context.Context, id int64) (bool, error) {
	if f.panic {
		panic("effect blew up")
	}
	if f.ackOff {
		return false, nil
	}
	return true, f.rec(ctx, "ack "+itoa(id))
}

func (f *fakeEffects) OpenHolds(ctx context.Context, issueID int64) ([]int64, error) {
	return f.holds[issueID], nil
}

func (f *fakeEffects) ReleaseHolds(ctx context.Context, ids []int64) (int, error) {
	b, _ := json.Marshal(ids)
	return len(ids), f.rec(ctx, "release "+string(b))
}

func (f *fakeEffects) OwnerMissed(ctx context.Context, decisionID int64) (bool, error) {
	return f.missed[decisionID], nil
}

func (f *fakeEffects) Snooze(ctx context.Context, id int64, until time.Time) error {
	return f.rec(ctx, "snooze "+itoa(id)+" until "+until.UTC().Format(time.RFC3339))
}

func (f *fakeEffects) GateFeedback(ctx context.Context, decisionID int64, verdict, note, via string) error {
	return f.rec(ctx, "feedback "+itoa(decisionID)+" "+verdict+" via "+via)
}

func (f *fakeEffects) PauseGate(ctx context.Context, until time.Time) error {
	return f.rec(ctx, "pause until "+until.UTC().Format(time.RFC3339))
}

func (f *fakeEffects) list() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

// countingStore counts UseAction calls on a real store.
type countingStore struct {
	*store.Store
	mu   sync.Mutex
	uses int
}

func (c *countingStore) UseAction(token string, now time.Time, by string) (channels.TelegramAction, channels.UseResult, error) {
	c.mu.Lock()
	c.uses++
	c.mu.Unlock()
	return c.Store.UseAction(token, now, by)
}

type pressRig struct {
	t    *testing.T
	db   *countingStore
	eff  *fakeEffects
	api  *fakeBotAPI
	bot  Bot
	h    *Handler
	clk  *fakeClock
	logs *bytes.Buffer
	cfg  config.TelegramButtons
}

func newPressRig(t *testing.T) *pressRig {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	api := newFakeBotAPI()
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	on := true
	r := &pressRig{t: t, db: &countingStore{Store: db}, eff: &fakeEffects{}, api: api, clk: newFakeClock(), logs: &bytes.Buffer{},
		cfg: config.TelegramButtons{Buttons: &on, AllowedUserIDs: []string{"7001"}, ButtonTTL: config.Duration{Duration: 168 * time.Hour},
			SnoozeFor: config.Duration{Duration: 24 * time.Hour}}}
	r.bot = Bot{APIURL: srv.URL, Token: "1:secret-bot-token", Channels: []BotChannel{{ID: "tg", ChatID: "100"}}}
	r.h = &Handler{Actions: r.db, Effects: r.eff, Buttons: func() config.TelegramButtons { return r.cfg },
		Zone: func() *time.Location { return time.UTC }, Now: r.clk.Now,
		Log: slog.New(slog.NewTextHandler(r.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	return r
}

// mint stores a button and returns its callback data.
func (r *pressRig) mint(a channels.TelegramAction) string {
	r.t.Helper()
	if a.Channel == "" {
		a.Channel = "tg"
	}
	if a.Created.IsZero() {
		a.Created = r.clk.Now()
	}
	if a.Expires.IsZero() {
		a.Expires = a.Created.Add(168 * time.Hour)
	}
	tok, err := r.db.MintAction(a)
	if err != nil {
		r.t.Fatal(err)
	}
	return channels.CallbackPrefix + tok
}

var nextUpdate int64

// press handles a callback query from user in chat with data, on a message
// whose keyboard is kb.
func (r *pressRig) press(user, chat int64, data string, kb *channels.InlineKeyboard) {
	r.t.Helper()
	nextUpdate++
	q := &CallbackQuery{ID: "q" + itoa(nextUpdate), From: User{ID: user}, Data: data,
		Message: &Message{MessageID: 55, Chat: Chat{ID: chat}, ReplyMarkup: kb}}
	r.h.Handle(context.Background(), r.bot, Update{UpdateID: nextUpdate, CallbackQuery: q})
}

// answers lists the toasts and edits sent, in order.
func (r *pressRig) answers() (toasts []string, edits []map[string]any) {
	r.api.mu.Lock()
	defer r.api.mu.Unlock()
	return r.api.toasts, r.api.edits
}

// nothingChanged checks that no effect ran and nothing was edited.
func (r *pressRig) nothingChanged() {
	r.t.Helper()
	if c := r.eff.list(); len(c) != 0 {
		r.t.Errorf("effects ran: %v", c)
	}
	if _, edits := r.answers(); len(edits) != 0 {
		r.t.Errorf("message edited: %v", edits)
	}
}

// loggedRefusal checks the log names user, chat and reason and never the
// token or the bot token.
func (r *pressRig) loggedRefusal(data, reason string, user, chat int64) {
	r.t.Helper()
	out := r.logs.String()
	if !strings.Contains(out, "refused") || !strings.Contains(out, "user="+itoa(user)) || !strings.Contains(out, "chat="+itoa(chat)) || !strings.Contains(out, reason) {
		r.t.Errorf("log does not name the refusal: %s", out)
	}
	tok := strings.TrimPrefix(data, channels.CallbackPrefix)
	if (tok != "" && strings.Contains(out, tok)) || strings.Contains(out, "secret-bot-token") {
		r.t.Errorf("log carries a token: %s", out)
	}
}

func (r *pressRig) lastToast() string {
	r.t.Helper()
	toasts, _ := r.answers()
	if len(toasts) == 0 {
		r.t.Fatal("no answer to the press")
	}
	return toasts[len(toasts)-1]
}

func TestPressFromOtherUserChangesNothing(t *testing.T) {
	r := newPressRig(t)
	data := r.mint(channels.TelegramAction{Action: channels.ActionGateOff, OneShot: true})
	r.press(9999, chatID, data, nil)
	if got := r.lastToast(); got != "Not allowed" {
		t.Errorf("toast %q", got)
	}
	r.nothingChanged()
	if r.db.uses != 0 {
		t.Errorf("token looked up %d times for a stranger", r.db.uses)
	}
	r.loggedRefusal(data, "user not allowed", 9999, chatID)
	// The token is still good for the owner.
	r.press(ownerID, chatID, data, nil)
	if c := r.eff.list(); len(c) != 1 {
		t.Errorf("owner press after a stranger's: %v", c)
	}
}

func TestPressFromOtherChatChangesNothing(t *testing.T) {
	r := newPressRig(t)
	data := r.mint(channels.TelegramAction{Action: channels.ActionAck, IssueID: 42, DeliveryID: 5})
	r.press(ownerID, 555, data, nil)
	if got := r.lastToast(); got != "Not allowed" {
		t.Errorf("toast %q", got)
	}
	r.nothingChanged()
	if r.db.uses != 0 {
		t.Errorf("token looked up %d times from another chat", r.db.uses)
	}
	r.loggedRefusal(data, "other chat", ownerID, 555)

	// A token minted for another channel on the same bot, pressed in this
	// chat, does nothing either.
	r2 := newPressRig(t)
	other := r2.mint(channels.TelegramAction{Action: channels.ActionAck, Channel: "tg-other", IssueID: 42, DeliveryID: 5})
	r2.press(ownerID, chatID, other, nil)
	if got := r2.lastToast(); got != "Not allowed" {
		t.Errorf("toast %q", got)
	}
	r2.nothingChanged()
	r2.loggedRefusal(other, "another channel", ownerID, chatID)
}

func TestExpiredToken(t *testing.T) {
	r := newPressRig(t)
	data := r.mint(channels.TelegramAction{Action: channels.ActionSnooze, IssueID: 42, DeliveryID: 5, Expires: t0.Add(time.Hour)})
	r.clk.Advance(time.Hour - time.Millisecond)
	r.press(ownerID, chatID, data, nil)
	if len(r.eff.list()) != 1 {
		t.Fatalf("press one tick before expiry: %v", r.eff.list())
	}
	r.eff.calls = nil
	r.clk.Advance(time.Millisecond)
	r.press(ownerID, chatID, data, nil)
	if got := r.lastToast(); got != "Expired, open the issue" {
		t.Errorf("toast %q", got)
	}
	if c := r.eff.list(); len(c) != 0 {
		t.Errorf("effects after expiry: %v", c)
	}
	r.loggedRefusal(data, "expired", ownerID, chatID)
}

func TestReusedOneShotToken(t *testing.T) {
	r := newPressRig(t)
	data := r.mint(channels.TelegramAction{Action: channels.ActionPageMe, IssueID: 42, DecisionID: 7, NoticeID: 3, OneShot: true})
	r.press(ownerID, chatID, data, nil)
	if c := r.eff.list(); len(c) != 1 {
		t.Fatalf("first press: %v", c)
	}
	r.press(ownerID, chatID, data, nil)
	if got := r.lastToast(); got != "Already done" {
		t.Errorf("toast %q", got)
	}
	if c := r.eff.list(); len(c) != 1 {
		t.Errorf("second press acted: %v", c)
	}
	r.loggedRefusal(data, "already used", ownerID, chatID)
}

func TestUnknownToken(t *testing.T) {
	for _, data := range []string{"p1:AAAAAAAAAAAAAAAAAAAAAA", "ack:42", "", "p1:"} {
		r := newPressRig(t)
		r.press(ownerID, chatID, data, nil)
		if got := r.lastToast(); got != "Not allowed" {
			t.Errorf("%q: toast %q", data, got)
		}
		r.nothingChanged()
		r.loggedRefusal(data, "unknown", ownerID, chatID)
	}
}

func TestRateLimit31stDropped(t *testing.T) {
	r := newPressRig(t)
	data := r.mint(channels.TelegramAction{Action: channels.ActionAck, IssueID: 42, DeliveryID: 5})
	for i := 0; i < 30; i++ {
		r.press(ownerID, chatID, data, nil)
		r.clk.Advance(time.Second)
	}
	if c := r.eff.list(); len(c) != 30 {
		t.Fatalf("%d presses acted, want 30", len(c))
	}
	uses := r.db.uses
	r.press(ownerID, chatID, data, nil)
	if c := r.eff.list(); len(c) != 30 {
		t.Errorf("31st press acted")
	}
	if r.db.uses != uses {
		t.Errorf("a dropped press used its token")
	}
	r.loggedRefusal(data, "rate limit", ownerID, chatID)
	// The first press was at t0; at t0+1m-1ms it still counts.
	r.clk.Advance(time.Minute - 30*time.Second - time.Millisecond)
	r.press(ownerID, chatID, data, nil)
	if c := r.eff.list(); len(c) != 30 {
		t.Errorf("press one tick before the window moved acted")
	}
	r.clk.Advance(time.Millisecond)
	r.press(ownerID, chatID, data, nil)
	if c := r.eff.list(); len(c) != 31 {
		t.Errorf("press after the window moved: %d effects, want 31", len(c))
	}
	// Strangers' presses do not use the owner's budget.
	r2 := newPressRig(t)
	d2 := r2.mint(channels.TelegramAction{Action: channels.ActionAck, IssueID: 42, DeliveryID: 5})
	for i := 0; i < 40; i++ {
		r2.press(9999, chatID, d2, nil)
	}
	r2.press(ownerID, chatID, d2, nil)
	if c := r2.eff.list(); len(c) != 1 {
		t.Errorf("owner press after strangers': %v", c)
	}
}

func TestButtonsOffRefusesEveryone(t *testing.T) {
	r := newPressRig(t)
	data := r.mint(channels.TelegramAction{Action: channels.ActionAck, IssueID: 42, DeliveryID: 5})
	r.cfg.AllowedUserIDs = nil
	r.press(ownerID, chatID, data, nil)
	if got := r.lastToast(); got != "Not allowed" {
		t.Errorf("toast %q", got)
	}
	r.nothingChanged()
	off := false
	r.cfg.AllowedUserIDs, r.cfg.Buttons = []string{"7001"}, &off
	r.press(ownerID, chatID, data, nil)
	r.nothingChanged()
}
