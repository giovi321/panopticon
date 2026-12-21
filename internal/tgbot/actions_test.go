package tgbot

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/channels"
)

// edited is the keyboard of the n-th edit as rows of button texts and
// callback data.
func edited(t *testing.T, e map[string]any) [][]channels.InlineButton {
	t.Helper()
	if e["chat_id"] != float64(chatID) || e["message_id"] != float64(55) {
		t.Errorf("edit addressed to %v / %v", e["chat_id"], e["message_id"])
	}
	raw, _ := json.Marshal(e["reply_markup"])
	var kb channels.InlineKeyboard
	if err := json.Unmarshal(raw, &kb); err != nil {
		t.Fatal(err)
	}
	return kb.Rows
}

func TestButtonEffects(t *testing.T) {
	cases := []struct {
		name   string
		action channels.TelegramAction
		effect string
		toast  string
	}{
		{"ack", channels.TelegramAction{Action: channels.ActionAck, IssueID: 42, DeliveryID: 5},
			"telegram:7001 ack 42", "Acknowledged"},
		{"snooze", channels.TelegramAction{Action: channels.ActionSnooze, IssueID: 42, DeliveryID: 5},
			"telegram:7001 snooze 42 until 2026-12-21T10:00:00Z", "Snoozed until Mon 10:00"},
		{"snooze for the labelled time", channels.TelegramAction{Action: channels.ActionSnooze, IssueID: 42, DeliveryID: 5, Data: "2h0m0s"},
			"telegram:7001 snooze 42 until 2026-12-20T12:00:00Z", "Snoozed until Sun 12:00"},
		{"useful", channels.TelegramAction{Action: channels.ActionUseful, IssueID: 42, DeliveryID: 5, DecisionID: 7},
			"telegram:7001 feedback 7 useful via telegram", "Thanks: noted as useful"},
		{"should not have paged", channels.TelegramAction{Action: channels.ActionNoise, IssueID: 42, DeliveryID: 5, DecisionID: 7},
			"telegram:7001 feedback 7 noise via telegram", "Thanks: noted as not needed"},
		{"page me", channels.TelegramAction{Action: channels.ActionPageMe, IssueID: 42, DecisionID: 7, NoticeID: 3, OneShot: true},
			"telegram:7001 feedback 7 missed via telegram", "Paged"},
		{"gate off", channels.TelegramAction{Action: channels.ActionGateOff, NoticeID: 4, OneShot: true},
			"telegram:7001 pause until 2026-12-21T10:00:00Z", "Gate off until Mon 10:00"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newPressRig(t)
			data := r.mint(c.action)
			r.press(ownerID, chatID, data, nil)
			if got := r.eff.list(); len(got) != 1 || got[0] != c.effect {
				t.Errorf("effects %v, want [%s]", got, c.effect)
			}
			toasts, edits := r.answers()
			if len(toasts) != 1 || toasts[0] != c.toast {
				t.Errorf("toasts %v, want %q", toasts, c.toast)
			}
			if len(edits) != 1 {
				t.Fatalf("edits %v", edits)
			}
			rows := edited(t, edits[0])
			if len(rows) != 1 || len(rows[0]) != 1 || rows[0][0].Text != c.toast || rows[0][0].CallbackData != DoneData {
				t.Errorf("keyboard after the press %+v", rows)
			}
		})
	}
}

