package config

import (
	"strings"
	"testing"
	"time"
)

func TestChannels(t *testing.T) {
	body := `
auth: {mode: none}
public_url: https://panopticon.example
channels:
  - {id: telegram, type: telegram, enabled: false, settings: {chat_id: "-100", token_env: TG}}
  - {id: mqtt, type: mqtt, settings: {prefix: homelab}}
  - {id: hook, type: webhook, events: [raised], settings: {url: "https://x/in", secret_env: HOOK}}
  - {id: vault, type: vault}
vault:
  issues_dir: /vault/ops-notes/Issues
`
	c, err := load(t, body, map[string]string{"HOOK": "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Channels) != 4 || c.Channels[0].On() || !c.Channels[1].On() || c.PublicURL != "https://panopticon.example" {
		t.Fatalf("%+v", c.Notify)
	}
	if got := strings.Join(c.Channels[0].Events, ","); got != "raised,worse" {
		t.Errorf("telegram default events %s", got)
	}
	if got := strings.Join(c.Channels[1].Events, ","); got != "all" {
		t.Errorf("mqtt default events %s", got)
	}
	if c.Channels[2].Secrets["secret"] != "s3cret" || c.Channels[2].Public()["secret_env"] != nil || c.Channels[2].Public()["url"] != "https://x/in" {
		t.Errorf("webhook secrets %+v", c.Channels[2])
	}
	if c.Vault.PollEvery.Duration != time.Minute || c.Vault.Timezone != "Europe/Zurich" || c.Outbox.MaxAttempts != 20 ||
		c.Outbox.BackoffBase.Duration != 30*time.Second || c.Outbox.BackoffMax.Duration != 30*time.Minute {
		t.Errorf("defaults %+v %+v", c.Vault, c.Outbox)
	}

	for _, b := range []struct{ name, body, want string }{
		{"empty secret", "auth: {mode: none}\nchannels: [{id: hook, type: webhook, settings: {url: 'https://x', secret_env: NOPE}}]\n", "NOPE is empty"},
		{"bad type", "auth: {mode: none}\nchannels: [{id: x, type: email}]\n", "must be one of"},
		{"bad id", "auth: {mode: none}\nchannels: [{id: X Y, type: mqtt}]\n", "lowercase"},
		{"twice", "auth: {mode: none}\nchannels: [{id: m, type: mqtt}, {id: m, type: mqtt}]\n", "appears twice"},
		{"vault dir", "auth: {mode: none}\nchannels: [{id: v, type: vault}]\n", "issues_dir"},
		{"timezone", "auth: {mode: none}\nvault: {timezone: Mars/Base}\n", "vault.timezone"},
		{"public url", "auth: {mode: none}\npublic_url: panopticon.example\n", "public_url"},
	} {
		if _, err := load(t, b.body, nil); err == nil || !strings.Contains(err.Error(), b.want) {
			t.Errorf("%s: %v", b.name, err)
		}
	}
}

func TestExampleConfigLoads(t *testing.T) {
	env := map[string]string{"PANOPTICON_MQTT_PASSWORD": "pw", "PANOPTICON_SESSION_KEY": strings.Repeat("k", 32),
		"PANOPTICON_OIDC_SECRET": "s", "PANOPTICON_HASH_ALEX": "$2a$12$abc", "PANOPTICON_HA_TOKEN": "t"}
	c, err := Load("../../deploy/panopticon.example.yaml", func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, ch := range c.Channels {
		ids = append(ids, ch.ID+"="+map[bool]string{true: "on", false: "off"}[ch.On()])
	}
	if strings.Join(ids, ",") != "telegram=off,mqtt=on,vault=on" || c.Vault.IssuesDir != "/vault/ops-notes/Issues" {
		t.Fatalf("example channels %v, issues %s", ids, c.Vault.IssuesDir)
	}
}

func TestVaultGraceConfig(t *testing.T) {
	c, err := load(t, "auth: {mode: none}\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.Vault.Grace.Duration != 10*time.Minute {
		t.Errorf("default grace %v", c.Vault.Grace.Duration)
	}
	c, err = load(t, "auth: {mode: none}\nvault: {grace: 1m, note_link: 'obsidian://open?vault=Notes&file=Issues/{file}'}\n", nil)
	if err != nil || c.Vault.Grace.Duration != time.Minute || c.Vault.NoteLink == "" {
		t.Fatalf("1m: %v %+v", err, c.Vault)
	}
	if _, err = load(t, "auth: {mode: none}\nvault: {grace: 24h}\n", nil); err != nil {
		t.Errorf("24h: %v", err)
	}
	for _, b := range []struct{ body, want string }{
		{"vault: {grace: 30s}", "vault.grace: between 1m and 24h"},
		{"vault: {grace: 25h}", "vault.grace: between 1m and 24h"},
		{"vault: {note_link: x}", "vault.note_link must contain {file}"},
	} {
		if _, err := load(t, "auth: {mode: none}\n"+b.body+"\n", nil); err == nil || !strings.Contains(err.Error(), b.want) {
			t.Errorf("%s: err = %v", b.body, err)
		}
	}
}
