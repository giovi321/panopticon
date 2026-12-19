package integrations

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Errors of Manager.Webhook.
var (
	// ErrNotWebhook marks a post to an instance that is not a webhook.
	ErrNotWebhook = fmt.Errorf("%w: not a webhook instance", ErrInvalid)
	// ErrDisabled marks a post to an instance that is switched off or has
	// no valid configuration.
	ErrDisabled = fmt.Errorf("%w: webhook not accepting posts", ErrConflict)
	// ErrUnauthorized marks a post with a missing or wrong secret.
	ErrUnauthorized = errors.New("unauthorized")
	// ErrBadBody marks a post whose body is not JSON.
	ErrBadBody = errors.New("body is not JSON")
)

// WebhookType is implemented by a type whose instances take posts of JSON
// from scripts (the webhook type).
type WebhookType interface {
	AcceptsWebhooks()
}

// WebhookReceiver is implemented by the instance of a webhook type.
type WebhookReceiver interface {
	// Authorize says whether the headers (or the body, for a signature)
	// prove the post comes from the sender. It compares in constant time.
	Authorize(h http.Header, body []byte) bool
	// Receive maps one JSON body and applies it through sink.
	Receive(body []byte, sink Sink, now time.Time) (WebhookResult, error)
}

// WebhookResult is what a post did.
type WebhookResult struct {
	// Items is how many values the post set.
	Items int `json:"items"`
	// Unmapped lists values the mapping did not know, as
	// "<item key>=<value>". Those items keep their last value.
	Unmapped []string `json:"unmapped,omitempty"`
	// Note says something about the post that is not an error: a forward
	// notice held back from the paging channels, for example. It is kept on
	// the receipt.
	Note string `json:"note,omitempty"`
}

// Webhook applies a post of JSON to the webhook instance id. h holds the
// request headers; they are checked and never stored. Items of an object
// that is not bound to a node yet land on the instance's own node. Every
// post to an existing webhook instance leaves a receipt, accepted or not.
func (m *Manager) Webhook(id string, h http.Header, body []byte) (res WebhookResult, err error) {
	r, gerr := m.get(id)
	if gerr != nil {
		return WebhookResult{}, gerr
	}
	if _, ok := r.typ.(WebhookType); !ok || !r.known {
		// No receipt: the route is public, and a post to another kind of
		// instance must not write into that instance's receipts.
		return WebhookResult{}, fmt.Errorf("%w: %s", ErrNotWebhook, id)
	}
	at := m.clock.Now()
	defer func() { m.recordWebhookReceipt(id, body, at, res, err) }()
	r.mu.Lock()
	inst, enabled := r.inst, r.rec.Enabled
	r.mu.Unlock()
	rcv, ok := inst.(WebhookReceiver)
	if !enabled || !ok {
		return WebhookResult{}, fmt.Errorf("%w: %s is disabled or has no valid configuration", ErrDisabled, id)
	}
	if !rcv.Authorize(h, body) {
		return WebhookResult{}, ErrUnauthorized
	}
	if !json.Valid(body) {
		return WebhookResult{}, ErrBadBody
	}
	res, err = rcv.Receive(body, r.sink.WithFallback(InstanceNode(id)), at)
	if err != nil {
		return WebhookResult{}, err
	}
	m.notify()
	return res, nil
}

func (m *Manager) recordWebhookReceipt(id string, body []byte, at time.Time, res WebhookResult, err error) {
	preview := func(b []byte) (string, bool) { return RedactPreview(b, ReceiptPreview) }
	note := ""
	if len(res.Unmapped) > 0 {
		note = "unmapped: " + strings.Join(res.Unmapped, "; ")
	}
	if res.Note != "" {
		if note != "" {
			note += "; "
		}
		note += res.Note
	}
	m.recordReceiptNote(id, "webhook", body, preview, at, PushResult{Items: res.Items}, err, note)
}

type noticeFunc func(node string, channels []string, title, body, ref string) error

// SetNotifier sets the function that queues a notice to channels, for the
// webhook type's forward mode. The outbox starts after the manager, so an
// instance reaches it through Env.Notify.
func (m *Manager) SetNotifier(fn func(node string, channels []string, title, body, ref string) error) {
	nf := noticeFunc(fn)
	m.notice.Store(&nf)
}

type channelCheckFunc func(ids []string) error

// SetChannelChecker sets the function that checks channel ids named in an
// instance's config (ChannelRefs) when the instance is saved. Without it the
// ids are checked only when a post arrives.
func (m *Manager) SetChannelChecker(fn func(ids []string) error) {
	cf := channelCheckFunc(fn)
	m.chanchk.Store(&cf)
}

func (m *Manager) sendNotice(node string, channels []string, title, body, ref string) error {
	f := m.notice.Load()
	if f == nil {
		return errors.New("notices are not available")
	}
	return (*f)(node, channels, title, body, ref)
}
