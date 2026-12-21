package tgbot

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/config"
)

// Press limits and answers.
const (
	// pressesPerMinute is the most presses a chat may make in a rolling
	// minute; more are dropped.
	pressesPerMinute = 30
	answerTimeout    = 15 * time.Second

	toastNotAllowed = "Not allowed"
	toastExpired    = "Expired, open the issue"
	toastUsed       = "Already done"
	toastRate       = "Too many presses, try again in a minute"
	toastFailed     = "Failed, open the issue"
)

// ActionUser checks a pressed token: GateStore.UseAction.
type ActionUser interface {
	UseAction(token string, now time.Time, by string) (channels.TelegramAction, channels.UseResult, error)
}

// Handler checks each press and runs its effect. A press acts only when, in
// this order: the user id is allowed, the message is in the chat of one of
// the bot's channels, the chat is under its rate limit, and the stored token
// is known, not expired, not a used one-shot, and of that channel. Every
// refusal is logged (user id, chat id, reason; never a token) and answered
// with a toast.
type Handler struct {
	Actions ActionUser
	Effects Effects
	// Buttons gives the button settings at each press.
	Buttons func() config.TelegramButtons
	// Zone is the zone of the times in answers (digest.timezone).
	Zone func() *time.Location
	Now  func() time.Time
	// Client answers presses; default a client with a 15 s timeout.
	Client *http.Client
	Log    *slog.Logger

	mu      sync.Mutex
	presses map[string][]time.Time
}

func (h *Handler) log() *slog.Logger {
	if h.Log == nil {
		return slog.Default()
	}
	return h.Log
}

func (h *Handler) client() *http.Client {
	if h.Client == nil {
		return &http.Client{Timeout: answerTimeout}
	}
	return h.Client
}

// DoneData is the callback data of the line that replaces the buttons
// after a press. It keys no stored action: a press on it acts on nothing.
const DoneData = channels.CallbackPrefix + "done"

// Handle checks and runs one update. It never returns an error and never
// panics: a press that cannot act is answered and logged.
func (h *Handler) Handle(ctx context.Context, b Bot, u Update) {
	q := u.CallbackQuery
	if q == nil {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			h.log().Error("telegram: button press failed", "user", q.From.ID, "panic", fmt.Sprint(r))
			h.answer(ctx, b, q, toastFailed)
		}
	}()
	var chat int64
	if q.Message != nil {
		chat = q.Message.Chat.ID
	}
	refuse := func(reason, toast string) {
		h.log().Warn("telegram: button press refused", "user", q.From.ID, "chat", chat, "reason", reason)
		h.answer(ctx, b, q, toast)
	}
	cfg := h.Buttons()
	if !cfg.On() || !cfg.AllowedUser(q.From.ID) {
		refuse("user not allowed", toastNotAllowed)
		return
	}
	if q.Message == nil {
		refuse("no message", toastNotAllowed)
		return
	}
	var chans []string
	for _, c := range b.Channels {
		if strings.TrimSpace(c.ChatID) == strconv.FormatInt(chat, 10) {
			chans = append(chans, c.ID)
		}
	}
	if len(chans) == 0 {
		refuse("other chat", toastNotAllowed)
		return
	}
	if q.Data == DoneData {
		h.answer(ctx, b, q, toastUsed)
		return
	}
	now := h.Now()
	if !h.allow(strconv.FormatInt(chat, 10), now) {
		refuse("rate limit", toastRate)
		return
	}
	tok, ok := strings.CutPrefix(q.Data, channels.CallbackPrefix)
	if !ok || tok == "" {
		refuse("unknown token", toastNotAllowed)
		return
	}
	who := "telegram:" + strconv.FormatInt(q.From.ID, 10)
	a, res, err := h.Actions.UseAction(tok, now, who)
	switch {
	case err != nil:
		h.log().Error("telegram: button press not checked", "user", q.From.ID, "chat", chat, "err", err)
		h.answer(ctx, b, q, toastFailed)
		return
	case res == channels.UseUnknown:
		refuse("unknown token", toastNotAllowed)
		return
	case res == channels.UseExpired:
		refuse("expired", toastExpired)
		return
	case res == channels.UseUsed:
		refuse("already used", toastUsed)
		return
	}
	if !contains(chans, a.Channel) {
		refuse("token of another channel", toastNotAllowed)
		return
	}
	h.log().Info("telegram: button pressed", "user", q.From.ID, "chat", chat, "channel", a.Channel, "action", a.Action,
		"issue", a.IssueID, "decision", a.DecisionID)
	h.act(ctx, b, q, a, who, now)
}

// allow counts a press of a chat and reports whether it is within the rate
// limit; a dropped press does not count.
func (h *Handler) allow(chat string, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.presses == nil {
		h.presses = map[string][]time.Time{}
	}
	from := now.Add(-time.Minute)
	keep := h.presses[chat][:0]
	for _, t := range h.presses[chat] {
		if t.After(from) {
			keep = append(keep, t)
		}
	}
	if len(keep) >= pressesPerMinute {
		h.presses[chat] = keep
		return false
	}
	h.presses[chat] = append(keep, now)
	return true
}

// answer shows a toast for a press.
func (h *Handler) answer(ctx context.Context, b Bot, q *CallbackQuery, text string) {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	if err := call(ctx, h.client(), b, "answerCallbackQuery", map[string]any{"callback_query_id": q.ID, "text": text}, nil); err != nil {
		h.log().Warn("telegram: press not answered", "err", err)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
