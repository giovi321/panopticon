package ai

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/giovi321/panopticon/internal/ai/aitest"
)

type plainKey string

func (k plainKey) Reveal() string { return string(k) }

func agentFixture(t *testing.T, extra ...ssh.Signer) (*aitest.Fixture, *SSHAgent) {
	t.Helper()
	f := aitest.Start(t, extra...)
	cfg := TargetConfig{ID: "host1-agent", Type: TypeSSHAgent, SSH: &SSHConfig{
		Host: f.Host, Port: f.Port, User: "triage", Command: "/usr/local/bin/runner", ModelHint: "opus", PinnedHostKey: f.KnownHostsLine}}
	a, err := NewSSHAgent(cfg, plainKey(f.KeyPEM), "")
	if err != nil {
		t.Fatal(err)
	}
	return f, a
}

func triageReq() Request {
	return Request{Kind: KindTriage, Session: "11111111-2222-4333-8444-555555555555", Deadline: 30 * time.Second,
		Fields: map[string]any{"issue": map[string]any{"id": 7}, "question": "is this known?", "bundle": "# issue", "files": []any{}}}
}

func TestParseLastLine(t *testing.T) {
	out := []byte("warming up\n{\"not\":\"this\"}\nmore noise\n" +
		`{"v":1,"status":"ok","result":"  the answer ","session_id":"s1","cost_usd":0.5,"tokens_in":10,"tokens_out":4,"model":"opus","duration_ms":1500,"runner":"claude-code 1.0"}` + "\n\n  \n")
	a, err := ParseRunnerOutput(out)
	if err != nil {
		t.Fatal(err)
	}
	if a.Status != "ok" || a.Text != "the answer" || a.Session != "s1" || a.Model != "opus" || a.Runner != "claude-code 1.0" ||
		a.TokensIn != 10 || a.TokensOut != 4 || a.Duration != 1500*time.Millisecond || a.CostUSD == nil || *a.CostUSD != 0.5 {
		t.Errorf("answer %+v", a)
	}
	if _, err := ParseRunnerOutput([]byte("just text\n")); err == nil || !strings.Contains(err.Error(), "not JSON") {
		t.Errorf("err %v", err)
	}
	if _, err := ParseRunnerOutput(nil); err == nil {
		t.Error("empty output accepted")
	}
}

func TestParseTotalCostCompat(t *testing.T) {
	a, err := ParseRunnerOutput([]byte(`{"status":"ok","result":"x","total_cost_usd":0.25}`))
	if err != nil || a.CostUSD == nil || *a.CostUSD != 0.25 {
		t.Fatalf("%+v %v", a, err)
	}
	a, _ = ParseRunnerOutput([]byte(`{"status":"ok","result":"x","cost_usd":0.1,"total_cost_usd":0.25}`))
	if a.CostUSD == nil || *a.CostUSD != 0.1 {
		t.Errorf("cost_usd must win: %+v", a)
	}
	a, _ = ParseRunnerOutput([]byte(`{"status":"ok","result":"x"}`))
	if a.CostUSD != nil {
		t.Errorf("no reported cost must stay nil: %v", *a.CostUSD)
	}
}

func TestStatusMapping(t *testing.T) {
	for in, want := range map[string]string{"ok": "ok", "error": "error", "busy": "busy", "refused": "refused", "rejected": "refused",
		"timeout": "error", "usage-limit": "error", "auth": "error", "bad-output": "error"} {
		a, err := ParseRunnerOutput([]byte(`{"status":"` + in + `","result":"why"}`))
		if err != nil || a.Status != want {
			t.Errorf("%s: %+v %v, want %s", in, a, err, want)
		}
		if want == "error" && in != "error" && !strings.Contains(a.Text, in) {
			t.Errorf("%s: status missing from text %q", in, a.Text)
		}
	}
}

func TestRejectedIsRefused(t *testing.T) {
	f, a := agentFixture(t)
	f.Gate.Reply = func(string, []byte) string {
		return `{"status":"rejected","result":"gate: command does not match"}` + "\n"
	}
	ans, err := a.Run(context.Background(), triageReq())
	var se *StatusError
	if !errors.As(err, &se) || se.Status != "refused" || ans.Status != "refused" {
		t.Fatalf("%+v %v", ans, err)
	}
}

