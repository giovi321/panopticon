package config

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// GateKinds are the event kinds the notification gate can judge.
var GateKinds = []string{"raised", "worse", "reminder", "unfolded"}

// Gate configures the notification gate: the AI check that decides whether
// a paging event is sent now or held. Off by default.
type Gate struct {
	Enabled bool `yaml:"enabled"`
	// PausedUntil, RFC 3339 or empty, pages every event in scope without
	// the AI until that time.
	PausedUntil string `yaml:"paused_until"`
	// Kinds are the judged event kinds; empty means GateKinds.
	Kinds []string `yaml:"kinds"`
	// Timeout is how long a gated delivery waits for a decision before it
	// is sent anyway. Default 150s; above BatchWindow.
	Timeout Duration `yaml:"timeout"`
	// RunnerDeadline is the deadline sent to a runner. Default 90s.
	RunnerDeadline Duration `yaml:"runner_deadline"`
	// BatchWindow is how long the gate collects events before one AI run.
	// Default 30s.
	BatchWindow  Duration         `yaml:"batch_window"`
	Availability GateAvailability `yaml:"availability"`
	// MaxRunsPerDay caps the gate's AI requests per UTC day; past it every
	// event pages (source cap). Default 300.
	MaxRunsPerDay int `yaml:"max_runs_per_day"`
	// MaxHold pages a held issue still open this long after its first hold.
	// Default 72h. MaxHoldCritical is the same for critical issues, default
	// 12h, at most MaxHold.
	MaxHold         Duration `yaml:"max_hold"`
	MaxHoldCritical Duration `yaml:"max_hold_critical"`
	// HoldAlarmPerHour: more holds than this in a rolling hour send one
	// alarm notice. Default 10.
	HoldAlarmPerHour int `yaml:"hold_alarm_per_hour"`
	// Instructions are the owner's words added to the gate prompt.
	Instructions string `yaml:"instructions"`
	// FeedbackExamples is how many past verdicts the prompt shows. Default
	// 20; 0 shows none.
	FeedbackExamples *int           `yaml:"feedback_examples"`
	LateReview       GateLateReview `yaml:"late_review"`
	Summary          GateSummary    `yaml:"summary"`
	Bundle           GateBundle     `yaml:"bundle"`
	// Burst caps the pages of one rule on one node per paging channel. It
	// applies with the gate off too.
	Burst GateBurst `yaml:"burst"`
	// Flood is the hard ceiling of pages per paging channel per clock hour.
	// It applies with the gate off too.
	Flood GateFlood `yaml:"flood"`
}

// GateBundle limits the related issues in the gate's decision bundle.
type GateBundle struct {
	// RelatedMax is how many related issues the bundle shows. Default 20;
	// 0 shows none; at most 100.
	RelatedMax *int `yaml:"related_max"`
	// RelatedMaxBytes is the byte limit of the related section. Default
	// 16384, 1024 to 65536.
	RelatedMaxBytes int `yaml:"related_max_bytes"`
}

// GateBurst is the burst cap: at most MaxPages pages of one rule on one node
// go out on a paging channel within Window; the rest are listed in the page
// that went out or in one follow-up at the window's end.
type GateBurst struct {
	// MaxPages defaults to 1; 0 turns the cap off. At most 50.
	MaxPages *int `yaml:"max_pages"`
	// Window is the sliding window. Default 15m; 1m to 24h.
	Window Duration `yaml:"window"`
}

// GateFlood is the flood guard: at most MaxPerHour pages go out on a paging
// channel in a clock hour; the rest come as one summary at the hour's end.
type GateFlood struct {
	// MaxPerHour defaults to 10; 0 turns the guard off. At most 1000.
	MaxPerHour *int `yaml:"max_per_hour"`
}

