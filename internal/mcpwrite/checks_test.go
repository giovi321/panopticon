package mcpwrite_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/checks"
	"github.com/giovi321/panopticon/internal/mcpwrite"
	"github.com/giovi321/panopticon/internal/probe"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/triage"
)

// fakeChecks records the calls it was given.
type fakeChecks struct {
	calls []string
	until time.Time
	err   error
	res   *checks.TestResult // what TestRef answers, when set
}

func (f *fakeChecks) TestRef(_ context.Context, who, ref string) (checks.TestResult, error) {
	f.calls = append(f.calls, "test "+ref+" "+who)
	if f.res != nil {
		return *f.res, f.err
	}
	return checks.TestResult{Err: `Get "https://user:secret@files.example.org/?token=abc": refused`}, f.err
}

func (f *fakeChecks) Pause(ref string, until time.Time, note, who, source string) (store.CheckPause, error) {
	f.calls = append(f.calls, strings.Join([]string{"pause", ref, note, who, source}, " "))
	f.until = until
	node, id, _ := strings.Cut(ref, "/")
	return store.CheckPause{Node: node, Check: id, Until: until, Note: note, SetBy: who, Source: source}, f.err
}

func (f *fakeChecks) Resume(ref, who, source string) error {
	f.calls = append(f.calls, strings.Join([]string{"resume", ref, who, source}, " "))
	return f.err
}

func checksRig(t *testing.T) (*rig, *fakeChecks, *mcpwrite.Toolset) {
	f := &fakeChecks{}
	var ts *mcpwrite.Toolset
	r := newRigWith(t, true, func(_ *rig, w *mcpwrite.Toolset) { w.Checks = f; ts = w })
	return r, f, ts
}

func (r *rig) hasAudit(tool, who, outcome string) bool {
	return slices.ContainsFunc(r.audit(), func(a store.MCPAuditRow) bool {
		return a.Tool == tool && a.Actor == who && a.Outcome == outcome
	})
}

func TestTestCheckTakesRefOnly(t *testing.T) {
	r, f, _ := checksRig(t)
	r.refused("test_check", `{"ref":"orion/web","target":"http://192.0.2.1"}`, "unknown field")
	r.refused("test_check", `{}`, "ref is required")
	if len(f.calls) != 0 {
		t.Fatalf("calls %v", f.calls)
	}
	out := r.ok("test_check", `{"ref":"orion/web"}`)
	if len(f.calls) != 1 || f.calls[0] != "test orion/web ops-laptop" {
		t.Fatalf("calls %v", f.calls)
	}
	if strings.Contains(out, "secret") || strings.Contains(out, "abc") || !strings.Contains(out, "refused") {
		t.Fatalf("not masked: %s", out)
	}
	tool := toolMap(r)["test_check"]
	if tool["inputSchema"].(map[string]any)["additionalProperties"] != false {
		t.Fatalf("schema %v", tool["inputSchema"])
	}
}

func TestTestCheckGivesTriageNoBody(t *testing.T) {
	_, f, ts := checksRig(t)
	f.res = &checks.TestResult{OK: true, Detail: &probe.Detail{Status: 200, Body: "page text", Subject: "CN=files.example.org"}}
	tool, ok := ts.Find("test_check")
	if !ok {
		t.Fatal("no test_check")
	}
	for who, body := range map[string]bool{triage.ActorName: false, "Triage": false, "ops-laptop": true} {
		out, err := tool.Run(actor.With(context.Background(), who), json.RawMessage(`{"ref":"orion/web"}`))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out, "page text") != body || !strings.Contains(out, "200") || !strings.Contains(out, "CN=files.example.org") {
			t.Errorf("%s: %s", who, out)
		}
	}
	if f.res.Detail.Body != "page text" {
		t.Error("the service's result was changed")
	}
}

