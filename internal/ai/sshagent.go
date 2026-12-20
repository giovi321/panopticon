package ai

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/giovi321/panopticon/internal/redact"
)

// NewSessionID returns a random lowercase UUID (version 4).
func NewSessionID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func asStatus(err error, target **StatusError) bool { return errors.As(err, target) }

// Runner runs one command over SSH with stdin and returns its stdout and
// stderr.
type Runner interface {
	Run(ctx context.Context, command string, stdin []byte) (stdout, stderr []byte, err error)
}

// Secret is a value read only to use it, such as a sealing.Value.
type Secret interface{ Reveal() string }

// HostKeys says which host key to trust: the pinned line, or else the
// known_hosts file.
type HostKeys struct {
	// Pinned is a known_hosts line or a bare "type base64" public key.
	Pinned string
	// KnownHostsFile is the path of a known_hosts file.
	KnownHostsFile string
}

// SSHRunner connects with a private key and a pinned host key.
type SSHRunner struct {
	Addr   string
	Config *ssh.ClientConfig
}

// NewSSHRunner parses the key and the host key. Errors never contain key
// material.
func NewSSHRunner(host string, port int, user string, key Secret, hk HostKeys) (*SSHRunner, error) {
	signer, err := ssh.ParsePrivateKey([]byte(key.Reveal()))
	if err != nil {
		return nil, errors.New("ssh key cannot be read as a private key")
	}
	cb, algos, err := hostKeyCheck(hk)
	if err != nil {
		return nil, err
	}
	if port == 0 {
		port = 22
	}
	return &SSHRunner{
		Addr: net.JoinHostPort(host, strconv.Itoa(port)),
		Config: &ssh.ClientConfig{
			User:              user,
			Auth:              []ssh.AuthMethod{ssh.PublicKeys(signer)},
			HostKeyCallback:   cb,
			HostKeyAlgorithms: algos,
			Timeout:           15 * time.Second,
		},
	}, nil
}

var errHostKeyChanged = errors.New("Host key changed: the host presented another key than the pinned one")

func hostKeyCheck(hk HostKeys) (ssh.HostKeyCallback, []string, error) {
	if text := strings.TrimSpace(hk.Pinned); text != "" {
		keys, err := parsePinnedSet(text)
		if err != nil {
			return nil, nil, err
		}
		var algos []string
		for _, key := range keys {
			algos = appendUnique(algos, algosOf(key)...)
		}
		cb := func(_ string, _ net.Addr, k ssh.PublicKey) error {
			got := k.Marshal()
			for _, key := range keys {
				if bytes.Equal(got, key.Marshal()) {
					return nil
				}
			}
			return errHostKeyChanged
		}
		return cb, algos, nil
	}
	if hk.KnownHostsFile == "" {
		return nil, nil, errors.New("ssh target needs a pinned host key or a known_hosts file")
	}
	fileCB, err := knownhosts.New(hk.KnownHostsFile)
	if err != nil {
		return nil, nil, fmt.Errorf("known_hosts: %w", err)
	}
	raw, err := os.ReadFile(hk.KnownHostsFile)
	if err != nil {
		return nil, nil, fmt.Errorf("known_hosts: %w", err)
	}
	var algos []string
	for len(raw) > 0 {
		var key ssh.PublicKey
		_, _, key, _, raw, err = ssh.ParseKnownHosts(raw)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("known_hosts %s: %w", hk.KnownHostsFile, err)
		}
		algos = appendUnique(algos, algosOf(key)...)
	}
	if len(algos) == 0 {
		return nil, nil, fmt.Errorf("known_hosts %s: no host key", hk.KnownHostsFile)
	}
	cb := func(h string, r net.Addr, k ssh.PublicKey) error {
		err := fileCB(h, r, k)
		var ke *knownhosts.KeyError
		if errors.As(err, &ke) && len(ke.Want) > 0 {
			return errHostKeyChanged
		}
		return err
	}
	return cb, algos, nil
}

// PinnedIsPath reports whether a pinned host key value names a file instead
// of holding the key: a file: reference or an absolute path, as the
// known_hosts key of the old triage block always was.
func PinnedIsPath(v string) bool {
	v = strings.TrimSpace(v)
	return strings.HasPrefix(v, "file:") || filepath.IsAbs(v)
}

