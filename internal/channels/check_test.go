package channels_test

import (
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/config"
)

// Check refuses what Build refuses, without building a channel.
func TestCheckRefusesWhatBuildRefuses(t *testing.T) {
	off := false
	cases := []struct {
		name   string
		c      config.Channel
		broker bool
		want   string
	}{
		{"telegram without chat", config.Channel{ID: "tg", Type: "telegram", Secrets: map[string]string{"token": "t"}}, true, "chat_id"},
		{"telegram bad thread", config.Channel{ID: "tg", Type: "telegram", Settings: map[string]any{"chat_id": "1", "message_thread_id": "abc"}, Secrets: map[string]string{"token": "t"}}, true, "message_thread_id"},
		{"webhook without url", config.Channel{ID: "wh", Type: "webhook", Secrets: map[string]string{"secret": "s"}}, true, "url"},
		{"mqtt without broker", config.Channel{ID: "bus", Type: "mqtt"}, false, "mqtt.broker"},
		{"unknown type", config.Channel{ID: "x", Type: "fax"}, true, "unknown type"},
	}
	for _, c := range cases {
		if err := channels.Check(c.c, c.broker); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	ok := []config.Channel{
		{ID: "bus", Type: "mqtt"},
		{ID: "v", Type: "vault"},
		{ID: "tg", Type: "telegram", Enabled: &off},
	}
	for _, c := range ok {
		if err := channels.Check(c, true); err != nil {
			t.Errorf("%s: %v", c.ID, err)
		}
	}
}