// GateAvailability are the gate's times for events of availability rules.
type GateAvailability struct {
	// BatchWindow defaults to 0s: availability events are sent to the AI at
	// once.
	BatchWindow Duration `yaml:"batch_window"`
	// Timeout defaults to 60s; at least 30s.
	Timeout Duration `yaml:"timeout"`
}

// GateLateReview is the second look at held events.
type GateLateReview struct {
	// At is the daily review time, "HH:MM" in digest.timezone. Default 07:30.
	At string `yaml:"at"`
	// CriticalEvery is how often held events of critical issues are
	// reviewed. Default 1h; 0s switches the hourly review off.
	CriticalEvery *Duration `yaml:"critical_every"`
}

// GateSummary is the periodic summary of what the gate held.
type GateSummary struct {
	// Day of the month, 1 to 31 (a day past the month's end runs on its last
	// day). Default 15.
	Day int `yaml:"day"`
	// At is "HH:MM" in digest.timezone. Default 09:00.
	At string `yaml:"at"`
	// Channels get the summary; empty means the paging channels.
	Channels []string `yaml:"channels"`
	// SendEmpty sends a short summary when nothing was held. Default true.
	SendEmpty *bool `yaml:"send_empty"`
}

// TelegramButtons configures the inline buttons of Telegram messages and the
// inbound path for their presses. The keys apply to every Telegram channel.
type TelegramButtons struct {
	// Buttons adds inline buttons to messages. Default true; no buttons are
	// sent while AllowedUserIDs is empty.
	Buttons *bool `yaml:"buttons"`
	// Inbound is how presses arrive: "poll" (long polling).
	Inbound string `yaml:"inbound"`
	// AllowedUserIDs are the Telegram user ids whose presses act.
	AllowedUserIDs []string `yaml:"allowed_user_ids"`
	// ButtonTTL is how long a page's buttons work. Default 168h.
	ButtonTTL Duration `yaml:"button_ttl"`
	// SnoozeFor is the snooze of the Snooze button. Default 24h.
	SnoozeFor Duration `yaml:"snooze_for"`
}

// AINotifyGateTask is how the notify-gate task spends its targets.
type AINotifyGateTask struct {
	// CapShare is the share (above 0, up to 1) of a target's daily cap the
	// task may spend; 0 in the file means the default, 0.2.
	CapShare float64 `yaml:"cap_share"`
	// Model is a model hint for coding agents. Absent it is "sonnet"; an
	// explicit empty string uses the target's own.
	Model *string `yaml:"model"`
	// MaxBundleBytes caps the decision bundle. Default 40000.
	MaxBundleBytes int `yaml:"max_bundle_bytes"`
}

func (g *Gate) applyDefaults() {
	if len(g.Kinds) == 0 {
		g.Kinds = append([]string(nil), GateKinds...)
	}
	setDur(&g.Timeout, 150*time.Second)
	setDur(&g.RunnerDeadline, 90*time.Second)
	setDur(&g.BatchWindow, 30*time.Second)
	setDur(&g.Availability.Timeout, 60*time.Second)
	setDur(&g.MaxHold, 72*time.Hour)
	// A shorter max_hold caps the critical default with it.
	setDur(&g.MaxHoldCritical, min(12*time.Hour, g.MaxHold.Duration))
	if g.MaxRunsPerDay == 0 {
		g.MaxRunsPerDay = 300
	}
	if g.HoldAlarmPerHour == 0 {
		g.HoldAlarmPerHour = 10
	}
	if g.FeedbackExamples == nil {
		v := 20
		g.FeedbackExamples = &v
	}
	if g.Bundle.RelatedMax == nil {
		v := 20
		g.Bundle.RelatedMax = &v
	}
	if g.Bundle.RelatedMaxBytes == 0 {
		g.Bundle.RelatedMaxBytes = 16384
	}
	if g.LateReview.At == "" {
		g.LateReview.At = "07:30"
	}
	if g.LateReview.CriticalEvery == nil {
		g.LateReview.CriticalEvery = &Duration{time.Hour}
	}
	if g.Summary.Day == 0 {
		g.Summary.Day = 15
	}
	if g.Summary.At == "" {
		g.Summary.At = "09:00"
	}
	if g.Summary.SendEmpty == nil {
		v := true
		g.Summary.SendEmpty = &v
	}
	if g.Burst.MaxPages == nil {
		v := 1
		g.Burst.MaxPages = &v
	}
	setDur(&g.Burst.Window, 15*time.Minute)
	if g.Flood.MaxPerHour == nil {
		v := 10
		g.Flood.MaxPerHour = &v
	}
}

