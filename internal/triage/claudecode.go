package triage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/giovi321/panopticon/internal/ai"
)

// Runner runs one command over SSH with stdin and returns its stdout and
// stderr.
type Runner = ai.Runner

// SSHRunner connects with a private key and a pinned host key.
type SSHRunner = ai.SSHRunner

type keyText string

func (k keyText) Reveal() string { return string(k) }

// NewSSHRunner reads the key and the known_hosts file.
func NewSSHRunner(host string, port int, user, keyFile, knownHostsFile string) (*SSHRunner, error) {
	raw, err := os.ReadFile(keyFile)
	if err != nil {
		return nil, fmt.Errorf("triage key: %w", err)
	}
	r, err := ai.NewSSHRunner(host, port, user, keyText(raw), ai.HostKeys{KnownHostsFile: knownHostsFile})
	if err != nil {
		return nil, fmt.Errorf("triage key %s: %w", keyFile, err)
	}
	return r, nil
}

// ClaudeCode is the main target: a coding agent on the triage host behind the
// forced SSH command. It adapts a triage request to the ssh-agent target of
// package ai, which speaks the runner contract.
type ClaudeCode struct {
	Runner  Runner
	Command string
	Model   string
}

func (c *ClaudeCode) Name() string { return "claudecode" }

func (c *ClaudeCode) Run(ctx context.Context, req Request) (Answer, error) {
	p := NewPayload(req, c.Model, false)
	r := ai.Request{Kind: ai.KindTriage, Session: req.Session, Model: c.Model,
		Fields: map[string]any{"issue": p.Issue, "bundle": p.Bundle, "files": p.Files}}
	if p.Question != "" {
		r.Fields["question"] = p.Question
	}
	if dl, ok := ctx.Deadline(); ok {
		r.Deadline = time.Until(dl)
	}
	agent := &ai.SSHAgent{TargetID: c.Name(), Runner: c.Runner, Command: c.Command, ModelHint: c.Model}
	a, err := agent.Run(ctx, r)
	out := Answer{Text: a.Text, Session: a.Session, Tokens: a.TokensIn + a.TokensOut}
	if a.CostUSD != nil {
		out.CostUSD = *a.CostUSD
	}
	if errors.Is(err, ai.ErrNoAnswer) {
		err = fmt.Errorf("%w; on the triage host: claude --resume %s", err, req.Session)
	}
	return out, err
}

func ctxErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}
