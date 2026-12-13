package config

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Notify configures the outputs: the channels, the vault issue notes and
// the delivery outbox. It sits inline in Config.
type Notify struct {
	// PublicURL is the address of the UI, for links in messages, for example
	// https://panopticon.<domain>.
	PublicURL string    `yaml:"public_url"`
	Channels  []Channel `yaml:"channels"`
	Vault     Vault     `yaml:"vault"`
	Outbox    Outbox    `yaml:"outbox"`
}

// Channel is one output. Settings are per type; a setting whose name ends in
// _env names an environment variable, read into Secrets under the name
// without _env (token_env: X gives Secrets["token"]).
type Channel struct {
	ID       string            `yaml:"id"`
	Type     string            `yaml:"type"`
	Enabled  *bool             `yaml:"enabled"`
	Events   []string          `yaml:"events"`
	Settings map[string]any    `yaml:"settings"`
	Secrets  map[string]string `yaml:"-"`
}

// On reports whether the channel is enabled; it is unless set false.
func (c Channel) On() bool { return c.Enabled == nil || *c.Enabled }

// Public returns the settings without the *_env entries.
func (c Channel) Public() map[string]any {
	out := map[string]any{}
	for k, v := range c.Settings {
		if !strings.HasSuffix(k, "_env") {
			out[k] = v
		}
	}
	return out
}

// Vault configures the issue notes in the vault copy (PLAN A7).
type Vault struct {
	// IssuesDir is ops-notes/Issues in the two-way vault copy.
	IssuesDir string `yaml:"issues_dir"`
	// PollEvery is how often the notes are read back. Default 60s.
	PollEvery Duration `yaml:"poll_every"`
	// Timezone for dates and times written in the notes and for "snooze
	// HH:MM". Default Europe/Berlin.
	Timezone string `yaml:"timezone"`
	// Grace is how long an issue must have been active before it gets a
	// note. Default 10m, from 1m to 24h.
	Grace Duration `yaml:"grace"`
	// NoteLink is a URL template for the link to an issue's note; {file}
	// is the note's file name without .md, percent-encoded. Empty hides
	// the link.
	NoteLink string `yaml:"note_link"`
}

// Outbox is the retry policy of deliveries.
type Outbox struct {
	BackoffBase Duration `yaml:"backoff_base"`
	BackoffMax  Duration `yaml:"backoff_max"`
	MaxAttempts int      `yaml:"max_attempts"`
}

var channelIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// ValidChannelID reports whether id is a usable channel id.
func ValidChannelID(id string) bool { return channelIDRe.MatchString(id) }

// ChannelTypes are the channel types Panopticon has.
var ChannelTypes = []string{"telegram", "mqtt", "webhook", "vault"}

// DefaultEvents are the event kinds a channel type gets when the config does
// not name them: Telegram pages on raised and worse, the rest get all.
func DefaultEvents(typ string) []string {
	if typ == "telegram" {
		return []string{"raised", "worse"}
	}
	return []string{"all"}
}

func (n *Notify) resolve(getenv func(string) string) error {
	if n.Vault.PollEvery.Duration == 0 {
		n.Vault.PollEvery.Duration = 60 * time.Second
	}
	if n.Vault.Grace.Duration == 0 {
		n.Vault.Grace.Duration = 10 * time.Minute
	}
	if n.Vault.Timezone == "" {
		n.Vault.Timezone = "Europe/Berlin"
	}
	if n.Outbox.BackoffBase.Duration == 0 {
		n.Outbox.BackoffBase.Duration = 30 * time.Second
	}
	if n.Outbox.BackoffMax.Duration == 0 {
		n.Outbox.BackoffMax.Duration = 30 * time.Minute
	}
	if n.Outbox.MaxAttempts == 0 {
		n.Outbox.MaxAttempts = 20
	}
	if n.Outbox.BackoffBase.Duration < 0 || n.Outbox.BackoffMax.Duration < n.Outbox.BackoffBase.Duration || n.Outbox.MaxAttempts < 1 {
		return fmt.Errorf("outbox: backoff_base must be positive, backoff_max at least backoff_base, max_attempts at least 1")
	}
	if n.Vault.PollEvery.Duration < time.Second {
		return fmt.Errorf("vault.poll_every: at least 1s")
	}
	if g := n.Vault.Grace.Duration; g < time.Minute || g > 24*time.Hour {
		return fmt.Errorf("vault.grace: between 1m and 24h")
	}
	if n.Vault.NoteLink != "" && !strings.Contains(n.Vault.NoteLink, "{file}") {
		return fmt.Errorf("vault.note_link must contain {file}")
	}
	if _, err := time.LoadLocation(n.Vault.Timezone); err != nil {
		return fmt.Errorf("vault.timezone %q: %w", n.Vault.Timezone, err)
	}
	if n.PublicURL != "" && !strings.HasPrefix(n.PublicURL, "http://") && !strings.HasPrefix(n.PublicURL, "https://") {
		return fmt.Errorf("public_url %q: must start with http:// or https://", n.PublicURL)
	}
	seen := map[string]bool{}
	vaults := 0
	for i := range n.Channels {
		c := &n.Channels[i]
		if !channelIDRe.MatchString(c.ID) {
			return fmt.Errorf("channels[%d]: id %q: lowercase letters, digits, - and _", i, c.ID)
		}
		if seen[c.ID] {
			return fmt.Errorf("channels: %q appears twice", c.ID)
		}
		seen[c.ID] = true
		ok := false
		for _, t := range ChannelTypes {
			ok = ok || c.Type == t
		}
		if !ok {
			return fmt.Errorf("channel %s: type %q: must be one of %v", c.ID, c.Type, ChannelTypes)
		}
		if c.Type == "vault" {
			vaults++
			if c.On() && n.Vault.IssuesDir == "" {
				return fmt.Errorf("channel %s: vault.issues_dir is not set", c.ID)
			}
		}
		if len(c.Events) == 0 {
			c.Events = DefaultEvents(c.Type)
		}
		c.Secrets = map[string]string{}
		for k, v := range c.Settings {
			if !strings.HasSuffix(k, "_env") {
				continue
			}
			name, _ := v.(string)
			if name == "" {
				return fmt.Errorf("channel %s: settings.%s must name an environment variable", c.ID, k)
			}
			val := getenv(name)
			if val == "" && c.On() {
				return fmt.Errorf("channel %s: environment variable %s is empty", c.ID, name)
			}
			c.Secrets[strings.TrimSuffix(k, "_env")] = val
		}
	}
	if vaults > 1 {
		return fmt.Errorf("channels: only one vault channel is allowed")
	}
	return nil
}

// NoteLink fills the vault.note_link template: {file} becomes the note's
// file name without .md, percent-encoded with spaces as %20. It is "" when
// the template or the file is empty.
func NoteLink(template, file string) string {
	file = strings.TrimSuffix(file, ".md")
	if template == "" || file == "" {
		return ""
	}
	return strings.ReplaceAll(template, "{file}", strings.ReplaceAll(url.QueryEscape(file), "+", "%20"))
}
