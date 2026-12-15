package integrations

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestParseSecretRef(t *testing.T) {
	ok := []string{"env:PANOPTICON_INT_HA_TOKEN", "file:ha_token", "file:pve.token-1"}
	for _, s := range ok {
		if _, err := ParseSecretRef(s); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
	bad := []string{
		"env:PANOPTICON_MQTT_PASSWORD", // outside the prefix
		"env:PANOPTICON_INT_",          // prefix only
		"env:panopticon_int_x",         // lower case
		"env:HOME",
		"file:../triage_ed25519",
		"file:/etc/passwd",
		"file:sub/token",
		"file:..",
		"file:a..b",
		"file:",
		"plain-token-value",
		"vault:x",
	}
	for _, s := range bad {
		if _, err := ParseSecretRef(s); err == nil {
			t.Errorf("%s: accepted", s)
		}
	}
}

func secretsDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, SecretsSubdir), 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestResolveEnvAndFile(t *testing.T) {
	dir := secretsDir(t)
	os.WriteFile(filepath.Join(dir, SecretsSubdir, "ha_token"), []byte("tok-from-file\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "triage_ed25519"), []byte("private key"), 0o600)
	env := map[string]string{"PANOPTICON_INT_HA": "tok-from-env", "PANOPTICON_MQTT_PASSWORD": "mqtt-secret"}
	s := &Secrets{Getenv: func(k string) string { return env[k] }, Dir: dir}

	if v, err := s.Resolve("env:PANOPTICON_INT_HA"); err != nil || v != "tok-from-env" {
		t.Fatalf("env: %q %v", v, err)
	}
	if v, err := s.Resolve("file:ha_token"); err != nil || v != "tok-from-file" {
		t.Fatalf("file: %q %v", v, err)
	}
	if _, err := s.Resolve("env:PANOPTICON_MQTT_PASSWORD"); err == nil {
		t.Fatal("read a variable outside the prefix")
	}
	if _, err := s.Resolve("env:PANOPTICON_INT_MISSING"); err == nil || !strings.Contains(err.Error(), "PANOPTICON_INT_MISSING") {
		t.Fatalf("missing variable: %v", err)
	}
	if _, err := s.Resolve("file:../triage_ed25519"); err == nil {
		t.Fatal("read a file outside secrets_dir/integrations")
	}
	if _, err := s.Resolve("file:missing"); err == nil {
		t.Fatal("missing file resolved")
	}
	if _, err := (&Secrets{}).Resolve("file:ha_token"); err == nil {
		t.Fatal("file: without secrets_dir resolved")
	}
}

func TestResolveRefusesSymlinkOut(t *testing.T) {
	dir := secretsDir(t)
	outside := filepath.Join(dir, "triage_ed25519")
	os.WriteFile(outside, []byte("private key"), 0o600)
	if err := os.Symlink(outside, filepath.Join(dir, SecretsSubdir, "sneaky")); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	s := &Secrets{Dir: dir}
	v, err := s.Resolve("file:sneaky")
	if err == nil {
		t.Fatalf("followed a symlink out of the folder: %q", v)
	}
	if strings.Contains(err.Error(), "private key") {
		t.Fatal("error carries the file content")
	}
	// A relative symlink that stays inside the folder is fine (Kubernetes
	// secret mounts link through ..data); an absolute one counts as leaving.
	inside := filepath.Join(dir, SecretsSubdir, "real")
	os.WriteFile(inside, []byte("ok-value"), 0o600)
	if err := os.Symlink("real", filepath.Join(dir, SecretsSubdir, "alias")); err != nil {
		t.Skip(err)
	}
	if v, err := s.Resolve("file:alias"); err != nil || v != "ok-value" {
		t.Fatalf("symlink inside: %q %v", v, err)
	}
}

func TestAvailableListsNamesNotValues(t *testing.T) {
	dir := secretsDir(t)
	os.WriteFile(filepath.Join(dir, SecretsSubdir, "pve_token"), []byte("v1"), 0o600)
	s := &Secrets{
		Getenv: func(k string) string { return map[string]string{"PANOPTICON_INT_A": "secret-a"}[k] },
		Environ: func() []string {
			return []string{"PANOPTICON_INT_A=secret-a", "PANOPTICON_MQTT_PASSWORD=x", "HOME=/root"}
		},
		Dir: dir,
	}
	got := s.Available([]string{"env:PANOPTICON_INT_GONE"})
	want := []RefState{{"env:PANOPTICON_INT_A", true}, {"env:PANOPTICON_INT_GONE", false}, {"file:pve_token", true}}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	}
}

func TestSecretHostBinding(t *testing.T) {
	s := Schema{URLField: "url", Fields: []Field{{Key: "url", Type: FieldURL}, {Key: "token", Type: FieldSecret}}}
	sec := &Secrets{Getenv: func(string) string { return "value-1234" }}
	cfg := Config{"url": "http://ha.lan:8123/", "token": "env:PANOPTICON_INT_HA"}
	bound := bindAll(s, cfg)
	if bound["token"] != "ha.lan:8123" {
		t.Fatalf("bound %v", bound)
	}
	if _, err := resolveSecrets(sec, s, cfg, bound); err != nil {
		t.Fatal(err)
	}
	// The URL moves to another host: the secret is refused until selected again.
	moved := Config{"url": "http://evil.example:8123/", "token": "env:PANOPTICON_INT_HA"}
	if _, err := resolveSecrets(sec, s, moved, bound); !errors.Is(err, ErrSecretHost) {
		t.Fatalf("moved host: %v", err)
	}
	if _, err := rebind(s, moved, bound, map[string]bool{"url": true}); err == nil {
		t.Fatal("edit of the host without the secret accepted")
	}
	hosts, err := rebind(s, moved, bound, map[string]bool{"url": true, "token": true})
	if err != nil || hosts["token"] != "evil.example:8123" {
		t.Fatalf("rebind with the secret: %v %v", hosts, err)
	}
	// A path change on the same host keeps the binding.
	if _, err := rebind(s, Config{"url": "http://ha.lan:8123/api", "token": "env:PANOPTICON_INT_HA"}, bound, map[string]bool{"url": true}); err != nil {
		t.Fatal(err)
	}
}

func TestRedact(t *testing.T) {
	got := redact("401 for token abcd1234 at host", map[string]string{"token": "abcd1234"})
	if strings.Contains(got, "abcd1234") {
		t.Fatal(got)
	}
}

func TestStoreAndReplace(t *testing.T) {
	dir := t.TempDir() // no integrations subfolder yet
	s := &Secrets{Dir: dir}
	ref, err := s.Store("pve_token", "first-key\n")
	if err != nil || ref != "file:pve_token" {
		t.Fatalf("store: %q %v", ref, err)
	}
	if v, err := s.Resolve(ref); err != nil || v != "first-key" {
		t.Fatalf("resolve: %q %v", v, err)
	}
	// A running Secrets sees a replaced key at once: no cache.
	if _, err := s.Store("pve_token", "second-key"); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.Resolve(ref); v != "second-key" {
		t.Fatalf("replaced: %q", v)
	}
	ents, _ := os.ReadDir(filepath.Join(dir, SecretsSubdir))
	if len(ents) != 1 {
		t.Fatalf("leftovers: %v", ents)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(filepath.Join(dir, SecretsSubdir, "pve_token")); fi.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v", fi.Mode().Perm())
		}
	}
	for _, bad := range []string{"", "../x", "a/b", ".x", "a b", "a..b"} {
		if _, err := s.Store(bad, "v"); err == nil {
			t.Errorf("accepted name %q", bad)
		}
	}
	if _, err := s.Store("big", strings.Repeat("x", maxSecretBytes+1)); err == nil {
		t.Error("accepted an oversize key")
	}
	if _, err := (&Secrets{}).Store("x", "v"); !errors.Is(err, ErrNoSecretsDir) {
		t.Errorf("no dir: %v", err)
	}
	if !s.FileExists("pve_token") || s.FileExists("nope") {
		t.Error("FileExists")
	}
}

