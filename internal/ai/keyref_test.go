package ai

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/config"
)

func resolverFor(t *testing.T) KeyResolver {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "integrations"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "integrations", "ai-key"), []byte("sk-one\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "outside"), []byte("sk-one\n"), 0o600)
	return KeyResolver{
		SecretsDir: dir,
		Getenv: func(k string) string {
			return map[string]string{"ANTHROPIC_API_KEY": " sk-one\n", "PANOPTICON_INT_KEY": "sk-one", "PANOPTICON_SECRETS_KEY": "master", "HOME": "/root"}[k]
		},
		Stored: func(name string) (Secret, error) {
			if name == "ai/t1/key" {
				return Text("sk-one"), nil
			}
			return nil, errors.New("no such secret")
		},
		ReadFile: func(p string) ([]byte, error) {
			if p == "/run/keys/anthropic" {
				return []byte("sk-one\n"), nil
			}
			return nil, errors.New("missing")
		},
	}
}

// The old block, the migrated target, a saved row and the bare old name reach
// the same key.
func TestKeyRefFormatsResolveAlike(t *testing.T) {
	r := resolverFor(t)
	legacy, _ := FromLegacy(config.Triage{
		ClaudeAPI: config.ClaudeAPITarget{Enabled: true, APIKeyEnv: "ANTHROPIC_API_KEY"},
		Present:   []string{LegacyClaudeAPI},
	})
	if len(legacy) != 1 {
		t.Fatalf("legacy targets %d", len(legacy))
	}
	trusted := r.Trusting()
	for _, ref := range []string{legacy[0].API.KeyRef, "ANTHROPIC_API_KEY", "env:PANOPTICON_INT_KEY", "secret:ai/t1/key", "file:/run/keys/anthropic"} {
		k, err := trusted.Resolve(ref)
		if err != nil || k == nil || k.Reveal() != "sk-one" {
			t.Errorf("trusted %q: %v %v", ref, k, err)
		}
	}
	for _, ref := range []string{"env:PANOPTICON_INT_KEY", "PANOPTICON_INT_KEY", "secret:ai/t1/key", "file:ai-key"} {
		k, err := r.Resolve(ref)
		if err != nil || k == nil || k.Reveal() != "sk-one" {
			t.Errorf("saved row %q: %v %v", ref, k, err)
		}
	}
	if k, err := r.Resolve(""); k != nil || err != nil {
		t.Errorf("empty ref: %v %v", k, err)
	}
	for _, bad := range []string{"env:MISSING", "secret:nope", "vault:abc"} {
		if _, err := trusted.Resolve(bad); err == nil {
			t.Errorf("%q resolved", bad)
		}
	}
}

// A target edited in Settings cannot read any variable or file of the host.
func TestKeyRefSavedRowsFollowIntegrationRules(t *testing.T) {
	r := resolverFor(t)
	for _, ref := range []string{"env:HOME", "env:PANOPTICON_SECRETS_KEY", "ANTHROPIC_API_KEY", "env:ANTHROPIC_API_KEY",
		"file:/etc/hostname", "file:../outside", "file:/run/keys/anthropic", "file:sub/ai-key", "file:missing"} {
		if k, err := r.Resolve(ref); err == nil {
			t.Errorf("%q resolved to %v", ref, k)
		}
	}
	r.SecretsDir = ""
	if _, err := r.Resolve("file:ai-key"); err == nil {
		t.Error("file ref resolved without secrets_dir")
	}
}

// A key pasted into a key reference field is never repeated in an error.
func TestKeyRefLiteralKeyNotEchoed(t *testing.T) {
	r := resolverFor(t)
	for _, ref := range []string{"sk-ant-api03-AbC-123", "env:sk-ant-api03-AbC-123", "sk-ant-xyz:abc123"} {
		for _, res := range []KeyResolver{r, r.Trusting()} {
			_, err := res.Resolve(ref)
			if err == nil {
				t.Fatalf("%q resolved", ref)
			}
			if strings.Contains(err.Error(), "AbC-123") || strings.Contains(err.Error(), "abc123") {
				t.Errorf("error repeats the reference: %v", err)
			}
		}
	}
}

// A variable name that may be a pasted key (letters, digits, underscores) is
// not repeated when the variable is not set.
func TestKeyRefUnsetVariableDoesNotEchoName(t *testing.T) {
	r := resolverFor(t)
	for _, ref := range []string{"env:sk_live_AbC123xyz", "sk_live_AbC123xyz"} {
		_, err := r.Trusting().Resolve(ref)
		if err == nil {
			t.Fatalf("%q resolved", ref)
		}
		if strings.Contains(err.Error(), "AbC123xyz") || !strings.Contains(err.Error(), "not set") {
			t.Errorf("error %q", err)
		}
		_, err = r.Resolve(ref)
		if err == nil || strings.Contains(err.Error(), "AbC123xyz") {
			t.Errorf("strict error %v", err)
		}
	}
}
