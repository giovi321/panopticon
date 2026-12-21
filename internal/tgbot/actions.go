package tgbot

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/channels"
)

// Effects is what a press changes. The main program implements it with the
// API server, so a press does what the same action in the UI does. The
// context carries the actor, telegram:<user id> (actor.From).
type Effects interface {
	// AckIssue acknowledges an issue as POST /api/issues/{ref}/ack does;
	// acked is false when the stack light settings switch acks off.
	AckIssue(ctx context.Context, issueID int64) (acked bool, err error)
	// OpenHolds lists the gate's open hold decisions of an issue.
	OpenHolds(ctx context.Context, issueID int64) ([]int64, error)
	// ReleaseHolds pages the events held by the decisions without storing
	// a verdict; it returns how many deliveries moved.
	ReleaseHolds(ctx context.Context, decisionIDs []int64) (int, error)
	// OwnerMissed reports whether the owner already said a hold should
	// have paged.
	OwnerMissed(ctx context.Context, decisionID int64) (bool, error)
	// Snooze snoozes an issue until a time, as a snooze decision.
	Snooze(ctx context.Context, issueID int64, until time.Time) error
	// GateFeedback stores a verdict on a gate decision, as POST
	// /api/gate/decisions/{id}/feedback does; missed on a hold releases it.
	GateFeedback(ctx context.Context, decisionID int64, verdict, note, via string) error
	// PauseGate sets gate.paused_until and tells every paging channel.
	PauseGate(ctx context.Context, until time.Time) error
}

// feedbackVia is the via of every verdict given with a button.
const feedbackVia = "telegram"

// act runs the effect of a checked press, answers it with a toast and
// replaces the pressed buttons with one inert line. The token is already marked
// used: a failed effect is logged and answered "Failed, open the issue",
// and the late review and the maximum hold still page a held event.
func (h *Handler) act(ctx context.Context, b Bot, q *CallbackQuery, a channels.TelegramAction, who string, now time.Time) {
	ectx := actor.With(ctx, who)
	at := func(t time.Time) string {
		loc := time.UTC
		if h.Zone != nil && h.Zone() != nil {
			loc = h.Zone()
		}
		return t.In(loc).Format("Mon 15:04")
	}
	var line string
	var err error
	switch a.Action {
	case channels.ActionAck:
		var acked bool
		acked, err = h.Effects.AckIssue(ectx, a.IssueID)
		if err == nil && !acked {
			h.answer(ctx, b, q, "Ack is off in the stack light settings")
			return
		}
		line = "Acknowledged"
	case channels.ActionSnooze:
		// The snooze its label showed; an older button without one uses
		// the setting.
		d, perr := time.ParseDuration(a.Data)
		if perr != nil || d <= 0 {
			d = h.Buttons().SnoozeFor.Duration
		}
		until := now.Add(d)
		err, line = h.Effects.Snooze(ectx, a.IssueID, until), "Snoozed until "+at(until)
	case channels.ActionUseful:
		err, line = h.Effects.GateFeedback(ectx, a.DecisionID, channels.VerdictUseful, "", feedbackVia), "Thanks: noted as useful"
	case channels.ActionNoise:
		err, line = h.Effects.GateFeedback(ectx, a.DecisionID, channels.VerdictNoise, "", feedbackVia), "Thanks: noted as not needed"
	case channels.ActionPageMe:
		var n int
		n, err = h.pageMe(ectx, a)
		line = "Paged"
		if n > 1 {
			line = fmt.Sprintf("Paged, %d holds released", n)
		}
	case channels.ActionAllFine:
		var n int
		n, err = h.allFine(ectx, a)
		line = fmt.Sprintf("All fine noted for %d holds", n)
		if n == 1 {
			line = "All fine noted for 1 hold"
		}
	case channels.ActionGateOff:
		until := now.Add(channels.GateOffFor)
		err, line = h.Effects.PauseGate(ectx, until), "Gate off until "+at(until)
	case channels.ActionTest:
		line = "Button works"
	default:
		err = fmt.Errorf("unknown action %q", a.Action)
	}
	if err != nil {
		h.log().Error("telegram: button press failed after its token was used", "user", q.From.ID, "chat", q.Message.Chat.ID,
			"action", a.Action, "issue", a.IssueID, "decision", a.DecisionID, "err", err)
		h.answer(ctx, b, q, toastFailed)
		return
	}
	h.answer(ctx, b, q, line)
	h.edit(ctx, b, q, a, line)
}

