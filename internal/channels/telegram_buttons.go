package channels

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
)

// Notice kinds of the notification gate that carry buttons on Telegram: the
// summary and the hold-rate alarm.
const (
	KindGateSummary = "gate_summary"
	KindGateAlarm   = "gate_alarm"
)

// CallbackPrefix starts the callback data of every button: "p1:" and a
// stored token, 25 bytes in all (Telegram allows 64).
const CallbackPrefix = "p1:"

// SummaryButtonTTL is how long the buttons of a gate summary work.
const SummaryButtonTTL = 30 * 24 * time.Hour

// MaxSummaryButtons caps the "Page me" buttons of a summary.
const MaxSummaryButtons = 8

// GateOffFor is how long the "Gate off" button pauses the gate.
const GateOffFor = 24 * time.Hour

// ButtonConfig is what the buttons of a message depend on, read at each send.
type ButtonConfig struct {
	// On: buttons are switched on and at least one user id may press them.
	On bool
	// GateActions: the gate's feedback and pause can be acted on. Without
	// them no feedback, "Page me", "All fine" or "Gate off" button is shown.
	GateActions bool
	// TTL is how long a page's buttons work.
	TTL time.Duration
	// SnoozeFor is the snooze of the Snooze button (its label).
	SnoozeFor time.Duration
	// PublicURL is the UI's address, for the "Open list" button; empty
	// leaves the button out.
	PublicURL string
}

// ActionStore stores the buttons of a message and gives what choosing them
// needs. The store implements it.
type ActionStore interface {
	// MintAction stores a button and returns its token (GateStore.MintAction).
	MintAction(a TelegramAction) (string, error)
	// NoticeData is a notice's JSON data.
	NoticeData(noticeID int64) (string, error)
}

// GateNoticeData is the JSON data of a gate summary notice: the still-open
// holds it lists, in the order of the message. A summary gets one "Page me"
// button for each of the first MaxSummaryButtons holds and one "All fine"
// for all of them.
type GateNoticeData struct {
	Holds []GateNoticeHold `json:"holds"`
}

// GateNoticeHold is one hold a gate summary lists: the hold decision, its
// issue and the issue's ref as the button shows it.
type GateNoticeHold struct {
	Decision int64  `json:"decision"`
	Issue    int64  `json:"issue"`
	Ref      string `json:"ref"`
}

// InlineButton is a button of a Telegram inline keyboard: a callback button
// or a URL button.
type InlineButton struct {
	Text         string `json:"text"`
	CallbackData string `json:"callback_data,omitempty"`
	URL          string `json:"url,omitempty"`
}

// InlineKeyboard is a Telegram reply_markup of rows of buttons.
type InlineKeyboard struct {
	Rows [][]InlineButton `json:"inline_keyboard"`
}

// Keyboard is the inline keyboard of a delivery, nil for none. Buttons are
// stored through Actions before the message is sent; a retried send reuses
// them. Without Actions or Buttons, with buttons off or with no allowed
// user, there is no keyboard.
func (t *Telegram) Keyboard(d Delivery) (*InlineKeyboard, error) {
	if t.Actions == nil || t.Buttons == nil {
		return nil, nil
	}
	cfg := t.Buttons()
	if !cfg.On {
		return nil, nil
	}
	m := minter{store: t.Actions, d: d}
	var rows [][]InlineButton
	var err error
	switch {
	case d.Kind == KindTest:
		rows, err = m.test(cfg)
	case d.Kind == KindGateSummary:
		rows, err = m.summary(cfg)
	case d.Kind == KindGateAlarm:
		rows, err = m.alarm(cfg)
	case IsNotice(d.Kind) || d.Kind == KindTracked || d.Issue.ID == 0 || d.ID == 0:
		return nil, nil
	default:
		rows, err = m.page(cfg)
	}
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &InlineKeyboard{Rows: rows}, nil
}

// minter stores the buttons of one delivery.
type minter struct {
	store ActionStore
	d     Delivery
}

func (m minter) button(text string, a TelegramAction) (InlineButton, error) {
	a.Channel, a.Created = m.d.Channel, m.d.Now
	tok, err := m.store.MintAction(a)
	if err != nil {
		return InlineButton{}, err
	}
	return InlineButton{Text: text, CallbackData: CallbackPrefix + tok}, nil
}

// page: Ack and Snooze, feedback on the gate's decision when the gate
// judged the page, and Open.
func (m minter) page(cfg ButtonConfig) ([][]InlineButton, error) {
	exp := m.d.Now.Add(cfg.TTL)
	base := TelegramAction{IssueID: m.d.Issue.ID, DeliveryID: m.d.ID, Expires: exp}
	ack := base
	ack.Action = ActionAck
	b, err := m.button("Ack", ack)
	if err != nil {
		return nil, err
	}
	first := []InlineButton{b}
	// A recovery or a close ends the issue: nothing left to snooze.
	if m.d.Kind != engine.EvRecovered && m.d.Kind != engine.EvClosed {
		sn := base
		// The snooze is the one its label shows, whatever the setting is
		// when the button is pressed.
		sn.Action, sn.Data = ActionSnooze, cfg.SnoozeFor.String()
		b, err := m.button("Snooze "+shortDuration(cfg.SnoozeFor), sn)
		if err != nil {
			return nil, err
		}
		first = append(first, b)
	}
	rows := [][]InlineButton{first}
	// The gate decision the page went out under, as the outbox read it.
	if g := m.d.Gate; g != nil && cfg.GateActions && g.Decision == GateNotify {
		good, bad := "", ""
		switch g.Source {
		case GateSourceLateReview, GateSourceMaxHold:
			good, bad = "Right call", "Should have held"
		case GateSourceAI, GateSourceFollow:
			good, bad = "Useful", "Should not have paged"
		default:
			// Rule, pause, owner release, fail-open, budget cap: the AI did
			// not judge this page, so a verdict would teach it nothing.
		}
		if good != "" {
			// A verdict is given once.
			u, n := base, base
			u.Action, u.DecisionID, u.OneShot = ActionUseful, g.DecisionID, true
			n.Action, n.DecisionID, n.OneShot = ActionNoise, g.DecisionID, true
			ub, err := m.button(good, u)
			if err != nil {
				return nil, err
			}
			nb, err := m.button(bad, n)
			if err != nil {
				return nil, err
			}
			rows = append(rows, []InlineButton{ub, nb})
		}
	}
	if m.d.Link != "" {
		rows = append(rows, []InlineButton{{Text: "Open", URL: m.d.Link}})
	}
	return rows, nil
}

