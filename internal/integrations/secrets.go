package integrations

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// EnvPrefix is the prefix every environment variable an integration may
// read starts with. Without it, an instance could send the MQTT password or
// the session key as a header to a URL of its choosing.
const EnvPrefix = "PANOPTICON_INT_"

// SecretsSubdir is the folder under secrets_dir that file: references read.
const SecretsSubdir = "integrations"

// maxSecretBytes caps a secret file.
const maxSecretBytes = 64 << 10

// SecretRef is a parsed secret reference.
type SecretRef struct {
	// Kind is "env", "file" or "secret" (sealed in the database).
	Kind string
	Name string
}

func (r SecretRef) String() string { return r.Kind + ":" + r.Name }

var fileName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// SealedNamespace starts the name of every sealed integration secret. The
// secrets table also holds the Settings secrets and the AI target keys; the
// prefix keeps a secret: reference from reading or replacing those.
const SealedNamespace = "int."

var sealedName = regexp.MustCompile(`^int\.[a-z0-9][a-z0-9._-]{0,123}$`)

// ValidSealedName reports whether name is a usable secret: reference name:
// int. followed by 1 to 124 lower case letters, digits, dots, dashes or
// underscores, starting with a letter or digit.
func ValidSealedName(name string) bool { return sealedName.MatchString(name) }

// sealedNameRule describes ValidSealedName for error messages.
const sealedNameRule = "int. followed by 1 to 124 lower case letters, digits, dots, dashes or underscores, starting with a letter or digit"

// ErrNoSealing is returned for a secret: reference when stored secrets
// cannot be used.
var ErrNoSealing = errors.New("stored secrets need PANOPTICON_SECRETS_KEY")

// SealedStore keeps integration secrets sealed in the database. Values are
// never logged or returned to a client.
type SealedStore interface {
	// Available reports whether secrets can be sealed and opened
	// (PANOPTICON_SECRETS_KEY is set and usable).
	Available() bool
	// Open returns the value stored under name; found is false when there
	// is none.
	Open(name string) (value string, found bool, err error)
	// Put seals value under name.
	Put(name, value, who string) error
	// Delete removes name; a missing name is not an error.
	Delete(name, who string) error
}

// ParseSecretRef reads env:NAME, file:NAME or secret:NAME and refuses
// anything else: a variable without the PANOPTICON_INT_ prefix, a file name
// with a path.
func ParseSecretRef(s string) (SecretRef, error) {
	kind, name, ok := strings.Cut(s, ":")
	if !ok {
		return SecretRef{}, errors.New(`must be env:NAME, file:NAME or secret:NAME`)
	}
	switch kind {
	case "env":
		if !envName.MatchString(name) || !strings.HasPrefix(name, EnvPrefix) || name == EnvPrefix {
			return SecretRef{}, fmt.Errorf("env:%s: integrations may only read variables named %s<NAME> (upper case, digits, underscores)", name, EnvPrefix)
		}
	case "file":
		if !fileName.MatchString(name) || strings.Contains(name, "..") {
			return SecretRef{}, fmt.Errorf("file:%s: a file name in secrets_dir/%s, without a path", name, SecretsSubdir)
		}
	case "secret":
		if !sealedName.MatchString(name) {
			return SecretRef{}, fmt.Errorf("secret:%s: the name must be %s", name, sealedNameRule)
		}
	default:
		return SecretRef{}, errors.New(`must be env:NAME, file:NAME or secret:NAME`)
	}
	return SecretRef{Kind: kind, Name: name}, nil
}

// Secrets resolves secret references. Env values come from the process
// environment; file values from <Dir>/integrations/<name>, read through an
// os.Root so neither "..", an absolute path nor a symlink leaves the folder.
type Secrets struct {
	// Getenv reads the environment; os.Getenv when nil.
	Getenv func(string) string
	// Environ lists the environment for the picker; os.Environ when nil.
	Environ func() []string
	// Dir is secrets_dir. Empty switches file: references off.
	Dir string
	// Sealed serves secret: references; nil switches them off.
	Sealed SealedStore
}

// SealedOn reports whether secret: references can be stored and read.
func (s *Secrets) SealedOn() bool { return s.Sealed != nil && s.Sealed.Available() }

func (s *Secrets) getenv(k string) string {
	if s.Getenv != nil {
		return s.Getenv(k)
	}
	return os.Getenv(k)
}

