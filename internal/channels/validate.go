package channels

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/giovi321/panopticon/internal/brokerref"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/engine"
)

// FieldError is an error about one field of a channel, named as a dotted path
// relative to the channel row (id, type, events[1], settings.chat_id). Its
// text starts with the path.
type FieldError struct {
	Field string
	Err   error
}

func (e *FieldError) Error() string { return e.Field + ": " + e.Err.Error() }
func (e *FieldError) Unwrap() error { return e.Err }

// FieldName is the field path of the error.
func (e *FieldError) FieldName() string { return e.Field }

// FieldOf returns the field path of the first FieldError in err's chain.
func FieldOf(err error) (string, bool) {
	var fe *FieldError
	if errors.As(err, &fe) {
		return fe.Field, true
	}
	return "", false
}

// EventKind is an event name a channel's events list may hold.
type EventKind struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

// EventKinds are the names a channel's events list accepts: "all", the kinds
// a rule can route, and the two kinds only the vault and MQTT channels get.
func EventKinds() []EventKind {
	labels := map[string]string{
		engine.EvRaised:          "Raised",
		engine.EvWorse:           "Got worse",
		engine.EvBetter:          "Got better",
		engine.EvReminder:        "Reminder",
		engine.EvDecision:        "Decision",
		engine.EvRecovered:       "Recovered",
		engine.EvClosed:          "Closed",
		engine.EvComment:         "Comment",
		engine.EvFolded:          "Folded into another issue",
		engine.EvUnfolded:        "Unfolded",
		engine.EvTriageRequested: "Triage requested",
		engine.EvTriageStarted:   "Triage started",
		engine.EvAgentNote:       "Agent note",
		engine.EvTriageFailed:    "Triage failed",
		engine.EvNoted:           "Note number given",
		engine.EvRuleChanged:     "Limits changed",
		engine.EvReported:        "Script report changed",
		engine.EvGateHold:        "Held by gate",
	}
	out := []EventKind{{Name: "all", Label: "Every event"}}
	for _, k := range append(slices.Clone(engine.RouteKinds), engine.EvNoted, engine.EvRuleChanged, engine.EvReported, engine.EvGateHold) {
		l := labels[k]
		if l == "" {
			l = k
		}
		out = append(out, EventKind{Name: k, Label: l})
	}
	return out
}

// KnownEvent reports whether name is accepted in a channel's events list.
func KnownEvent(name string) bool {
	for _, k := range EventKinds() {
		if k.Name == name {
			return true
		}
	}
	return false
}

// ValidateRow checks a saved channel row before anything resolves its
// secrets: the id, the type, the events, and the settings the type needs. It
// checks that a secret reference is named, not that it has a value. Every
// error is a *FieldError. The broker is checked against the MQTT broker
// integrations when they are loaded.
func ValidateRow(c config.Channel) error {
	if !config.ValidChannelID(c.ID) {
		return &FieldError{Field: "id", Err: errors.New("lowercase letters, digits, - and _, up to 64, starting with a letter or digit")}
	}
	if !slices.Contains(config.ChannelTypes, c.Type) {
		return &FieldError{Field: "type", Err: fmt.Errorf("%q: must be one of %s", c.Type, strings.Join(config.ChannelTypes, ", "))}
	}
	for i, e := range c.Events {
		if !KnownEvent(e) {
			return &FieldError{Field: fmt.Sprintf("events[%d]", i), Err: fmt.Errorf("unknown event %q", e)}
		}
	}
	on := c.On()
	ref := func(key string) error {
		v, err := str(c.Settings, key)
		if err != nil {
			return err
		}
		if on && strings.TrimSpace(v) == "" {
			return &FieldError{Field: "settings." + key, Err: errors.New("is required: name the secret")}
		}
		return nil
	}
	switch c.Type {
	case "telegram":
		chat, err := str(c.Settings, "chat_id")
		if err != nil {
			return err
		}
		if on && strings.TrimSpace(chat) == "" {
			return &FieldError{Field: "settings.chat_id", Err: errors.New("is required for a telegram channel")}
		}
		if _, err := num(c.Settings, "message_thread_id"); err != nil {
			return err
		}
		if _, err := str(c.Settings, "api_url"); err != nil {
			return err
		}
		return ref("token_env")
	case "webhook":
		u, err := str(c.Settings, "url")
		if err != nil {
			return err
		}
		if pu, err := url.Parse(u); on && (err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "") {
			return &FieldError{Field: "settings.url", Err: errors.New("must be an http or https URL")}
		}
		return ref("secret_env")
	case "mqtt":
		prefix, err := str(c.Settings, "prefix")
		if err != nil {
			return err
		}
		if strings.ContainsAny(prefix, "+#\x00") {
			return &FieldError{Field: "settings.prefix", Err: errors.New("must not contain the MQTT wildcards + or #")}
		}
		broker, err := str(c.Settings, "broker")
		if err != nil {
			return err
		}
		if err := brokerref.Check(broker); err != nil {
			return &FieldError{Field: "settings.broker", Err: err}
		}
	}
	return nil
}
