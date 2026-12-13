package ai_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/giovi321/panopticon/internal/ai"
)

type idTarget struct{ id string }

func (f idTarget) ID() string          { return f.id }
func (f idTarget) Type() string        { return ai.TypeAnthropic }
func (f idTarget) AnswersInCall() bool { return true }
func (f idTarget) Run(context.Context, ai.Request) (ai.Answer, error) {
	return ai.Answer{Status: ai.StatusOK, Text: f.id}, nil
}

type noSpend struct{}

func (noSpend) AddSpend(string, string, string, float64, int64, int64) error { return nil }
func (noSpend) SpendDay(string, string) (float64, map[string]float64, error) {
	return 0, map[string]float64{}, nil
}

// The order of the old triage block is the order the router tries.
func TestTriageUnchangedOrder(t *testing.T) {
	c := loadTriage(t, "triage:\n  order: [claudeapi, claudecode]\n  claudecode:\n    enabled: true\n    host: host1\n    key_file: /secrets/triage_key\n    known_hosts: \"host1 ssh-ed25519 AAAA\"\n  claudeapi:\n    enabled: true\n    api_key_env: LEGACY_KEY\n    daily_cap_usd: 3\n    tokens_per_issue: 20000\n",
		map[string]string{"LEGACY_KEY": "x"})
	targets, tasks := ai.FromLegacy(c.Triage)
	var es []ai.Entry
	for _, tc := range targets {
		es = append(es, ai.Entry{Target: idTarget{tc.ID}, Cfg: tc})
	}
	r := ai.NewRouter(noSpend{})
	r.Set(ai.Routing{Targets: es, Tasks: tasks})
	if got, want := r.TaskTargets(ai.TaskTriage), []string{"claudeapi", "claudecode"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
	ans, id, err := r.Run(context.Background(), ai.TaskTriage, ai.Request{})
	if err != nil || id != "claudeapi" || ans.Text != "claudeapi" {
		t.Errorf("first target tried: %q %v", id, err)
	}
}
