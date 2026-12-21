package channels

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
)

var httpClient = &http.Client{Timeout: 15 * time.Second}

func kindLabel(kind string) string {
	switch kind {
	case engine.EvRaised:
		return "Raised"
	case engine.EvWorse:
		return "Worse"
	case engine.EvBetter:
		return "Better"
	case engine.EvReminder:
		return "Reminder"
	case engine.EvRecovered:
		return "Recovered"
	case engine.EvClosed:
		return "Closed"
	case engine.EvDecision:
		return "Decision"
	case engine.EvFolded:
		return "Folded in"
	case engine.EvUnfolded:
		return "Unfolded"
	case engine.EvTriageRequested:
		return "Triage requested"
	case engine.EvTriageStarted:
		return "Triage started"
	case engine.EvAgentNote:
		return "Agent note"
	case engine.EvTriageFailed:
		return "Triage failed"
	case KindTest:
		return "Test"
	case KindTracked:
		return "Tracked"
	case KindMaintenanceStarted:
		return "Maintenance started"
	case KindMaintenanceSummary:
		return "Maintenance summary"
	case KindDigest:
		return "Digest"
	case KindMuteEnded:
		return "Mute ended"
	case KindHoldEnded:
		return "Hold ended"
	case KindWebhookForward:
		return "Forwarded"
	case engine.EvHold:
		return "Hold"
	case engine.EvGateHold:
		return "Held by gate"
	case KindGateSummary:
		return "Gate summary"
	case KindGateAlarm:
		return "Gate alarm"
	case KindBurstSummary:
		return "Burst summary"
	case KindFloodTripped:
		return "Flood guard"
	case KindFloodSummary:
		return "Flood summary"
	}
	return kind
}

// maxGateReason is how much of a gate reason a page shows.
const maxGateReason = 300

// cutReason cuts by runes: it may split a grapheme, and it bounds the gate
// line only, not the whole message (the title is not cut).
func cutReason(s string) string {
	if r := []rune(s); len(r) > maxGateReason {
		return string(r[:maxGateReason]) + "..."
	}
	return s
}

// GateLine is the line a page carries about the gate decision that let it
// out: the AI's reason, a fail-open, a late page or a release by the owner.
// A decision of the rule, a pause or a follow, or none, has no line.
func GateLine(n *GateNote, now time.Time) string {
	if n == nil {
		return ""
	}
	reason := cutReason(n.Reason)
	switch n.Source {
	case GateSourceAI:
		if reason == "" {
			reason = "no reason given"
		}
		return "Gate: " + reason
	case GateSourceFailOpen, GateSourceCap:
		return "Gate: not decided (" + reason + "), sent anyway"
	case GateSourceLateReview:
		if n.HeldAt.IsZero() {
			return "Late page: now: " + reason
		}
		at := n.HeldAt.Format("15:04")
		if n.HeldAt.Format("2006-01-02") != now.In(n.HeldAt.Location()).Format("2006-01-02") {
			at = n.HeldAt.Format("2 Jan 15:04")
		}
		return "Late page: held at " + at + " because " + cutReason(n.HeldReason) + "; now: " + reason
	case GateSourceMaxHold:
		// The backstop writes the held time in its reason; the hours since
		// the superseded hold are the fallback.
		if reason != "" {
			return "Late page: " + reason
		}
		if n.HeldAt.IsZero() {
			return "Late page: held too long and still open"
		}
		return fmt.Sprintf("Late page: held %d h and still open", int(now.Sub(n.HeldAt).Hours()))
	case GateSourceReleased:
		return "(released by you)"
	}
	return ""
}

// Telegram sends a short HTML message through the Bot API (sendMessage).
type Telegram struct {
	APIURL   string // default https://api.telegram.org
	Token    string
	ChatID   string
	ThreadID int64 // forum topic; 0 for none
	Client   *http.Client
	// Actions stores the inline buttons; nil sends no buttons.
	Actions ActionStore
	// Buttons gives the button settings at each send; nil sends no buttons.
	Buttons func() ButtonConfig
	// Inbound reports the state of the poller that reads button presses for
	// this channel, shown as the channel's status; nil for none.
	Inbound func() string
}

