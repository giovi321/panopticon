package ai

import (
	"errors"
	"testing"

	"github.com/giovi321/panopticon/internal/config"
)

func TestKeyRefFormatsResolveAlike(t *testing.T) {
	r := KeyResolver{
		Getenv: func(k string) string {
			return map[string]string{"ANTHROPIC_API_KEY": " sk-one\n", "PANOPTICON_INT_KEY": "sk-one"}[k]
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
	// The legacy block names the variable bare; the migrated target holds
	// env:NAME; a saved row holds secret:NAME, env:NAME or file:PATH.
	legacy, _ := FromLegacy(config.Triage{
		ClaudeAPI: config.ClaudeAPITarget{Enabled: true, APIKeyEnv: "ANTHROPIC_API_KEY"},
		Present:   []string{LegacyClaudeAPI},
	})
	if len(legacy) != 1 {
		t.Fatalf("legacy targets %d", len(legacy))
	}
	refs := []string{legacy[0].API.KeyRef, "ANTHROPIC_API_KEY", "env:PANOPTICON_INT_KEY", "secret:ai/t1/key", "file:/run/keys/anthropic"}
	for _, ref := range refs {
		k, err := r.Resolve(ref)
		if err != nil || k == nil || k.Reveal() != "sk-one" {
			t.Errorf("%q: %v %v", ref, k, err)
		}
	}
	if k, err := r.Resolve(""); k != nil || err != nil {
		t.Errorf("empty ref: %v %v", k, err)
	}
	for _, bad := range []string{"env:MISSING", "secret:nope", "file:/x", "vault:abc"} {
		if _, err := r.Resolve(bad); err == nil {
			t.Errorf("%q resolved", bad)
		}
	}
}
