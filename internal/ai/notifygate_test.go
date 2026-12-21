package ai

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestNotifyGateTaskSkipsWebhookAndMQTT(t *testing.T) {
	for _, typ := range Types {
		want := typ != TypeWebhook && typ != TypeMQTT
		if got := TasksAccept(TaskNotifyGate, typ); got != want {
			t.Errorf("TasksAccept(notify-gate, %s) = %v, want %v", typ, got, want)
		}
	}
	if opts := optionsOf(TaskNotifyGate); !opts.NeedsAnswerInCall || opts.CapShareKey != "ai.tasks.notify-gate.cap_share" {
		t.Errorf("options %+v", opts)
	}
	// A target that answers later (a webhook or MQTT target) is passed over.
	a := &fakeTarget{id: "a", err: ErrDeferred}
	b := &fakeTarget{id: "b", inCall: true, ans: ok("[]", 0)}
	r, _ := newRouter(newSpend(), 0, entry(a, 0), entry(b, 0))
	r.Set(Routing{Targets: []Entry{entry(a, 0), entry(b, 0)}, Tasks: map[string][]string{TaskNotifyGate: {"a", "b"}}})
	if got := r.TaskTargets(TaskNotifyGate); len(got) != 1 || got[0] != "b" {
		t.Errorf("TaskTargets = %v, want [b]", got)
	}
	if _, id, err := r.Run(context.Background(), TaskNotifyGate, Request{Kind: KindNotifyGate}); err != nil || id != "b" || a.runs != 0 {
		t.Errorf("run went to %q (%v), a ran %d", id, err, a.runs)
	}
}

func TestNotifyGateCapShare(t *testing.T) {
	sp := newSpend()
	a := &fakeTarget{id: "a", inCall: true, ans: ok("[]", 0.2)}
	r := NewRouter(sp)
	r.Now = func() time.Time { return time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC) }
	var asked string
	r.CapShare = func(key string) float64 { asked = key; return 0.2 }
	r.Set(Routing{Targets: []Entry{entry(a, 1.0)}, Tasks: map[string][]string{TaskNotifyGate: {"a"}}})
	if _, _, err := r.Run(context.Background(), TaskNotifyGate, Request{Kind: KindNotifyGate}); err != nil {
		t.Fatalf("first run: %v", err)
	}
	if asked != "ai.tasks.notify-gate.cap_share" {
		t.Errorf("share read from %q", asked)
	}
	_, _, err := r.Run(context.Background(), TaskNotifyGate, Request{Kind: KindNotifyGate})
	var re *RunError
	if !errors.As(err, &re) || !re.Capped || !strings.Contains(err.Error(), "share") || a.runs != 1 {
		t.Fatalf("second run: err %v, runs %d; want a capped refusal naming the share", err, a.runs)
	}
}

func TestNotifyGatePromptHasNoTools(t *testing.T) {
	req := Request{Kind: KindNotifyGate, Fields: map[string]any{"instructions": "Decide whether to page.", "bundle": "event 7: raised"}}
	p := buildPrompt(req, "rw")
	if p.tools {
		t.Error("tools offered")
	}
	if p.system != "Decide whether to page." {
		t.Errorf("system %q", p.system)
	}
	if !strings.HasPrefix(p.user, "Decide for each event in this batch. Reply with the JSON array only.\n\n") || !strings.HasSuffix(p.user, "event 7: raised") {
		t.Errorf("user %q", p.user)
	}
	if p.bundle != "" || strings.Contains(p.systemText(), "event 7") {
		t.Errorf("the bundle must ride in the user turn only: %q", p.systemText())
	}
}

// The gate's model hint names a runner model; an API target uses its own.
func TestNotifyGateAPIUsesOwnModel(t *testing.T) {
	var rec recorder
	g, ep := provider(t, answerFor(TypeOpenAI, &rec))
	tg, err := NewAPITarget(apiCfg(TypeOpenAI, ep), keyText("k"), g, WithTools(toolsRW()))
	if err != nil {
		t.Fatal(err)
	}
	req := Request{Kind: KindNotifyGate, Session: "s1", Model: "sonnet",
		Fields: map[string]any{"instructions": "Decide.", "bundle": "event 7"}}
	if _, err := tg.Run(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if len(rec.bodies) != 1 {
		t.Fatalf("%d requests", len(rec.bodies))
	}
	b := rec.bodies[0]
	if b["model"] != "m1" {
		t.Errorf("model %v, want the target's own", b["model"])
	}
	if len(toolNames(b)) != 0 {
		t.Errorf("tools sent: %v", b["tools"])
	}
}
