package config

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestGateDefaultsAfterLoad(t *testing.T) {
	c, err := loadTriage(t, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	g := c.Gate
	if g.Enabled || g.PausedUntil != "" || g.Instructions != "" {
		t.Errorf("enabled %v paused %q instructions %q", g.Enabled, g.PausedUntil, g.Instructions)
	}
	if !reflect.DeepEqual(g.Kinds, []string{"raised", "worse", "reminder", "unfolded"}) {
		t.Errorf("kinds %v", g.Kinds)
	}
	durs := []struct {
		name string
		got  time.Duration
		want time.Duration
	}{
		{"timeout", g.Timeout.Duration, 150 * time.Second},
		{"runner_deadline", g.RunnerDeadline.Duration, 90 * time.Second},
		{"batch_window", g.BatchWindow.Duration, 30 * time.Second},
		{"availability.batch_window", g.Availability.BatchWindow.Duration, 0},
		{"availability.timeout", g.Availability.Timeout.Duration, 60 * time.Second},
		{"max_hold", g.MaxHold.Duration, 72 * time.Hour},
		{"max_hold_critical", g.MaxHoldCritical.Duration, 12 * time.Hour},
		{"late_review.critical_every", g.LateReview.CriticalEvery.Duration, time.Hour},
	}
	for _, d := range durs {
		if d.got != d.want {
			t.Errorf("%s = %v, want %v", d.name, d.got, d.want)
		}
	}
	if g.MaxRunsPerDay != 300 || g.HoldAlarmPerHour != 10 || *g.FeedbackExamples != 20 {
		t.Errorf("runs %d alarm %d examples %d", g.MaxRunsPerDay, g.HoldAlarmPerHour, *g.FeedbackExamples)
	}
	if *g.Bundle.RelatedMax != 20 || g.Bundle.RelatedMaxBytes != 16384 {
		t.Errorf("bundle %+v", g.Bundle)
	}
	if g.LateReview.At != "07:30" || g.Summary.Day != 15 || g.Summary.At != "09:00" || !*g.Summary.SendEmpty || len(g.Summary.Channels) != 0 {
		t.Errorf("late review %q summary %+v", g.LateReview.At, g.Summary)
	}
	if !g.Paused(time.Now()).IsZero() {
		t.Error("paused with no paused_until")
	}
	n := c.AI.Tasks.NotifyGate
	if n.CapShare != 0.2 || n.Model == nil || *n.Model != "sonnet" || n.MaxBundleBytes != 40000 {
		t.Errorf("notify-gate task %+v", n)
	}
	tg := c.Telegram
	if !*tg.Buttons || tg.Inbound != "poll" || len(tg.AllowedUserIDs) != 0 || tg.ButtonTTL.Duration != 168*time.Hour || tg.SnoozeFor.Duration != 24*time.Hour {
		t.Errorf("telegram %+v", tg)
	}
	if *c.Storage.Retention.GateDays != 400 {
		t.Errorf("gate_days %d", *c.Storage.Retention.GateDays)
	}
	// Default() has the same values for a fresh install.
	d := Default()
	if d.Gate.Timeout.Duration != 150*time.Second || d.Telegram.Inbound != "poll" || d.AI.Tasks.NotifyGate.CapShare != 0.2 || *d.Storage.Retention.GateDays != 400 {
		t.Errorf("Default(): gate %+v telegram %+v", d.Gate, d.Telegram)
	}
}

func TestGateExplicitZeroKept(t *testing.T) {
	c, err := loadTriage(t, "gate:\n  feedback_examples: 0\n  bundle:\n    related_max: 0\n  late_review:\n    critical_every: 0s\n  summary:\n    send_empty: false\ntelegram:\n  buttons: false\nstorage:\n  retention:\n    gate_days: 0\nai:\n  tasks:\n    notify-gate:\n      model: \"\"\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	if *c.Gate.FeedbackExamples != 0 || *c.Gate.Bundle.RelatedMax != 0 || c.Gate.LateReview.CriticalEvery.Duration != 0 || *c.Gate.Summary.SendEmpty || *c.Telegram.Buttons ||
		*c.Storage.Retention.GateDays != 0 || *c.AI.Tasks.NotifyGate.Model != "" {
		t.Errorf("explicit zeros lost: gate %+v telegram %+v", c.Gate, c.Telegram)
	}
}

func TestGatePausedUntil(t *testing.T) {
	c, err := loadTriage(t, "gate:\n  paused_until: \"2026-12-21T14:10:00Z\"\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	until := time.Date(2026, 12, 21, 14, 10, 0, 0, time.UTC)
	if got := c.Gate.Paused(until.Add(-time.Second)); !got.Equal(until) {
		t.Errorf("before: %v", got)
	}
	if got := c.Gate.Paused(until); !got.IsZero() {
		t.Errorf("at the end: %v, want zero", got)
	}
}

func TestGateValidation(t *testing.T) {
	cases := []struct{ body, key string }{
		{"gate:\n  timeout: 30s\n  batch_window: 30s\n", "gate.timeout"},
		{"gate:\n  late_review:\n    at: \"7:30\"\n", "gate.late_review.at"},
		{"gate:\n  summary:\n    at: \"25:00\"\n", "gate.summary.at"},
		{"gate:\n  summary:\n    day: 32\n", "gate.summary.day"},
		{"gate:\n  summary:\n    day: -1\n", "gate.summary.day"},
		{"gate:\n  kinds: [closed]\n", "gate.kinds"},
		{"gate:\n  paused_until: tomorrow\n", "gate.paused_until"},
		{"gate:\n  availability:\n    timeout: 20s\n", "gate.availability.timeout"},
		{"gate:\n  max_hold: 6h\n  max_hold_critical: 12h\n", "gate.max_hold_critical"},
		{"gate:\n  runner_deadline: 10s\n", "gate.runner_deadline"},
		{"gate:\n  max_runs_per_day: -1\n", "gate.max_runs_per_day"},
		{"gate:\n  hold_alarm_per_hour: -1\n", "gate.hold_alarm_per_hour"},
		{"gate:\n  feedback_examples: -1\n", "gate.feedback_examples"},
		{"gate:\n  bundle:\n    related_max: 101\n", "gate.bundle.related_max"},
		{"gate:\n  bundle:\n    related_max: -1\n", "gate.bundle.related_max"},
		{"gate:\n  bundle:\n    related_max_bytes: 1000\n", "gate.bundle.related_max_bytes"},
		{"gate:\n  bundle:\n    related_max_bytes: 70000\n", "gate.bundle.related_max_bytes"},
		{"gate:\n  late_review:\n    critical_every: -1h\n", "gate.late_review.critical_every"},
		{"telegram:\n  allowed_user_ids: [\"abc\"]\n", "telegram.allowed_user_ids"},
		{"telegram:\n  inbound: webhook\n", "telegram.inbound"},
		{"telegram:\n  button_ttl: 30s\n", "telegram.button_ttl"},
		{"telegram:\n  snooze_for: 30s\n", "telegram.snooze_for"},
		{"ai:\n  tasks:\n    notify-gate:\n      cap_share: 1.5\n", "ai.tasks.notify-gate.cap_share"},
		{"ai:\n  tasks:\n    notify-gate:\n      max_bundle_bytes: 100\n", "ai.tasks.notify-gate.max_bundle_bytes"},
		{"storage:\n  retention:\n    gate_days: -1\n", "storage.retention.gate_days"},
	}
	for _, c := range cases {
		_, err := loadTriage(t, c.body, nil)
		if err == nil || !strings.Contains(err.Error(), c.key) {
			t.Errorf("%q: error %v, want one naming %s", c.body, err, c.key)
		}
	}
	ok := "gate:\n  timeout: 61s\n  batch_window: 60s\n  kinds: [raised]\n  paused_until: \"2026-12-21T14:10:00+01:00\"\n  summary:\n    day: 31\ntelegram:\n  allowed_user_ids: [\"123456789\"]\n"
	if _, err := loadTriage(t, ok, nil); err != nil {
		t.Errorf("valid gate block refused: %v", err)
	}
}

func TestGateRound1Config(t *testing.T) {
	c, err := loadTriage(t, "gate:\n  max_hold: 6h\n", nil)
	if err != nil {
		t.Fatalf("max_hold 6h alone refused: %v", err)
	}
	if c.Gate.MaxHoldCritical.Duration != 6*time.Hour {
		t.Errorf("critical %v, want capped at max_hold", c.Gate.MaxHoldCritical.Duration)
	}
	for _, id := range []string{"-5", "0"} {
		if _, err := loadTriage(t, "telegram:\n  allowed_user_ids: [\""+id+"\"]\n", nil); err == nil || !strings.Contains(err.Error(), "telegram.allowed_user_ids") {
			t.Errorf("user id %s: %v", id, err)
		}
	}
}
