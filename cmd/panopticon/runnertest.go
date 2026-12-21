package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/gate"
)

type fileSecret string

func (s fileSecret) Reveal() string { return string(s) }

// runnerTest checks that a runner host speaks runner contract v1: it sends a
// probe and a fixture payload of the chosen kind (triage by default,
// notify-gate with -kind) and checks the shape of each reply. A notify-gate
// reply must also parse with gate.ParseReply.
//
//	panopticon runner-test -host 192.0.2.10 -user triage -key ./key [-kind triage|notify-gate] [-port 22] [-command ...] [-known-hosts file | -host-key "ssh-ed25519 AAAA..."]
//
// It returns an error naming each failed check; main exits 1 on it.
func runnerTest(args []string, w io.Writer) error {
	fs := flag.NewFlagSet("runner-test", flag.ContinueOnError)
	host := fs.String("host", "", "runner host")
	port := fs.Int("port", 22, "ssh port")
	user := fs.String("user", "", "ssh user")
	keyPath := fs.String("key", "", "private key file")
	command := fs.String("command", "", "command line to send; empty for a forced command (the session id is appended)")
	known := fs.String("known-hosts", "", "known_hosts file; default ~/.ssh/known_hosts")
	hostKey := fs.String("host-key", "", "pinned host key as a known_hosts line or a bare public key; wins over -known-hosts")
	kind := fs.String("kind", "triage", "kind of the fixture request: triage or notify-gate")
	deadline := fs.Duration("deadline", ai.DefaultConformanceDeadline, "deadline_s sent to the runner and the time each request may take; the triage request calls the real agent")
	timeout := fs.Duration("timeout", 12*time.Minute, "time for the whole check; must exceed twice -deadline")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *host == "" || *user == "" || *keyPath == "" {
		return errors.New("runner-test needs -host, -user and -key")
	}
	var reqKind string
	switch *kind {
	case "triage":
		reqKind = ai.KindTriage
	case "notify-gate":
		reqKind = ai.KindNotifyGate
	default:
		return fmt.Errorf("runner-test: -kind must be triage or notify-gate, not %q", *kind)
	}
	if *timeout <= 2**deadline {
		return errors.New("runner-test: -timeout must be more than twice -deadline")
	}
	key, err := os.ReadFile(*keyPath)
	if err != nil {
		return fmt.Errorf("read key: %w", err)
	}
	kh := *known
	if kh == "" && *hostKey == "" {
		home, herr := os.UserHomeDir()
		if herr != nil {
			return errors.New("runner-test needs -known-hosts or -host-key")
		}
		kh = filepath.Join(home, ".ssh", "known_hosts")
	}
	r, err := ai.NewSSHRunner(*host, *port, *user, fileSecret(key), ai.HostKeys{Pinned: *hostKey, KnownHostsFile: kh})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	fails := ai.RunConformanceKind(ctx, r, *command, *deadline, reqKind, gateReplyParser)
	if len(fails) == 0 {
		fmt.Fprintf(w, "runner-test: pass (probe and %s replies conform to runner contract v1)\n", *kind)
		return nil
	}
	for _, f := range fails {
		fmt.Fprintln(w, "FAIL:", f)
	}
	return fmt.Errorf("runner-test: %d check(s) failed", len(fails))
}

// gateReplyParser checks a notify-gate reply with the parser the gate itself
// uses: the reply must hold an answer for every wanted event id.
func gateReplyParser(text string, want []int64) error {
	answers, err := gate.ParseReply(text, want)
	if err != nil {
		return err
	}
	for _, id := range want {
		if a := answers[id]; a.Err != nil {
			return fmt.Errorf("event %d: %w", id, a.Err)
		}
	}
	return nil
}