// CheckPinned reports whether text is a usable pinned host key: one or more
// known_hosts lines or public keys. The error never repeats the text.
func CheckPinned(text string) error {
	_, err := parsePinnedSet(strings.TrimSpace(text))
	return err
}

// IsKnownHostsText reports whether every line of text, blank lines and #
// comments aside, is a known_hosts line with a host field (markers allowed),
// so the file can be checked with its host names.
func IsKnownHostsText(text string) bool {
	n := 0
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		_, hosts, _, _, _, err := ssh.ParseKnownHosts([]byte(line))
		if err != nil || len(hosts) == 0 {
			return false
		}
		n++
	}
	return n > 0
}

// parsePinnedSet reads every key of a pinned value: one known_hosts line or
// public key per line, blank lines and # comments skipped. A file of the
// target's own holds the keys of one host, so every key in it is trusted.
func parsePinnedSet(text string) ([]ssh.PublicKey, error) {
	var keys []ssh.PublicKey
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, err := parsePinned(line)
		if err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	if len(keys) == 0 {
		return nil, errors.New("pinned host key is neither a known_hosts line nor a public key")
	}
	return keys, nil
}

func parsePinned(line string) (ssh.PublicKey, error) {
	if marker, _, key, _, _, err := ssh.ParseKnownHosts([]byte(line)); err == nil {
		if marker != "" {
			// @revoked must never be trusted and @cert-authority is not a host key.
			return nil, errors.New("pinned host key must be a plain known_hosts line or a public key")
		}
		return key, nil
	}
	if key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line)); err == nil {
		return key, nil
	}
	return nil, errors.New("pinned host key is neither a known_hosts line nor a public key")
}

// algosOf lists the host key algorithms that match key. Without it the client
// offers its default order, the server may answer with a key type that is not
// pinned, and the check rejects the handshake as a key mismatch.
func algosOf(key ssh.PublicKey) []string {
	if key.Type() == ssh.KeyAlgoRSA {
		return []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA}
	}
	return []string{key.Type()}
}

func appendUnique(dst []string, add ...string) []string {
	for _, a := range add {
		found := false
		for _, d := range dst {
			found = found || d == a
		}
		if !found {
			dst = append(dst, a)
		}
	}
	return dst
}

// tailBuffer keeps the last max bytes written to it, so the last line of an
// output longer than the bound survives.
type tailBuffer struct {
	buf []byte
	max int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if len(p) >= t.max {
		t.buf = append(t.buf[:0], p[len(p)-t.max:]...)
		return n, nil
	}
	if over := len(t.buf) + len(p) - t.max; over > 0 {
		t.buf = append(t.buf[:0], t.buf[over:]...)
	}
	t.buf = append(t.buf, p...)
	return n, nil
}

// headBuffer keeps the first max bytes written to it and drops the rest. Only
// the start of stderr is shown, and cutting at the front could split a secret
// (or a key block's BEGIN line) before it is stripped.
type headBuffer struct {
	buf []byte
	max int
}

func (h *headBuffer) Write(p []byte) (int, error) {
	if room := h.max - len(h.buf); room > 0 {
		h.buf = append(h.buf, p[:min(room, len(p))]...)
	}
	return len(p), nil
}

