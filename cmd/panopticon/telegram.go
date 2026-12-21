package main

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/tgbot"
)

// telegramButtons gives every Telegram channel its inline buttons and runs
// the pollers that receive their presses. wire runs on a new set of
// channels before the outbox takes it, apply after; the telegram.* keys are
// in the channels section, so a change to them reloads the channels too.
type telegramButtons struct {
	live *settings.Live
	db   *store.Store
	mgr  *tgbot.Manager
}

func startTelegramButtons(ctx context.Context, live *settings.Live, db *store.Store, srv *api.Server, zone func() *time.Location,
	now func() time.Time, log *slog.Logger) *telegramButtons {
	t := &telegramButtons{live: live, db: db}
	h := &tgbot.Handler{
		Actions: db,
		Effects: telegramEffects{srv: srv, db: db, log: log},
		Buttons: func() config.TelegramButtons { return t.live.Get().Config.Telegram },
		Zone:    zone,
		Now:     now,
		Log:     log,
	}
	t.mgr = &tgbot.Manager{Meta: db, Handle: h.Handle, Now: now, Log: log}
	t.mgr.Start(ctx)
	return t
}

// numericChat reports whether a chat_id is the numeric id a press carries;
// an @name never matches one.
func numericChat(id string) bool {
	_, err := strconv.ParseInt(strings.TrimSpace(id), 10, 64)
	return err == nil
}

// wire sets the buttons of the Telegram channels among specs. A channel
// whose chat_id is not numeric gets none, and its status says why.
func (t *telegramButtons) wire(specs []channels.Spec) {
	for _, s := range specs {
		tg, ok := s.Channel.(*channels.Telegram)
		if !ok {
			continue
		}
		numeric := numericChat(tg.ChatID)
		tg.Actions = t.db
		tg.Buttons = func() channels.ButtonConfig {
			c := t.live.Get().Config
			return channels.ButtonConfig{On: c.Telegram.On() && numeric, GateActions: true, TTL: c.Telegram.ButtonTTL.Duration,
				SnoozeFor: c.Telegram.SnoozeFor.Duration, PublicURL: c.PublicURL}
		}
		id := s.ID
		tg.Inbound = func() string {
			if !numeric && t.live.Get().Config.Telegram.On() {
				return "buttons off: chat_id must be the numeric chat id for button presses"
			}
			return t.mgr.Status(id)
		}
	}
}

// apply makes the pollers match the channels the outbox took: one per bot
// token of an enabled channel with a numeric chat id, none while buttons
// are off or no user id is allowed.
func (t *telegramButtons) apply(specs []channels.Spec) {
	cfg := t.live.Get().Config
	var bots []tgbot.Bot
	for _, s := range specs {
		tg, ok := s.Channel.(*channels.Telegram)
		if !ok {
			continue
		}
		if s.Enabled && tg.Token != "" && numericChat(tg.ChatID) {
			bots = append(bots, tgbot.Bot{APIURL: tg.APIURL, Token: tg.Token, Channels: []tgbot.BotChannel{{ID: s.ID, ChatID: strings.TrimSpace(tg.ChatID)}}})
		}
	}
	if !cfg.Telegram.On() || (cfg.Telegram.Inbound != "" && cfg.Telegram.Inbound != "poll") {
		bots = nil
	}
	t.mgr.Apply(bots)
}

// telegramEffects runs button presses through the API server, so a press
// does what the same action in the UI does. The actor is in the context.
type telegramEffects struct {
	srv *api.Server
	db  *store.Store
	log *slog.Logger
}

var _ tgbot.Effects = telegramEffects{}

// AckIssue acknowledges through the API's ack path, which honours the
// stack light's ack-on-open setting; with that off nothing is acknowledged
// and acked is false. An ack writes no thread event, as in the UI.
func (e telegramEffects) AckIssue(ctx context.Context, id int64) (bool, error) {
	if e.srv.Engine == nil {
		return false, errors.New("no engine")
	}
	if e.srv.Light != nil && !e.srv.Light.Settings().AckOnOpen {
		return false, nil
	}
	if _, err := e.srv.AckIssue(id); err != nil {
		return false, err
	}
	return true, nil
}

// OpenHolds lists the open hold decisions of an issue.
func (e telegramEffects) OpenHolds(ctx context.Context, issueID int64) ([]int64, error) {
	ds, err := e.db.GateDecisions(channels.GateFilter{IssueID: issueID, Open: true})
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(ds))
	for _, d := range ds {
		ids = append(ids, d.ID)
	}
	return ids, nil
}

// Snooze is a snooze decision by the pressing user; the engine writes it to
// the thread.
func (e telegramEffects) Snooze(ctx context.Context, id int64, until time.Time) error {
	if e.srv.Engine == nil {
		return errors.New("no engine")
	}
	_, err := e.srv.Engine.Decide(id, "snooze", until, actor.From(ctx))
	return err
}

// ReleaseHolds pages held events without a verdict.
func (e telegramEffects) ReleaseHolds(ctx context.Context, decisionIDs []int64) (int, error) {
	return e.srv.ReleaseHolds(ctx, decisionIDs)
}

// OwnerMissed reports whether the owner's newest verdict on a decision is
// missed.
func (e telegramEffects) OwnerMissed(ctx context.Context, decisionID int64) (bool, error) {
	fb, err := e.db.GateFeedbackOf(decisionID)
	if err != nil {
		return false, err
	}
	for i := len(fb) - 1; i >= 0; i-- {
		if fb[i].Origin == channels.FeedbackOwner {
			return fb[i].Verdict == channels.VerdictMissed, nil
		}
	}
	return false, nil
}

// GateFeedback stores a verdict as POST /api/gate/decisions/{id}/feedback
// does; missed releases the hold. The actor is the one in ctx.
func (e telegramEffects) GateFeedback(ctx context.Context, decisionID int64, verdict, note, via string) error {
	_, err := e.srv.GateFeedback(ctx, decisionID, verdict, note, via)
	return err
}

// PauseGate pauses the gate as the settings do and tells every paging
// channel. When the pause was stored but its notice could not be queued,
// the press still did what it says: that is logged, not failed.
func (e telegramEffects) PauseGate(ctx context.Context, until time.Time) error {
	err := e.srv.PauseGate(ctx, until)
	if err != nil && e.srv.Config != nil && e.srv.Config.Get().Config.Gate.PausedUntil == until.UTC().Format(time.RFC3339) {
		e.log.Error("telegram: gate paused, notice failed", "until", until, "err", err)
		return nil
	}
	return err
}
