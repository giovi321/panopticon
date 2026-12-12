package ai

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/giovi321/panopticon/internal/integrations"
)

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// errBareNotName never repeats the reference: what was typed there may be the
// secret itself.
var errBareNotName = errors.New("key reference is not a variable name; use env:NAME, file:PATH or secret:NAME (the key itself must not be written here)")

// Text is a secret held as plain text, for a key read from the environment
// or a file; a stored secret arrives as a sealing.Value, which satisfies
// Secret as well.
type Text string

// Reveal returns the text.
func (t Text) Reveal() string { return string(t) }

// KeyResolver reads the key a target's reference names. By default it applies
// the rules of the integrations' secret references, which is what a target
// edited in Settings gets: env:NAME only for a variable named
// PANOPTICON_INT_<NAME>, file:NAME only for a file inside
// <secrets_dir>/integrations (read through an os.Root, at most 64 KiB), and
// secret:NAME for a stored secret. Without those rules a target row could
// send any variable or file of the host to an endpoint of its choosing.
// Trusting lifts them for the targets of the operator's own config file.
type KeyResolver struct {
	// Stored opens the stored secret of a secret:NAME reference.
	Stored func(name string) (Secret, error)
	// Getenv reads the environment; os.Getenv when nil.
	Getenv func(string) string
	// SecretsDir is integrations.secrets_dir, where file:NAME is read.
	SecretsDir string
	// Trusted accepts any variable name and any file path, as the old triage
	// block and the config file always did.
	Trusted bool
	// ReadFile reads a path in trusted mode; os.ReadFile when nil.
	ReadFile func(path string) ([]byte, error)
}

// Trusting returns the resolver for targets declared in the config file or
// made from the old triage block.
func (r KeyResolver) Trusting() KeyResolver {
	r.Trusted = true
	return r
}

// Resolve reads the key behind ref. Two spellings reach the same key: a
// saved row holds secret:NAME, env:NAME or file:NAME, and a target of the
// config file or the old triage block holds env:NAME or file:PATH, or a bare
// NAME (the old api_key_env value, meaning env:NAME); only those may name a
// variable without the PANOPTICON_INT_ prefix or a path. An empty ref is no
// key (ollama and a local endpoint need none) and returns nil.
func (r KeyResolver) Resolve(ref string) (Secret, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, nil
	}
	kind, name, ok := strings.Cut(ref, ":")
	if !ok || kind == "" || strings.ContainsAny(kind, `/\ `) {
		kind, name = "env", ref
		// A bare reference is a variable name. Anything else may be the key
		// itself pasted into the field, so it is never repeated.
		if !envName.MatchString(ref) {
			return nil, errBareNotName
		}
	}
	get := r.Getenv
	if get == nil {
		get = os.Getenv
	}
	switch kind {
	case "secret":
		if r.Stored == nil {
			return nil, fmt.Errorf("secret:%s: stored secrets are not available", name)
		}
		return r.Stored(name)
	case "env":
		if !envName.MatchString(name) {
			return nil, errBareNotName
		}
		if !r.Trusted {
			if _, err := integrations.ParseSecretRef("env:" + name); err != nil {
				return nil, fmt.Errorf("a saved key reference may only read variables named %s<NAME> (upper case, digits, underscores)", integrations.EnvPrefix)
			}
		}
		v := strings.TrimSpace(get(name))
		if v == "" {
			// The name is not repeated: a key made of letters, digits and
			// underscores passes the name rule and may be a pasted key.
			return nil, errors.New("the variable named in the key reference is not set on the Panopticon host; set it and restart")
		}
		return Text(v), nil
	case "file":
		if !r.Trusted {
			s := integrations.Secrets{Getenv: get, Dir: r.SecretsDir}
			v, err := s.Resolve("file:" + name)
			if err != nil {
				return nil, err
			}
			return Text(v), nil
		}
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
	return nil, errors.New("key reference must be secret:NAME, env:NAME or file:PATH")
}