func TestProbePredates(t *testing.T) {
	f, a := agentFixture(t)
	f.Gate.Reply = func(string, []byte) string { return `{"status":"rejected","result":"gate: unknown kind"}` + "\n" }
	res, err := TestConnection(context.Background(), a)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Reachable || res.Message != "runner predates the probe" {
		t.Errorf("%+v", res)
	}
	var p map[string]any
	if err := json.Unmarshal(f.Gate.Stdin()[0], &p); err != nil || p["kind"] != KindProbe {
		t.Errorf("probe payload %v %v", p, err)
	}

	f2, a2 := agentFixture(t)
	f2.Gate.Reply = func(string, []byte) string {
		return `{"v":1,"status":"ok","result":"","runner":"claude-code 1.2","model":""}` + "\n"
	}
	res, err = TestConnection(context.Background(), a2)
	if err != nil || !res.Reachable || res.Runner != "claude-code 1.2" || res.Message != "" {
		t.Errorf("%+v %v", res, err)
	}
}

func TestPayloadAndCommand(t *testing.T) {
	f, a := agentFixture(t)
	f.Gate.Reply = func(string, []byte) string { return `{"status":"ok","result":"fine","cost_usd":0.3}` + "\n" }
	req := triageReq()
	ans, err := a.Run(context.Background(), req)
	if err != nil || ans.Text != "fine" {
		t.Fatalf("%+v %v", ans, err)
	}
	if got := f.Gate.Commands(); len(got) != 1 || got[0] != "/usr/local/bin/runner "+req.Session {
		t.Errorf("command %q", got)
	}
	var p map[string]any
	if err := json.Unmarshal(f.Gate.Stdin()[0], &p); err != nil {
		t.Fatal(err)
	}
	if p["v"] != float64(1) || p["kind"] != KindTriage || p["session"] != req.Session || p["model"] != "opus" ||
		p["deadline_s"] != float64(30) || p["question"] != "is this known?" || p["bundle"] != "# issue" {
		t.Errorf("payload %v", p)
	}
	if a.ID() != "host1-agent" || a.Type() != TypeSSHAgent || !a.AnswersInCall() {
		t.Errorf("identity %s %s %v", a.ID(), a.Type(), a.AnswersInCall())
	}
	// A request model overrides the target's hint.
	req.Model = "sonnet"
	a.Run(context.Background(), req)
	json.Unmarshal(f.Gate.Stdin()[1], &p)
	if p["model"] != "sonnet" {
		t.Errorf("model %v", p["model"])
	}
}

func TestOutputCut1MB(t *testing.T) {
	f, a := agentFixture(t)
	noise := strings.Repeat("x", 99) + "\n"
	f.Gate.Reply = func(string, []byte) string {
		return strings.Repeat(noise, 20000) + `{"status":"ok","result":"after noise"}` + "\n"
	}
	ans, err := a.Run(context.Background(), triageReq())
	if err != nil || ans.Text != "after noise" {
		t.Fatalf("noise longer than 1 MB before the line: %+v %v", ans, err)
	}
	f2, a2 := agentFixture(t)
	f2.Gate.Reply = func(string, []byte) string {
		return `{"status":"ok","result":"` + strings.Repeat("y", 1<<20+10) + `"}` + "\n"
	}
	if _, err := a2.Run(context.Background(), triageReq()); err == nil {
		t.Error("a line over 1 MB parsed")
	}
	if _, err := ParseRunnerOutput([]byte(strings.Repeat(noise, 20000) + `{"status":"ok","result":"direct"}`)); err != nil {
		t.Errorf("parse of oversized output: %v", err)
	}
}

