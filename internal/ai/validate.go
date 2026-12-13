package ai

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

var efforts = []string{"low", "medium", "high", "xhigh", "max"}

// Validate checks one target. The shape is always checked (id, type, the
// section of the type and no other, numbers not negative). What a target
// needs to run is checked when it is enabled: a paid API target needs a daily
// cap above 0 and either prices or a provider that reports cost.
func Validate(t TargetConfig) error {
	l := "target " + t.ID
	if t.ID == "" {
		return errors.New("target: id is required")
	}
	if !slices.Contains(Types, t.Type) {
		return fmt.Errorf("%s: type %q must be one of %s", l, t.Type, strings.Join(Types, ", "))
	}
	if t.Timeout < 0 {
		return fmt.Errorf("%s: timeout must not be negative", l)
	}
	if t.DailyCapUSD < 0 {
		return fmt.Errorf("%s: daily_cap_usd must not be negative", l)
	}
	if err := checkSections(t, l); err != nil {
		return err
	}
	if a := t.API; a != nil {
		if a.TokensPerRun < 0 || a.InUSDPerMTok < 0 || a.OutUSDPerMTok < 0 {
			return fmt.Errorf("%s: tokens_per_run and prices must not be negative", l)
		}
		if !slices.Contains([]string{"", "off", "read", "read-write"}, a.Tools) {
			return fmt.Errorf("%s: tools %q must be off, read or read-write", l, a.Tools)
		}
		if a.Effort != "" && !slices.Contains(efforts, a.Effort) {
			return fmt.Errorf("%s: effort %q must be one of %s", l, a.Effort, strings.Join(efforts, ", "))
		}
	}
	if s := t.SSH; s != nil && (s.Port < 0 || s.Port > 65535) {
		return fmt.Errorf("%s: port must be 0 (the default, 22) or 1 to 65535", l)
	}
	if a := t.API; a != nil && a.Endpoint != "" {
		if u, err := url.Parse(a.Endpoint); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("%s: endpoint must be an http or https URL with a host", l)
		}
	}
	if !t.Enabled {
		return nil
	}
	switch t.Type {
	case TypeSSHAgent:
		return validateSSH(t, l)
	case TypeWebhook:
		return validateWebhook(t, l)
	case TypeMQTT:
		return nil
	}
	return validateAPI(t, l)
}

// checkSections refuses a target that carries the section of another type.
func checkSections(t TargetConfig, l string) error {
	api := t.Type != TypeSSHAgent && t.Type != TypeWebhook && t.Type != TypeMQTT
	for _, c := range []struct {
		name string
		set  bool
		ok   bool
	}{
		{"ssh", t.SSH != nil, t.Type == TypeSSHAgent},
		{"api", t.API != nil, api},
		{"webhook", t.Webhook != nil, t.Type == TypeWebhook},
		{"mqtt", t.MQTT != nil, t.Type == TypeMQTT},
	} {
		if c.set && !c.ok {
			return fmt.Errorf("%s: a %s target has no %s section", l, t.Type, c.name)
		}
	}
	return nil
}

func validateSSH(t TargetConfig, l string) error {
	s := t.SSH
	if s == nil || s.Host == "" || s.KeyRef == "" {
		return fmt.Errorf("%s: host and key are required", l)
	}
	if s.KnownHostsRef == "" && s.PinnedHostKey == "" {
		return fmt.Errorf("%s: a pinned host key or a known_hosts reference is required", l)
	}
	if HasControl(s.Command) {
		return fmt.Errorf("%s: command must not contain control characters or line breaks", l)
	}
	return nil
}

func validateWebhook(t TargetConfig, l string) error {
	w := t.Webhook
	if w == nil {
		return fmt.Errorf("%s: url is required", l)
	}
	u, err := url.Parse(w.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%s: url must be an http or https URL", l)
	}
	if w.SecretRef == "" {
		return fmt.Errorf("%s: a signing secret is required for the HMAC signature", l)
	}
	return nil
}

// CapEnforceable says whether the cost of a run is known, so the daily cap
// can stop it. An ssh-agent target whose runner reports no cost, an ollama or
// unpriced openai-compatible endpoint, a webhook and an MQTT target are
// unmetered: they are allowed without a cap, count runs only, and the page
// says the cap cannot be enforced.
func CapEnforceable(t TargetConfig) bool {
	switch t.Type {
	case TypeAnthropic, TypeOpenAI, TypeOpenRouter:
		return true
	case TypeOpenAICompatible:
		return paid(t)
	}
	return false
}

// reportsCost says whether the provider returns the cost of a call.
func reportsCost(typ string) bool { return typ == TypeOpenRouter }

// paid says whether a target of this type spends money. A custom endpoint
// costs money only when prices are set for it.
func paid(t TargetConfig) bool {
	switch t.Type {
	case TypeAnthropic, TypeOpenAI, TypeOpenRouter:
		return true
	case TypeOpenAICompatible:
		return t.API != nil && (t.API.InUSDPerMTok > 0 || t.API.OutUSDPerMTok > 0)
	}
	return false
}

func validateAPI(t TargetConfig, l string) error {
	a := t.API
	if a == nil {
		return fmt.Errorf("%s: model is required", l)
	}
	if a.Model == "" {
		return fmt.Errorf("%s: model is required", l)
	}
	if (t.Type == TypeOllama || t.Type == TypeOpenAICompatible) && a.Endpoint == "" {
		return fmt.Errorf("%s: endpoint is required for %s", l, t.Type)
	}
	if t.Type != TypeOllama && t.Type != TypeOpenAICompatible && a.KeyRef == "" {
		return fmt.Errorf("%s: an API key is required", l)
	}
	if paid(t) {
		if t.DailyCapUSD <= 0 {
			return fmt.Errorf("%s: a paid target needs daily_cap_usd above 0", l)
		}
		if a.TokensPerRun <= 0 {
			return fmt.Errorf("%s: a paid target with a cap needs tokens_per_run above 0, so a run can be bounded and reserved against the cap", l)
		}
		in, out := a.InUSDPerMTok, a.OutUSDPerMTok
		if in <= 0 && out <= 0 {
			if di, do, ok := DefaultPrices(t.Type, a.Model); ok {
				in, out = di, do
			}
		}
		if !reportsCost(t.Type) && (in <= 0 || out <= 0) {
			return fmt.Errorf("%s: the provider does not report cost, so in_usd_per_mtok and out_usd_per_mtok are required", l)
		}
	}
	return nil
}