// Resolve returns the value of a reference.
func (s *Secrets) Resolve(ref string) (string, error) {
	r, err := ParseSecretRef(ref)
	if err != nil {
		return "", err
	}
	switch r.Kind {
	case "env":
		v := s.getenv(r.Name)
		if v == "" {
			return "", fmt.Errorf("env:%s is not set on the Panopticon host; set it and restart", r.Name)
		}
		return v, nil
	case "secret":
		if !ValidSealedName(r.Name) {
			return "", fmt.Errorf("secret:%s: the name must be %s", r.Name, sealedNameRule)
		}
		if !s.SealedOn() {
			return "", fmt.Errorf("secret:%s: %w", r.Name, ErrNoSealing)
		}
		v, found, err := s.Sealed.Open(r.Name)
		if err != nil {
			return "", fmt.Errorf("secret:%s cannot be opened: %v", r.Name, err)
		}
		if !found || v == "" {
			return "", fmt.Errorf("secret:%s is not stored; enter it again", r.Name)
		}
		return v, nil
	default:
		if s.Dir == "" {
			return "", fmt.Errorf("file:%s: integrations.secrets_dir is not set in the config", r.Name)
		}
		root, err := os.OpenRoot(filepath.Join(s.Dir, SecretsSubdir))
		if err != nil {
			return "", fmt.Errorf("file:%s: cannot open secrets_dir/%s", r.Name, SecretsSubdir)
		}
		defer root.Close()
		f, err := root.Open(r.Name)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return "", fmt.Errorf("file:%s does not exist in secrets_dir/%s", r.Name, SecretsSubdir)
			}
			return "", fmt.Errorf("file:%s cannot be read inside secrets_dir/%s", r.Name, SecretsSubdir)
		}
		defer f.Close()
		if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
			return "", fmt.Errorf("file:%s is not a regular file", r.Name)
		}
		b, err := io.ReadAll(io.LimitReader(f, maxSecretBytes+1))
		if err != nil {
			return "", fmt.Errorf("file:%s: %v", r.Name, err)
		}
		if len(b) > maxSecretBytes {
			return "", fmt.Errorf("file:%s is larger than 64 KiB", r.Name)
		}
		v := strings.TrimRight(string(b), "\r\n")
		if v == "" {
			return "", fmt.Errorf("file:%s is empty", r.Name)
		}
		return v, nil
	}
}

// ErrNoSecretsDir is returned by Store and FileExists when secrets_dir is
// not configured.
var ErrNoSecretsDir = errors.New("integrations.secrets_dir is not set in the config, so a key cannot be stored; set it to a writable folder and restart")

// ValidFileName reports whether name is a usable file: reference name.
func ValidFileName(name string) bool {
	return fileName.MatchString(name) && !strings.Contains(name, "..")
}

// Store writes value to <Dir>/integrations/<name> and returns the reference
// file:<name>. The folder is created with mode 0700 when missing; the file
// is written to a temporary name in the same folder with mode 0600, synced
// and renamed over the target, so a reader never sees half a key. The value
// is never returned or logged. Resolve reads the file on every use, so the
// new key works on the next test or poll without a restart.
func (s *Secrets) Store(name, value string) (string, error) {
	if s.Dir == "" {
		return "", ErrNoSecretsDir
	}
	if !ValidFileName(name) {
		return "", fmt.Errorf("%w: the name must be 1 to 128 letters, digits, dots, dashes or underscores, starting with a letter or digit, without a path", ErrInvalid)
	}
	value = strings.TrimRight(value, "\r\n")
	if value == "" {
		return "", fmt.Errorf("%w: the key is empty", ErrInvalid)
	}
	if len(value) > maxSecretBytes {
		return "", fmt.Errorf("%w: the key is larger than 64 KiB", ErrInvalid)
	}
	dir := filepath.Join(s.Dir, SecretsSubdir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("cannot create secrets_dir/%s: the mount must be writable", SecretsSubdir)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", fmt.Errorf("cannot open secrets_dir/%s", SecretsSubdir)
	}
	defer root.Close()
	if fi, err := root.Lstat(name); err == nil && !fi.Mode().IsRegular() {
		return "", fmt.Errorf("%w: %s exists and is not a regular file", ErrInvalid, name)
	}
	tmp := ".tmp-" + randHex()
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", fmt.Errorf("secrets_dir/%s is not writable: mount it read-write", SecretsSubdir)
	}
	ok := false
	defer func() {
		if !ok {
			root.Remove(tmp)
		}
	}()
	if _, err := f.WriteString(value); err != nil {
		f.Close()
		return "", errors.New("writing the key failed")
	}
	f.Chmod(0o600)
	f.Sync()
	if err := f.Close(); err != nil {
		return "", errors.New("writing the key failed")
	}
	if err := root.Rename(tmp, name); err != nil {
		return "", errors.New("replacing the key file failed")
	}
	ok = true
	return "file:" + name, nil
}

