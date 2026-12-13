package triage

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/giovi321/panopticon/internal/ai/aitest"
)

func sshFixture(t *testing.T, extraHostKeys ...ssh.Signer) (*aitest.Gate, *SSHRunner) {
	t.Helper()
	f := aitest.Start(t, extraHostKeys...)
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "triage_ed25519")
	os.WriteFile(keyFile, []byte(f.KeyPEM), 0o600)
	kh := filepath.Join(dir, "known_hosts")
	os.WriteFile(kh, []byte(f.KnownHostsLine+"\n"), 0o600)
	r, err := NewSSHRunner(f.Host, f.Port, "g", keyFile, kh)
	if err != nil {
		t.Fatal(err)
	}
	return f.Gate, r
}

func TestClaudeCodeOverSSH(t *testing.T) {
	g, r := sshFixture(t)
	g.Reply = func(cmd string, in []byte) string {
		return `{"status":"ok","result":"known #212: sdb is failing again","session_id":"x","is_error":false,"num_turns":4,"total_cost_usd":0.25,"duration_ms":9000,"vault_age_s":30,"workdir":"docs","claude_exit":0}` + "\n"
	}
	b, _, _ := fixture(t)
	bd, _ := b.Build(7, "is this #212?")
	cc := &ClaudeCode{Runner: r, Command: "/home/ops/bin/triage-run.sh --panopticon", Model: "opus"}
	sid := NewSession()
	ans, err := cc.Run(context.Background(), Request{Session: sid, Bundle: bd, Question: "is this #212?"})
	if err != nil {
		t.Fatal(err)
	}
	if ans.Text != "known #212: sdb is failing again" || ans.CostUSD != 0.25 {
		t.Errorf("answer %+v", ans)
	}
	if len(g.Commands()) != 1 || g.Commands()[0] != "/home/ops/bin/triage-run.sh --panopticon "+sid {
		t.Errorf("command %q", g.Commands())
	}
	var p Payload
	if err := json.Unmarshal(g.Stdin()[0], &p); err != nil {
		t.Fatalf("stdin is not the payload: %v", err)
	}
	if p.V != 1 || p.Kind != "panopticon.triage" || p.Session != sid || p.Model != "opus" || p.Issue.ID != 7 ||
		p.Question != "is this #212?" || !strings.Contains(p.Bundle, "# Panopticon issue L7") || len(p.Files) == 0 || p.Context != nil {
		t.Errorf("payload %+v", p)
	}
}

// The triage host offers ECDSA, RSA and ed25519 host keys and only ed25519 is pinned:
// the client must ask for the pinned type, or the handshake fails with
// "knownhosts: key mismatch".
func TestSSHRunnerAsksForThePinnedHostKeyType(t *testing.T) {
	ek, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	es, err := ssh.NewSignerFromKey(ek)
	if err != nil {
		t.Fatal(err)
	}
	g, r := sshFixture(t, es)
	g.Reply = func(string, []byte) string { return "ok\n" }
	out, _, err := r.Run(context.Background(), "true", nil)
	if err != nil || string(out) != "ok\n" {
		t.Fatalf("run: %q %v", out, err)
	}
}

func TestClaudeCodeGateStatuses(t *testing.T) {
	b, _, _ := fixture(t)
	bd, _ := b.Build(7, "")
	cases := []struct {
		out, err string
	}{
		{`{"status":"usage-limit","result":"Claude AI usage limit reached","total_cost_usd":0}`, "usage-limit"},
		{`{"status":"rejected","result":"gate: command does not match"}`, "runner status refused"},
		{`not json`, "not JSON"},
		{`{"status":"ok","result":"  "}`, "empty result"},
	}
	for _, c := range cases {
		cc := &ClaudeCode{Runner: runnerFunc(func(ctx context.Context, cmd string, in []byte) ([]byte, []byte, error) {
			return []byte(c.out), nil, nil
		}), Command: "x"}
		if _, err := cc.Run(context.Background(), Request{Session: NewSession(), Bundle: bd}); err == nil || !strings.Contains(err.Error(), c.err) {
			t.Errorf("%s: err %v, want %q", c.out, err, c.err)
		}
	}
}

func TestClaudeCodeTimeoutClosesConnection(t *testing.T) {
	g, r := sshFixture(t)
	g.Hang = make(chan struct{})
	defer close(g.Hang)
	b, _, _ := fixture(t)
	bd, _ := b.Build(7, "")
	ctx, cancel := context.WithCancelCause(context.Background())
	cc := &ClaudeCode{Runner: r, Command: "c"}
	done := make(chan error, 1)
	sid := NewSession()
	go func() {
		_, err := cc.Run(ctx, Request{Session: sid, Bundle: bd})
		done <- err
	}()
	// Wait until the gate holds the request, then expire the deadline.
	for i := 0; ; i++ {
		n := len(g.Commands())
		if n == 1 {
			break
		}
		if i > 500 {
			t.Fatal("gate never got the command")
		}
		time.Sleep(10 * time.Millisecond) // waiting on the server goroutine, not on a business delay
	}
	cancel(context.DeadlineExceeded)
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), sid) || !strings.Contains(err.Error(), "claude --resume "+sid) {
			t.Errorf("err %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not end when the context ended")
	}
}

type runnerFunc func(ctx context.Context, cmd string, in []byte) ([]byte, []byte, error)

func (f runnerFunc) Run(ctx context.Context, cmd string, in []byte) ([]byte, []byte, error) {
	return f(ctx, cmd, in)
}

func TestQuestionSentOnlyWhenSet(t *testing.T) {
	b, _, _ := fixture(t)
	bd, _ := b.Build(7, "")
	var got []byte
	cc := &ClaudeCode{Runner: runnerFunc(func(ctx context.Context, cmd string, in []byte) ([]byte, []byte, error) {
		got = in
		return []byte(`{"status":"ok","result":"x"}`), nil, nil
	}), Command: "x"}
	cc.Run(context.Background(), Request{Session: NewSession(), Bundle: bd})
	if strings.Contains(string(got), `"question"`) {
		t.Errorf("empty question sent: %s", got)
	}
	cc.Run(context.Background(), Request{Session: NewSession(), Bundle: bd, Question: "why?"})
	if !strings.Contains(string(got), `"question":"why?"`) {
		t.Errorf("question missing: %s", got)
	}
}