type memSealed struct {
	on   bool
	vals map[string]string
}

func (m *memSealed) Available() bool { return m.on }
func (m *memSealed) Open(name string) (string, bool, error) {
	v, ok := m.vals[name]
	return v, ok, nil
}
func (m *memSealed) Put(name, value, _ string) error { m.vals[name] = value; return nil }
func (m *memSealed) Delete(name, _ string) error     { delete(m.vals, name); return nil }

// secret:NAME reads a value sealed in the database; without the secrets key
// it fails with a message that names the key.
func TestSealedSecretRefs(t *testing.T) {
	for _, s := range []string{"secret:int.mqtt.password", "secret:int.a", "secret:int.new-0a1b2c.token"} {
		if _, err := ParseSecretRef(s); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
	for _, s := range []string{"secret:", "secret:Upper", "secret:../x", "secret:a/b", "secret:.x"} {
		if _, err := ParseSecretRef(s); err == nil {
			t.Errorf("%s: accepted", s)
		}
	}
	off := &Secrets{}
	if _, err := off.Resolve("secret:int.x.password"); err == nil || !strings.Contains(err.Error(), "stored secrets need PANOPTICON_SECRETS_KEY") {
		t.Errorf("without a store: %v", err)
	}
	noKey := &Secrets{Sealed: &memSealed{vals: map[string]string{}}}
	if _, err := noKey.Resolve("secret:int.x.password"); !errors.Is(err, ErrNoSealing) {
		t.Errorf("without the key: %v", err)
	}
	if _, err := noKey.StoreSealed("int.x.password", "v", "ann"); !errors.Is(err, ErrInvalid) {
		t.Errorf("store without the key: %v", err)
	}
	st := &memSealed{on: true, vals: map[string]string{}}
	s := &Secrets{Sealed: st}
	ref, err := s.StoreSealed("int.x.password", "s3cret-value\n", "ann")
	if err != nil || ref != "secret:int.x.password" {
		t.Fatalf("store: %q %v", ref, err)
	}
	if v, err := s.Resolve(ref); err != nil || v != "s3cret-value" {
		t.Errorf("resolve: %q %v", v, err)
	}
	if !s.SealedExists("int.x.password") || s.SealedExists("int.y.password") {
		t.Error("exists")
	}
	if _, err := s.Resolve("secret:int.y.password"); err == nil || !strings.Contains(err.Error(), "not stored") {
		t.Errorf("missing: %v", err)
	}
	if _, err := s.StoreSealed("Bad Name", "v", "ann"); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad name: %v", err)
	}
	if _, err := s.StoreSealed("int.x.password", "", "ann"); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty value: %v", err)
	}
}

