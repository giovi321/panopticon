package config

import (
	"fmt"
	"net/url"
	"time"
)

// History configures the sources of "test against last 7 days": Home
// Assistant's recorder first, Panopticon's own rolling history as the
// fallback.
type History struct {
	// Retention is how long the own history keeps item values. Default
	// 168h (7 days); "0s" switches the own history off.
	Retention *Duration `yaml:"retention"`
	// SampleEvery is the longest gap between two rows of an item whose
	// value does not change. Default 5m.
	SampleEvery Duration `yaml:"sample_every"`
	// Sources is the order the sources are asked in; per item the first
	// one that is reachable and covers it wins. Names: home_assistant,
	// openobserve, own. A listed source that is not configured (no url, or
	// own with retention 0s) is skipped. Default [home_assistant, own].
	Sources []string `yaml:"sources"`
	// HomeAssistant is the recorder source; on when its url is set.
	HomeAssistant HomeAssistantHistory `yaml:"home_assistant"`
	// OpenObserve is the metrics source; on when its url is set.
	OpenObserve OpenObserveHistory `yaml:"openobserve"`
}

// OpenObserveHistory reads OpenObserve's PromQL query_range endpoint with
// basic auth: user and password_env, or token_env holding the value after
// "Basic " that OpenObserve shows for a user.
type OpenObserveHistory struct {
	URL         string   `yaml:"url"`
	Org         string   `yaml:"org"`
	Stream      string   `yaml:"stream"`
	User        string   `yaml:"user"`
	PasswordEnv string   `yaml:"password_env"`
	Password    string   `yaml:"-"`
	TokenEnv    string   `yaml:"token_env"`
	Token       string   `yaml:"-"`
	Step        Duration `yaml:"step"`
	Timeout     Duration `yaml:"timeout"`
	// Map turns item keys into PromQL. An item whose key matches no entry
	// is not covered by OpenObserve.
	Map []OpenObserveMap `yaml:"map"`
}

// OpenObserveMap is one key pattern and its query. In the query {node} is
// the node id, {key} the item key, {match} what the first * of the key
// matched and {stream} the configured stream.
type OpenObserveMap struct {
	Key   string `yaml:"key"`
	Query string `yaml:"query"`
}

// HomeAssistantHistory reads Home Assistant's recorder with a long-lived
// access token. The token is read from the variable TokenEnv names.
type HomeAssistantHistory struct {
	URL             string   `yaml:"url"`
	TokenEnv        string   `yaml:"token_env"`
	Token           string   `yaml:"-"`
	Timeout         Duration `yaml:"timeout"`
	RegistryRefresh Duration `yaml:"registry_refresh"`
}

func (h *History) applyDefaults() {
	if h.Retention == nil {
		h.Retention = &Duration{7 * 24 * time.Hour}
	}
	if h.SampleEvery.Duration == 0 {
		h.SampleEvery.Duration = 5 * time.Minute
	}
	if h.HomeAssistant.TokenEnv == "" {
		h.HomeAssistant.TokenEnv = "PANOPTICON_HA_TOKEN"
	}
	if h.HomeAssistant.Timeout.Duration == 0 {
		h.HomeAssistant.Timeout.Duration = 10 * time.Second
	}
	if h.HomeAssistant.RegistryRefresh.Duration == 0 {
		h.HomeAssistant.RegistryRefresh.Duration = 10 * time.Minute
	}
	if h.Sources == nil {
		h.Sources = []string{"home_assistant", "own"}
	}
	o := &h.OpenObserve
	if o.Org == "" {
		o.Org = "default"
	}
	if o.Step.Duration == 0 {
		o.Step.Duration = time.Minute
	}
	if o.Timeout.Duration == 0 {
		o.Timeout.Duration = 15 * time.Second
	}
}

func (h *History) resolve(getenv func(string) string) error {
	if h.Retention.Duration < 0 {
		return fmt.Errorf("history.retention: must not be negative")
	}
	if h.Retention.Duration > 0 && h.Retention.Duration < time.Hour {
		return fmt.Errorf("history.retention: at least 1h, or 0s to switch the own history off")
	}
	if h.SampleEvery.Duration < 10*time.Second {
		return fmt.Errorf("history.sample_every: at least 10s")
	}
	seen := map[string]bool{}
	for _, n := range h.Sources {
		switch n {
		case "home_assistant", "openobserve", "own":
		default:
			return fmt.Errorf("history.sources: %q is not a source; use home_assistant, openobserve or own", n)
		}
		if seen[n] {
			return fmt.Errorf("history.sources: %q appears twice", n)
		}
		seen[n] = true
	}
	if err := h.OpenObserve.resolve(getenv); err != nil {
		return err
	}
	ha := &h.HomeAssistant
	if ha.URL == "" {
		return nil
	}
	u, err := url.Parse(ha.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("history.home_assistant.url %q: want http(s)://host:port", ha.URL)
	}
	if ha.Timeout.Duration < time.Second {
		return fmt.Errorf("history.home_assistant.timeout: at least 1s")
	}
	if ha.RegistryRefresh.Duration < time.Minute {
		return fmt.Errorf("history.home_assistant.registry_refresh: at least 1m")
	}
	ha.Token = getenv(ha.TokenEnv)
	if ha.Token == "" {
		return fmt.Errorf("history.home_assistant: environment variable %s is empty", ha.TokenEnv)
	}
	return nil
}

func (o *OpenObserveHistory) resolve(getenv func(string) string) error {
	if o.URL == "" {
		return nil
	}
	u, err := url.Parse(o.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("history.openobserve.url %q: want http(s)://host:port", o.URL)
	}
	if o.Step.Duration < time.Second {
		return fmt.Errorf("history.openobserve.step: at least 1s")
	}
	if o.Timeout.Duration < time.Second {
		return fmt.Errorf("history.openobserve.timeout: at least 1s")
	}
	switch {
	case o.TokenEnv != "" && (o.User != "" || o.PasswordEnv != ""):
		return fmt.Errorf("history.openobserve: set token_env, or user and password_env, not both")
	case o.TokenEnv != "":
		if o.Token = getenv(o.TokenEnv); o.Token == "" {
			return fmt.Errorf("history.openobserve: environment variable %s is empty", o.TokenEnv)
		}
	case o.User != "" && o.PasswordEnv != "":
		if o.Password = getenv(o.PasswordEnv); o.Password == "" {
			return fmt.Errorf("history.openobserve: environment variable %s is empty", o.PasswordEnv)
		}
	default:
		return fmt.Errorf("history.openobserve: set token_env, or user and password_env")
	}
	if len(o.Map) == 0 {
		return fmt.Errorf("history.openobserve.map: map at least one item key to a query, or OpenObserve covers nothing")
	}
	for i, m := range o.Map {
		if m.Key == "" || m.Query == "" {
			return fmt.Errorf("history.openobserve.map[%d]: key and query are required", i)
		}
	}
	return nil
}