// StoreSealed seals value under name in the database and returns the
// reference secret:<name>. The value is never returned or logged.
func (s *Secrets) StoreSealed(name, value, who string) (string, error) {
	if !s.SealedOn() {
		return "", fmt.Errorf("%w: %v; set it and restart, or store the key in a file", ErrInvalid, ErrNoSealing)
	}
	if !ValidSealedName(name) {
		return "", fmt.Errorf("%w: the name must be %s", ErrInvalid, sealedNameRule)
	}
	value = strings.TrimRight(value, "\r\n")
	if value == "" {
		return "", fmt.Errorf("%w: the key is empty", ErrInvalid)
	}
	if len(value) > maxSecretBytes {
		return "", fmt.Errorf("%w: the key is larger than 64 KiB", ErrInvalid)
	}
	if err := s.Sealed.Put(name, value, who); err != nil {
		return "", errors.New("storing the key failed")
	}
	return "secret:" + name, nil
}

// SealedExists reports whether a sealed secret is stored under name and
// can be opened. It returns no value.
func (s *Secrets) SealedExists(name string) bool {
	if !s.SealedOn() || !ValidSealedName(name) {
		return false
	}
	v, found, err := s.Sealed.Open(name)
	return err == nil && found && v != ""
}

// FileExists reports whether <Dir>/integrations/<name> is a non-empty
// regular file. It reads no value.
func (s *Secrets) FileExists(name string) bool {
	if s.Dir == "" || !ValidFileName(name) {
		return false
	}
	_, err := s.Resolve("file:" + name)
	return err == nil
}

func randHex() string {
	var b [8]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// RefState is one reference the picker offers.
type RefState struct {
	Ref string `json:"ref"`
	Set bool   `json:"set"`
}

// Available lists the references the UI can offer: every PANOPTICON_INT_
// variable that is set, every regular file in secrets_dir/integrations, and
// the references in used that are missing, as not set. Never values.
func (s *Secrets) Available(used []string) []RefState {
	seen := map[string]bool{}
	var out []RefState
	environ := os.Environ
	if s.Environ != nil {
		environ = s.Environ
	}
	for _, kv := range environ() {
		k, v, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, EnvPrefix) && envName.MatchString(k) && v != "" {
			ref := "env:" + k
			if !seen[ref] {
				seen[ref] = true
				out = append(out, RefState{Ref: ref, Set: true})
			}
		}
	}
	if s.Dir != "" {
		if root, err := os.OpenRoot(filepath.Join(s.Dir, SecretsSubdir)); err == nil {
			if entries, err := fs.ReadDir(root.FS(), "."); err == nil {
				for _, e := range entries {
					if !fileName.MatchString(e.Name()) {
						continue
					}
					ref := "file:" + e.Name()
					if _, err := s.Resolve(ref); err == nil && !seen[ref] {
						seen[ref] = true
						out = append(out, RefState{Ref: ref, Set: true})
					}
				}
			}
			root.Close()
		}
	}
	for _, ref := range used {
		if seen[ref] {
			continue
		}
		seen[ref] = true
		_, err := s.Resolve(ref)
		out = append(out, RefState{Ref: ref, Set: err == nil})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Ref < out[j].Ref })
	return out
}

// SecretHost is the host the secrets of cfg are bound to: the host of the
// schema's URL field, lower case, with the port. "" when there is none.
func SecretHost(s Schema, cfg Config) string {
	if s.URLField == "" {
		return ""
	}
	u, err := url.Parse(cfg.String(s.URLField))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Host)
}

// SecretFields lists the keys of the schema's secret fields.
func SecretFields(s Schema) []string {
	var out []string
	for _, f := range s.Fields {
		if f.Type == FieldSecret {
			out = append(out, f.Key)
		}
	}
	return out
}

// ErrSecretHost is returned when a secret is used with a URL host other
// than the one it was saved with.
var ErrSecretHost = errors.New("secret bound to another host")

// resolveSecrets resolves every secret field of cfg, refusing a secret
// whose bound host is not the current URL host.
func resolveSecrets(sec *Secrets, s Schema, cfg Config, bound map[string]string) (map[string]string, error) {
	host := SecretHost(s, cfg)
	out := map[string]string{}
	for _, k := range SecretFields(s) {
		ref := cfg.String(k)
		if ref == "" {
			continue
		}
		if b, ok := bound[k]; !ok || b != host {
			was := b
			if !ok {
				was = "no host"
			}
			return nil, fmt.Errorf("%w: %s was saved for %s, not %s; select the secret again for the new address", ErrSecretHost, k, was, host)
		}
		v, err := sec.Resolve(ref)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", k, err)
		}
		out[k] = v
	}
	return out, nil
}

// redact replaces every secret value in text.
func redact(text string, secrets map[string]string) string {
	for _, v := range secrets {
		if len(v) >= 4 {
			text = strings.ReplaceAll(text, v, "(hidden)")
		}
	}
	return text
}