func TestStderrCut2KBStripped(t *testing.T) {
	f, a := agentFixture(t)
	f.Gate.Stderr = "boom\nghp_abcdefghijklmnopqrstuvwxyz123456\napi_key=hunter2\n" + strings.Repeat("e", 5000) + "TAILMARK"
	f.Gate.Reply = func(string, []byte) string { return "no json here\n" }
	_, err := a.Run(context.Background(), triageReq())
	if err == nil {
		t.Fatal("no error")
	}
	msg := err.Error()
	if strings.Contains(msg, "ghp_abc") || strings.Contains(msg, "hunter2") {
		t.Errorf("secret in %q", msg)
	}
	if strings.Contains(msg, "TAILMARK") || len(msg) > 2300 {
		t.Errorf("stderr not cut to 2 KB: %d bytes", len(msg))
	}
	if !strings.Contains(msg, "boom") {
		t.Errorf("stderr missing: %q", msg)
	}
}

func TestDeadlineClosesSession(t *testing.T) {
	f, a := agentFixture(t)
	f.Gate.Hang = make(chan struct{})
	defer close(f.Gate.Hang)
	req := triageReq()
	req.Deadline = 300 * time.Millisecond
	done := make(chan error, 1)
	go func() { _, err := a.Run(context.Background(), req); done <- err }()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), req.Session) || !strings.Contains(err.Error(), "timeout") {
			t.Errorf("err %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not end at the deadline")
	}
	var p map[string]any
	json.Unmarshal(f.Gate.Stdin()[0], &p)
	if p["deadline_s"] != float64(1) {
		t.Errorf("deadline_s rounds up: %v", p["deadline_s"])
	}
}

func TestStatusErrorKeepsCostAndSession(t *testing.T) {
	f, a := agentFixture(t)
	f.Gate.Reply = func(string, []byte) string {
		return `{"status":"usage-limit","result":"limit reached","session_id":"agent-s","total_cost_usd":0.2}` + "\n"
	}
	ans, err := a.Run(context.Background(), triageReq())
	if err == nil || !strings.Contains(err.Error(), "usage-limit") || ans.Status != "error" || ans.Session != "agent-s" || ans.CostUSD == nil {
		t.Errorf("%+v %v", ans, err)
	}
	f.Gate.Reply = func(string, []byte) string { return `{"status":"ok","result":"  "}` + "\n" }
	if _, err := a.Run(context.Background(), triageReq()); err == nil || !strings.Contains(err.Error(), "empty result") {
		t.Errorf("err %v", err)
	}
}

// The host offers ECDSA, RSA and ed25519 host keys and only ed25519 is pinned:
// the client must ask for the pinned type.
func TestPinnedHostKeyType(t *testing.T) {
	ek, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	es, err := ssh.NewSignerFromKey(ek)
	if err != nil {
		t.Fatal(err)
	}
	f, a := agentFixture(t, es)
	f.Gate.Reply = func(string, []byte) string { return `{"status":"ok","result":"fine"}` + "\n" }
	if _, err := a.Run(context.Background(), triageReq()); err != nil {
		t.Fatal(err)
	}
}

func TestHostKeySources(t *testing.T) {
	f := aitest.Start(t)
	f.Gate.Reply = func(string, []byte) string { return `{"status":"ok","result":"fine"}` + "\n" }
	cfg := func(pinned string) TargetConfig {
		return TargetConfig{ID: "a", Type: TypeSSHAgent, SSH: &SSHConfig{Host: f.Host, Port: f.Port, User: "triage", Command: "run", PinnedHostKey: pinned}}
	}
	// A bare authorized_keys style line, without the host field.
	bare := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(f.HostKey)))
	for name, pinned := range map[string]string{"known_hosts line": f.KnownHostsLine, "bare key": bare} {
		a, err := NewSSHAgent(cfg(pinned), plainKey(f.KeyPEM), "")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := a.Run(context.Background(), triageReq()); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The known_hosts file.
	kh := filepath.Join(t.TempDir(), "known_hosts")
	os.WriteFile(kh, []byte(f.KnownHostsLine+"\n"), 0o600)
	a, err := NewSSHAgent(cfg(""), plainKey(f.KeyPEM), kh)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Run(context.Background(), triageReq()); err != nil {
		t.Errorf("known_hosts file: %v", err)
	}
	// Neither: refused at construction.
	if _, err := NewSSHAgent(cfg(""), plainKey(f.KeyPEM), ""); err == nil {
		t.Error("no host key accepted")
	}
	// A different host key fails the connection.
	other := aitest.Start(t)
	_, pinOther := other.KnownHostsLine, other.HostKey
	b, err := NewSSHAgent(cfg(strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pinOther)))), plainKey(f.KeyPEM), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Run(context.Background(), triageReq()); err == nil || !strings.Contains(err.Error(), "Host key changed") {
		t.Errorf("err %v", err)
	}
}