func setDur(d *Duration, def time.Duration) {
	if d.Duration == 0 {
		d.Duration = def
	}
}

func validHHMM(s string) bool {
	_, err := time.Parse("15:04", s)
	return err == nil && len(s) == 5
}

func (g *Gate) validate() error {
	for _, k := range g.Kinds {
		if !slices.Contains(GateKinds, k) {
			return fmt.Errorf("gate.kinds: %q is not a judged kind; use %s", k, strings.Join(GateKinds, ", "))
		}
	}
	if g.PausedUntil != "" {
		if _, err := time.Parse(time.RFC3339, g.PausedUntil); err != nil {
			return fmt.Errorf("gate.paused_until %q: want an RFC 3339 time or empty", g.PausedUntil)
		}
	}
	if g.BatchWindow.Duration < 0 || g.Availability.BatchWindow.Duration < 0 {
		return fmt.Errorf("gate.batch_window: must not be negative")
	}
	if g.Timeout.Duration <= g.BatchWindow.Duration {
		return fmt.Errorf("gate.timeout: must be longer than gate.batch_window (%s)", g.BatchWindow.Duration)
	}
	if g.RunnerDeadline.Duration < 15*time.Second {
		return fmt.Errorf("gate.runner_deadline: at least 15s")
	}
	if g.Availability.Timeout.Duration < 30*time.Second {
		return fmt.Errorf("gate.availability.timeout: at least 30s")
	}
	if g.Availability.Timeout.Duration <= g.Availability.BatchWindow.Duration {
		return fmt.Errorf("gate.availability.timeout: must be longer than gate.availability.batch_window")
	}
	if g.MaxRunsPerDay < 0 {
		return fmt.Errorf("gate.max_runs_per_day: must not be negative")
	}
	if g.MaxHold.Duration < time.Hour || g.MaxHoldCritical.Duration < time.Hour {
		return fmt.Errorf("gate.max_hold: at least 1h, and gate.max_hold_critical too")
	}
	if g.MaxHoldCritical.Duration > g.MaxHold.Duration {
		return fmt.Errorf("gate.max_hold_critical: must not be longer than gate.max_hold (%s)", g.MaxHold.Duration)
	}
	if g.HoldAlarmPerHour < 0 {
		return fmt.Errorf("gate.hold_alarm_per_hour: must not be negative")
	}
	if *g.FeedbackExamples < 0 || *g.FeedbackExamples > 100 {
		return fmt.Errorf("gate.feedback_examples: 0 to 100")
	}
	if *g.Bundle.RelatedMax < 0 || *g.Bundle.RelatedMax > 100 {
		return fmt.Errorf("gate.bundle.related_max: 0 to 100")
	}
	if g.Bundle.RelatedMaxBytes < 1024 || g.Bundle.RelatedMaxBytes > 65536 {
		return fmt.Errorf("gate.bundle.related_max_bytes: 1024 to 65536")
	}
	if !validHHMM(g.LateReview.At) {
		return fmt.Errorf("gate.late_review.at %q: want HH:MM, for example 07:30", g.LateReview.At)
	}
	if g.LateReview.CriticalEvery.Duration < 0 {
		return fmt.Errorf("gate.late_review.critical_every: must not be negative; 0s switches it off")
	}
	if g.Summary.Day < 1 || g.Summary.Day > 31 {
		return fmt.Errorf("gate.summary.day %d: 1 to 31", g.Summary.Day)
	}
	if !validHHMM(g.Summary.At) {
		return fmt.Errorf("gate.summary.at %q: want HH:MM, for example 09:00", g.Summary.At)
	}
	if *g.Burst.MaxPages < 0 || *g.Burst.MaxPages > 50 {
		return fmt.Errorf("gate.burst.max_pages: 0 to 50; 0 turns the burst cap off")
	}
	if g.Burst.Window.Duration < time.Minute || g.Burst.Window.Duration > 24*time.Hour {
		return fmt.Errorf("gate.burst.window: 1m to 24h")
	}
	if *g.Flood.MaxPerHour < 0 || *g.Flood.MaxPerHour > 1000 {
		return fmt.Errorf("gate.flood.max_per_hour: 0 to 1000; 0 turns the flood guard off")
	}
	return nil
}

