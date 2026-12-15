package config

import (
	"strings"
	"testing"
	"time"
)

func TestHistoryDefaultsAndSources(t *testing.T) {
	c, err := load(t, "auth: {mode: none}\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	h := c.History
	if h.Retention.Duration != 168*time.Hour || h.SampleEvery.Duration != 5*time.Minute ||
		strings.Join(h.Sources, ",") != "home_assistant,own" || h.HomeAssistant.TokenEnv != "PANOPTICON_HA_TOKEN" ||
		h.OpenObserve.Org != "default" || h.OpenObserve.Step.Duration != time.Minute {
		t.Fatalf("defaults %+v", h)
	}

	body := `auth: {mode: none}
history:
  retention: 0s
  sources: [openobserve, home_assistant]
  home_assistant: {url: "http://203.0.113.20:8123"}
  openobserve:
    url: http://o2:5080
    org: homelab
    user: panopticon
    password_env: O2_PW
    map:
      - {key: "fs_usage/*", query: "up{instance=\"{node}\"}"}
`
	c, err = load(t, body, map[string]string{"PANOPTICON_HA_TOKEN": "t", "O2_PW": "p"})
	if err != nil {
		t.Fatal(err)
	}
	if c.History.Retention.Duration != 0 || c.History.HomeAssistant.Token != "t" || c.History.OpenObserve.Password != "p" ||
		c.History.Sources[0] != "openobserve" {
		t.Fatalf("loaded %+v", c.History)
	}
	for _, bad := range []struct{ body, want string }{
		{"history: {sources: [Influx]}", "not a source"},
		{"history: {sources: [\"ha main\"]}", "not a source"},
		{"history: {sources: [own, own]}", "twice"},
		{"history: {sources: [ha-main, ha-main]}", "twice"},
		{"history: {openobserve: {url: \"http://o2:5080\", user: u}}", "token_env, or user and password_env"},
		{"history: {retention: 10m}", "at least 1h"},
	} {
		_, err := load(t, "auth: {mode: none}\n"+bad.body+"\n", map[string]string{"O2_PW": "p"})
		if err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Errorf("%s: err %v, want %q", bad.body, err, bad.want)
		}
	}
	// Instance ids are sources; an empty token variable is no error (the
	// source moves into an integration without it).
	c, err = load(t, "auth: {mode: none}\nhistory: {sources: [ha-main, o2_metrics, own], home_assistant: {url: \"http://ha:8123\"}}\n", nil)
	if err != nil || strings.Join(c.History.Sources, ",") != "ha-main,o2_metrics,own" || c.History.HomeAssistant.Token != "" {
		t.Fatalf("instance ids: %v %+v", err, c.History)
	}
	_, err = load(t, "auth: {mode: none}\nhistory: {openobserve: {url: \"http://o2:5080\", token_env: T}}\n", map[string]string{"T": "tok"})
	if err == nil || !strings.Contains(err.Error(), "map") {
		t.Errorf("openobserve without a map: %v", err)
	}
}