func TestKeyNeverInErrors(t *testing.T) {
	f := aitest.Start(t)
	cfg := TargetConfig{ID: "a", Type: TypeSSHAgent, SSH: &SSHConfig{Host: f.Host, Port: f.Port, User: "triage", Command: "run", PinnedHostKey: f.KnownHostsLine}}
	_, err := NewSSHAgent(cfg, plainKey("-----BEGIN OPENSSH PRIVATE KEY-----\nSECRETBODY\n-----END OPENSSH PRIVATE KEY-----"), "")
	if err == nil || strings.Contains(err.Error(), "SECRETBODY") {
		t.Errorf("err %v", err)
	}
}

func TestStatusTextRedacted(t *testing.T) {
	f, a := agentFixture(t)
	for _, status := range []string{"auth", "error", "refused", "busy"} {
		f.Gate.Reply = func(string, []byte) string {
			return `{"status":"` + status + `","result":"invalid key sk-ant-abcdefghijkl and ghp_abcdefghijklmnopqrstuvwxyz123"}` + "\n"
		}
		ans, err := a.Run(context.Background(), triageReq())
		if err == nil || strings.Contains(err.Error(), "sk-ant-abc") || strings.Contains(err.Error(), "ghp_abc") {
			t.Errorf("%s: %v", status, err)
		}
		_ = ans
	}
}

// A runner that prints a private key on stderr: the part kept must start at
// the BEGIN line, so the block is recognised and withheld.
func TestStderrLongKeyBlockWithheld(t *testing.T) {
	f, a := agentFixture(t)
	f.Gate.Stderr = "-----BEGIN OPENSSH PRIVATE KEY-----\n" + strings.Repeat("KEYBODYKEYBODYKEYBODY\n", 5000) + "-----END OPENSSH PRIVATE KEY-----\n"
	f.Gate.Reply = func(string, []byte) string { return "no json\n" }
	_, err := a.Run(context.Background(), triageReq())
	if err == nil || strings.Contains(err.Error(), "KEYBODY") {
		t.Errorf("err %v", err)
	}
}

func TestDeadlineSecondsRoundDown(t *testing.T) {
	for d, want := range map[time.Duration]float64{300 * time.Millisecond: 1, 9200 * time.Millisecond: 9, 30 * time.Second: 30, 1999 * time.Millisecond: 1} {
		r := Request{Kind: KindTriage, Session: "s", Deadline: d}
		b, _ := r.payload("")
		var p map[string]any
		json.Unmarshal(b, &p)
		if p["deadline_s"] != want {
			t.Errorf("%s: deadline_s %v, want %v", d, p["deadline_s"], want)
		}
	}
}

func TestPinnedMarkersRefused(t *testing.T) {
	f := aitest.Start(t)
	for _, marker := range []string{"@revoked", "@cert-authority"} {
		cfg := TargetConfig{ID: "a", Type: TypeSSHAgent, SSH: &SSHConfig{Host: f.Host, Port: f.Port, User: "triage", Command: "run",
			PinnedHostKey: marker + " " + f.KnownHostsLine}}
		if _, err := NewSSHAgent(cfg, plainKey(f.KeyPEM), ""); err == nil {
			t.Errorf("%s line accepted as a pinned key", marker)
		}
	}
}

func TestTimeoutNamesSessionAndWrapsErrNoAnswer(t *testing.T) {
	f, a := agentFixture(t)
	f.Gate.Hang = make(chan struct{})
	defer close(f.Gate.Hang)
	req := triageReq()
	req.Deadline = 200 * time.Millisecond
	_, err := a.Run(context.Background(), req)
	if !errors.Is(err, ErrNoAnswer) || !strings.Contains(err.Error(), req.Session) {
		t.Errorf("err %v", err)
	}
}