// TelegramText is the message: severity, title, kind, age and a link.
func TelegramText(d Delivery) string {
	p := d.Issue
	var b strings.Builder
	if IsNotice(d.Kind) {
		// A notice: its title and its lines. Telegram takes 4096 characters.
		body := d.Event.Text
		if len(body) > 3500 {
			body = body[:3500] + "\n..."
		}
		fmt.Fprintf(&b, "<b>%s</b>", html.EscapeString(p.Title))
		if body != "" {
			b.WriteString("\n" + html.EscapeString(body))
		}
		if d.Link != "" && p.ID != 0 {
			fmt.Fprintf(&b, "\n<a href=\"%s\">issue %s</a>", html.EscapeString(d.Link), html.EscapeString(p.Ref))
		}
		return b.String()
	}
	fmt.Fprintf(&b, "<b>%s</b> %s\n", html.EscapeString(strings.ToUpper(p.Severity)), html.EscapeString(p.Title))
	line := kindLabel(d.Kind)
	if d.Kind != KindTest && !p.Opened.IsZero() {
		line += ", age " + Age(d.Now.Sub(p.Opened))
	}
	b.WriteString(html.EscapeString(line))
	if d.Kind == KindTest {
		b.WriteString("\n" + html.EscapeString(d.Event.Text))
	}
	if g := GateLine(d.Gate, d.Now); g != "" {
		b.WriteString("\n" + html.EscapeString(g))
	}
	if l := BurstText(d.Burst); l != "" {
		b.WriteString("\n" + html.EscapeString(l))
	}
	if d.Link != "" {
		label := "Panopticon"
		if p.ID != 0 {
			label = "issue " + html.EscapeString(p.Ref)
		}
		fmt.Fprintf(&b, "\n<a href=\"%s\">%s</a>", html.EscapeString(d.Link), label)
	}
	return b.String()
}

func (t *Telegram) Send(ctx context.Context, d Delivery) error {
	body := map[string]any{
		"chat_id":                  t.ChatID,
		"text":                     TelegramText(d),
		"parse_mode":               "HTML",
		"disable_web_page_preview": true,
	}
	if t.ThreadID != 0 {
		body["message_thread_id"] = t.ThreadID
	}
	if kb := t.replyMarkup(d); kb != nil {
		// Telegram may refuse a keyboard (an Open URL it does not take, for
		// one): try again without the URL buttons, then without any, so the
		// page still goes out.
		for _, k := range []*InlineKeyboard{kb, kb.withoutURLs()} {
			if k == nil {
				continue
			}
			body["reply_markup"] = k
			err := t.sendMessage(ctx, body)
			if err == nil || !IsPermanent(err) {
				return err
			}
			slog.Warn("telegram: buttons refused", "channel", d.Channel, "kind", d.Kind, "delivery", d.ID, "err", err)
		}
		delete(body, "reply_markup")
	}
	return t.sendMessage(ctx, body)
}