func TestPageMeKeepsTheOtherSummaryButtons(t *testing.T) {
	r := newPressRig(t)
	a := r.mint(channels.TelegramAction{Action: channels.ActionPageMe, IssueID: 1, DecisionID: 101, NoticeID: 3, OneShot: true})
	b := r.mint(channels.TelegramAction{Action: channels.ActionPageMe, IssueID: 2, DecisionID: 102, NoticeID: 3, OneShot: true})
	kb := &channels.InlineKeyboard{Rows: [][]channels.InlineButton{
		{{Text: "Page me: L81", CallbackData: a}},
		{{Text: "Page me: L82", CallbackData: b}},
		{{Text: "Open list", URL: "https://panopticon.example/#/gate"}},
	}}
	r.press(ownerID, chatID, b, kb)
	_, edits := r.answers()
	if len(edits) != 1 {
		t.Fatalf("edits %v", edits)
	}
	rows := edited(t, edits[0])
	got := []string{}
	for _, row := range rows {
		got = append(got, row[0].Text)
	}
	if strings.Join(got, "|") != "Page me: L81|Paged|Open list" || rows[0][0].CallbackData != a || rows[1][0].CallbackData != DoneData || rows[2][0].URL == "" {
		t.Errorf("keyboard %+v", rows)
	}
}

func TestAllFineNotesEveryListedHold(t *testing.T) {
	r := newPressRig(t)
	data := r.mint(channels.TelegramAction{Action: channels.ActionAllFine, NoticeID: 3, Data: "[101,102,103,104,105]", OneShot: true})
	r.press(ownerID, chatID, data, nil)
	got := r.eff.list()
	if len(got) != 5 || got[0] != "telegram:7001 feedback 101 ok_hold via telegram" || got[4] != "telegram:7001 feedback 105 ok_hold via telegram" {
		t.Errorf("effects %v", got)
	}
	if toast := r.lastToast(); toast != "All fine noted for 5 holds" {
		t.Errorf("toast %q", toast)
	}
	_, edits := r.answers()
	if len(edits) != 1 || edited(t, edits[0])[0][0].Text != "All fine noted for 5 holds" {
		t.Errorf("edits %v", edits)
	}
	// Pressed again: already done, nothing noted twice.
	r.press(ownerID, chatID, data, nil)
	if len(r.eff.list()) != 5 || r.lastToast() != "Already done" {
		t.Errorf("second press: %v %q", r.eff.list(), r.lastToast())
	}
}

func TestTestButtonChangesNothing(t *testing.T) {
	r := newPressRig(t)
	data := r.mint(channels.TelegramAction{Action: channels.ActionTest})
	r.press(ownerID, chatID, data, nil)
	if c := r.eff.list(); len(c) != 0 {
		t.Errorf("effects %v", c)
	}
	if toast := r.lastToast(); toast != "Button works" {
		t.Errorf("toast %q", toast)
	}
	_, edits := r.answers()
	if len(edits) != 1 || edited(t, edits[0])[0][0].Text != "Button works" {
		t.Errorf("edits %v", edits)
	}
}

func TestFailedEffectIsLoggedAndToasted(t *testing.T) {
	r := newPressRig(t)
	r.eff.fail = errors.New("issue 42 is resolved")
	data := r.mint(channels.TelegramAction{Action: channels.ActionPageMe, IssueID: 42, DecisionID: 7, NoticeID: 3, OneShot: true})
	r.press(ownerID, chatID, data, nil)
	if toast := r.lastToast(); toast != "Failed, open the issue" {
		t.Errorf("toast %q", toast)
	}
	if _, edits := r.answers(); len(edits) != 0 {
		t.Errorf("edited after a failure: %v", edits)
	}
	if out := r.logs.String(); !strings.Contains(out, "level=ERROR") || !strings.Contains(out, "issue 42 is resolved") || strings.Contains(out, strings.TrimPrefix(data, "p1:")) {
		t.Errorf("log %s", out)
	}
	// The one-shot was used before the effect: a second press does not retry.
	r.press(ownerID, chatID, data, nil)
	if r.lastToast() != "Already done" || len(r.eff.list()) != 1 {
		t.Errorf("second press: %q %v", r.lastToast(), r.eff.list())
	}
}

