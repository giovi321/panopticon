package ai

import (
	"strings"
	"testing"
)

func api(typ string, cap float64, in, out float64) TargetConfig {
	return TargetConfig{
		ID: "t1", Type: typ, Enabled: true, DailyCapUSD: cap,
		API: &APIConfig{Model: "m1", KeyRef: "env:PANOPTICON_INT_K", TokensPerRun: 100000, InUSDPerMTok: in, OutUSDPerMTok: out},
	}
}

func TestPaidNeedsCap(t *testing.T) {
	err := Validate(api(TypeAnthropic, 0, 3, 15))
	if err == nil || !strings.Contains(err.Error(), "daily_cap_usd") {
		t.Fatalf("err = %v", err)
	}
	if err := Validate(api(TypeAnthropic, 5, 3, 15)); err != nil {
		t.Fatalf("with cap: %v", err)
	}
	disabled := api(TypeAnthropic, 0, 0, 0)
	disabled.Enabled = false
	if err := Validate(disabled); err != nil {
		t.Fatalf("a disabled target needs no cap: %v", err)
	}
}

func TestPaidNeedsPricesOrReporter(t *testing.T) {
	err := Validate(api(TypeOpenAI, 5, 0, 0))
	if err == nil || !strings.Contains(err.Error(), "in_usd_per_mtok") {
		t.Fatalf("openai without prices: %v", err)
	}
	if err := Validate(api(TypeOpenRouter, 5, 0, 0)); err != nil {
		t.Fatalf("openrouter reports cost: %v", err)
	}
	if err := Validate(api(TypeOpenRouter, 0, 0, 0)); err == nil {
		t.Fatal("openrouter still needs a cap")
	}
}

func TestFreeEndpointsNeedNoCap(t *testing.T) {
	o := TargetConfig{ID: "local", Type: TypeOllama, Enabled: true, API: &APIConfig{Endpoint: "http://192.0.2.7:11434", Model: "m1"}}
	if err := Validate(o); err != nil {
		t.Fatalf("ollama: %v", err)
	}
	c := TargetConfig{ID: "proxy", Type: TypeOpenAICompatible, Enabled: true, API: &APIConfig{Endpoint: "https://llm.example.net/v1", Model: "m1"}}
	if err := Validate(c); err != nil {
		t.Fatalf("openai-compatible without prices: %v", err)
	}
	c.API.InUSDPerMTok = 1
	if err := Validate(c); err == nil {
		t.Fatal("openai-compatible with prices spends money and needs a cap")
	}
}

func TestSmartReviewRefusesWebhook(t *testing.T) {
	for _, typ := range []string{TypeWebhook, TypeMQTT} {
		if TasksAccept(TaskSmartReview, typ) {
			t.Errorf("smart-review accepts %s", typ)
		}
		if !TasksAccept(TaskTriage, typ) {
			t.Errorf("triage refuses %s", typ)
		}
	}
	for _, typ := range Types {
		if typ != TypeWebhook && typ != TypeMQTT && !TasksAccept(TaskSmartReview, typ) {
			t.Errorf("smart-review refuses %s", typ)
		}
	}
	if TasksAccept(TaskTriage, "carrier-pigeon") {
		t.Error("an unknown type is accepted")
	}
}

