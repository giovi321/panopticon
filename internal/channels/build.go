package channels

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"

	"github.com/giovi321/panopticon/internal/config"
)

func str(settings map[string]any, key string) (string, error) {
	v, ok := settings[key]
	if !ok || v == nil {
		return "", nil
	}
	switch x := v.(type) {
	case string:
		return x, nil
	case int:
		return strconv.Itoa(x), nil
	case int64:
		return strconv.FormatInt(x, 10), nil
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), nil
	}
	return "", &FieldError{Field: "settings." + key, Err: errors.New("is not a string")}
}

func num(settings map[string]any, key string) (int64, error) {
	s, err := str(settings, key)
	if err != nil || s == "" {
		return 0, err
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, &FieldError{Field: "settings." + key, Err: errors.New("is not a whole number")}
	}
	return n, nil
}

// Publishers gives the publisher of an MQTT broker by integration id; the
// empty id is the default broker. A nil Publishers means there is no broker.
type Publishers func(broker string) Publisher

// Fixed is a Publishers that gives pub for every id; nil gives none.
func Fixed(pub Publisher) Publishers {
	if pub == nil {
		return nil
	}
	return func(string) Publisher { return pub }
}

// Build turns a configured channel into a Spec. pubs gives the MQTT
// connection of a broker (nil without any); vault is the vault issue-note
// channel.
func Build(c config.Channel, pubs Publishers, vault Channel) (Spec, error) {
	s := Spec{ID: c.ID, Type: c.Type, Enabled: c.On(), Events: c.Events, Settings: c.Public()}
	fail := func(err error) (Spec, error) { return Spec{}, fmt.Errorf("channel %s: %w", c.ID, err) }
	switch c.Type {
	case "telegram":
		chat, err := str(c.Settings, "chat_id")
		if err != nil {
			return fail(err)
		}
		thread, err := num(c.Settings, "message_thread_id")
		if err != nil {
			return fail(err)
		}
		api, err := str(c.Settings, "api_url")
		if err != nil {
			return fail(err)
		}
		if s.Enabled && (chat == "" || c.Secrets["token"] == "") {
			if chat == "" {
				return fail(&FieldError{Field: "settings.chat_id", Err: errors.New("is required for a telegram channel")})
			}
			return fail(&FieldError{Field: "settings.token_env", Err: errors.New("is required for a telegram channel: name the bot token")})
		}
		s.Pages = true
		s.Channel = &Telegram{APIURL: api, Token: c.Secrets["token"], ChatID: chat, ThreadID: thread}
	case "webhook":
		u, err := str(c.Settings, "url")
		if err != nil {
			return fail(err)
		}
		if pu, err := url.Parse(u); s.Enabled && (err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "") {
			return fail(&FieldError{Field: "settings.url", Err: errors.New("must be an http or https URL")})
		}
		if s.Enabled && c.Secrets["secret"] == "" {
			return fail(&FieldError{Field: "settings.secret_env", Err: errors.New("is required for a webhook channel: the HMAC signature needs a secret")})
		}
		s.Channel = &Webhook{URL: u, Secret: c.Secrets["secret"]}
	case "mqtt":
		prefix, err := str(c.Settings, "prefix")
		if err != nil {
			return fail(err)
		}
		if prefix == "" {
			prefix = "homelab"
			s.Settings["prefix"] = prefix
		}
		broker, err := str(c.Settings, "broker")
		if err != nil {
			return fail(err)
		}
		if s.Enabled && pubs == nil {
			return fail(&FieldError{Field: "settings.broker", Err: errors.New("an mqtt channel needs an MQTT broker: add one in Settings > Integrations")})
		}
		var pub Publisher
		if pubs != nil {
			pub = pubs(broker)
		}
		s.Channel = &MQTT{Prefix: prefix, Pub: pub}
	case "vault":
		if vault == nil {
			return fail(&FieldError{Field: "type", Err: errors.New("the vault channel is not set up")})
		}
		s.Channel = vault
	default:
		return fail(&FieldError{Field: "type", Err: fmt.Errorf("unknown type %q", c.Type)})
	}
	return s, nil
}

type noPublisher struct{}

func (noPublisher) Publish(string, []byte, bool) error { return nil }

type noChannel struct{}

func (noChannel) Send(context.Context, Delivery) error { return nil }

// Check runs the checks Build makes on a channel's settings, without
// building anything: the chat id and thread of a telegram channel, the URL of
// a webhook, the broker of an mqtt channel. broker says whether an MQTT
// broker is configured. The vault channel is not checked here (it depends on
// the vault being set up at the start).
func Check(c config.Channel, broker bool) error {
	var pubs Publishers
	if broker {
		pubs = Fixed(noPublisher{})
	}
	_, err := Build(c, pubs, noChannel{})
	return err
}
