package channels_test

import (
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/brokerref"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/config"
)

func TestValidateRowNamesTheField(t *testing.T) {
	brokerref.SetCheck(func(id string) bool { return id == "bus1" })
	t.Cleanup(func() { brokerref.SetCheck(nil) })
	off := false
	cases := []struct {
		name  string
		c     config.Channel
		field string
	}{
		{"bad id", config.Channel{ID: "Not Valid", Type: "mqtt"}, "id"},
		{"empty id", config.Channel{Type: "mqtt"}, "id"},
		{"bad type", config.Channel{ID: "a", Type: "fax"}, "type"},
		{"unknown event", config.Channel{ID: "a", Type: "mqtt", Events: []string{"raised", "exploded"}}, "events[1]"},
		{"telegram without chat", config.Channel{ID: "a", Type: "telegram", Settings: map[string]any{"token_env": "secret:x"}}, "settings.chat_id"},
		{"telegram bad thread", config.Channel{ID: "a", Type: "telegram", Settings: map[string]any{"chat_id": "1", "message_thread_id": "abc", "token_env": "secret:x"}}, "settings.message_thread_id"},
		{"telegram without token reference", config.Channel{ID: "a", Type: "telegram", Settings: map[string]any{"chat_id": "1"}}, "settings.token_env"},
		{"telegram chat not a string", config.Channel{ID: "a", Type: "telegram", Settings: map[string]any{"chat_id": []any{1}, "token_env": "secret:x"}}, "settings.chat_id"},
		{"webhook without url", config.Channel{ID: "a", Type: "webhook", Settings: map[string]any{"secret_env": "secret:x"}}, "settings.url"},
		{"webhook ftp url", config.Channel{ID: "a", Type: "webhook", Settings: map[string]any{"url": "ftp://host1.example.net/in", "secret_env": "secret:x"}}, "settings.url"},
		{"webhook without secret reference", config.Channel{ID: "a", Type: "webhook", Settings: map[string]any{"url": "https://host1.example.net/in"}}, "settings.secret_env"},
		{"mqtt bad prefix", config.Channel{ID: "a", Type: "mqtt", Settings: map[string]any{"prefix": "home/#"}}, "settings.prefix"},
		{"mqtt unknown broker", config.Channel{ID: "a", Type: "mqtt", Settings: map[string]any{"broker": "nope"}}, "settings.broker"},
	}
	for _, c := range cases {
		err := channels.ValidateRow(c.c)
		if err == nil {
			t.Errorf("%s: accepted", c.name)
			continue
		}
		f, ok := channels.FieldOf(err)
		if !ok || f != c.field || !strings.HasPrefix(err.Error(), c.field+": ") {
			t.Errorf("%s: field %q (%v), want %q", c.name, f, err, c.field)
		}
	}
	ok := []config.Channel{
		{ID: "a", Type: "mqtt"},
		{ID: "a", Type: "mqtt", Events: []string{"all"}, Settings: map[string]any{"broker": "bus1", "prefix": "site1"}},
		{ID: "v", Type: "vault"},
		{ID: "tg", Type: "telegram", Events: []string{"raised", "worse", "rule_changed"}, Settings: map[string]any{"chat_id": "-100", "message_thread_id": 7, "token_env": "secret:list:channels/tg/settings.token_env"}},
		{ID: "wh", Type: "webhook", Settings: map[string]any{"url": "https://host1.example.net/in", "secret_env": "env:PANOPTICON_INT_HOOK"}},
		// A channel that is off needs nothing to be filled in yet.
		{ID: "tg", Type: "telegram", Enabled: &off},
		{ID: "wh", Type: "webhook", Enabled: &off},
	}
	for _, c := range ok {
		if err := channels.ValidateRow(c); err != nil {
			t.Errorf("%s %s: %v", c.Type, c.ID, err)
		}
	}
}

func TestBuildErrorsNameTheField(t *testing.T) {
	_, err := channels.Build(config.Channel{ID: "tg", Type: "telegram", Settings: map[string]any{"chat_id": "1"}}, nil, nil)
	if f, ok := channels.FieldOf(err); !ok || f != "settings.token_env" || !strings.Contains(err.Error(), "channel tg: settings.token_env: ") {
		t.Errorf("%v (%q)", err, f)
	}
	_, err = channels.Build(config.Channel{ID: "bus", Type: "mqtt"}, nil, nil)
	if f, ok := channels.FieldOf(err); !ok || f != "settings.broker" || !strings.Contains(err.Error(), "MQTT broker") {
		t.Errorf("%v (%q)", err, f)
	}
}

func TestEventKinds(t *testing.T) {
	kinds := channels.EventKinds()
	if kinds[0].Name != "all" || kinds[0].Label != "Every event" {
		t.Errorf("first = %+v", kinds[0])
	}
	seen := map[string]bool{}
	for _, k := range kinds {
		if k.Label == "" || seen[k.Name] {
			t.Errorf("bad kind %+v", k)
		}
		seen[k.Name] = true
	}
	for _, want := range []string{"raised", "worse", "recovered", "closed", "decision", "rule_changed", "noted"} {
		if !seen[want] || !channels.KnownEvent(want) {
			t.Errorf("no %s", want)
		}
	}
	if channels.KnownEvent("hold") || channels.KnownEvent("") {
		t.Error("hold or empty accepted")
	}
}
