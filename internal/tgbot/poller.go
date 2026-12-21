// Package tgbot receives the presses of Telegram inline buttons: one long
// poller per bot token reads callback queries with getUpdates, each press is
// checked (user, chat, stored token, rate) and then acts through Effects.
// Panopticon is the only reader of its bot's updates; a conflict (HTTP 409)
// is reported, never cleared by deleting a webhook.
package tgbot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
)

// Long polling: Telegram holds a getUpdates request up to pollTimeout; the
// client gives up later than that.
const (
	pollTimeout   = 50
	clientTimeout = 65 * time.Second
	backoffMin    = 5 * time.Second
	backoffMax    = 2 * time.Minute
	conflictRetry = 5 * time.Minute
)

// Bot is one bot token and the Telegram channels that send through it. Two
// channels on one bot share one poller.
type Bot struct {
	APIURL   string // default https://api.telegram.org
	Token    string
	Channels []BotChannel
}

// BotChannel is a Telegram channel: its id and the chat it sends to.
type BotChannel struct {
	ID     string
	ChatID string
}

// Update is a getUpdates result; only callback queries are asked for.
type Update struct {
	UpdateID      int64          `json:"update_id"`
	CallbackQuery *CallbackQuery `json:"callback_query"`
}

// CallbackQuery is a button press.
type CallbackQuery struct {
	ID      string   `json:"id"`
	From    User     `json:"from"`
	Message *Message `json:"message"`
	Data    string   `json:"data"`
}

// User is the Telegram user who pressed.
type User struct {
	ID int64 `json:"id"`
}

// Message is the message the pressed button belongs to.
type Message struct {
	MessageID   int64                    `json:"message_id"`
	Chat        Chat                     `json:"chat"`
	ReplyMarkup *channels.InlineKeyboard `json:"reply_markup"`
}

// Chat is the chat of a message.
type Chat struct {
	ID int64 `json:"id"`
}

// MetaStore keeps each poller's offset (meta telegram_offset_<channel id>).
type MetaStore interface {
	Meta(key string) (string, bool, error)
	SetMeta(key, value string) error
}

// Manager runs one poller per distinct bot token. Apply follows the
// channels after every reload.
type Manager struct {
	Meta MetaStore
	// Handle is called for every update, in order; the offset moves past
	// the update once it returns.
	Handle func(ctx context.Context, b Bot, u Update)
	Now    func() time.Time
	// After waits; tests pass a fake clock. Default time.After.
	After func(time.Duration) <-chan time.Time
	// Client is the long-poll client; default a client with a 65 s timeout.
	Client *http.Client
	Log    *slog.Logger

	applyMu sync.Mutex
	mu      sync.Mutex
	ctx     context.Context
	pollers map[string]*poller
	// stopping are pollers cancelled but maybe still running, by key: a
	// successor on the same key waits for them.
	stopping map[string]*poller
	wg       sync.WaitGroup
	live     atomic.Int64
}

// Start sets the context every poller runs under.
func (m *Manager) Start(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ctx = ctx
	if m.pollers == nil {
		m.pollers = map[string]*poller{}
		m.stopping = map[string]*poller{}
	}
	if m.Log == nil {
		m.Log = slog.Default()
	}
	if m.After == nil {
		m.After = time.After
	}
	if m.Now == nil {
		m.Now = time.Now
	}
	if m.Client == nil {
		m.Client = &http.Client{Timeout: clientTimeout}
	}
}

// Wait returns once every poller has stopped.
func (m *Manager) Wait() { m.wg.Wait() }

// Live is the number of poller goroutines still running, stopped ones that
// have not ended included.
func (m *Manager) Live() int { return int(m.live.Load()) }

func botKey(b Bot) string { return apiBase(b.APIURL) + "\x00" + b.Token }

// Apply makes the running pollers match bots: a poller starts for a new
// token, stops for a token that is gone, and a poller whose token stays
// keeps running and hands later presses the bot's channels as they are now.
func (m *Manager) Apply(bots []Bot) {
	// One Apply at a time; m.mu is held only while the maps change, not
	// while a stopped poller is waited for, so Status keeps answering.
	m.applyMu.Lock()
	defer m.applyMu.Unlock()
	m.mu.Lock()
	if m.ctx == nil {
		m.mu.Unlock()
		return
	}
	for k, p := range m.stopping {
		select {
		case <-p.done:
			delete(m.stopping, k)
		default:
		}
	}
	want := map[string]Bot{}
	for _, b := range bots {
		if b.Token == "" || len(b.Channels) == 0 {
			continue
		}
		k := botKey(b)
		if have, ok := want[k]; ok {
			b.Channels = append(have.Channels, b.Channels...)
		}
		b.Channels = append([]BotChannel(nil), b.Channels...)
		sort.Slice(b.Channels, func(i, j int) bool { return b.Channels[i].ID < b.Channels[j].ID })
		want[k] = b
	}
	for k, p := range m.pollers {
		if _, ok := want[k]; !ok {
			p.cancel()
			delete(m.pollers, k)
			m.stopping[k] = p
		}
	}
	type start struct {
		key string
		bot Bot
		old *poller
	}
	var starts []start
	for k, b := range want {
		if p, ok := m.pollers[k]; ok {
			p.setBot(b)
			continue
		}
		starts = append(starts, start{key: k, bot: b, old: m.stopping[k]})
	}
	m.mu.Unlock()
	// A stopped poller of the same token may still be handling a press; its
	// successor starts once it has stored its offset.
	for _, st := range starts {
		if st.old != nil {
			<-st.old.done
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, st := range starts {
		k, b := st.key, st.bot
		delete(m.stopping, k)
		ctx, cancel := context.WithCancel(m.ctx)
		p := &poller{m: m, cancel: cancel, status: "button presses: starting", done: make(chan struct{})}
		p.setBot(b)
		m.pollers[k] = p
		m.wg.Add(1)
		m.live.Add(1)
		go func() {
			defer m.wg.Done()
			defer m.live.Add(-1)
			defer close(p.done)
			p.run(ctx)
		}()
	}
}

// Running is the number of pollers.
func (m *Manager) Running() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.pollers)
}

