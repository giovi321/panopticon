package channels_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/store"
)

var btnT0 = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

// fakeActions is an ActionStore in memory: it records what was minted and
// answers the gate decision of a delivery and the data of a notice.
type fakeActions struct {
	mu      sync.Mutex
	minted  []channels.TelegramAction
	notices map[int64]string
	fail    error
}

func (f *fakeActions) MintAction(a channels.TelegramAction) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return "", f.fail
	}
	f.minted = append(f.minted, a)
	return fmt.Sprintf("tok%019d", len(f.minted)), nil
}

// withGate is the page as the outbox builds it for a delivery the gate
// decided on: its decision in Delivery.Gate.
func withGate(d channels.Delivery, g channels.GateDecision) channels.Delivery {
	d.Gate = &channels.GateNote{DecisionID: g.ID, Decision: g.Decision, Source: g.Source, Reason: g.Reason}
	return d
}

var aiNotify = channels.GateDecision{ID: 7, NewGateDecision: channels.NewGateDecision{Decision: channels.GateNotify, Source: channels.GateSourceAI}}

func (f *fakeActions) NoticeData(id int64) (string, error) { return f.notices[id], nil }

// botAPI is a fake Bot API: it records each sendMessage body and answers ok,
// or 400 for a body with reply_markup when refuseMarkup is set.
type botAPI struct {
	mu           sync.Mutex
	bodies       []map[string]any
	refuseMarkup bool
	refuseURL    bool
}

func (b *botAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	b.mu.Lock()
	b.bodies = append(b.bodies, m)
	b.mu.Unlock()
	if _, ok := m["reply_markup"]; ok && b.refuseURL && strings.Contains(string(raw), `"url"`) {
		w.WriteHeader(400)
		io.WriteString(w, `{"ok":false,"description":"Bad Request: BUTTON_URL_INVALID"}`)
		return
	}
	if _, ok := m["reply_markup"]; ok && b.refuseMarkup {
		w.WriteHeader(400)
		io.WriteString(w, `{"ok":false,"description":"Bad Request: BUTTON_URL_INVALID"}`)
		return
	}
	io.WriteString(w, `{"ok":true,"result":{"message_id":1}}`)
}

// keyboard is the reply_markup of the n-th sent body as rows of buttons.
func (b *botAPI) keyboard(t *testing.T, n int) [][]channels.InlineButton {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	if n >= len(b.bodies) {
		t.Fatalf("only %d bodies", len(b.bodies))
	}
	rm, ok := b.bodies[n]["reply_markup"]
	if !ok {
		return nil
	}
	raw, _ := json.Marshal(rm)
	var kb channels.InlineKeyboard
	if err := json.Unmarshal(raw, &kb); err != nil {
		t.Fatal(err)
	}
	return kb.Rows
}

func buttonsOn() channels.ButtonConfig {
	return channels.ButtonConfig{On: true, GateActions: true, TTL: 168 * time.Hour, SnoozeFor: 24 * time.Hour, PublicURL: "https://panopticon.example"}
}

func newButtonsTelegram(t *testing.T, acts channels.ActionStore, cfg channels.ButtonConfig) (*channels.Telegram, *botAPI) {
	t.Helper()
	api := &botAPI{}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	tg := &channels.Telegram{APIURL: srv.URL, Token: "1:x", ChatID: "100", Actions: acts, Buttons: func() channels.ButtonConfig { return cfg }}
	return tg, api
}

func pageDelivery(id int64, kind string) channels.Delivery {
	p := engine.Issue{ID: 42, Ref: "L42", Title: "Disk usage high", Severity: "warning", State: engine.StateOpen, Opened: btnT0}
	return channels.Delivery{ID: id, Channel: "tg", Kind: kind, Issue: p, Event: channels.Event{ID: 9, IssueID: 42, Event: engine.Event{At: btnT0, Kind: kind}},
		Link: channels.IssueLink("https://panopticon.example", "L42"), Now: btnT0}
}

func labels(rows [][]channels.InlineButton) []string {
	var out []string
	for _, r := range rows {
		for _, b := range r {
			out = append(out, b.Text)
		}
	}
	return out
}