func TestCheckToolErrors(t *testing.T) {
	r, f, _ := checksRig(t)
	for _, err := range []error{checks.ErrBusy, checks.ErrRateLimited} {
		f.err = err
		r.refused("test_check", `{"ref":"orion/web"}`, err.Error())
	}
	f.err = fmt.Errorf(`%w: target "http://user:secret@files.example.org"`, checks.ErrInvalid)
	for name, args := range map[string]string{"test_check": `{"ref":"orion/web"}`, "pause_check": `{"ref":"orion/web"}`, "resume_check": `{"ref":"orion/web"}`} {
		text, isErr := r.call(name, args)
		if !isErr || strings.Contains(text, "secret") {
			t.Errorf("%s: %v %q", name, isErr, text)
		}
	}
	for _, a := range r.audit() {
		if strings.Contains(a.Error, "secret") {
			t.Errorf("audit row holds the password: %+v", a)
		}
	}
	f.err = checks.ErrNotFound
	r.refused("resume_check", `{"ref":"orion/web"}`, "not paused")
}

func TestPauseCheckAudited(t *testing.T) {
	r, f, _ := checksRig(t)
	r.ok("pause_check", `{"ref":"orion/web","for":"2h","note":"upgrade"}`)
	if f.calls[0] != "pause orion/web upgrade ops-laptop mcp" || !f.until.Equal(r.now.Add(2*time.Hour)) {
		t.Fatalf("calls %v until %v", f.calls, f.until)
	}
	if !r.hasAudit("pause_check", "ops-laptop", "ok") {
		t.Fatalf("audit %+v", r.audit())
	}
	// Neither until nor for: until resumed, as the API takes it.
	r.ok("pause_check", `{"ref":"orion/web"}`)
	if !f.until.IsZero() {
		t.Fatalf("until %v", f.until)
	}
	r.refused("pause_check", `{"ref":"orion/web","for":"1h","until":"2026-12-10T00:00:00Z"}`, "not both")
	r.refused("pause_check", `{"for":"1h"}`, "ref is required")

	r.ok("resume_check", `{"ref":"orion/web"}`)
	if f.calls[len(f.calls)-1] != "resume orion/web ops-laptop mcp" || !r.hasAudit("resume_check", "ops-laptop", "ok") {
		t.Fatalf("calls %v audit %+v", f.calls, r.audit())
	}
}

func TestPauseCheckTriageSource(t *testing.T) {
	r, f, ts := checksRig(t)
	ctx := actor.With(context.Background(), triage.ActorName)
	run := func(name, args string) error {
		tool, ok := ts.Find(name)
		if !ok {
			t.Fatalf("no %s", name)
		}
		_, err := tool.Run(ctx, json.RawMessage(args))
		return err
	}
	if err := run("pause_check", `{"ref":"orion/web","for":"2h"}`); err != nil {
		t.Fatal(err)
	}
	if err := run("resume_check", `{"ref":"orion/web"}`); err != nil {
		t.Fatal(err)
	}
	want := []string{"pause orion/web  triage triage", "resume orion/web triage triage"}
	if !slices.Equal(f.calls, want) {
		t.Fatalf("calls %q", f.calls)
	}
	// Triage does not silence a check without an end.
	for _, args := range []string{`{"ref":"orion/web"}`, `{"ref":"orion/web","for":"31d"}`} {
		if err := run("pause_check", args); err == nil || !strings.Contains(err.Error(), "triage") {
			t.Errorf("%s: %v", args, err)
		}
	}
	if len(f.calls) != 2 || !r.hasAudit("pause_check", "triage", "error") {
		t.Fatalf("calls %q", f.calls)
	}
}

func TestCheckToolsWithoutChecks(t *testing.T) {
	r := newRig(t, true)
	for _, name := range []string{"test_check", "pause_check", "resume_check"} {
		r.refused(name, `{"ref":"orion/web"}`, "checks are off")
	}
}

func TestCheckToolAnnotations(t *testing.T) {
	tools := toolMap(newRig(t, true))
	for name, idempotent := range map[string]bool{"test_check": false, "pause_check": true, "resume_check": true} {
		a := tools[name]["annotations"].(map[string]any)
		if a["readOnlyHint"] != false || a["destructiveHint"] != false || a["idempotentHint"] != idempotent {
			t.Errorf("%s annotations %v", name, a)
		}
	}
}
