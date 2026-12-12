package channels

import (
	"context"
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
	return "", fmt.Errorf("settings.%s: not a string", key)
}

func num(settings map[string]any, key string) (int64, error) {
	s, err := str(settings, key)
	if err != nil || s == "" {
		return 0, err
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("settings.%s: not a whole number", key)
	}
	return n, nil
}

// Build turns a configured channel into a Spec. pub is the MQTT connection
// (nil without a broker); vault is the vault issue-note channel.
func Build(c config.Channel, pub Publisher, vault Channel) (Spec, error) {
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
			return fail(fmt.Errorf("telegram needs settings.chat_id and settings.token_env"))
		}
		s.Pages = true
		s.Channel = &Telegram{APIURL: api, Token: c.Secrets["token"], ChatID: chat, ThreadID: thread}
	case "webhook":
		u, err := str(c.Settings, "url")
		if err != nil {
			return fail(err)
		}
		if pu, err := url.Parse(u); s.Enabled && (err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "") {
			return fail(fmt.Errorf("webhook needs settings.url, an http or https URL"))
		}
		if s.Enabled && c.Secrets["secret"] == "" {
			return fail(fmt.Errorf("webhook needs settings.secret_env for the HMAC signature"))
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
		if s.Enabled && pub == nil {
			return fail(fmt.Errorf("mqtt needs mqtt.broker"))
		}
		s.Channel = &MQTT{Prefix: prefix, Pub: pub}
	case "vault":
		if vault == nil {
			return fail(fmt.Errorf("vault channel is not set up"))
		}
		s.Channel = vault
	default:
		return fail(fmt.Errorf("unknown type %q", c.Type))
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
	var pub Publisher
	if broker {
		pub = noPublisher{}
	}
	_, err := Build(c, pub, noChannel{})
	return err
}