// The result line is inert: pressing it acts on nothing and answers
// "Already done", without a token lookup.
func TestResultLineIsInert(t *testing.T) {
	for _, act := range []string{channels.ActionSnooze, channels.ActionUseful} {
		r := newPressRig(t)
		data := r.mint(channels.TelegramAction{Action: act, IssueID: 42, DeliveryID: 5, DecisionID: 7, OneShot: act == channels.ActionUseful})
		r.press(ownerID, chatID, data, nil)
		_, edits := r.answers()
		if len(edits) != 1 {
			t.Fatalf("%s: edits %v", act, edits)
		}
		line := edited(t, edits[0])[0][0]
		uses := r.db.uses
		r.press(ownerID, chatID, line.CallbackData, nil)
		if c := r.eff.list(); len(c) != 1 {
			t.Errorf("%s: result line acted again: %v", act, c)
		}
		if r.lastToast() != "Already done" || r.db.uses != uses {
			t.Errorf("%s: toast %q, uses %d -> %d", act, r.lastToast(), uses, r.db.uses)
		}
		// A stranger pressing it is still refused first.
		r.press(9999, chatID, line.CallbackData, nil)
		if r.lastToast() != "Not allowed" {
			t.Errorf("%s: stranger toast %q", act, r.lastToast())
		}
	}
}

// "Page me" releases every open hold of the issue, not only the listed one.
func TestPageMeReleasesEveryOpenHold(t *testing.T) {
	r := newPressRig(t)
	r.eff.holds = map[int64][]int64{42: {9, 7}}
	data := r.mint(channels.TelegramAction{Action: channels.ActionPageMe, IssueID: 42, DecisionID: 7, NoticeID: 3, OneShot: true})
	r.press(ownerID, chatID, data, nil)
	got := r.eff.list()
	// missed on the listed hold only; the other open holds are released
	// without a verdict.
	if strings.Join(got, ";") != "telegram:7001 feedback 7 missed via telegram;telegram:7001 release [9]" {
		t.Errorf("effects %v", got)
	}
	if toast := r.lastToast(); toast != "Paged, 2 holds released" {
		t.Errorf("toast %q", toast)
	}
}

func TestAckOffSaysSo(t *testing.T) {
	r := newPressRig(t)
	r.eff.ackOff = true
	data := r.mint(channels.TelegramAction{Action: channels.ActionAck, IssueID: 42, DeliveryID: 5})
	r.press(ownerID, chatID, data, nil)
	if toast := r.lastToast(); toast != "Ack is off in the stack light settings" {
		t.Errorf("toast %q", toast)
	}
	if _, edits := r.answers(); len(edits) != 0 {
		t.Errorf("buttons replaced although nothing was acknowledged: %v", edits)
	}
}

func TestPanicInAnEffectIsAnswered(t *testing.T) {
	r := newPressRig(t)
	r.eff.panic = true
	data := r.mint(channels.TelegramAction{Action: channels.ActionAck, IssueID: 42, DeliveryID: 5})
	r.press(ownerID, chatID, data, nil)
	if toast := r.lastToast(); toast != "Failed, open the issue" {
		t.Errorf("toast %q", toast)
	}
	if out := r.logs.String(); !strings.Contains(out, "level=ERROR") || !strings.Contains(out, "effect blew up") {
		t.Errorf("log %s", out)
	}
}

// "All fine" skips holds the owner already said should have paged.
func TestAllFineSkipsHoldsMarkedMissed(t *testing.T) {
	r := newPressRig(t)
	r.eff.missed = map[int64]bool{102: true}
	data := r.mint(channels.TelegramAction{Action: channels.ActionAllFine, NoticeID: 3, Data: "[101,102,103]", OneShot: true})
	r.press(ownerID, chatID, data, nil)
	got := r.eff.list()
	if strings.Join(got, ";") != "telegram:7001 feedback 101 ok_hold via telegram;telegram:7001 feedback 103 ok_hold via telegram" {
		t.Errorf("effects %v", got)
	}
	if toast := r.lastToast(); toast != "All fine noted for 2 holds" {
		t.Errorf("toast %q", toast)
	}
}
