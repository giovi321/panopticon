package smartreview

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/ai"
)

type spend struct {
	mu sync.Mutex
	by map[string]float64
}

func (s *spend) AddSpend(string, string, string, float64, int64, int64) error { return nil }
func (s *spend) SpendDay(_, target string) (float64, map[string]float64, error) {
	if target == "a" {
		return s.by[Task], map[string]float64{Task: s.by[Task]}, nil
	}
	return 0, nil, nil
}

type fake struct {
	id   string
	runs int
}

func (f *fake) ID() string          { return f.id }
func (f *fake) Type() string        { return ai.TypeAnthropic }
func (f *fake) AnswersInCall() bool { return true }
func (f *fake) Run(context.Context, ai.Request) (ai.Answer, error) {
	f.runs++
	c := 0.0
	return ai.Answer{Status: ai.StatusOK, Text: "{}", CostUSD: &c}, nil
}

func TestTaskKeys(t *testing.T) {
	if Task != ai.TaskSmartReview {
		t.Fatalf("Task = %q", Task)
	}
	if CapShareKey != "ai.tasks.smart-review.cap_share" || ModelKey != "ai.tasks.smart-review.model" {
		t.Fatalf("keys = %q %q", CapShareKey, ModelKey)
	}
	if ai.TasksAccept(Task, ai.TypeWebhook) || ai.TasksAccept(Task, ai.TypeMQTT) {
		t.Error("smart-review accepts a target that answers later")
	}
}

// The router reads the task's share through CapShareKey: a target whose
// share is spent is skipped.
func TestTaskRegisteredWithCapShare(t *testing.T) {
	a, b := &fake{id: "a"}, &fake{id: "b"}
	r := ai.NewRouter(&spend{by: map[string]float64{Task: 1.0}})
	r.Now = func() time.Time { return time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC) }
	var asked []string
	r.CapShare = func(k string) float64 { asked = append(asked, k); return 0.5 }
	mk := func(f *fake, cap float64) ai.Entry {
		return ai.Entry{Target: f, Cfg: ai.TargetConfig{ID: f.id, Type: ai.TypeAnthropic, Enabled: true, DailyCapUSD: cap}}
	}
	r.Set(ai.Routing{Targets: []ai.Entry{mk(a, 2.0), mk(b, 0)}, Tasks: map[string][]string{Task: {"a", "b"}}})
	_, id, err := r.Run(context.Background(), Task, ai.Request{})
	if err != nil || id != "b" || a.runs != 0 {
		t.Fatalf("ran on %q (%v), a.runs %d; want b", id, err, a.runs)
	}
	if len(asked) == 0 || asked[0] != CapShareKey {
		t.Fatalf("share read through %v, want %s", asked, CapShareKey)
	}
}
