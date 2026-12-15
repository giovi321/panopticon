package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/ai/aitest"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/settings"
)

// routingFrom loads a config file body through the loader and the settings,
// as the binary does at start, and builds the AI routing from it.
func routingFrom(t *testing.T, body string, env map[string]string) ai.Routing {
	t.Helper()
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte("auth: {mode: none}\n"+body), 0o600); err != nil {
		t.Fatal(err)
	}
	f, src, err := config.LoadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	eff, err := settings.Resolve(f, src, func(k string) string { return env[k] }, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := buildRouting(eff.Config, noLists{}, aiDeps{Log: slog.New(slog.NewTextHandler(testLog{t}, nil)), Guard: &integrations.Guard{}})
	if err != nil {
		t.Fatal(err)
	}
	return rt
}

// testLog writes the log lines into the test's output.
type testLog struct{ t *testing.T }

func (w testLog) Write(p []byte) (int, error) {
	w.t.Helper()
	w.t.Log(strings.TrimSpace(string(p)))
	return len(p), nil
}

// legacyGate starts a runner host and writes its client key and a known_hosts
// file with its host key into a temporary folder.
func legacyGate(t *testing.T) (f *aitest.Fixture, keyPath, knownHostsPath string) {
	t.Helper()
	f = aitest.Start(t)
	dir := t.TempDir()
	keyPath = filepath.Join(dir, "triage_ed25519")
	knownHostsPath = filepath.Join(dir, "triage_known_hosts")
	if err := os.WriteFile(keyPath, []byte(f.KeyPEM), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(knownHostsPath, []byte(f.KnownHostsLine+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.Gate.Reply = func(string, []byte) string {
		return `{"v":1,"status":"ok","result":"an answer","session":"s"}` + "\n"
	}
	return f, filepath.ToSlash(keyPath), filepath.ToSlash(knownHostsPath)
}

func entryOf(rt ai.Routing, id string) (ai.Entry, bool) {
	for _, e := range rt.Targets {
		if e.Target.ID() == id {
			return e, true
		}
	}
	return ai.Entry{}, false
}

// The old triage block in the shape a running install has it: known_hosts is
// the path of a known_hosts file and key_file the path of the key, as the old
// loader read them. The claudecode target is built, routed for triage, and
// carries the values the old code used; a run reaches the host with the key
// and the pinned host key.
func TestOldTriageBlockWithKnownHostsFile(t *testing.T) {
	f, keyPath, khPath := legacyGate(t)
	body := fmt.Sprintf(`triage:
  claudecode:
    enabled: true
    host: %s
    port: %d
    user: triage
    key_file: %s
    known_hosts: %s
    model: opus
    timeout: 330s
    daily_cap_usd: 20
  claudeapi:
    enabled: false
    api_key_env: ANTHROPIC_API_KEY
    model: claude-opus-5-5
`, f.Host, f.Port, keyPath, khPath)
	rt := routingFrom(t, body, nil)
	e, ok := entryOf(rt, "claudecode")
	if !ok {
		t.Fatalf("claudecode target not built; targets %d", len(rt.Targets))
	}
	if _, ok := entryOf(rt, "claudeapi"); ok {
		t.Error("the disabled claudeapi block was built")
	}
	router := ai.NewRouter(nil)
	router.Set(rt)
	if got := strings.Join(router.TaskTargets(ai.TaskTriage), ","); got != "claudecode" {
		t.Errorf("triage runs on %q, want claudecode", got)
	}
	c := e.Cfg
	s := c.SSH
	if !c.Enabled || c.Type != ai.TypeSSHAgent || c.ManagedBy != ai.ManagedBase {
		t.Errorf("target %+v", c)
	}
	if s.Host != f.Host || s.Port != f.Port || s.User != "triage" {
		t.Errorf("address %s@%s:%d", s.User, s.Host, s.Port)
	}
	if s.KeyRef != "file:"+keyPath || s.PinnedHostKey != khPath {
		t.Errorf("key %q, pinned host key %q", s.KeyRef, s.PinnedHostKey)
	}
	if s.Command != "/home/ops/bin/triage-run.sh --panopticon" || s.ModelHint != "opus" {
		t.Errorf("command %q, model hint %q", s.Command, s.ModelHint)
	}
	if c.Timeout != 330*time.Second || c.DailyCapUSD != 20 {
		t.Errorf("timeout %v, cap %v", c.Timeout, c.DailyCapUSD)
	}
	agent, ok := e.Target.(*ai.SSHAgent)
	if !ok {
		t.Fatalf("target type %T", e.Target)
	}
	r := agent.Runner.(*ai.SSHRunner)
	if r.Config.User != "triage" || r.Addr != f.Gate.Addr {
		t.Errorf("runner %s@%s", r.Config.User, r.Addr)
	}
	ans, err := agent.Run(context.Background(), ai.Request{Kind: ai.KindTriage, Session: "s1", Fields: map[string]any{"issue": "1"}})
	if err != nil || ans.Status != "ok" {
		t.Fatalf("run: %+v %v", ans, err)
	}
	cmds := f.Gate.Commands()
	if len(cmds) != 1 || cmds[0] != "/home/ops/bin/triage-run.sh --panopticon s1" {
		t.Errorf("commands %q", cmds)
	}
	var p map[string]any
	if err := json.Unmarshal(f.Gate.Stdin()[0], &p); err != nil || p["model"] != "opus" {
		t.Errorf("payload %v %v", p, err)
	}
}

// pinned_host of the new form takes a file: reference as well; a file the
// target cannot read leaves it out with an error that names the setting and
// the path, never the contents.
func TestPinnedHostFromFile(t *testing.T) {
	f, keyPath, khPath := legacyGate(t)
	newForm := func(pinned string) string {
		return fmt.Sprintf(`ai:
  targets:
    - id: runner1
      type: ssh-agent
      enabled: true
      ssh:
        host: %s
        port: %d
        user: triage
        command: /usr/local/bin/runner
        key_env: file:%s
        pinned_host: %s
`, f.Host, f.Port, keyPath, pinned)
	}
	rt := routingFrom(t, newForm("file:"+khPath), nil)
	e, ok := entryOf(rt, "runner1")
	if !ok {
		t.Fatal("target with pinned_host file: not built")
	}
	if ans, err := e.Target.Run(context.Background(), ai.Request{Kind: ai.KindTriage, Session: "s2"}); err != nil || ans.Status != "ok" {
		t.Fatalf("run: %+v %v", ans, err)
	}

	// A file holding a bare public key works too.
	pub := filepath.Join(t.TempDir(), "host_key.pub")
	line := strings.SplitN(f.KnownHostsLine, " ", 2)[1]
	if err := os.WriteFile(pub, []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := entryOf(routingFrom(t, newForm(filepath.ToSlash(pub)), nil), "runner1"); !ok {
		t.Error("target with a public key file not built")
	}

	missing := filepath.ToSlash(filepath.Join(t.TempDir(), "absent_known_hosts"))
	tc := e.Cfg
	tc.SSH = &ai.SSHConfig{}
	*tc.SSH = *e.Cfg.SSH
	tc.SSH.PinnedHostKey = missing
	d := aiDeps{Log: quietLog, Guard: &integrations.Guard{}}
	_, err := buildTarget(tc, d.resolver(""), d, "")
	if err == nil || !strings.Contains(err.Error(), "pinned host key") || !strings.Contains(err.Error(), missing) {
		t.Errorf("unreadable file: %v", err)
	}

	junk := filepath.Join(t.TempDir(), "junk")
	if err := os.WriteFile(junk, []byte("not-a-host-key-secret-text\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tc.SSH.PinnedHostKey = "file:" + filepath.ToSlash(junk)
	_, err = buildTarget(tc, d.resolver(""), d, "")
	if err == nil || !strings.Contains(err.Error(), "pinned host key") || strings.Contains(err.Error(), "not-a-host-key-secret-text") {
		t.Errorf("unparsable file: %v", err)
	}

	// A saved target follows the key rule: no path outside the integrations
	// folder.
	sd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(sd, integrations.SecretsSubdir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sd, integrations.SecretsSubdir, "key"), []byte(f.KeyPEM), 0o600); err != nil {
		t.Fatal(err)
	}
	tc.ManagedBy = "ui"
	tc.SSH.KeyRef = "file:key"
	tc.SSH.PinnedHostKey = "file:" + khPath
	_, err = buildTarget(tc, d.resolver(sd), d, sd)
	if err == nil || !strings.Contains(err.Error(), "pinned host key") {
		t.Errorf("a saved target read a path outside the integrations folder: %v", err)
	}
}

// A known_hosts file of the old block is checked with its host names, as the
// old code did: the host's key listed under another name is refused, and the
// command never reaches the host.
func TestOldBlockKnownHostsFileChecksHostNames(t *testing.T) {
	f, keyPath, _ := legacyGate(t)
	other := filepath.Join(t.TempDir(), "triage_known_hosts")
	line := "host2 " + strings.SplitN(f.KnownHostsLine, " ", 2)[1]
	if err := os.WriteFile(other, []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`triage:
  claudecode:
    enabled: true
    host: %s
    port: %d
    user: triage
    key_file: %s
    known_hosts: %s
`, f.Host, f.Port, keyPath, filepath.ToSlash(other))
	e, ok := entryOf(routingFrom(t, body, nil), "claudecode")
	if !ok {
		t.Fatal("claudecode target not built")
	}
	if _, err := e.Target.Run(context.Background(), ai.Request{Kind: ai.KindTriage, Session: "s3"}); err == nil {
		t.Fatal("ran on a host whose key the file lists under another name")
	}
	if cmds := f.Gate.Commands(); len(cmds) != 0 {
		t.Errorf("the host received %q", cmds)
	}
}
