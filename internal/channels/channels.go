// Package channels turns issue events into deliveries and sends them:
// an outbox in SQLite, a worker per channel, retries with exponential
// backoff, every attempt recorded. Channel adapters: Telegram, MQTT, webhook.
// The vault issue notes are a channel too (internal/tracker).
package channels

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
)

// Delivery kinds beyond the engine's event kinds.
const (
	// KindTracked starts the vault issue note of an issue; Thread holds the
	// events so far.
	KindTracked = "tracked"
	// KindTest is a test message from POST /api/channels/{id}/test. It is
	// never stored.
	KindTest = "test"
)

// Event is a stored issue event with its id.
type Event struct {
	ID      int64
	IssueID int64
	engine.Event
}

// Delivery is what a channel sends: one event of one issue.
type Delivery struct {
	ID      int64
	Channel string
	// Kind is the event kind (raised, worse, ...), KindTracked or KindTest.
	Kind    string
	Attempt int
	// Issue is the issue as it is now, with its events.
	Issue engine.Issue
	Rule  string
	Event Event
	// Thread holds the issue's events up to Event, for KindTracked.
	Thread []Event
	// ReopenOf names the tracked issue whose note a reopen appends to.
	ReopenOf int64
	// Link is the issue in the Panopticon UI.
	Link string
	// NoteLink is the issue's vault note, from the note_link template;
	// empty without a number or a template.
	NoteLink string
	Now      time.Time
	// Gate is the notification gate's decision that let the delivery out;
	// nil when the gate took none.
	Gate *GateNote
	// Burst lists the pages of the same rule on the same node this page
	// stands for under the burst cap; nil when it stands for none.
	Burst *BurstNote
}

// GateNote is the gate decision a page carries: one line on Telegram, a
// gate object in the webhook payload.
type GateNote struct {
	DecisionID int64
	Decision   string
	Source     string
	Reason     string
	// HeldAt and HeldReason are the hold a late page or a release replaced,
	// HeldAt in the outbox's time zone.
	HeldAt     time.Time
	HeldReason string
}

// Channel sends deliveries. An error means the delivery is retried, unless
// it is Permanent.
type Channel interface {
	Send(ctx context.Context, d Delivery) error
}

// TrackedOnly is implemented by channels that receive only events of
// tracked issues (the vault issue notes).
type TrackedOnly interface{ TrackedOnly() bool }

// Statuser is implemented by channels that can report their own health.
type Statuser interface{ Status() string }

type permanent struct{ error }

func (p permanent) Unwrap() error { return p.error }

// Permanent marks an error that no retry can fix.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return permanent{err}
}

func IsPermanent(err error) bool {
	var p permanent
	return errors.As(err, &p)
}

// Spec is a configured channel.
type Spec struct {
	ID      string
	Type    string
	Enabled bool
	// Events are the default event kinds the channel receives when a rule
	// does not route a kind itself; "all" means every kind.
	Events []string
	// Settings without secrets, for GET /api/channels.
	Settings map[string]any
	Channel  Channel
	// Source is "db": channels are saved in Settings. Empty counts as "db".
	Source string
	// Pages marks a paging channel (Telegram): it is muted while an issue
	// is snoozed or ignored, except for decisions and the end of an issue.
	Pages bool
}

// muted reports whether a paging channel skips an event of an issue in
// this state.
func (s Spec) muted(state, kind string) bool {
	if !s.Pages || (state != engine.StateSnoozed && state != engine.StateIgnored) {
		return false
	}
	switch kind {
	case engine.EvDecision, engine.EvRecovered, engine.EvClosed:
		return false
	}
	return true
}

func (s Spec) wants(kind string) bool {
	for _, e := range s.Events {
		if e == "all" || e == kind {
			return true
		}
	}
	return false
}

func (s Spec) trackedOnly() bool {
	t, ok := s.Channel.(TrackedOnly)
	return ok && t.TrackedOnly()
}

// Backoff is the retry policy: the n-th failure waits Base*2^(n-1), at most
// Max; after MaxAttempts attempts the delivery fails for good.
type Backoff struct {
	Base        time.Duration
	Max         time.Duration
	MaxAttempts int
}

func DefaultBackoff() Backoff {
	return Backoff{Base: 30 * time.Second, Max: 30 * time.Minute, MaxAttempts: 20}
}

// Delay is the wait after the n-th failed attempt (n from 1).
func (b Backoff) Delay(n int) time.Duration {
	d := b.Base
	for i := 1; i < n; i++ {
		d *= 2
		if d >= b.Max {
			return b.Max
		}
	}
	if d > b.Max {
		return b.Max
	}
	return d
}

// IssueLink is the issue's page in the UI, from its ref: "L27" or "#256".
func IssueLink(publicURL, ref string) string {
	if publicURL == "" || ref == "" {
		return ""
	}
	return fmt.Sprintf("%s/#/issues/%s", strings.TrimRight(publicURL, "/"), strings.TrimPrefix(ref, "#"))
}

// Age writes an issue's age as "5 min", "3 h" or "2 days".
func Age(d time.Duration) string {
	switch {
	case d >= 48*time.Hour:
		return fmt.Sprintf("%d days", int(d.Hours()/24))
	case d >= time.Hour:
		return fmt.Sprintf("%d h", int(d.Hours()))
	case d < time.Minute:
		return "under a minute"
	}
	return fmt.Sprintf("%d min", int(d.Minutes()))
}

// TestDelivery is the fixed message of POST /api/channels/{id}/test.
func TestDelivery(channel, publicURL string, now time.Time) Delivery {
	p := engine.Issue{ID: 0, Title: "Panopticon test message", Severity: engine.SevWarning, State: engine.StateOpen,
		Root: "panopticon", Node: "panopticon", Opened: now, Children: []string{}, Events: []engine.Event{}}
	ev := engine.Event{At: now, Kind: KindTest, Who: "me", Text: "Test message from Panopticon; nothing is wrong"}
	link := ""
	if publicURL != "" {
		link = strings.TrimRight(publicURL, "/") + "/"
	}
	return Delivery{Channel: channel, Kind: KindTest, Attempt: 1, Issue: p, Rule: "test",
		Event: Event{Event: ev}, Link: link, Now: now}
}
