package engine

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

// WebhookRulesKey is the meta key that records the webhook rules as seeded.
const WebhookRulesKey = "rules_seeded_webhook"

// ReportedEvery is the shortest time between two reported events of an issue.
const ReportedEvery = 10 * time.Minute

// WebhookRules are the default rules on the items a script's webhook posts
// create. They are seeded once per database, without touching other rules; a
// deleted one is not recreated. Script reports failure tracks (default) and
// leaves triage at its default (on request). Script silent is off until the
// owner turns it on. Both set their own stale time of 10 years: a script posts
// only when its state changes, so its last post is the current value until the
// next post, however long it is quiet.
func WebhookRules() []Rule {
	return []Rule{
		{Name: "Script reports failure", Type: TypeThreshold, Selector: Selector{Node: "*", Key: "webhook/*/failing"},
			Raise: "[VALUE] == 1", Clear: "[VALUE] == 0", Severity: SevWarning, StaleAfter: "87600h", Enabled: true},
		{Name: "Script silent", Type: TypeThreshold, Selector: Selector{Node: "*", Key: "webhook/*/silent"},
			Raise: "[VALUE] == 1", Clear: "[VALUE] == 0", Severity: SevWarning, StaleAfter: "87600h", Enabled: false},
	}
}

// webhookMessage is the message a webhook item carries, empty for any other
// item and for a webhook item without one.
func webhookMessage(it state.Item) string {
	if !strings.HasPrefix(it.Key, "webhook/") || len(it.Attributes) == 0 {
		return ""
	}
	var a struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(it.Attributes, &a) != nil {
		return ""
	}
	return strings.TrimSpace(a.Message)
}

// webhookTitle is "<node> <item name>: <message>". ok is false for an item
// outside webhook/ and for one without a message.
func webhookTitle(n state.Node, it state.Item) (string, bool) {
	msg := webhookMessage(it)
	if msg == "" {
		return "", false
	}
	name := it.Name
	if name == "" {
		name = it.Key
	}
	host := n.Name
	if host == "" {
		host = n.ID
	}
	if !strings.HasPrefix(strings.ToLower(name), strings.ToLower(host)) {
		name = host + " " + name
	}
	return name + ": " + msg, true
}

func messageSuffix(msg string) string {
	if msg == "" {
		return ""
	}
	return " - " + msg
}

func isWebhookKey(key string) bool { return strings.HasPrefix(key, "webhook/") }

// sameAsLast reports whether msg is the message the issue already shows. For
// a raised event read at Load the text is compared by its " - "+msg ending,
// so a " - " inside the rule's own text never needs parsing.
func (p *Issue) sameAsLast(msg string) bool {
	if p.lastMessage == msg {
		return true
	}
	return p.lastRaisedText != "" && strings.HasSuffix(p.lastRaisedText, " - "+msg)
}

// loadWebhookState rebuilds the repeat state of a webhook issue from its
// events: the latest raised or reported one is the text the issue shows.
func (e *Engine) loadWebhookState(p *Issue) {
	if !isWebhookKey(p.ItemKey) {
		return
	}
	full, ok, err := e.repo.Issue(p.ID)
	if err != nil {
		e.log.Error("load webhook issue events", "id", p.ID, "err", err)
		return
	}
	if !ok {
		return
	}
	for i := len(full.Events) - 1; i >= 0; i-- {
		ev := full.Events[i]
		switch ev.Kind {
		case EvReported:
			p.lastMessage, p.lastReportedAt = ev.Text, ev.At
			return
		case EvRaised:
			p.lastRaisedText, p.lastReportedAt = ev.Text, ev.At
			return
		}
	}
}

// reportLocked handles the message of an active webhook issue: a changed
// message becomes a reported event, at most once per ReportedEvery, the
// latest text waiting meanwhile. An empty message changes nothing.
func (e *Engine) reportLocked(p *Issue, now time.Time, msg string) bool {
	if msg == "" || !isWebhookKey(p.ItemKey) || (p.State != StateOpen && p.State != StateSnoozed) {
		return false
	}
	if p.sameAsLast(msg) {
		p.pendingMessage = ""
		return false
	}
	p.pendingMessage = msg
	return e.flushOneLocked(p, now)
}

// flushOneLocked adds the pending message once the limit has passed.
func (e *Engine) flushOneLocked(p *Issue, now time.Time) bool {
	if p.pendingMessage == "" || now.Sub(p.lastReportedAt) < ReportedEvery {
		return false
	}
	msg := p.pendingMessage
	p.pendingMessage = ""
	e.eventLocked(p, Event{At: now, Kind: EvReported, Who: "source", Text: msg})
	p.lastMessage, p.lastRaisedText, p.lastReportedAt = msg, "", now
	return true
}

// flushReportedLocked flushes pending messages of issues the pass did not
// reach with a fresh item. An issue that cleared is gone from active and its
// pending message with it.
func (e *Engine) flushReportedLocked(now time.Time) bool {
	changed := false
	for _, p := range e.active {
		if (p.State == StateOpen || p.State == StateSnoozed) && !p.clearing && e.flushOneLocked(p, now) {
			changed = true
		}
	}
	return changed
}