// TestSealedNamesStayInIntegrationNamespace: the secrets table also holds
// the Settings secrets and the AI target keys, so a secret: reference may
// only name int.* secrets, for parsing, resolving, storing and checking.
func TestSealedNamesStayInIntegrationNamespace(t *testing.T) {
	foreign := []string{"auth.oidc.client_secret_env", "ai.main.ssh_key", "mqtt.password_env", "a", "int", "int.", "intx.y"}
	st := &memSealed{on: true, vals: map[string]string{}}
	for _, n := range foreign {
		st.vals[n] = "settings-secret-value"
	}
	s := &Secrets{Sealed: st}
	for _, n := range foreign {
		if _, err := ParseSecretRef("secret:" + n); err == nil {
			t.Errorf("parse secret:%s: accepted", n)
		}
		if v, err := s.Resolve("secret:" + n); err == nil || v != "" {
			t.Errorf("resolve secret:%s: %q %v", n, v, err)
		}
		if _, err := s.StoreSealed(n, "x", "ann"); !errors.Is(err, ErrInvalid) {
			t.Errorf("store %s: %v", n, err)
		}
		if s.SealedExists(n) {
			t.Errorf("exists %s: true", n)
		}
		if ValidSealedName(n) {
			t.Errorf("valid %s: true", n)
		}
	}
	for _, n := range foreign {
		if st.vals[n] != "settings-secret-value" {
			t.Errorf("%s was changed", n)
		}
	}
}
