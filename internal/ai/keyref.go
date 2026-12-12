package ai

import (
	"fmt"
	"os"
	"strings"
)

// Text is a secret held as plain text, for a key read from the environment
// or a file; a stored secret arrives as a sealing.Value, which satisfies
// Secret as well.
type Text string

// Reveal returns the text.
func (t Text) Reveal() string { return string(t) }

// KeyResolver reads the key a target's reference names.
type KeyResolver struct {
	// Stored opens the stored secret of a secret:NAME reference.
	Stored func(name string) (Secret, error)
	// Getenv reads the environment; os.Getenv when nil.
	Getenv func(string) string
	// ReadFile reads a file: reference; os.ReadFile when nil.
	ReadFile func(path string) ([]byte, error)
}

// Resolve reads the key behind ref. Two spellings reach the same key: a
// saved row holds secret:NAME, env:NAME or file:PATH, and the target made
// from the old triage block holds env:NAME or file:PATH with the variable or
// path exactly as the old block named it (so a variable without any
// PANOPTICON_INT_ prefix resolves). A bare NAME is the old api_key_env
// value and means env:NAME. An empty ref is no key (ollama and a local
// endpoint need none) and returns nil.
func (r KeyResolver) Resolve(ref string) (Secret, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, nil
	}
	kind, name, ok := strings.Cut(ref, ":")
	if !ok || kind == "" || strings.ContainsAny(kind, `/\ `) {
		kind, name = "env", ref
	}
	switch kind {
	case "secret":
		if r.Stored == nil {
			return nil, fmt.Errorf("secret:%s: stored secrets are not available", name)
		}
		return r.Stored(name)
	case "env":
		get := r.Getenv
		if get == nil {
			get = os.Getenv
		}
		v := strings.TrimSpace(get(name))
		if v == "" {
			return nil, fmt.Errorf("env:%s is not set on the Panopticon host; set it and restart", name)
		}
		return Text(v), nil
	case "file":
		read := r.ReadFile
		if read == nil {
			read = os.ReadFile
		}
		b, err := read(name)
		if err != nil {
			return nil, fmt.Errorf("file:%s cannot be read", name)
		}
		v := strings.TrimRight(string(b), "\r\n")
		if strings.TrimSpace(v) == "" {
			return nil, fmt.Errorf("file:%s is empty", name)
		}
		return Text(v), nil
	}
	return nil, fmt.Errorf("key reference %q must be secret:NAME, env:NAME or file:PATH", ref)
}
