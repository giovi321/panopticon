package ai_test

import (
	"context"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/ai/aitest"
)

func TestGenerateKeyPair(t *testing.T) {
	priv, pub, err := ai.GenerateKey("panopticon-host1")
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.ParsePrivateKey([]byte(priv))
	if err != nil {
		t.Fatalf("private key does not parse: %v", err)
	}
	if signer.PublicKey().Type() != ssh.KeyAlgoED25519 {
		t.Errorf("type = %s", signer.PublicKey().Type())
	}
	got, _, _, _, err := ssh.ParseAuthorizedKey([]byte(pub))
	if err != nil || string(got.Marshal()) != string(signer.PublicKey().Marshal()) {
		t.Errorf("public line %q does not match the private key (%v)", pub, err)
	}
	if strings.Contains(pub, "PRIVATE") {
		t.Error("public line holds private text")
	}
}

func TestAuthorizedKeysLineQuotesCommand(t *testing.T) {
	line, err := ai.AuthorizedKeysLine(`/home/triage/bin/run.sh --opt "x"`, "ssh-ed25519 AAAA host")
	if err != nil {
		t.Fatal(err)
	}
	want := `command="/home/triage/bin/run.sh --opt \"x\"",restrict ssh-ed25519 AAAA host`
	if line != want {
		t.Errorf("line = %q", line)
	}
}

func TestFetchHostKeyAndFingerprint(t *testing.T) {
	fx := aitest.Start(t)
	hk, err := ai.FetchHostKey(context.Background(), fx.Host, fx.Port)
	if err != nil {
		t.Fatal(err)
	}
	if want := ssh.FingerprintSHA256(fx.HostKey); hk.Fingerprint != want {
		t.Errorf("fingerprint %s, want %s", hk.Fingerprint, want)
	}
	if fp, err := ai.Fingerprint(hk.Line); err != nil || fp != hk.Fingerprint {
		t.Errorf("Fingerprint(line) = %s, %v", fp, err)
	}
}

func TestHostKeyFromKnownHosts(t *testing.T) {
	_, a, _ := ai.GenerateKey("")
	_, b, _ := ai.GenerateKey("")
	ka, _, _, _, _ := ssh.ParseAuthorizedKey([]byte(a))
	kb, _, _, _, _ := ssh.ParseAuthorizedKey([]byte(b))
	file := knownhosts.Line([]string{"host2"}, kb) + "\n" + knownhosts.Line([]string{"host1"}, ka) + "\n"
	got, err := ai.HostKeyFromKnownHosts(file, "host1", 22)
	if err != nil || got != strings.Fields(a)[0]+" "+strings.Fields(a)[1] {
		t.Errorf("host1 = %q, %v", got, err)
	}
	hashed := knownhosts.HashHostname("host1")
	file2 := hashed + " " + strings.Fields(a)[0] + " " + strings.Fields(a)[1] + "\n" + knownhosts.Line([]string{"host2"}, kb) + "\n"
	if got, err := ai.HostKeyFromKnownHosts(file2, "host1", 22); err != nil || !strings.Contains(got, strings.Fields(a)[1]) {
		t.Errorf("hashed host1 = %q, %v", got, err)
	}
	if _, err := ai.HostKeyFromKnownHosts(file, "host3", 22); err == nil {
		t.Error("host3 matched")
	}
	one := knownhosts.Line([]string{"other"}, ka) + "\n"
	if got, err := ai.HostKeyFromKnownHosts(one, "host9", 22); err != nil || got == "" {
		t.Errorf("single-line file = %q, %v", got, err)
	}
}

func TestAuthorizedKeysLineRefusesControlCharacters(t *testing.T) {
	for _, cmd := range []string{"run.sh\nssh-ed25519 AAAA", "run.sh\r", "run.sh\x00", "run.sh\t-x"} {
		if line, err := ai.AuthorizedKeysLine(cmd, "ssh-ed25519 AAAA host"); err == nil {
			t.Errorf("command %q gave %q", cmd, line)
		}
	}
}

func TestHostKeyFromKnownHostsRefusesRevokedKey(t *testing.T) {
	_, a, _ := ai.GenerateKey("")
	_, b, _ := ai.GenerateKey("")
	ka, _, _, _, _ := ssh.ParseAuthorizedKey([]byte(a))
	kb, _, _, _, _ := ssh.ParseAuthorizedKey([]byte(b))
	file := "@revoked " + knownhosts.Line([]string{"host9"}, ka) + "\n" + knownhosts.Line([]string{"host1"}, ka) + "\n" + knownhosts.Line([]string{"host2"}, kb) + "\n"
	if got, err := ai.HostKeyFromKnownHosts(file, "host1", 22); err == nil {
		t.Errorf("a revoked key was picked: %q", got)
	}
	if _, err := ai.HostKeyFromKnownHosts(file, "host2", 22); err != nil {
		t.Errorf("an unrevoked key: %v", err)
	}
}