// Paused returns the end of a pause that is still running at now, or the
// zero time when the gate is not paused.
func (g Gate) Paused(now time.Time) time.Time {
	if g.PausedUntil == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, g.PausedUntil)
	if err != nil || !t.After(now) {
		return time.Time{}
	}
	return t
}

// Judged reports whether the gate judges events of kind.
func (g Gate) Judged(kind string) bool { return slices.Contains(g.Kinds, kind) }

// TelegramInbound are the inbound modes of the Telegram buttons.
var TelegramInbound = []string{"poll"}

func (t *TelegramButtons) applyDefaults() {
	if t.Buttons == nil {
		v := true
		t.Buttons = &v
	}
	if t.Inbound == "" {
		t.Inbound = "poll"
	}
	setDur(&t.ButtonTTL, 168*time.Hour)
	setDur(&t.SnoozeFor, 24*time.Hour)
}

func (t *TelegramButtons) validate() error {
	if !slices.Contains(TelegramInbound, t.Inbound) {
		return fmt.Errorf("telegram.inbound %q: must be one of %v", t.Inbound, TelegramInbound)
	}
	for _, id := range t.AllowedUserIDs {
		if v, err := strconv.ParseInt(strings.TrimSpace(id), 10, 64); err != nil || v <= 0 {
			return fmt.Errorf("telegram.allowed_user_ids: %q is not a numeric Telegram user id", id)
		}
	}
	if t.ButtonTTL.Duration < time.Minute {
		return fmt.Errorf("telegram.button_ttl: at least 1m")
	}
	if t.SnoozeFor.Duration < time.Minute {
		return fmt.Errorf("telegram.snooze_for: at least 1m")
	}
	return nil
}

// AllowedUser reports whether a Telegram user id may press buttons.
func (t TelegramButtons) AllowedUser(id int64) bool {
	for _, s := range t.AllowedUserIDs {
		if v, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil && v == id {
			return true
		}
	}
	return false
}

// On reports whether messages carry buttons: Buttons is on and at least one
// user id is allowed.
func (t TelegramButtons) On() bool {
	return t.Buttons != nil && *t.Buttons && len(t.AllowedUserIDs) > 0
}

func (n *AINotifyGateTask) applyDefaults() {
	if n.Model == nil {
		m := "sonnet"
		n.Model = &m
	}
	if n.CapShare == 0 {
		n.CapShare = 0.2
	}
	if n.MaxBundleBytes == 0 {
		n.MaxBundleBytes = 40000
	}
}

func (n *AINotifyGateTask) validate() error {
	if n.CapShare < 0 || n.CapShare > 1 {
		return fmt.Errorf("ai.tasks.notify-gate.cap_share: must be above 0 and at most 1")
	}
	if n.MaxBundleBytes < 4000 {
		return fmt.Errorf("ai.tasks.notify-gate.max_bundle_bytes: at least 4000")
	}
	return nil
}