// pageMe stores missed on the listed hold, which releases it, and then
// releases the issue's other open holds without a verdict, so one press
// pages the whole issue while the verdict stays on the hold the owner
// judged. It reports how many holds were released; err is set when the
// listed hold's verdict failed.
func (h *Handler) pageMe(ctx context.Context, a channels.TelegramAction) (int, error) {
	if err := h.Effects.GateFeedback(ctx, a.DecisionID, channels.VerdictMissed, "", feedbackVia); err != nil {
		return 0, err
	}
	open, err := h.Effects.OpenHolds(ctx, a.IssueID)
	if err != nil {
		h.log().Error("telegram: open holds of the issue not read", "issue", a.IssueID, "err", err)
		return 1, nil
	}
	var others []int64
	for _, id := range open {
		if id != a.DecisionID {
			others = append(others, id)
		}
	}
	if len(others) == 0 {
		return 1, nil
	}
	if _, err := h.Effects.ReleaseHolds(ctx, others); err != nil {
		h.log().Error("telegram: other holds of the issue not released", "issue", a.IssueID, "err", err)
		return 1, nil
	}
	return 1 + len(others), nil
}

// allFine stores ok_hold on every hold an "All fine" button lists. It
// reports how many were stored; err is set when none was.
func (h *Handler) allFine(ctx context.Context, a channels.TelegramAction) (int, error) {
	var ids []int64
	if err := json.Unmarshal([]byte(a.Data), &ids); err != nil {
		return 0, fmt.Errorf("all fine: decision list: %w", err)
	}
	n := 0
	var last error
	for _, id := range ids {
		// A hold the owner already said should have paged stays so.
		if missed, err := h.Effects.OwnerMissed(ctx, id); err != nil {
			h.log().Error("telegram: verdicts of a hold not read", "decision", id, "err", err)
			last = err
			continue
		} else if missed {
			continue
		}
		if err := h.Effects.GateFeedback(ctx, id, channels.VerdictOKHold, "", feedbackVia); err != nil {
			h.log().Error("telegram: all fine not noted for a hold", "decision", id, "err", err)
			last = err
			continue
		}
		n++
	}
	if n == 0 && last != nil {
		return 0, last
	}
	return n, nil
}

// edit replaces the buttons with the line, as one button that keeps the
// pressed token. On a summary, a "Page me" replaces only its own button, so
// the other holds can still be paged.
func (h *Handler) edit(ctx context.Context, b Bot, q *CallbackQuery, a channels.TelegramAction, line string) {
	done := channels.InlineButton{Text: line, CallbackData: DoneData}
	kb := channels.InlineKeyboard{Rows: [][]channels.InlineButton{{done}}}
	if a.Action == channels.ActionPageMe && q.Message.ReplyMarkup != nil {
		var rows [][]channels.InlineButton
		for _, row := range q.Message.ReplyMarkup.Rows {
			var out []channels.InlineButton
			for _, btn := range row {
				if btn.CallbackData == q.Data {
					btn = done
				}
				out = append(out, btn)
			}
			rows = append(rows, out)
		}
		kb.Rows = rows
	}
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	if err := call(ctx, h.client(), b, "editMessageReplyMarkup", map[string]any{
		"chat_id": q.Message.Chat.ID, "message_id": q.Message.MessageID, "reply_markup": kb,
	}, nil); err != nil {
		h.log().Warn("telegram: buttons not replaced after a press", "err", err)
	}
}
