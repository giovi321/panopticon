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
	if t, err := time.Parse(time.RFC3339, g.PausedUntil); err == nil {
		cfg.PausedUntil = t
	}
	if g.FeedbackExamples != nil {
		cfg.FeedbackExamples = *g.FeedbackExamples
	}
	if m := c.AI.Tasks.NotifyGate.Model; m != nil {
		cfg.Model = *m
	}
	return cfg
}