// summary: "Page me" per listed hold (at most MaxSummaryButtons), "All fine"
// for every listed hold, and Open list.
func (m minter) summary(cfg ButtonConfig) ([][]InlineButton, error) {
	raw, err := m.store.NoticeData(m.d.ID)
	if err != nil {
		return nil, err
	}
	var data GateNoticeData
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &data); err != nil {
			return nil, fmt.Errorf("gate summary %d: data: %w", m.d.ID, err)
		}
	}
	exp := m.d.Now.Add(SummaryButtonTTL)
	var rows [][]InlineButton
	var ids []int64
	if !cfg.GateActions {
		data.Holds = nil
	}
	for i, h := range data.Holds {
		ids = append(ids, h.Decision)
		if i >= MaxSummaryButtons {
			continue
		}
		b, err := m.button("Page me: "+h.Ref, TelegramAction{Action: ActionPageMe, IssueID: h.Issue, DecisionID: h.Decision,
			NoticeID: m.d.ID, OneShot: true, Expires: exp})
		if err != nil {
			return nil, err
		}
		rows = append(rows, []InlineButton{b})
	}
	if len(ids) > 0 {
		list, _ := json.Marshal(ids)
		b, err := m.button("All fine", TelegramAction{Action: ActionAllFine, NoticeID: m.d.ID, Data: string(list), OneShot: true, Expires: exp})
		if err != nil {
			return nil, err
		}
		rows = append(rows, []InlineButton{b})
	}
	if u := gateListURL(cfg.PublicURL); u != "" {
		rows = append(rows, []InlineButton{{Text: "Open list", URL: u}})
	}
	return rows, nil
}

// alarm: Gate off and Open list.
func (m minter) alarm(cfg ButtonConfig) ([][]InlineButton, error) {
	var rows [][]InlineButton
	if cfg.GateActions {
		b, err := m.button("Gate off "+shortDuration(GateOffFor), TelegramAction{Action: ActionGateOff, NoticeID: m.d.ID, OneShot: true,
			Expires: m.d.Now.Add(cfg.TTL)})
		if err != nil {
			return nil, err
		}
		rows = append(rows, []InlineButton{b})
	}
	if u := gateListURL(cfg.PublicURL); u != "" {
		rows = append(rows, []InlineButton{{Text: "Open list", URL: u}})
	}
	return rows, nil
}

// test: one button that answers and changes nothing.
func (m minter) test(cfg ButtonConfig) ([][]InlineButton, error) {
	b, err := m.button("Test button", TelegramAction{Action: ActionTest, Expires: m.d.Now.Add(cfg.TTL)})
	if err != nil {
		return nil, err
	}
	return [][]InlineButton{{b}}, nil
}

// gateListURL is the gate decisions list in the UI; empty without a public URL.
func gateListURL(public string) string {
	if public == "" {
		return ""
	}
	return strings.TrimRight(public, "/") + "/#/gate"
}

// shortDuration writes 24h, 90m or 1h30m.
func shortDuration(d time.Duration) string {
	switch {
	case d > 0 && d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	case d > 0 && d%time.Minute == 0 && d < time.Hour:
		return fmt.Sprintf("%dm", d/time.Minute)
	}
	return strings.TrimSuffix(d.String(), "0s")
}

// replyMarkup is the keyboard of a delivery for sendMessage, nil without
// one. A keyboard never costs a message: when its buttons cannot be stored
// the message goes out without them.
func (t *Telegram) replyMarkup(d Delivery) *InlineKeyboard {
	kb, err := t.Keyboard(d)
	if err != nil {
		slog.Warn("telegram: message sent without buttons", "channel", d.Channel, "kind", d.Kind, "delivery", d.ID, "err", err)
		return nil
	}
	return kb
}

// Status is the state of the button poller of the channel; empty without one.
func (t *Telegram) Status() string {
	if t.Inbound == nil {
		return ""
	}
	return t.Inbound()
}

// withoutURLs is the keyboard without its URL buttons; nil when nothing is
// left or there was no URL button to drop.
func (k *InlineKeyboard) withoutURLs() *InlineKeyboard {
	out := &InlineKeyboard{}
	dropped := false
	for _, row := range k.Rows {
		var keep []InlineButton
		for _, b := range row {
			if b.URL != "" {
				dropped = true
				continue
			}
			keep = append(keep, b)
		}
		if len(keep) > 0 {
			out.Rows = append(out.Rows, keep)
		}
	}
	if !dropped || len(out.Rows) == 0 {
		return nil
	}
	return out
}
