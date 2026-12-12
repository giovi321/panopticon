package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/netip"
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

// A target of the old block that triage.order leaves out does not run; other
// enabled targets follow the order.
func TestTriageOrderSkipsOldBlockTargetsNotListed(t *testing.T) {
	tc := config.Triage{Order: []string{"claudecode"}, Present: []string{"claudecode", "webhook"}}
	tc.ClaudeCode.Enabled, tc.Webhook.Enabled = true, true
	if got := strings.Join(triageOrder(tc, []string{"claudecode", "webhook", "extra"}), ","); got != "claudecode,extra" {
		t.Errorf("order %s, want claudecode,extra", got)
	}
	tc.Order = []string{"webhook", "claudecode"}
	if got := strings.Join(triageOrder(tc, []string{"claudecode", "webhook"}), ","); got != "webhook,claudecode" {
		t.Errorf("order %s", got)
	}
}

// The config file's targets, and the old block's, are stamped "file" and read
// keys with the config file's rules; saved ones are stamped "ui" and read them
// with the integrations' rules (PANOPTICON_INT_ variables only).
func TestKeyRulesFollowTheStamp(t *testing.T) {
	t.Setenv("PLAIN_KEY_VAR", "sk-one")
	d := aiDeps{Log: quietLog, Guard: &integrations.Guard{}}
	mk := func(by string) ai.TargetConfig {
		return ai.TargetConfig{ID: "t1", Type: ai.TypeOpenAICompatible, Enabled: true, ManagedBy: by,
			API: &ai.APIConfig{Endpoint: "http://127.0.0.1:9/v1", Model: "m", KeyRef: "env:PLAIN_KEY_VAR"}}
	}
	if _, err := buildTarget(mk("file"), d.resolver(""), d, ""); err != nil {
		t.Errorf("file target with a plain variable: %v", err)
	}
	if _, err := buildTarget(mk("ui"), d.resolver(""), d, ""); err == nil {
		t.Error("a saved target read a variable outside PANOPTICON_INT_")
	}
}

// A file target whose host network.allow does not let through is logged once,
// naming the host.
func TestWarnsForFileTargetOutsideAllow(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	g := &integrations.Guard{Resolver: fixedAddr{netip.MustParseAddr("203.0.113.10")}}
	g.SetAllowList(nil, nil)
	cfg := config.Config{}
	cfg.AI.Targets = []config.AITarget{
		{ID: "a1", Type: "anthropic", Enabled: true, ManagedBy: "file", API: &config.AIAPI{}},
		{ID: "a2", Type: "anthropic", Enabled: true, ManagedBy: "ui", API: &config.AIAPI{Endpoint: "https://other.example.net"}},
	}
	warnOutsideAllow(cfg, aiDeps{Log: log, Guard: g})
	out := buf.String()
	if strings.Count(out, "outside network.allow") != 1 || !strings.Contains(out, "api.anthropic.com") || strings.Contains(out, "other.example.net") {
		t.Errorf("log:\n%s", out)
	}
	buf.Reset()
	g.SetAllowList(nil, []string{"api.anthropic.com"})
	warnOutsideAllow(cfg, aiDeps{Log: log, Guard: g})
	if buf.Len() != 0 {
		t.Errorf("warned for a listed host: %s", buf.String())
	}
}

type fixedAddr struct{ a netip.Addr }

func (f fixedAddr) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{f.a}, nil
}
