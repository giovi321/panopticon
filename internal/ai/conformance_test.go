package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/ai/aitest"
)

const goodTriage = `{"v":1,"status":"ok","result":"likely a log volume; check du on host1","session_id":"s1","cost_usd":0.02,"runner":"fake/1"}`
const goodProbe = `{"v":1,"status":"ok","result":"","runner":"fake/1","kinds":["panopticon.triage","panopticon.smart-review","panopticon.probe"]}`

func check(t *testing.T, kind, raw string) []string {
	t.Helper()
	a, _ := ParseRunnerOutput([]byte(raw))
	return CheckReply(kind, a, []byte(raw))
}

func TestConformanceGoodRunner(t *testing.T) {
	f := aitest.Start(t)
	f.Gate.Reply = func(_ string, stdin []byte) string {
		var p struct{ Kind string }
		_ = json.Unmarshal(stdin, &p)
		if p.Kind == KindProbe {
			return "banner\n" + goodProbe + "\n"
		}
		return "thinking...\n" + goodTriage + "\n"
	}
	r, err := NewSSHRunner(f.Host, f.Port, "triage", plainKey(f.KeyPEM), HostKeys{Pinned: f.KnownHostsLine})
	if err != nil {
		t.Fatal(err)
	}
	if fails := RunConformance(context.Background(), r, "/usr/local/bin/runner"); len(fails) != 0 {
		t.Errorf("good runner failed: %v", fails)
	}
	if got := len(f.Gate.Commands()); got != 2 {
		t.Fatalf("commands %v", f.Gate.Commands())
	}
	var p map[string]any
	if err := json.Unmarshal(f.Gate.Stdin()[1], &p); err != nil {
		t.Fatal(err)
	}
	if p["kind"] != KindTriage || p["bundle"] == "" || p["issue"] == nil || p["deadline_s"] == nil {
		t.Errorf("triage payload %v", p)
	}
	for _, tc := range []struct{ kind, raw string }{{KindTriage, goodTriage}, {KindProbe, goodProbe}} {
		if fails := check(t, tc.kind, tc.raw); len(fails) != 0 {
			t.Errorf("%s: %v", tc.kind, fails)
		}
	}
}

func TestConformanceMissingStatus(t *testing.T) {
	fails := check(t, KindTriage, `{"v":1,"result":"an answer"}`)
	if len(fails) != 1 || !strings.Contains(fails[0], "status") {
		t.Errorf("fails %v", fails)
	}
}

func TestConformanceFailures(t *testing.T) {
	for _, tc := range []struct{ name, kind, raw, want string }{
		{"not json", KindTriage, "plain text\n", "not one JSON object"},
		{"nothing", KindTriage, "\n", "printed nothing"},
		{"no v", KindTriage, `{"status":"ok","result":"x"}`, "field v is missing"},
		{"wrong v", KindTriage, `{"v":2,"status":"ok","result":"x"}`, "field v is not 1"},
		{"no result", KindTriage, `{"v":1,"status":"ok"}`, "field result is missing"},
		{"empty result", KindTriage, `{"v":1,"status":"ok","result":""}`, "field result is empty"},
		{"unknown status", KindTriage, `{"v":1,"status":"done","result":"x"}`, "not one of"},
		{"refused", KindTriage, `{"v":1,"status":"refused","result":"x"}`, "status is refused"},
		{"negative cost", KindTriage, `{"v":1,"status":"ok","result":"x","cost_usd":-1}`, "cost_usd"},
		{"probe without kinds", KindProbe, `{"v":1,"status":"ok","runner":"r/1"}`, "no kinds list"},
		{"probe without triage", KindProbe, `{"v":1,"status":"ok","runner":"r/1","kinds":["panopticon.probe"]}`, "does not list"},
		{"probe without runner", KindProbe, `{"v":1,"status":"ok","kinds":["panopticon.triage"]}`, "no runner name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fails := check(t, tc.kind, tc.raw)
			if len(fails) != 1 || !strings.Contains(fails[0], tc.want) {
				t.Errorf("fails %v, want one containing %q", fails, tc.want)
			}
		})
	}
}

