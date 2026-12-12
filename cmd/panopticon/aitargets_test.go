package main

import (
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/config"
)

type noLists struct{ m map[string][]string }

func (n noLists) TaskTargets() (map[string][]string, error) { return n.m, nil }

// Targets are built from the rows; one that cannot be built is left out; the
// order falls back to the old block's, then the list order.
func TestBuildRoutingFromRows(t *testing.T) {
	cfg := config.Config{}
	cfg.AI.Targets = []config.AITarget{
		{ID: "hook", Type: "webhook", Enabled: true, Webhook: &config.AIWebhook{URL: "https://hooks.example.net/x"}},
		{ID: "off", Type: "webhook", Enabled: false, Webhook: &config.AIWebhook{URL: "https://hooks.example.net/y"}},
		{ID: "api", Type: "anthropic", Enabled: true, DailyCapUSD: 1, API: &config.AIAPI{Model: "m", KeyEnv: "env:NOT_SET_ANYWHERE_1"}},
		{ID: "mq", Type: "mqtt", Enabled: true, MQTT: &config.AIMQTT{Prefix: "p"}},
	}
	rt, err := buildRouting(cfg, noLists{}, aiDeps{Log: quietLog})
	if err != nil {
		t.Fatal(err)
	}
	if len(rt.Targets) != 1 || rt.Targets[0].Target.ID() != "hook" {
		t.Fatalf("targets built: %d", len(rt.Targets))
	}
	if got := strings.Join(rt.Tasks[ai.TaskTriage], ","); got != "hook" {
		t.Errorf("fallback order %s", got)
	}
	rt, _ = buildRouting(cfg, noLists{map[string][]string{ai.TaskTriage: {"api", "hook"}}}, aiDeps{Log: quietLog})
	if got := strings.Join(rt.Tasks[ai.TaskTriage], ","); got != "api,hook" {
		t.Errorf("saved order %s", got)
	}
}