// A pinned value read from a known_hosts file may hold several lines: every
// key in it is trusted and offered, comments and blank lines are skipped, and
// a host key outside it is refused.
func TestPinnedSeveralLines(t *testing.T) {
	ec, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	other, _ := ssh.NewSignerFromKey(ec)
	f := aitest.Start(t)
	pinned := "# host1\n\n" + string(ssh.MarshalAuthorizedKey(other.PublicKey())) + f.KnownHostsLine + "\n"
	r, err := NewSSHRunner(f.Host, f.Port, "triage", plainKey(f.KeyPEM), HostKeys{Pinned: pinned})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(r.Config.HostKeyAlgorithms, ","); got != ssh.KeyAlgoECDSA256+","+ssh.KeyAlgoED25519 {
		t.Errorf("algorithms %s", got)
	}
	f.Gate.Reply = func(string, []byte) string { return `{"v":1,"status":"ok","result":"x"}` + "\n" }
	if _, _, err := r.Run(context.Background(), "/usr/local/bin/runner", nil); err != nil {
		t.Errorf("run with the gate's key among several: %v", err)
	}
	r, err = NewSSHRunner(f.Host, f.Port, "triage", plainKey(f.KeyPEM), HostKeys{Pinned: "# only a comment\n" + strings.TrimSpace(string(ssh.MarshalAuthorizedKey(other.PublicKey())))})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.Run(context.Background(), "/usr/local/bin/runner", nil); err == nil {
		t.Error("connected to a host whose key is not pinned")
	}
	for _, bad := range []string{"# only a comment\n", f.KnownHostsLine + "\nnot a key"} {
		if err := CheckPinned(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestPinnedIsPath(t *testing.T) {
	abs, _ := filepath.Abs("known_hosts")
	for v, want := range map[string]bool{"file:known_hosts": true, abs: true, " file:/x ": true,
		"ssh-ed25519 AAAA": false, "host1 ssh-ed25519 AAAA": false, "known_hosts": false, "": false} {
		if got := PinnedIsPath(v); got != want {
			t.Errorf("PinnedIsPath(%q) = %v", v, got)
		}
	}
}

func TestIsKnownHostsText(t *testing.T) {
	f := aitest.Start(t)
	bare := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(f.HostKey)))
	for text, want := range map[string]bool{
		"# c\n\n" + f.KnownHostsLine + "\n":                true,
		"@revoked host2 " + bare + "\n" + f.KnownHostsLine: true,
		bare:                           false,
		f.KnownHostsLine + "\n" + bare: false,
		"# only a comment\n":           false,
	} {
		if got := IsKnownHostsText(text); got != want {
			t.Errorf("IsKnownHostsText(%q) = %v", text, got)
		}
	}
}

var uuidRE = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// A request without a session (the SMART review sends none) still names one
// on the command line: the runner gate only accepts "<command> <uuid>".
func TestSSHAgentAddsSessionWhenMissing(t *testing.T) {
	f, a := agentFixture(t)
	f.Gate.Reply = func(string, []byte) string {
		return `{"v":1,"status":"ok","result":"{\"verdict\":\"healthy\"}"}`
	}
	req := Request{Kind: KindSmartReview, Deadline: 30 * time.Second,
		Fields: map[string]any{"component": "disk-a", "node": "host1", "bundle": "# disk", "instructions": "x"}}
	ans, err := a.Run(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	cmds := f.Gate.Commands()
	if len(cmds) != 1 {
		t.Fatalf("commands %v", cmds)
	}
	sid, ok := strings.CutPrefix(cmds[0], "/usr/local/bin/runner ")
	if !ok || !uuidRE.MatchString(sid) {
		t.Fatalf("command %q has no session uuid", cmds[0])
	}
	if ans.Session != sid {
		t.Errorf("answer session %q, command session %q", ans.Session, sid)
	}
}