// Run implements Runner. The connection closes when ctx ends.
func (r *SSHRunner) Run(ctx context.Context, command string, stdin []byte) ([]byte, []byte, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", r.Addr)
	if err != nil {
		return nil, nil, err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	c, chans, reqs, err := ssh.NewClientConn(conn, r.Addr, r.Config)
	if err != nil {
		conn.Close()
		return nil, nil, ctxErr(ctx, err)
	}
	client := ssh.NewClient(c, chans, reqs)
	defer client.Close()
	sess, err := client.NewSession()
	if err != nil {
		return nil, nil, ctxErr(ctx, err)
	}
	defer sess.Close()
	out := &tailBuffer{max: MaxRunnerOutput}
	errb := &headBuffer{max: 64 << 10}
	sess.Stdin = bytes.NewReader(stdin)
	sess.Stdout = out
	sess.Stderr = errb
	if err := sess.Run(command); err != nil {
		if len(out.buf) > 0 {
			// A runner may print its JSON and exit non-zero; the answer's
			// status still counts.
			return out.buf, errb.buf, nil
		}
		return nil, errb.buf, ctxErr(ctx, err)
	}
	return out.buf, errb.buf, nil
}

func ctxErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// SSHAgent is an ssh-agent target: a coding agent behind a forced command that
// speaks runner contract v1. The payload goes on stdin; the last line of
// stdout is the answer.
type SSHAgent struct {
	TargetID  string
	Runner    Runner
	Command   string
	ModelHint string
}

// NewSSHAgent builds the target of an ssh-agent config. key is the private
// key; knownHostsFile is used when the config pins no host key.
func NewSSHAgent(cfg TargetConfig, key Secret, knownHostsFile string) (*SSHAgent, error) {
	s := cfg.SSH
	if s == nil {
		return nil, fmt.Errorf("target %s has no ssh section", cfg.ID)
	}
	r, err := NewSSHRunner(s.Host, s.Port, s.User, key, HostKeys{Pinned: s.PinnedHostKey, KnownHostsFile: knownHostsFile})
	if err != nil {
		return nil, fmt.Errorf("target %s: %w", cfg.ID, err)
	}
	return &SSHAgent{TargetID: cfg.ID, Runner: r, Command: s.Command, ModelHint: s.ModelHint}, nil
}

func (a *SSHAgent) ID() string          { return a.TargetID }
func (a *SSHAgent) Type() string        { return TypeSSHAgent }
func (a *SSHAgent) AnswersInCall() bool { return true }

// Run sends the request. It returns the answer with an error when the runner
// did not answer ok; a *StatusError carries the status. A run that ends at its
// deadline or its context names the session, so the owner can resume it on
// the host.
func (a *SSHAgent) Run(ctx context.Context, req Request) (Answer, error) {
	// The runner's gate accepts only "<command> <uuid>"; a caller without a
	// session of its own (the SMART review) gets a fresh one.
	if req.Session == "" {
		req.Session = NewSessionID()
	}
	body, err := req.payload(a.ModelHint)
	if err != nil {
		return Answer{}, err
	}
	if req.Deadline > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Deadline)
		defer cancel()
	}
	stdout, stderr, err := a.Runner.Run(ctx, strings.TrimSpace(a.Command+" "+req.Session), body)
	// The connection's own deadline is the context's deadline, so the read
	// can fail a moment before the context timer fires; the clock decides.
	dl, hasDL := ctx.Deadline()
	late := hasDL && !time.Now().Before(dl)
	if ctx.Err() != nil || (err != nil && late) {
		why := "canceled"
		if late || errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(context.Cause(ctx), context.DeadlineExceeded) {
			why = "timeout"
		}
		return Answer{Session: req.Session, Status: StatusFailed}, fmt.Errorf("%w (%s); resume session %s on the host", ErrNoAnswer, why, req.Session)
	}
	if err != nil {
		return Answer{}, fmt.Errorf("ssh: %w%s", err, stderrSuffix(stderr))
	}
	ans, err := ParseRunnerOutput(stdout)
	if err != nil {
		return Answer{}, fmt.Errorf("%w%s", err, stderrSuffix(stderr))
	}
	if ans.Session == "" {
		ans.Session = req.Session
	}
	if ans.Status != StatusOK {
		return ans, &StatusError{Status: ans.Status, Text: clipText(redact.StripSecrets(ans.Text), 300)}
	}
	if ans.Text == "" && req.Kind != KindProbe {
		return ans, fmt.Errorf("runner answered ok with an empty result")
	}
	return ans, nil
}

// stderrSuffix is the runner's stderr as the tail of an error message: secrets
// stripped first, then cut to MaxStderr.
func stderrSuffix(stderr []byte) string {
	s := strings.TrimSpace(redact.StripSecrets(string(stderr)))
	if s == "" {
		return ""
	}
	return "; stderr: " + clipText(s, MaxStderr)
}
