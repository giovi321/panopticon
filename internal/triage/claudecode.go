package triage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// Runner runs one command over SSH with stdin and returns its stdout.
type Runner interface {
	Run(ctx context.Context, command string, stdin []byte) ([]byte, error)
}

// SSHRunner connects with a private key and a pinned host key.
type SSHRunner struct {
	Addr   string
	Config *ssh.ClientConfig
}

// maxGateOutput bounds what the gate may print.
const maxGateOutput = 1 << 20

// NewSSHRunner reads the key and the known_hosts file.
func NewSSHRunner(host string, port int, user, keyFile, knownHostsFile string) (*SSHRunner, error) {
	raw, err := os.ReadFile(keyFile)
	if err != nil {
		return nil, fmt.Errorf("triage key: %w", err)
	}
	signer, err := ssh.ParsePrivateKey(raw)
	if err != nil {
		return nil, fmt.Errorf("triage key %s: %w", keyFile, err)
	}
	hk, err := knownhosts.New(knownHostsFile)
	if err != nil {
		return nil, fmt.Errorf("triage known_hosts: %w", err)
	}
	algos, err := pinnedHostKeyAlgorithms(knownHostsFile)
	if err != nil {
		return nil, err
	}
	return &SSHRunner{
		Addr: net.JoinHostPort(host, strconv.Itoa(port)),
		Config: &ssh.ClientConfig{
			User:              user,
			Auth:              []ssh.AuthMethod{ssh.PublicKeys(signer)},
			HostKeyCallback:   hk,
			HostKeyAlgorithms: algos,
			Timeout:           15 * time.Second,
		},
	}, nil
}

// pinnedHostKeyAlgorithms lists the host key algorithms that match the keys in
// the known_hosts file. Without it the client offers its default order, the
// server may answer with a key type that is not pinned (ECDSA before ed25519),
// and knownhosts rejects the handshake as a key mismatch. The file is the
// target's own, so every entry in it counts.
func pinnedHostKeyAlgorithms(knownHostsFile string) ([]string, error) {
	rest, err := os.ReadFile(knownHostsFile)
	if err != nil {
		return nil, fmt.Errorf("triage known_hosts: %w", err)
	}
	var algos []string
	seen := map[string]bool{}
	add := func(a ...string) {
		for _, x := range a {
			if !seen[x] {
				seen[x] = true
				algos = append(algos, x)
			}
		}
	}
	for len(rest) > 0 {
		var key ssh.PublicKey
		_, _, key, _, rest, err = ssh.ParseKnownHosts(rest)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("triage known_hosts %s: %w", knownHostsFile, err)
		}
		if key.Type() == ssh.KeyAlgoRSA {
			add(ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA)
		} else {
			add(key.Type())
		}
	}
	if len(algos) == 0 {
		return nil, fmt.Errorf("triage known_hosts %s: no host key", knownHostsFile)
	}
	return algos, nil
}

type limitedBuffer struct {
	bytes.Buffer
	max int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if l.Len()+len(p) > l.max {
		return 0, fmt.Errorf("output longer than %d bytes", l.max)
	}
	return l.Buffer.Write(p)
}

// Run implements Runner. The connection closes when ctx ends.
func (r *SSHRunner) Run(ctx context.Context, command string, stdin []byte) ([]byte, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", r.Addr)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	c, chans, reqs, err := ssh.NewClientConn(conn, r.Addr, r.Config)
	if err != nil {
		conn.Close()
		return nil, ctxErr(ctx, err)
	}
	client := ssh.NewClient(c, chans, reqs)
	defer client.Close()
	sess, err := client.NewSession()
	if err != nil {
		return nil, ctxErr(ctx, err)
	}
	defer sess.Close()
	out := &limitedBuffer{max: maxGateOutput}
	var errb limitedBuffer
	errb.max = 64 << 10
	sess.Stdin = bytes.NewReader(stdin)
	sess.Stdout = out
	sess.Stderr = &errb
	if err := sess.Run(command); err != nil {
		if out.Len() > 0 {
			// The gate prints its JSON and exits 0; a non-zero exit with
			// output still carries the answer's status.
			return out.Bytes(), nil
		}
		msg := strings.TrimSpace(errb.String())
		if msg != "" {
			return nil, fmt.Errorf("%w: %s", ctxErr(ctx, err), clip(msg, 300))
		}
		return nil, ctxErr(ctx, err)
	}
	return out.Bytes(), nil
}

func ctxErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// ClaudeCode is the main target: Claude Code headless on the triage host behind the
// confined SSH gate. The payload goes on stdin; the gate prints one JSON
// object (the n8n contract of triage-run.py).
type ClaudeCode struct {
	Runner  Runner
	Command string
	Model   string
}

func (c *ClaudeCode) Name() string { return "claudecode" }

// GateResult is the JSON object triage-run.py prints.
type GateResult struct {
	Status       string   `json:"status"`
	Result       string   `json:"result"`
	SessionID    string   `json:"session_id"`
	IsError      bool     `json:"is_error"`
	NumTurns     *int     `json:"num_turns"`
	TotalCostUSD *float64 `json:"total_cost_usd"`
	DurationMS   int64    `json:"duration_ms"`
	VaultAgeS    *int64   `json:"vault_age_s"`
}

func (c *ClaudeCode) Run(ctx context.Context, req Request) (Answer, error) {
	body, err := json.Marshal(NewPayload(req, c.Model, false))
	if err != nil {
		return Answer{}, err
	}
	out, err := c.Runner.Run(ctx, c.Command+" "+req.Session, body)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return Answer{Session: req.Session}, fmt.Errorf("no answer within the timeout; on the triage host: claude --resume %s", req.Session)
		}
		return Answer{}, fmt.Errorf("ssh: %w", err)
	}
	var g GateResult
	line := bytes.TrimSpace(out)
	if i := bytes.LastIndexByte(line, '\n'); i >= 0 {
		line = line[i+1:]
	}
	if err := json.NewDecoder(io.LimitReader(bytes.NewReader(line), maxGateOutput)).Decode(&g); err != nil {
		return Answer{}, fmt.Errorf("gate output is not JSON: %s", clip(string(out), 200))
	}
	a := Answer{Session: g.SessionID}
	if g.TotalCostUSD != nil {
		a.CostUSD = *g.TotalCostUSD
	}
	if g.Status != "ok" {
		return a, fmt.Errorf("gate status %s: %s", g.Status, clip(strings.TrimSpace(g.Result), 300))
	}
	a.Text = strings.TrimSpace(g.Result)
	if a.Text == "" {
		return a, fmt.Errorf("gate answered ok with an empty result")
	}
	return a, nil
}
