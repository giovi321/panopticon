package triage

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// fakeGate is an SSH server standing in for the triage host: it accepts one client
// key, records the command and stdin of each exec, and answers with reply.
type fakeGate struct {
	addr  string
	mu    sync.Mutex
	cmds  []string
	stdin [][]byte
	reply func(cmd string, stdin []byte) string
	hang  chan struct{}
}

func startGate(t *testing.T, clientPub ssh.PublicKey, extraHostKeys ...ssh.Signer) (*fakeGate, ssh.PublicKey) {
	t.Helper()
	_, hostPriv, _ := ed25519.GenerateKey(rand.Reader)
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		if string(k.Marshal()) == string(clientPub.Marshal()) {
			return nil, nil
		}
		return nil, errors.New("unknown key")
	}}
	for _, k := range extraHostKeys {
		cfg.AddHostKey(k)
	}
	cfg.AddHostKey(hostSigner)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	g := &fakeGate{addr: ln.Addr().String()}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go g.serve(c, cfg)
		}
	}()
	return g, hostSigner.PublicKey()
}

func (g *fakeGate) serve(c net.Conn, cfg *ssh.ServerConfig) {
	_, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		ch, creqs, err := nc.Accept()
		if err != nil {
			continue
		}
		go func() {
			defer ch.Close()
			for r := range creqs {
				if r.Type != "exec" {
					r.Reply(false, nil)
					continue
				}
				var p struct{ Cmd string }
				ssh.Unmarshal(r.Payload, &p)
				r.Reply(true, nil)
				in, _ := io.ReadAll(ch)
				g.mu.Lock()
				g.cmds = append(g.cmds, p.Cmd)
				g.stdin = append(g.stdin, in)
				g.mu.Unlock()
				if g.hang != nil {
					<-g.hang
					return
				}
				io.WriteString(ch, g.reply(p.Cmd, in))
				ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
				return
			}
		}()
	}
}

func sshFixture(t *testing.T, extraHostKeys ...ssh.Signer) (*fakeGate, *SSHRunner) {
	t.Helper()
	_, cpriv, _ := ed25519.GenerateKey(rand.Reader)
	block, err := ssh.MarshalPrivateKey(cpriv, "")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "triage_ed25519")
	os.WriteFile(keyFile, pem.EncodeToMemory(block), 0o600)
	csigner, _ := ssh.NewSignerFromKey(cpriv)
	g, hostPub := startGate(t, csigner.PublicKey(), extraHostKeys...)
	kh := filepath.Join(dir, "known_hosts")
	os.WriteFile(kh, []byte(knownhosts.Line([]string{g.addr}, hostPub)+"\n"), 0o600)
	host, port, _ := net.SplitHostPort(g.addr)
	p, _ := strconv.Atoi(port)
	r, err := NewSSHRunner(host, p, "g", keyFile, kh)
	if err != nil {
		t.Fatal(err)
	}
	return g, r
}

func TestClaudeCodeOverSSH(t *testing.T) {
	g, r := sshFixture(t)
	g.reply = func(cmd string, in []byte) string {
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
	if len(g.cmds) != 1 || g.cmds[0] != "/home/ops/bin/triage-run.sh --panopticon "+sid {
		t.Errorf("command %q", g.cmds)
	}
	var p Payload
	if err := json.Unmarshal(g.stdin[0], &p); err != nil {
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
	g.reply = func(string, []byte) string { return "ok\n" }
	out, err := r.Run(context.Background(), "true", nil)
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
		{`{"status":"usage-limit","result":"Claude AI usage limit reached","total_cost_usd":0}`, "gate status usage-limit"},
		{`{"status":"rejected","result":"gate: command does not match"}`, "gate status rejected"},
		{`not json`, "not JSON"},
		{`{"status":"ok","result":"  "}`, "empty result"},
	}
	for _, c := range cases {
		cc := &ClaudeCode{Runner: runnerFunc(func(ctx context.Context, cmd string, in []byte) ([]byte, error) { return []byte(c.out), nil }), Command: "x"}
		if _, err := cc.Run(context.Background(), Request{Session: NewSession(), Bundle: bd}); err == nil || !strings.Contains(err.Error(), c.err) {
			t.Errorf("%s: err %v, want %q", c.out, err, c.err)
		}
	}
}

func TestClaudeCodeTimeoutClosesConnection(t *testing.T) {
	g, r := sshFixture(t)
	g.hang = make(chan struct{})
	defer close(g.hang)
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
		g.mu.Lock()
		n := len(g.cmds)
		g.mu.Unlock()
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
		if err == nil || !strings.Contains(err.Error(), "ssh") && !strings.Contains(err.Error(), sid) {
			t.Errorf("err %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not end when the context ended")
	}
}

type runnerFunc func(ctx context.Context, cmd string, in []byte) ([]byte, error)

func (f runnerFunc) Run(ctx context.Context, cmd string, in []byte) ([]byte, error) {
	return f(ctx, cmd, in)
}
