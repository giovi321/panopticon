package ai

import (
	"net/url"
	"strings"
)

// ProviderHost is the host name of a provider's own API, which a target of
// that type reaches when it sets no endpoint. It is what Settings proposes
// for network.allow; the entry is added only when the user confirms it. The
// types without a fixed provider return "".
func ProviderHost(typ string) string {
	switch typ {
	case TypeAnthropic:
		return "api.anthropic.com"
	case TypeOpenAI:
		return "api.openai.com"
	case TypeOpenRouter:
		return "openrouter.ai"
	}
	return ""
}

// defaultEndpoint is the base URL a target of the type uses without an
// endpoint of its own.
func defaultEndpoint(typ string) string {
	switch typ {
	case TypeAnthropic:
		return "https://api.anthropic.com"
	case TypeOpenAI:
		return "https://api.openai.com/v1"
	case TypeOpenRouter:
		return "https://openrouter.ai/api/v1"
	}
	return ""
}

type price struct{ in, out float64 }

// knownPrices holds list prices in USD per million tokens, keyed by type and
// model. An entry is added only from the provider's published price list and
// carries the date it was read. A model that is not listed has no default
// price: the target's own prices are used, and a paid target without them
// cannot be enabled. A target that sets neither price uses the default, in
// Validate and in the cost of a run.
var knownPrices = map[string]price{
	// The default of the former triage.claudeapi block (input 4, output 20);
	// no date was recorded for it, so check it against the provider's list
	// before relying on it.
	TypeAnthropic + "/claude-opus-5-5": {4, 20},
}

// DefaultPrices returns the default prices in USD per million tokens of a
// model, if one is known.
func DefaultPrices(typ, model string) (in, out float64, ok bool) {
	p, ok := knownPrices[typ+"/"+strings.TrimSpace(model)]
	return p.in, p.out, ok
}

// prices are the prices a target counts with: its own when set, else the
// defaults.
func (c APIConfig) prices(typ string) (in, out float64, ok bool) {
	if c.InUSDPerMTok > 0 || c.OutUSDPerMTok > 0 {
		return c.InUSDPerMTok, c.OutUSDPerMTok, true
	}
	return DefaultPrices(typ, c.Model)
}

// EndpointOrigin is where the requests of an API target go: scheme and host
// of its endpoint, or of the provider's own API when it sets none. A stored
// key may only follow a target whose origin does not change.
func EndpointOrigin(typ, endpoint string) string {
	if strings.TrimSpace(endpoint) == "" {
		if h := ProviderHost(typ); h != "" {
			return "https://" + h
		}
		return ""
	}
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || u.Host == "" {
		return strings.ToLower(strings.TrimSpace(endpoint))
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
}

// RedactEndpoint is an endpoint without credentials, fragment or query, for
// records that must not carry a key a URL holds.
func RedactEndpoint(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return Redact(endpoint, nil, endpoint)
	}
	u.User, u.Fragment = nil, ""
	if u.RawQuery != "" {
		u.RawQuery = "..."
	}
	return u.String()
}