func TestPageKeyboard(t *testing.T) {
	cases := []struct {
		name   string
		gate   *channels.GateDecision
		kind   string
		labels []string
		fb     []string // feedback actions minted, in order
	}{
		{"gate notified", &channels.GateDecision{ID: 7, NewGateDecision: channels.NewGateDecision{Decision: channels.GateNotify, Source: channels.GateSourceAI}},
			engine.EvRaised, []string{"Ack", "Snooze 24h", "Useful", "Should not have paged", "Open"}, []string{channels.ActionUseful, channels.ActionNoise}},
		{"fail-open", &channels.GateDecision{ID: 7, NewGateDecision: channels.NewGateDecision{Decision: channels.GateNotify, Source: channels.GateSourceFailOpen}},
			engine.EvRaised, []string{"Ack", "Snooze 24h", "Open"}, nil},
		{"budget cap", &channels.GateDecision{ID: 7, NewGateDecision: channels.NewGateDecision{Decision: channels.GateNotify, Source: channels.GateSourceCap}},
			engine.EvRaised, []string{"Ack", "Snooze 24h", "Open"}, nil},
		{"late review", &channels.GateDecision{ID: 7, NewGateDecision: channels.NewGateDecision{Decision: channels.GateNotify, Source: channels.GateSourceLateReview}},
			engine.EvRaised, []string{"Ack", "Snooze 24h", "Right call", "Should have held", "Open"}, []string{channels.ActionUseful, channels.ActionNoise}},
		{"max hold", &channels.GateDecision{ID: 7, NewGateDecision: channels.NewGateDecision{Decision: channels.GateNotify, Source: channels.GateSourceMaxHold}},
			engine.EvWorse, []string{"Ack", "Snooze 24h", "Right call", "Should have held", "Open"}, []string{channels.ActionUseful, channels.ActionNoise}},
		{"rule always", &channels.GateDecision{ID: 7, NewGateDecision: channels.NewGateDecision{Decision: channels.GateNotify, Source: channels.GateSourceRule}},
			engine.EvRaised, []string{"Ack", "Snooze 24h", "Open"}, nil},
		{"paused", &channels.GateDecision{ID: 7, NewGateDecision: channels.NewGateDecision{Decision: channels.GateNotify, Source: channels.GateSourcePaused}},
			engine.EvRaised, []string{"Ack", "Snooze 24h", "Open"}, nil},
		{"released by the owner", &channels.GateDecision{ID: 7, NewGateDecision: channels.NewGateDecision{Decision: channels.GateNotify, Source: channels.GateSourceReleased}},
			engine.EvRaised, []string{"Ack", "Snooze 24h", "Open"}, nil},
		{"gate off", nil, engine.EvRaised, []string{"Ack", "Snooze 24h", "Open"}, nil},
		{"recovered", nil, engine.EvRecovered, []string{"Ack", "Open"}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			acts := &fakeActions{}
			d := pageDelivery(5, c.kind)
			if c.gate != nil {
				d = withGate(d, *c.gate)
			}
			tg, api := newButtonsTelegram(t, acts, buttonsOn())
			if err := tg.Send(context.Background(), d); err != nil {
				t.Fatal(err)
			}
			rows := api.keyboard(t, 0)
			if got := labels(rows); strings.Join(got, "|") != strings.Join(c.labels, "|") {
				t.Fatalf("labels %v, want %v", got, c.labels)
			}
			last := rows[len(rows)-1][0]
			if last.URL != "https://panopticon.example/#/issues/L42" || last.CallbackData != "" {
				t.Errorf("open button %+v", last)
			}
			var fb []string
			for _, a := range acts.minted {
				if a.Channel != "tg" || a.DeliveryID != 5 || a.IssueID != 42 || a.NoticeID != 0 ||
					!a.Created.Equal(btnT0) || !a.Expires.Equal(btnT0.Add(168*time.Hour)) {
					t.Errorf("minted %+v", a)
				}
				switch a.Action {
				case channels.ActionAck, channels.ActionSnooze:
					if a.DecisionID != 0 || a.OneShot {
						t.Errorf("%s carries decision %d, one-shot %v", a.Action, a.DecisionID, a.OneShot)
					}
					if a.Action == channels.ActionSnooze && a.Data != "24h0m0s" {
						t.Errorf("snooze data %q, want the labelled duration", a.Data)
					}
				default:
					fb = append(fb, a.Action)
					// A verdict is given once.
					if a.DecisionID != 7 || !a.OneShot {
						t.Errorf("%s on decision %d, one-shot %v", a.Action, a.DecisionID, a.OneShot)
					}
				}
			}
			if strings.Join(fb, "|") != strings.Join(c.fb, "|") {
				t.Errorf("feedback actions %v, want %v", fb, c.fb)
			}
			for i, a := range acts.minted {
				if want := fmt.Sprintf("p1:tok%019d", i+1); !hasCallback(rows, want) {
					t.Errorf("%s: no button with %q", a.Action, want)
				}
			}
		})
	}
}