func TestRunConformanceNamesKind(t *testing.T) {
	f := aitest.Start(t)
	f.Gate.Reply = func(string, []byte) string { return `{"v":1,"result":"x"}` + "\n" }
	r, err := NewSSHRunner(f.Host, f.Port, "triage", plainKey(f.KeyPEM), HostKeys{Pinned: f.KnownHostsLine})
	if err != nil {
		t.Fatal(err)
	}
	fails := RunConformance(context.Background(), r, "")
	if len(fails) < 2 || !strings.HasPrefix(fails[0], KindProbe+": ") || !strings.Contains(strings.Join(fails, "\n"), KindTriage+": field status is missing") {
		t.Errorf("fails %v", fails)
	}
}

func TestRunnersAreShellcheckClean(t *testing.T) {
	sc, err := exec.LookPath("shellcheck")
	if err != nil {
		t.Skip("shellcheck is not on PATH")
	}
	scripts, _ := filepath.Glob("../../contrib/runners/*.sh")
	if len(scripts) != 3 {
		t.Fatalf("scripts %v", scripts)
	}
	for _, s := range scripts {
		if out, err := exec.Command(sc, "-s", "sh", s).CombinedOutput(); err != nil {
			t.Errorf("%s:\n%s", s, out)
		}
	}
}

// localRunner runs a script on this machine, as the forced command would.
type localRunner struct{ script, cli string }

func (l localRunner) Run(ctx context.Context, _ string, stdin []byte) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, "sh", l.script)
	cmd.Env = append(os.Environ(), "RUNNER_CLI="+l.cli)
	cmd.Stdin = bytes.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	return out.Bytes(), errb.Bytes(), err
}

const stubBody = `
case "$1" in --version) echo "9.9.9"; exit 0;; esac
cat >/dev/null
`

var stubCLIs = map[string]string{
	"claude-code.sh": stubBody + `echo '{"type":"result","is_error":false,"result":"stub answer","session_id":"s-1","total_cost_usd":0.01,"duration_ms":5}'`,
	"codex.sh": stubBody + `while [ $# -gt 0 ]; do [ "$1" = "--output-last-message" ] && { shift; echo "stub answer" >"$1"; }; shift; done
echo "progress noise"`,
	"gemini.sh": stubBody + `echo '{"response":"stub answer"}'`,
}

func TestReferenceRunnersConform(t *testing.T) {
	for _, bin := range []string{"sh", "jq"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " is not on PATH")
		}
	}
	for name, body := range stubCLIs {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			cli := filepath.Join(dir, "cli")
			if err := os.WriteFile(cli, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			script, _ := filepath.Abs(filepath.Join("../../contrib/runners", name))
			r := localRunner{script: script, cli: cli}
			if fails := RunConformance(context.Background(), r, ""); len(fails) != 0 {
				t.Errorf("fails %v", fails)
			}
			// An unknown kind is refused, and a review is answered.
			out, _, err := r.Run(context.Background(), "", []byte(`{"v":1,"kind":"panopticon.other","session":"11111111-2222-4333-8444-555555555555"}`))
			if err != nil {
				t.Fatal(err)
			}
			if a, perr := ParseRunnerOutput(out); perr != nil || a.Status != StatusRefused {
				t.Errorf("unknown kind: %q %v", out, perr)
			}
			out, _, err = r.Run(context.Background(), "", []byte(`{"v":1,"kind":"panopticon.smart-review","session":"11111111-2222-4333-8444-555555555555","instructions":"review","bundle":"data","deadline_s":30}`))
			if a, perr := ParseRunnerOutput(out); err != nil || perr != nil || a.Status != StatusOK || a.Text != "stub answer" {
				t.Errorf("review: %q %v %v", out, err, perr)
			}
			// Not JSON on stdin is an error answer, not a crash.
			out, _, _ = r.Run(context.Background(), "", []byte("not json"))
			if a, perr := ParseRunnerOutput(out); perr != nil || a.Status != StatusFailed {
				t.Errorf("bad payload: %q %v", out, perr)
			}
		})
	}
}

