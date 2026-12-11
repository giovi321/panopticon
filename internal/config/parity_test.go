package config

import (
	"strings"
	"testing"
	"time"
)

func TestParitySettings(t *testing.T) {
	base := `
auth: {mode: none}
channels:
  - {id: telegram, type: telegram, enabled: false, settings: {chat_id: "1", token_env: TG}}
  - {id: hook, type: webhook, enabled: false, settings: {url: "https://x", secret_env: S}}
  - {id: mqtt, type: mqtt, enabled: false}
`
	c, err := load(t, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.BootGrace.Duration != 300*time.Second || c.Maintenance.SwitchFor.Duration != 2*time.Hour ||
		c.Digest.Timezone != "Europe/Zurich" || len(c.Maintenance.PagingChannels) != 0 {
		t.Fatalf("defaults %+v %+v %+v", c.BootGrace, c.Maintenance, c.Digest)
	}
	c, err = load(t, base+`
boot_grace: 0s
maintenance: {paging_channels: [telegram, hook], switch_for: 30m}
digest: {timezone: UTC}
`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.BootGrace.Duration != 0 || c.Maintenance.SwitchFor.Duration != 30*time.Minute || c.Digest.Timezone != "UTC" ||
		strings.Join(c.Maintenance.PagingChannels, ",") != "telegram,hook" {
		t.Fatalf("%+v %+v %+v", c.BootGrace, c.Maintenance, c.Digest)
	}
	for body, want := range map[string]string{
		"maintenance: {paging_channels: [mqtt]}":       "only telegram and webhook",
		"maintenance: {paging_channels: [nope]}":       "no channel",
		"maintenance: {paging_channels: [hook, hook]}": "twice",
		"digest: {timezone: Mars/Base}":                "digest.timezone",
		"boot_grace: -1s":                              "boot_grace",
		"maintenance: {switch_for: 10s}":               "switch_for",
	} {
		if _, err := load(t, base+body+"\n", nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", body, err)
		}
	}
}