func hasCallback(rows [][]channels.InlineButton, data string) bool {
	for _, r := range rows {
		for _, b := range r {
			if b.CallbackData == data {
				return true
			}
		}
	}
	return false
}

func TestNoKeyboardWithoutAllowedIDs(t *testing.T) {
	for name, cfg := range map[string]*channels.ButtonConfig{
		"buttons off or no allowed ids": {On: false, TTL: time.Hour, SnoozeFor: time.Hour},
		"no button settings":            nil,
	} {
		t.Run(name, func(t *testing.T) {
			acts := &fakeActions{}
			api := &botAPI{}
			srv := httptest.NewServer(api)
			defer srv.Close()
			tg := &channels.Telegram{APIURL: srv.URL, Token: "1:x", ChatID: "100", Actions: acts}
			if cfg != nil {
				c := *cfg
				tg.Buttons = func() channels.ButtonConfig { return c }
			}
			if err := tg.Send(context.Background(), withGate(pageDelivery(5, engine.EvRaised), aiNotify)); err != nil {
				t.Fatal(err)
			}
			if rows := api.keyboard(t, 0); rows != nil {
				t.Errorf("keyboard %v", rows)
			}
			if len(acts.minted) != 0 {
				t.Errorf("minted %v", acts.minted)
			}
		})
	}
	// No action store: no keyboard either.
	api := &botAPI{}
	srv := httptest.NewServer(api)
	defer srv.Close()
	tg := &channels.Telegram{APIURL: srv.URL, Token: "1:x", ChatID: "100", Buttons: buttonsOn}
	if err := tg.Send(context.Background(), pageDelivery(5, engine.EvRaised)); err != nil {
		t.Fatal(err)
	}
	if rows := api.keyboard(t, 0); rows != nil {
		t.Errorf("keyboard without a store %v", rows)
	}
}

func openButtonStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

var callbackRE = regexp.MustCompile(`^p1:[A-Za-z0-9_-]{22}$`)

func TestCallbackDataIsOpaqueAndShort(t *testing.T) {
	db := openButtonStore(t)
	tg, api := newButtonsTelegram(t, db, buttonsOn())
	if err := tg.Send(context.Background(), pageDelivery(5, engine.EvRaised)); err != nil {
		t.Fatal(err)
	}
	rows := api.keyboard(t, 0)
	n := 0
	for _, r := range rows {
		for _, b := range r {
			if b.URL != "" {
				continue
			}
			n++
			if len(b.CallbackData) != 25 || len(b.CallbackData) > 64 || !callbackRE.MatchString(b.CallbackData) {
				t.Errorf("callback data %q", b.CallbackData)
			}
			// The data is the prefix and a stored token only: the action and
			// its ids come from the row the token keys.
			a, res, err := db.UseAction(strings.TrimPrefix(b.CallbackData, "p1:"), btnT0, "test")
			if err != nil || res != channels.UseOK || a.DeliveryID != 5 || a.IssueID != 42 {
				t.Errorf("%q: %+v %s %v", b.CallbackData, a, res, err)
			}
		}
	}
	if n != 2 {
		t.Errorf("%d callback buttons, want 2 (Ack, Snooze)", n)
	}
}

