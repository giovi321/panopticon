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

// The targets of a base config (a config file not imported yet), and the old
// block's, are stamped ai.ManagedBase and read keys with the config file's
// rules; saved ones are stamped "ui" and read them
// with the integrations' rules (PANOPTICON_INT_ variables only).
func TestKeyRulesFollowTheStamp(t *testing.T) {
	t.Setenv("PLAIN_KEY_VAR", "sk-one")
	d := aiDeps{Log: quietLog, Guard: &integrations.Guard{}}
	mk := func(by string) ai.TargetConfig {
		return ai.TargetConfig{ID: "t1", Type: ai.TypeOpenAICompatible, Enabled: true, ManagedBy: by,
			API: &ai.APIConfig{Endpoint: "http://127.0.0.1:9/v1", Model: "m", KeyRef: "env:PLAIN_KEY_VAR"}}
	}
	if _, err := buildTarget(mk(ai.ManagedBase), d.resolver(""), d, ""); err != nil {
		t.Errorf("base target with a plain variable: %v", err)
	}
	if _, err := buildTarget(mk("ui"), d.resolver(""), d, ""); err == nil || !strings.Contains(err.Error(), "may only read variables named PANOPTICON_INT_") {
		t.Errorf("a saved target read a variable outside PANOPTICON_INT_: %v", err)
	}
}

// A file target whose host network.allow does not let through is logged once,
// naming the host.
func TestWarnsForFileTargetOutsideAllow(t *testing.T) {
	resetOutsideAllowWarned()
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	g := &integrations.Guard{Resolver: fixedAddr{netip.MustParseAddr("203.0.113.10")}}
	g.SetAllowList(nil, nil)
	cfg := config.Config{}
	cfg.AI.Targets = []config.AITarget{
		{ID: "a1", Type: "anthropic", Enabled: true, ManagedBy: ai.ManagedBase, API: &config.AIAPI{}},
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

func resetOutsideAllowWarned() {
	outsideAllowWarned.Lock()
	outsideAllowWarned.seen = map[string]bool{}
	outsideAllowWarned.Unlock()
}

// The warning is logged once for a target and host however often the routing
// is rebuilt, and again after the host has passed and then regressed.
func TestWarnsOncePerTargetAndHost(t *testing.T) {
	resetOutsideAllowWarned()
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	g := &integrations.Guard{Resolver: fixedAddr{netip.MustParseAddr("203.0.113.10")}}
	g.SetAllowList(nil, nil)
	cfg := config.Config{}
	cfg.AI.Targets = []config.AITarget{{ID: "a1", Type: "anthropic", Enabled: true, ManagedBy: ai.ManagedBase, API: &config.AIAPI{}}}
	d := aiDeps{Log: log, Guard: g}
	for i := 0; i < 3; i++ {
		warnOutsideAllow(cfg, d)
	}
	if n := strings.Count(buf.String(), "outside network.allow"); n != 1 {
		t.Fatalf("warned %d times for three rebuilds", n)
	}
	g.SetAllowList(nil, []string{"api.anthropic.com"})
	warnOutsideAllow(cfg, d) // passes: the pair is forgotten
	g.SetAllowList(nil, nil)
	warnOutsideAllow(cfg, d)
	if n := strings.Count(buf.String(), "outside network.allow"); n != 2 {
		t.Errorf("warned %d times, want a second warning after the regression", n)
	}
}

type fixedAddr struct{ a netip.Addr }

func (f fixedAddr) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{f.a}, nil
}

// A saved ssh-agent row may name a known_hosts file only as a plain file name
// in the integrations folder; a file target may name any path.
func TestSavedKnownHostsFollowsKeyRule(t *testing.T) {
	t.Setenv("PANOPTICON_INT_KEY", "not-a-key")
	d := aiDeps{Log: quietLog, Guard: &integrations.Guard{}}
	mk := func(by, ref string) ai.TargetConfig {
		return ai.TargetConfig{ID: "t1", Type: ai.TypeSSHAgent, Enabled: true, ManagedBy: by,
			SSH: &ai.SSHConfig{Host: "host1.example.net", KeyRef: "env:PANOPTICON_INT_KEY", KnownHostsRef: ref}}
	}
	for _, ref := range []string{"file:/etc/known_hosts", "file:../known_hosts", "file:a/b"} {
		_, err := buildTarget(mk("ui", ref), d.resolver("/srv/secrets"), d, "/srv/secrets")
		if err == nil || !strings.Contains(err.Error(), "may only name a file") {
			t.Errorf("%s on a saved row: %v", ref, err)
		}
	}
	_, err := buildTarget(mk(ai.ManagedBase, "file:/etc/known_hosts"), d.resolver("/srv/secrets"), d, "/srv/secrets")
	if err != nil && strings.Contains(err.Error(), "may only name a file") {
		t.Errorf("a base target was held to the saved-row rule: %v", err)
	}
}