// Status is the state of the poller of a channel; empty when none runs for
// it.
func (m *Manager) Status(channelID string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.pollers {
		for _, c := range p.getBot().Channels {
			if c.ID == channelID {
				return p.getStatus()
			}
		}
	}
	return ""
}

type poller struct {
	m      *Manager
	cancel context.CancelFunc
	done   chan struct{}

	mu     sync.Mutex
	bot    Bot
	status string
}

func (p *poller) setBot(b Bot) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.bot = b
}

func (p *poller) getBot() Bot {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.bot
}

func (p *poller) setStatus(s string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.status = s
}

func (p *poller) getStatus() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.status
}

// offsetKey is the meta key of the bot's offset, named after its first
// channel.
func offsetKey(b Bot) string { return "telegram_offset_" + b.Channels[0].ID }

func (p *poller) run(ctx context.Context) {
	log := p.m.Log
	var offset int64
	if v, ok, err := p.m.Meta.Meta(offsetKey(p.getBot())); err != nil {
		log.Warn("telegram: button poller offset not read", "key", offsetKey(p.getBot()), "err", err)
	} else if ok {
		offset, _ = strconv.ParseInt(v, 10, 64)
	}
	wait := backoffMin
	for ctx.Err() == nil {
		b := p.getBot()
		ups, err := getUpdates(ctx, p.m.Client, b, offset)
		if ctx.Err() != nil {
			return
		}
		var delay time.Duration
		var ae *apiError
		switch {
		case errors.As(err, &ae) && ae.Status == http.StatusConflict:
			p.setStatus("button presses not received: another program reads this bot's updates (HTTP 409); retrying every 5m")
			log.Warn("telegram: button poller conflict: another reader of this bot", "channels", channelIDs(b))
			delay = conflictRetry
		case err != nil:
			p.setStatus(fmt.Sprintf("button presses not received: %s; retrying in %s", err, wait))
			log.Warn("telegram: button poller failed", "channels", channelIDs(b), "err", err, "retry", wait)
			delay = wait
			wait *= 2
			if wait > backoffMax {
				wait = backoffMax
			}
		default:
			p.setStatus("button presses: receiving")
			wait = backoffMin
			for _, u := range ups {
				if ctx.Err() != nil {
					return
				}
				if u.CallbackQuery != nil {
					p.m.Handle(ctx, p.getBot(), u)
				}
				offset = u.UpdateID + 1
				if err := p.m.Meta.SetMeta(offsetKey(b), strconv.FormatInt(offset, 10)); err != nil {
					log.Warn("telegram: button poller offset not stored", "key", offsetKey(b), "err", err)
				}
			}
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-p.m.After(delay):
		}
	}
}

func channelIDs(b Bot) []string {
	out := make([]string, 0, len(b.Channels))
	for _, c := range b.Channels {
		out = append(out, c.ID)
	}
	return out
}

// apiError is a Bot API answer that is not ok.
type apiError struct {
	Status      int
	Description string
}

func (e *apiError) Error() string {
	if e.Description == "" {
		return fmt.Sprintf("HTTP %d", e.Status)
	}
	return fmt.Sprintf("HTTP %d: %s", e.Status, e.Description)
}

func apiBase(u string) string {
	base := strings.TrimRight(u, "/")
	if base == "" {
		base = "https://api.telegram.org"
	}
	return base
}

// call posts a Bot API method and decodes its result into out (nil to drop
// it). Errors never carry the token.
func call(ctx context.Context, c *http.Client, b Bot, method string, body any, out any) error {
	raw, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiBase(b.APIURL)+"/bot"+b.Token+"/"+method, bytes.NewReader(raw))
	if err != nil {
		return errors.New("telegram: bad request URL")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		// The URL holds the token: never pass it on in an error.
		return fmt.Errorf("telegram %s: request failed: %s", method, strings.ReplaceAll(err.Error(), b.Token, "<token>"))
	}
	defer resp.Body.Close()
	var env struct {
		OK          bool            `json:"ok"`
		Description string          `json:"description"`
		Result      json.RawMessage `json:"result"`
	}
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	_ = json.Unmarshal(rb, &env)
	if resp.StatusCode/100 != 2 || !env.OK {
		return &apiError{Status: resp.StatusCode, Description: strings.ReplaceAll(env.Description, b.Token, "<token>")}
	}
	if out != nil && len(env.Result) > 0 {
		if err := json.Unmarshal(env.Result, out); err != nil {
			return fmt.Errorf("telegram %s: result: %w", method, err)
		}
	}
	return nil
}

func getUpdates(ctx context.Context, c *http.Client, b Bot, offset int64) ([]Update, error) {
	var ups []Update
	err := call(ctx, c, b, "getUpdates", map[string]any{
		"offset":          offset,
		"timeout":         pollTimeout,
		"allowed_updates": []string{"callback_query"},
	}, &ups)
	return ups, err
}