func TestRetryReusesTokens(t *testing.T) {
	db := openButtonStore(t)
	tg, api := newButtonsTelegram(t, db, buttonsOn())
	d := pageDelivery(5, engine.EvRaised)
	if err := tg.Send(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	d.Attempt, d.Now = 2, btnT0.Add(time.Minute)
	if err := tg.Send(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	first, second := api.keyboard(t, 0), api.keyboard(t, 1)
	a, _ := json.Marshal(first)
	b, _ := json.Marshal(second)
	if string(a) != string(b) {
		t.Errorf("retry changed the keyboard:\n%s\n%s", a, b)
	}
	// Another delivery gets its own tokens.
	if err := tg.Send(context.Background(), pageDelivery(6, engine.EvRaised)); err != nil {
		t.Fatal(err)
	}
	if third := api.keyboard(t, 2); third[0][0].CallbackData == first[0][0].CallbackData {
		t.Errorf("delivery 6 reuses delivery 5's token")
	}
}

func summaryDelivery(noticeID int64) channels.Delivery {
	d := channels.NoticeDelivery(channels.PendingNotice{ID: noticeID, Channel: "tg", Kind: channels.KindGateSummary, Title: "Gate summary",
		Body: "...", Created: btnT0}, btnT0)
	return d
}

func TestSummaryKeyboardMax8(t *testing.T) {
	var data channels.GateNoticeData
	for i := 1; i <= 10; i++ {
		data.Holds = append(data.Holds, channels.GateNoticeHold{Decision: int64(100 + i), Issue: int64(i), Ref: fmt.Sprintf("L%d", 80+i)})
	}
	raw, _ := json.Marshal(data)
	acts := &fakeActions{notices: map[int64]string{3: string(raw)}}
	tg, api := newButtonsTelegram(t, acts, buttonsOn())
	if err := tg.Send(context.Background(), summaryDelivery(3)); err != nil {
		t.Fatal(err)
	}
	rows := api.keyboard(t, 0)
	got := labels(rows)
	want := []string{"Page me: L81", "Page me: L82", "Page me: L83", "Page me: L84", "Page me: L85", "Page me: L86", "Page me: L87", "Page me: L88", "All fine", "Open list"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("labels %v, want %v", got, want)
	}
	if u := rows[len(rows)-1][0].URL; u != "https://panopticon.example/#/gate" {
		t.Errorf("open list url %q", u)
	}
	if len(acts.minted) != 9 {
		t.Fatalf("minted %d, want 9", len(acts.minted))
	}
	for i, a := range acts.minted[:8] {
		if a.Action != channels.ActionPageMe || a.DecisionID != int64(101+i) || a.IssueID != int64(1+i) || a.NoticeID != 3 || a.DeliveryID != 0 ||
			!a.OneShot || !a.Expires.Equal(btnT0.Add(30*24*time.Hour)) {
			t.Errorf("page me %d: %+v", i, a)
		}
	}
	all := acts.minted[8]
	var ids []int64
	if err := json.Unmarshal([]byte(all.Data), &ids); err != nil || len(ids) != 10 || ids[0] != 101 || ids[9] != 110 {
		t.Errorf("all fine data %q %v", all.Data, err)
	}
	if all.Action != channels.ActionAllFine || !all.OneShot || all.NoticeID != 3 || !all.Expires.Equal(btnT0.Add(30*24*time.Hour)) {
		t.Errorf("all fine %+v", all)
	}
}

func TestSummaryWithoutHoldsHasOnlyOpenList(t *testing.T) {
	acts := &fakeActions{notices: map[int64]string{3: `{"holds":[]}`}}
	tg, api := newButtonsTelegram(t, acts, buttonsOn())
	if err := tg.Send(context.Background(), summaryDelivery(3)); err != nil {
		t.Fatal(err)
	}
	if got := labels(api.keyboard(t, 0)); strings.Join(got, "|") != "Open list" {
		t.Errorf("labels %v", got)
	}
}

func TestAlarmKeyboard(t *testing.T) {
	acts := &fakeActions{}
	tg, api := newButtonsTelegram(t, acts, buttonsOn())
	d := channels.NoticeDelivery(channels.PendingNotice{ID: 4, Channel: "tg", Kind: channels.KindGateAlarm, Title: "Gate held 14 events in the last hour", Created: btnT0}, btnT0)
	if err := tg.Send(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	if got := labels(api.keyboard(t, 0)); strings.Join(got, "|") != "Gate off 24h|Open list" {
		t.Errorf("labels %v", got)
	}
	if len(acts.minted) != 1 || acts.minted[0].Action != channels.ActionGateOff || !acts.minted[0].OneShot || acts.minted[0].NoticeID != 4 ||
		!acts.minted[0].Expires.Equal(btnT0.Add(168*time.Hour)) {
		t.Errorf("minted %+v", acts.minted)
	}
}

func TestTestDeliveryHasTestButton(t *testing.T) {
	acts := &fakeActions{}
	tg, api := newButtonsTelegram(t, acts, buttonsOn())
	if err := tg.Send(context.Background(), channels.TestDelivery("tg", "https://panopticon.example", btnT0)); err != nil {
		t.Fatal(err)
	}
	if got := labels(api.keyboard(t, 0)); strings.Join(got, "|") != "Test button" {
		t.Errorf("labels %v", got)
	}
	if len(acts.minted) != 1 || acts.minted[0].Action != channels.ActionTest || acts.minted[0].Channel != "tg" {
		t.Errorf("minted %+v", acts.minted)
	}
}

func TestOtherNoticesHaveNoKeyboard(t *testing.T) {
	acts := &fakeActions{}
	tg, api := newButtonsTelegram(t, acts, buttonsOn())
	d := channels.NoticeDelivery(channels.PendingNotice{ID: 4, Channel: "tg", Kind: channels.KindMaintenanceSummary, Title: "Maintenance ended", Created: btnT0}, btnT0)
	if err := tg.Send(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	if rows := api.keyboard(t, 0); rows != nil || len(acts.minted) != 0 {
		t.Errorf("keyboard %v minted %v", rows, acts.minted)
	}
}

// A keyboard never costs a page: when minting fails, or Telegram refuses
// the message with its keyboard, the message goes out without one.
func TestKeyboardFailureStillSendsThePage(t *testing.T) {
	acts := &fakeActions{fail: fmt.Errorf("database is locked")}
	tg, api := newButtonsTelegram(t, acts, buttonsOn())
	if err := tg.Send(context.Background(), pageDelivery(5, engine.EvRaised)); err != nil {
		t.Fatal(err)
	}
	if rows := api.keyboard(t, 0); rows != nil {
		t.Errorf("keyboard after a mint failure %v", rows)
	}

	acts = &fakeActions{}
	tg, api = newButtonsTelegram(t, acts, buttonsOn())
	api.refuseMarkup = true
	if err := tg.Send(context.Background(), pageDelivery(5, engine.EvRaised)); err != nil {
		t.Fatalf("send: %v", err)
	}
	if len(api.bodies) != 3 || api.keyboard(t, 0) == nil || api.keyboard(t, 1) == nil || api.keyboard(t, 2) != nil {
		t.Errorf("bodies %v", api.bodies)
	}
}

// When Telegram refuses only the URL buttons (a public URL it does not
// take), the message keeps its other buttons.
func TestRefusedURLButtonsLeaveTheOthers(t *testing.T) {
	acts := &fakeActions{}
	tg, api := newButtonsTelegram(t, acts, buttonsOn())
	api.refuseURL = true
	if err := tg.Send(context.Background(), pageDelivery(5, engine.EvRaised)); err != nil {
		t.Fatal(err)
	}
	if len(api.bodies) != 2 {
		t.Fatalf("bodies %v", api.bodies)
	}
	if got := labels(api.keyboard(t, 1)); strings.Join(got, "|") != "Ack|Snooze 24h" {
		t.Errorf("second try %v", got)
	}
}

// Until the gate's feedback and pause are wired, no button offers them.
func TestGateButtonsHiddenUntilWired(t *testing.T) {
	cfg := buttonsOn()
	cfg.GateActions = false
	raw, _ := json.Marshal(channels.GateNoticeData{Holds: []channels.GateNoticeHold{{Decision: 101, Issue: 1, Ref: "L81"}}})
	acts := &fakeActions{notices: map[int64]string{3: string(raw)}}
	tg, api := newButtonsTelegram(t, acts, cfg)
	alarm := channels.NoticeDelivery(channels.PendingNotice{ID: 4, Channel: "tg", Kind: channels.KindGateAlarm, Title: "a", Created: btnT0}, btnT0)
	for _, d := range []channels.Delivery{withGate(pageDelivery(5, engine.EvRaised), aiNotify), summaryDelivery(3), alarm} {
		if err := tg.Send(context.Background(), d); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"Ack|Snooze 24h|Open", "Open list", "Open list"}
	for i, w := range want {
		if got := strings.Join(labels(api.keyboard(t, i)), "|"); got != w {
			t.Errorf("message %d: %s, want %s", i, got, w)
		}
	}
	for _, a := range acts.minted {
		if a.Action != channels.ActionAck && a.Action != channels.ActionSnooze {
			t.Errorf("minted %s", a.Action)
		}
	}
}