func TestValidateShape(t *testing.T) {
	good := TargetConfig{ID: "a1", Type: TypeSSHAgent, Enabled: true,
		SSH: &SSHConfig{Host: "host1", KeyRef: "file:/secrets/k", PinnedHostKey: "host1 ssh-ed25519 AAAA"}}
	if err := Validate(good); err != nil {
		t.Fatal(err)
	}
	for name, mut := range map[string]func(*TargetConfig){
		"no id":          func(x *TargetConfig) { x.ID = "" },
		"unknown type":   func(x *TargetConfig) { x.Type = "pigeon" },
		"wrong section":  func(x *TargetConfig) { x.API = &APIConfig{} },
		"no host key":    func(x *TargetConfig) { x.SSH.PinnedHostKey = "" },
		"no key":         func(x *TargetConfig) { x.SSH.KeyRef = "" },
		"negative cap":   func(x *TargetConfig) { x.DailyCapUSD = -1 },
		"bad port":       func(x *TargetConfig) { x.SSH.Port = 70000 },
		"negative timer": func(x *TargetConfig) { x.Timeout = -1 },
	} {
		x := good
		s := *good.SSH
		x.SSH = &s
		mut(&x)
		if err := Validate(x); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	w := TargetConfig{ID: "w1", Type: TypeWebhook, Enabled: true, Webhook: &WebhookConfig{URL: "ftp://example.net/x", SecretRef: "env:S"}}
	if err := Validate(w); err == nil {
		t.Error("webhook with an ftp URL accepted")
	}
	a := api(TypeAnthropic, 5, 3, 15)
	a.API.Tools = "write"
	if err := Validate(a); err == nil {
		t.Error("tools write accepted")
	}
	a.API.Tools = "read-write"
	if err := Validate(a); err != nil {
		t.Errorf("tools read-write: %v", err)
	}
}

func TestTasksAcceptRefusesUnknown(t *testing.T) {
	if TasksAccept(TaskSmartReview, "pigeon") || TasksAccept(TaskTriage, "pigeon") {
		t.Error("an unknown type is accepted")
	}
	if TasksAccept("nope", TypeOllama) {
		t.Error("an unknown task is accepted")
	}
	if !TasksAccept(TaskSmartReview, TypeSSHAgent) || !TasksAccept(TaskTriage, TypeWebhook) {
		t.Error("a known pair is refused")
	}
}

func TestEndpointMustBeHTTPURL(t *testing.T) {
	for _, ep := range []string{"ftp://example.net", "example.net:11434", "http://", "not a url"} {
		o := TargetConfig{ID: "local", Type: TypeOllama, Enabled: true, API: &APIConfig{Endpoint: ep, Model: "m1"}}
		if err := Validate(o); err == nil || !strings.Contains(err.Error(), "endpoint") {
			t.Errorf("%q: %v", ep, err)
		}
	}
	o := TargetConfig{ID: "local", Type: TypeOllama, Enabled: true, API: &APIConfig{Endpoint: "http://192.0.2.7:11434", Model: "m1"}}
	if err := Validate(o); err != nil {
		t.Error(err)
	}
}

// Unmetered targets are allowed without a cap; the cap cannot be enforced on
// them, and the page says so.
func TestCapEnforceable(t *testing.T) {
	for typ, want := range map[string]bool{
		TypeAnthropic: true, TypeOpenAI: true, TypeOpenRouter: true,
		TypeOllama: false, TypeSSHAgent: false, TypeWebhook: false, TypeMQTT: false,
	} {
		if got := CapEnforceable(TargetConfig{Type: typ}); got != want {
			t.Errorf("%s = %v", typ, got)
		}
	}
	c := TargetConfig{Type: TypeOpenAICompatible, API: &APIConfig{}}
	if CapEnforceable(c) {
		t.Error("openai-compatible without prices is unmetered")
	}
	c.API.InUSDPerMTok = 1
	if !CapEnforceable(c) {
		t.Error("openai-compatible with prices is metered")
	}
}

func TestPaidNeedsTokensPerRun(t *testing.T) {
	tg := api(TypeAnthropic, 5, 3, 15)
	tg.API.TokensPerRun = 0
	err := Validate(tg)
	if err == nil || !strings.Contains(err.Error(), "tokens_per_run") {
		t.Fatalf("a paid target with a cap and no token bound: %v", err)
	}
	tg.Enabled = false
	if err := Validate(tg); err != nil {
		t.Fatalf("a disabled target needs no token bound: %v", err)
	}
	free := api(TypeOllama, 0, 0, 0)
	free.API.TokensPerRun = 0
	free.API.Endpoint = "http://127.0.0.1:11434"
	if err := Validate(free); err != nil {
		t.Fatalf("an unmetered target needs no token bound: %v", err)
	}
}
