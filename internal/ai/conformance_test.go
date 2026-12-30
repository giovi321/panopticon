package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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
	if fails := RunConformance(context.Background(), r, "/usr/local/bin/runner", 0); len(fails) != 0 {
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

const goodGateProbe = `{"v":1,"status":"ok","result":"","runner":"fake/1","kinds":["panopticon.triage","panopticon.notify-gate","panopticon.probe"]}`
const goodGateReply = `{"v":1,"status":"ok","result":"[{\"event\":101,\"decision\":\"hold\",\"reason\":\"disk is slowly filling\"},{\"event\":102,\"decision\":\"notify\",\"reason\":\"host is down\"}]","runner":"fake/1"}`

// wantEvents is a stand-in for the gate package's reply parser: the reply
// must name every wanted id.
func wantEvents(text string, want []int64) error {
	for _, id := range want {
		if !strings.Contains(text, fmt.Sprintf(`"event":%d`, id)) {
			return fmt.Errorf("no answer for event %d", id)
		}
	}
	return nil
}

func gateRunner(t *testing.T, probe, reply string) (*aitest.Fixture, Runner) {
	t.Helper()
	f := aitest.Start(t)
	f.Gate.Reply = func(_ string, stdin []byte) string {
		var p struct{ Kind string }
		_ = json.Unmarshal(stdin, &p)
		if p.Kind == KindProbe {
			return probe + "\n"
		}
		return "thinking...\n" + reply + "\n"
	}
	r, err := NewSSHRunner(f.Host, f.Port, "triage", plainKey(f.KeyPEM), HostKeys{Pinned: f.KnownHostsLine})
	if err != nil {
		t.Fatal(err)
	}
	return f, r
}

func TestConformanceNotifyGateFixture(t *testing.T) {
	f, r := gateRunner(t, goodGateProbe, goodGateReply)
	if fails := RunConformanceKind(context.Background(), r, "", 0, KindNotifyGate, wantEvents); len(fails) != 0 {
		t.Fatalf("good gate runner failed: %v", fails)
	}
	var p map[string]any
	if err := json.Unmarshal(f.Gate.Stdin()[1], &p); err != nil {
		t.Fatal(err)
	}
	events, _ := p["events"].([]any)
	if p["kind"] != KindNotifyGate || len(events) != 2 || p["instructions"] == "" || p["bundle"] == "" || p["deadline_s"] == nil {
		t.Errorf("gate payload %v", p)
	}
}

func TestConformanceNotifyGateFailures(t *testing.T) {
	for _, tc := range []struct{ name, probe, reply, want string }{
		{"probe without the kind", goodProbe, goodGateReply, "probe kinds does not list " + KindNotifyGate},
		{"reply misses an event", goodGateProbe, `{"v":1,"status":"ok","result":"[{\"event\":101,\"decision\":\"hold\",\"reason\":\"x\"}]"}`, "result is not a valid gate reply: no answer for event 102"},
		{"refused", goodGateProbe, `{"v":1,"status":"refused","result":"unknown kind"}`, KindNotifyGate + ": status is refused"},
		{"empty result", goodGateProbe, `{"v":1,"status":"ok","result":""}`, "field result is empty"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, r := gateRunner(t, tc.probe, tc.reply)
			fails := strings.Join(RunConformanceKind(context.Background(), r, "", 0, KindNotifyGate, wantEvents), "\n")
			if !strings.Contains(fails, tc.want) {
				t.Errorf("fails %q lack %q", fails, tc.want)
			}
		})
	}
	if fails := RunConformanceKind(context.Background(), nil, "", 0, KindNotifyGate, nil); len(fails) != 1 || !strings.Contains(fails[0], "no reply parser") {
		t.Errorf("no parser: %v", fails)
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
	fails := RunConformance(context.Background(), r, "", 0)
	if len(fails) < 2 || !strings.HasPrefix(fails[0], KindProbe+": ") || !strings.Contains(strings.Join(fails, "\n"), KindTriage+": field status is missing") {
		t.Errorf("fails %v", fails)
	}
}

func TestRunnersAreShellcheckClean(t *testing.T) {
	sc, err := exec.LookPath("shellcheck")
	if err != nil {
		// CI must run this; a skip there would pass unnoticed.
		if os.Getenv("CI") != "" {
			t.Fatal("shellcheck is not on PATH")
		}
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
type localRunner struct {
	script string
	env    []string
}

func (l localRunner) Run(ctx context.Context, _ string, stdin []byte) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, "sh", l.script)
	cmd.Env = append(os.Environ(), l.env...)
	cmd.Stdin = bytes.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	return out.Bytes(), errb.Bytes(), err
}

// stubCLI is a stand-in for a runner's CLI. STUB_MODE selects ok, big (a reply
// over 200 KiB), limit (a usage limit and exit 1) or fail (another failure
// and exit 1); STUB_ARGV and STUB_STDIN name files that record the call.
var stubCLIs = map[string]string{
	"claude-code.sh": `
case "$1" in --version) echo "9.9.9"; exit 0;; esac
[ -n "${STUB_ARGV:-}" ] && printf '%s\n' "$@" >"$STUB_ARGV"
cat >"${STUB_STDIN:-/dev/null}"
case "${STUB_MODE:-ok}" in
ok) echo '{"type":"result","is_error":false,"result":"stub answer","session_id":"aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee","total_cost_usd":0.01}';;
big) printf '{"is_error":false,"result":"%s"}\n' "$(head -c 250000 /dev/zero | tr '\0' a)";;
limit) echo '{"is_error":true,"result":"Claude usage limit reached"}'; exit 1;;
fail) echo '{"is_error":true,"result":"something broke"}'; exit 1;;
nojson) echo "oops not json" >&2; exit 1;;
esac`,
	"codex.sh": `
case "$1" in --version) echo "9.9.9"; exit 0;; esac
cat >/dev/null
out=
while [ $# -gt 0 ]; do [ "$1" = "--output-last-message" ] && { shift; out=$1; }; shift; done
case "${STUB_MODE:-ok}" in
ok) echo "stub answer" >"$out";;
big) head -c 250000 /dev/zero | tr '\0' a >"$out";;
limit) echo "429 rate limit exceeded" >&2; exit 1;;
fail) echo "something broke" >&2; exit 1;;
esac`,
	"gemini.sh": `
case "$1" in --version) echo "9.9.9"; exit 0;; esac
cat >/dev/null
case "${STUB_MODE:-ok}" in
ok) echo '{"response":"stub answer"}';;
big) printf '{"response":"%s"}\n' "$(head -c 250000 /dev/zero | tr '\0' a)";;
limit) echo '{"error":{"message":"quota exceeded"}}'; exit 1;;
fail) echo '{"error":{"message":"something broke"}}'; exit 1;;
esac`,
}

const (
	stubSession = "11111111-2222-4333-8444-555555555555"
	stubReview  = `{"v":1,"kind":"panopticon.smart-review","session":"` + stubSession + `","instructions":"the system rules","bundle":"the data","deadline_s":60}`
	stubGate    = `{"v":1,"kind":"panopticon.notify-gate","session":"` + stubSession + `","instructions":"the gate rules","bundle":"the batch","events":[101,102],"mode":"late_review","deadline_s":60}`
	stubTriage  = `{"v":1,"kind":"panopticon.triage","session":"` + stubSession + `","issue":{"ref":"L1","title":"t"},"bundle":"b","deadline_s":60}`
)

func TestReferenceRunners(t *testing.T) {
	for _, bin := range []string{"sh", "jq"} {
		if _, err := exec.LookPath(bin); err != nil {
			// CI must run these; a skip there would pass unnoticed.
			if os.Getenv("CI") != "" {
				t.Fatal(bin + " is not on PATH")
			}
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
			run := func(mode, req string, extra ...string) Answer {
				t.Helper()
				r := localRunner{script: script, env: append([]string{"RUNNER_CLI=" + cli, "STUB_MODE=" + mode}, extra...)}
				out, _, err := r.Run(context.Background(), "", []byte(req))
				if err != nil {
					t.Fatalf("%s: %v", mode, err)
				}
				a, perr := ParseRunnerOutput(out)
				if perr != nil {
					t.Fatalf("%s: %v; stdout %.200q", mode, perr, out)
				}
				return a
			}
			isClaude := name == "claude-code.sh"

			if fails := RunConformance(context.Background(), localRunner{script: script, env: []string{"RUNNER_CLI=" + cli}}, "", 0); len(fails) != 0 {
				t.Errorf("fails %v", fails)
			}
			if a := run("ok", `{"v":1,"kind":"panopticon.other","session":"`+stubSession+`"}`); a.Status != StatusRefused {
				t.Errorf("unknown kind: %+v", a)
			}
			if a := run("ok", `{"v":2,"kind":"panopticon.probe"}`); a.Status != StatusRefused {
				t.Errorf("version 2: %+v", a)
			}
			if a := run("ok", `{"v":1,"kind":"panopticon.triage","bundle":"b","deadline_s":5}`); a.Status != StatusRefused {
				t.Errorf("short deadline: %+v", a)
			}
			// "Test connection" sends the probe with deadline_s 15, under the
			// minimum of a run; the probe is answered all the same.
			if a := run("ok", `{"v":1,"kind":"panopticon.probe","deadline_s":15}`); a.Status != StatusOK || len(a.Kinds) == 0 {
				t.Errorf("probe at deadline_s 15: %+v", a)
			}
			if a := run("ok", `not json`); a.Status != StatusFailed {
				t.Errorf("bad payload: %+v", a)
			}
			if a := run("ok", `{"v":1,"kind":"panopticon.triage","bundle":"b","model":"--dangerously-skip-permissions"}`); a.Status != StatusFailed {
				t.Errorf("option as model: %+v", a)
			}

			// A reply over 128 KiB still gets a reply line, cut to 100000 bytes.
			if a := run("big", stubTriage); a.Status != StatusOK || len(a.Text) < 90000 || len(a.Text) > 100000 {
				t.Errorf("big reply: status %s, %d bytes", a.Status, len(a.Text))
			}
			if a := run("big", stubTriage); !strings.HasSuffix(a.Text, "[reply cut at 100000 bytes]") {
				t.Errorf("a cut triage reply has no marker: %.40q", a.Text[max(0, len(a.Text)-40):])
			}
			for _, d := range []string{`-5`, `"60"`} {
				if a := run("ok", `{"v":1,"kind":"panopticon.triage","bundle":"b","deadline_s":`+d+`}`); a.Status != StatusRefused {
					t.Errorf("deadline_s %s: %+v", d, a)
				}
			}
			// A usage limit is busy and a failure is an error, both with the reason.
			if a := run("limit", stubTriage); a.Status != StatusBusy {
				t.Errorf("limit: %+v", a)
			}
			if a := run("fail", stubTriage); a.Status != StatusFailed || !strings.Contains(a.Text, "something broke") {
				t.Errorf("fail: %+v", a)
			}

			if isClaude {
				if a := run("big", stubReview); a.Status != StatusFailed || !strings.Contains(a.Text, "not cut") {
					t.Errorf("big review: status %s %.80q", a.Status, a.Text)
				}
				if a := run("nojson", stubTriage); a.Status != StatusFailed || !strings.Contains(a.Text, "oops not json") {
					t.Errorf("non-JSON exit 1: %+v", a)
				}
				long, _ := json.Marshal(strings.Repeat("a", 100001))
				req := `{"v":1,"kind":"panopticon.smart-review","bundle":"b","instructions":` + string(long) + `}`
				if a := run("ok", req); a.Status != StatusFailed || !strings.Contains(a.Text, "instructions") {
					t.Errorf("long instructions: %+v", a)
				}
				argv, stdin := filepath.Join(dir, "argv"), filepath.Join(dir, "stdin")
				a := run("ok", stubReview, "STUB_ARGV="+argv, "STUB_STDIN="+stdin)
				if a.Status != StatusOK || a.Text != "stub answer" || a.Session != "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee" {
					t.Errorf("review: %+v", a)
				}
				got, _ := os.ReadFile(argv)
				for _, want := range []string{"--system-prompt\nthe system rules\n", "--tools\n\n", "--strict-mcp-config", "--disallowedTools\nRead\n", "--session-id\n" + stubSession} {
					if !strings.Contains(string(got), want) {
						t.Errorf("review argv lacks %q:\n%s", want, got)
					}
				}
				if in, _ := os.ReadFile(stdin); string(in) != "the data" {
					t.Errorf("review stdin %q", in)
				}
				// A gate decision runs like a review: instructions as the
				// system prompt, the bundle on stdin, no tools; events and
				// mode are not passed to the CLI.
				if a := run("big", stubGate); a.Status != StatusFailed || !strings.Contains(a.Text, "not cut") {
					t.Errorf("big gate reply: status %s %.80q", a.Status, a.Text)
				}
				if a := run("ok", `{"v":1,"kind":"panopticon.notify-gate","bundle":"b"}`); a.Status != StatusFailed || !strings.Contains(a.Text, "instructions") {
					t.Errorf("gate without instructions: %+v", a)
				}
				a = run("ok", stubGate, "STUB_ARGV="+argv, "STUB_STDIN="+stdin)
				if a.Status != StatusOK || a.Text != "stub answer" {
					t.Errorf("gate: %+v", a)
				}
				got, _ = os.ReadFile(argv)
				for _, want := range []string{"--system-prompt\nthe gate rules\n", "--tools\n\n", "--strict-mcp-config", "--disallowedTools\nRead\n"} {
					if !strings.Contains(string(got), want) {
						t.Errorf("gate argv lacks %q:\n%s", want, got)
					}
				}
				if strings.Contains(string(got), "late_review") || strings.Contains(string(got), "101") {
					t.Errorf("gate argv carries request fields:\n%s", got)
				}
				if in, _ := os.ReadFile(stdin); string(in) != "the batch" {
					t.Errorf("gate stdin %q", in)
				}
				run("ok", stubTriage, "STUB_ARGV="+argv)
				got, _ = os.ReadFile(argv)
				if !strings.Contains(string(got), "--strict-mcp-config") || !strings.Contains(string(got), "--disallowedTools\nWrite\nEdit\nNotebookEdit\nBash") || strings.Contains(string(got), "--tools") {
					t.Errorf("triage argv:\n%s", got)
				}
			} else {
				if a := run("ok", stubReview); a.Status != StatusRefused {
					t.Errorf("review: %+v", a)
				}
				if a := run("ok", stubGate); a.Status != StatusRefused {
					t.Errorf("gate: %+v", a)
				}
				out, _, _ := localRunner{script: script, env: []string{"RUNNER_CLI=" + cli}}.Run(context.Background(), "", []byte(`{"v":1,"kind":"panopticon.probe"}`))
				if strings.Contains(string(out), KindSmartReview) || strings.Contains(string(out), KindNotifyGate) {
					t.Errorf("probe advertises a review or a gate decision: %s", out)
				}
			}
		})
	}
}

func TestRunnerNameShapes(t *testing.T) {
	for _, raw := range []string{
		`{"v":1,"status":"ok","runner":{"name":"triage-run","version":"2"},"kinds":["panopticon.triage"]}`,
		`{"v":1,"status":"ok","runner":"triage-run 2","kinds":["panopticon.triage"]}`,
	} {
		a, err := ParseRunnerOutput([]byte(raw))
		if err != nil || a.Runner != "triage-run 2" {
			t.Errorf("%s: runner %q err %v", raw, a.Runner, err)
		}
		if fails := CheckReply(KindProbe, a, []byte(raw)); len(fails) != 0 {
			t.Errorf("%s: %v", raw, fails)
		}
	}
	if _, err := ParseRunnerOutput([]byte(`{"v":1,"status":"ok","runner":5}`)); err == nil {
		t.Error("a number is not a runner name")
	}
}