// sendMessage posts a sendMessage body.
func (t *Telegram) sendMessage(ctx context.Context, body map[string]any) error {
	raw, _ := json.Marshal(body)
	base := strings.TrimRight(t.APIURL, "/")
	if base == "" {
		base = "https://api.telegram.org"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/bot"+t.Token+"/sendMessage", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	c := t.Client
	if c == nil {
		c = httpClient
	}
	resp, err := c.Do(req)
	if err != nil {
		// The URL holds the token: never pass it on in an error.
		return fmt.Errorf("telegram: request failed: %s", strings.ReplaceAll(err.Error(), t.Token, "<token>"))
	}
	defer resp.Body.Close()
	var out struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	_ = json.Unmarshal(rb, &out)
	if resp.StatusCode/100 != 2 || !out.OK {
		err := fmt.Errorf("telegram: %s: %s", resp.Status, out.Description)
		// 400 means the message or chat is wrong, which no retry fixes. A
		// 401 or 403 can be fixed by a new token and a restart, so those
		// and every other failure are retried.
		if resp.StatusCode == http.StatusBadRequest {
			return Permanent(err)
		}
		return err
	}
	return nil
}

// Webhook POSTs the delivery as JSON with an HMAC-SHA256 signature of the
// body in X-Panopticon-Signature ("sha256=<hex>").
type Webhook struct {
	URL    string
	Secret string
	Client *http.Client
}

// Payload is the JSON shape of webhook and MQTT event messages.
type Payload struct {
	Delivery int64        `json:"delivery,omitempty"`
	Kind     string       `json:"kind"`
	Event    PayloadEvent `json:"event"`
	Issue    PayloadIssue `json:"issue"`
	// Gate is the notification gate's decision that let the page out.
	Gate *PayloadGate `json:"gate,omitempty"`
	// Burst lists the pages of the same rule on the same node this page
	// stands for under the burst cap.
	Burst *PayloadBurst `json:"burst,omitempty"`
}

// PayloadBurst is a page's burst note in a payload: how many more pages it
// stands for and the first of their issues.
type PayloadBurst struct {
	More   int                 `json:"more"`
	Issues []PayloadBurstIssue `json:"issues"`
}

// PayloadBurstIssue is one issue a burst note names.
type PayloadBurstIssue struct {
	Ref   string `json:"ref"`
	Title string `json:"title"`
}

// PayloadGate is a gate decision in a payload.
type PayloadGate struct {
	Decision string `json:"decision"`
	Source   string `json:"source"`
	Reason   string `json:"reason"`
}

type PayloadEvent struct {
	ID   int64     `json:"id,omitempty"`
	At   time.Time `json:"at"`
	Kind string    `json:"kind"`
	Who  string    `json:"who"`
	Text string    `json:"text"`
}

// PayloadIssue is the issue state, also the retained MQTT message.
type PayloadIssue struct {
	ID       int64     `json:"id"`
	Ref      string    `json:"ref"`
	Local    string    `json:"local"`
	Number   int       `json:"number"`
	Note     string    `json:"note,omitempty"`
	NoteLink string    `json:"noteLink,omitempty"`
	Title    string    `json:"title"`
	Severity string    `json:"severity"`
	State    string    `json:"state"`
	Node     string    `json:"node"`
	Root     string    `json:"root"`
	Rule     string    `json:"rule"`
	ItemKey  string    `json:"itemKey,omitempty"`
	Children []string  `json:"children"`
	Opened   time.Time `json:"opened"`
	Resolved time.Time `json:"resolved,omitzero"`
	Snoozed  time.Time `json:"snoozedUntil,omitzero"`
	Link     string    `json:"link,omitempty"`
}

func issuePayload(d Delivery) PayloadIssue {
	p := d.Issue
	ch := p.Children
	if ch == nil {
		ch = []string{}
	}
	return PayloadIssue{ID: p.ID, Ref: p.Ref, Local: p.Local, Number: p.Number, Note: p.Note, NoteLink: d.NoteLink, Title: p.Title, Severity: p.Severity, State: p.State, Node: p.Node, Root: p.Root,
		Rule: d.Rule, ItemKey: p.ItemKey, Children: ch, Opened: p.Opened, Resolved: p.Resolved, Snoozed: p.SnoozedUntil, Link: d.Link}
}

func payloadOf(d Delivery) Payload {
	p := Payload{Delivery: d.ID, Kind: d.Kind, Issue: issuePayload(d),
		Event: PayloadEvent{ID: d.Event.ID, At: d.Event.At, Kind: d.Event.Kind, Who: d.Event.Who, Text: d.Event.Text}}
	if g := d.Gate; g != nil {
		p.Gate = &PayloadGate{Decision: g.Decision, Source: g.Source, Reason: g.Reason}
	}
	if b := d.Burst; b != nil && b.More > 0 {
		p.Burst = &PayloadBurst{More: b.More, Issues: []PayloadBurstIssue{}}
		for _, l := range b.named() {
			p.Burst.Issues = append(p.Burst.Issues, PayloadBurstIssue{Ref: l.Ref, Title: l.Title})
		}
	}
	return p
}

// Sign is the signature header value for body.
func Sign(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

func (w *Webhook) Send(ctx context.Context, d Delivery) error {
	body, err := json.Marshal(payloadOf(d))
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "panopticon")
	req.Header.Set("X-Panopticon-Event", d.Kind)
	req.Header.Set("X-Panopticon-Delivery", strconv.FormatInt(d.ID, 10))
	req.Header.Set("X-Panopticon-Signature", Sign(w.Secret, body))
	c := w.Client
	if c == nil {
		c = httpClient
	}
	resp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("webhook: %w", err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("webhook: answered %s", resp.Status)
	}
	return nil
}

// Publisher publishes on the MQTT connection Panopticon already holds.
type Publisher interface {
	Publish(topic string, payload []byte, retained bool) error
}

// MQTT publishes the issue state retained on <prefix>/issues/<id> and
// every event, not retained, on <prefix>/issues/events. A resolved
// issue's retained message is cleared, so the broker does not keep every
// issue ever seen.
type MQTT struct {
	Prefix string
	Pub    Publisher
}

func (m *MQTT) Send(_ context.Context, d Delivery) error {
	if m.Pub == nil {
		return fmt.Errorf("mqtt: no broker configured")
	}
	prefix := strings.TrimRight(m.Prefix, "/")
	ev, err := json.Marshal(payloadOf(d))
	if err != nil {
		return err
	}
	if d.Kind == KindTest || IsNotice(d.Kind) {
		return m.Pub.Publish(prefix+"/issues/events", ev, false)
	}
	topic := fmt.Sprintf("%s/issues/%d", prefix, d.Issue.ID)
	if d.Issue.State == engine.StateResolved {
		if err := m.Pub.Publish(topic, nil, true); err != nil {
			return err
		}
	} else {
		st, err := json.Marshal(issuePayload(d))
		if err != nil {
			return err
		}
		if err := m.Pub.Publish(topic, st, true); err != nil {
			return err
		}
	}
	return m.Pub.Publish(prefix+"/issues/events", ev, false)
}

// ClearOldTopics publishes an empty retained message on <prefix>/problems/<id>
// for each id. It exists to clean the broker after migration 0028 renamed
// the topic to <prefix>/issues/<id>. It stops at the first failed publish.
func ClearOldTopics(pub Publisher, prefix string, ids []int64) error {
	prefix = strings.TrimRight(prefix, "/")
	for _, id := range ids {
		if err := pub.Publish(fmt.Sprintf("%s/problems/%d", prefix, id), nil, true); err != nil {
			return err
		}
	}
	return nil
}
