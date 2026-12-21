package gate

import (
	"time"

	"github.com/giovi321/panopticon/internal/config"
)

// Config is the part of the settings the gate worker reads. The caller reads
// it from the live settings on every use, so a change reaches the worker
// without a restart.
type Config struct {
	Enabled bool
	// PausedUntil is the end of a pause: while it is in the future every
	// waiting row is notified without the AI. Zero when not paused.
	PausedUntil time.Time
	// Timeout is the time a gated delivery waits for a decision; the outbox
	// releases it past that. AvailTimeout is the same for availability rules.
	Timeout      time.Duration
	AvailTimeout time.Duration
	// RunnerDeadline is the longest a runner gets; it is shortened to what the
	// batch has left.
	RunnerDeadline time.Duration
	// BatchWindow is how long the oldest gated event of a batch waits;
	// AvailBatchWindow is the same for availability events (0: at once).
	BatchWindow      time.Duration
	AvailBatchWindow time.Duration
	// MaxRunsPerDay is the daily budget of AI requests (UTC day).
	MaxRunsPerDay int
	// Instructions are the owner's words, added to the prompt.
	Instructions string
	// FeedbackExamples is how many past verdicts the bundle shows.
	FeedbackExamples int
	// Model is the model hint sent to runners.
	Model string
	// MaxBundleBytes caps the bundle.
	MaxBundleBytes int
	// RelatedMax is how many related issues the bundle shows (0: none) and
	// RelatedMaxBytes the byte limit of that section.
	RelatedMax      int
	RelatedMaxBytes int

	// The backstops (late review, maximum hold, hold-rate alarm, summary).
	// LateAt is the daily late review, "HH:MM" in Zone; LateCriticalEvery
	// the extra review of critical holds (0: off).
	LateAt            string
	LateCriticalEvery time.Duration
	// MaxHold and MaxHoldCritical page a held issue still open that long
	// after its first hold.
	MaxHold         time.Duration
	MaxHoldCritical time.Duration
	// HoldAlarmPerHour: more holds than this in a rolling hour send an alarm.
	HoldAlarmPerHour int
	// SummaryDay and SummaryAt are when the monthly summary is due, in Zone;
	// SummaryChannels get it (empty: the paging channels).
	SummaryDay       int
	SummaryAt        string
	SummaryChannels  []string
	SummarySendEmpty bool
	// Zone is digest.timezone; nil is UTC. PublicURL is the UI's address
	// for the summary's link.
	Zone      *time.Location
	PublicURL string
}

// ConfigOf reads the gate's settings from the effective configuration.
func ConfigOf(c config.Config) Config {
	g := c.Gate
	cfg := Config{
		Enabled:          g.Enabled,
		Timeout:          g.Timeout.Duration,
		AvailTimeout:     g.Availability.Timeout.Duration,
		RunnerDeadline:   g.RunnerDeadline.Duration,
		BatchWindow:      g.BatchWindow.Duration,
		AvailBatchWindow: g.Availability.BatchWindow.Duration,
		MaxRunsPerDay:    g.MaxRunsPerDay,
		Instructions:     g.Instructions,
		Model:            "sonnet",
		MaxBundleBytes:   c.AI.Tasks.NotifyGate.MaxBundleBytes,
	}
	cfg.LateAt = g.LateReview.At
	if g.LateReview.CriticalEvery != nil {
		cfg.LateCriticalEvery = g.LateReview.CriticalEvery.Duration
	}
	cfg.MaxHold, cfg.MaxHoldCritical = g.MaxHold.Duration, g.MaxHoldCritical.Duration
	cfg.HoldAlarmPerHour = g.HoldAlarmPerHour
	cfg.SummaryDay, cfg.SummaryAt = g.Summary.Day, g.Summary.At
	cfg.SummaryChannels = append([]string(nil), g.Summary.Channels...)
	cfg.SummarySendEmpty = g.Summary.SendEmpty == nil || *g.Summary.SendEmpty
	cfg.PublicURL = c.PublicURL
	if loc, err := time.LoadLocation(c.Digest.Timezone); err == nil && c.Digest.Timezone != "" {
		cfg.Zone = loc
	}
	if t, err := time.Parse(time.RFC3339, g.PausedUntil); err == nil {
		cfg.PausedUntil = t
	}
	if g.FeedbackExamples != nil {
		cfg.FeedbackExamples = *g.FeedbackExamples
	}
	if g.Bundle.RelatedMax != nil {
		cfg.RelatedMax = *g.Bundle.RelatedMax
	}
	cfg.RelatedMaxBytes = g.Bundle.RelatedMaxBytes
	if m := c.AI.Tasks.NotifyGate.Model; m != nil {
		cfg.Model = *m
	}
	return cfg
}

// zone is Zone, or UTC when unset.
func (c Config) zone() *time.Location {
	if c.Zone == nil {
		return time.UTC
	}
	return c.Zone
}
