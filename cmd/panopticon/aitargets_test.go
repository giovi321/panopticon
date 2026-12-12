package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/triage"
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
	rt, err := buildRouting(cfg, noLists{}, aiDeps{Log: quietLog, Guard: &integrations.Guard{}})
	if err != nil {
		t.Fatal(err)
	}
	if len(rt.Targets) != 1 || rt.Targets[0].Target.ID() != "hook" {
		t.Fatalf("targets built: %d", len(rt.Targets))
	}
	if got := strings.Join(rt.Tasks[ai.TaskTriage], ","); got != "hook" {
		t.Errorf("fallback order %s", got)
	}
	rt, _ = buildRouting(cfg, noLists{map[string][]string{ai.TaskTriage: {"api", "hook"}}}, aiDeps{Log: quietLog, Guard: &integrations.Guard{}})
	if got := strings.Join(rt.Tasks[ai.TaskTriage], ","); got != "api,hook" {
		t.Errorf("saved order %s", got)
	}
}

// The webhook target dials through the guard: an address outside network.allow
// is refused.
func TestWebhookTargetUsesGuard(t *testing.T) {
	tc := ai.TargetConfig{ID: "hook", Type: ai.TypeWebhook, Enabled: true, ManagedBy: "ui",
		Webhook: &ai.WebhookConfig{URL: "http://203.0.113.9:8080/x"}}
	d := aiDeps{Log: quietLog, Guard: &integrations.Guard{}}
	tgt, err := buildTarget(tc, d.resolver(""), d, "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = tgt.Run(context.Background(), ai.Request{Kind: ai.KindTriage, Session: "s", Data: &triage.Bundle{}})
	if err == nil || !errors.Is(err, integrations.ErrRefused) && !strings.Contains(err.Error(), "network.allow") {
		t.Errorf("err %v", err)
	}
	if _, err := buildTarget(tc, d.resolver(""), aiDeps{Log: quietLog}, ""); err == nil {
		t.Error("webhook built without a guard")
	}
}
