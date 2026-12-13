package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/store"
)

const cliPassword = "correct horse battery staple"

// cliRig is a config file that names a database, opened a second time as the
// running server would hold it.
type cliRig struct {
	t      *testing.T
	cfg    string
	db     *store.Store
	server *auth.Authenticator
}

func newCLIRig(t *testing.T, extraYAML string) *cliRig {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "p.db")
	cfg := filepath.Join(dir, "panopticon.yaml")
	if err := os.WriteFile(cfg, []byte("database: "+dbPath+"\n"+extraYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	a, err := auth.New(t.Context(), config.Auth{}, db, nil)
	if err != nil {
		t.Fatal(err)
	}
	return &cliRig{t: t, cfg: cfg, db: db, server: a}
}

// run runs `panopticon user ...` with stdin and returns what it printed.
func (r *cliRig) run(stdin string, args ...string) (string, error) {
	r.t.Helper()
	var out bytes.Buffer
	err := userCmd(append(args, "--config", r.cfg), strings.NewReader(stdin), &out)
	return out.String(), err
}

func (r *cliRig) signIn(user, pw string) int {
	mux := http.NewServeMux()
	r.server.Routes(mux)
	req := httptest.NewRequest("POST", "/auth/sign-in", strings.NewReader(url.Values{"username": {user}, "password": {pw}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w.Code
}

func TestCLIAddPickedUpWithin5s(t *testing.T) {
	r := newCLIRig(t, "")
	if code := r.signIn("alex", cliPassword); code == http.StatusSeeOther {
		t.Fatal("setup: alex signs in before the CLI ran")
	}
	if _, err := r.run(cliPassword+"\n", "add", "alex", "--admin"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if code := r.signIn("alex", cliPassword); code == http.StatusSeeOther {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the running server does not see the user the CLI added within 5 seconds")
		}
		time.Sleep(100 * time.Millisecond)
	}
	u, ok, _ := r.db.UserByName("alex")
	if !ok || u.Role != "admin" || u.Source != "local" || u.CreatedBy != "cli" || u.MustChangePassword {
		t.Errorf("user = %+v", u)
	}
	evs, _ := r.db.AuthEvents(store.AuthEventFilter{Event: auth.EventUserAdded})
	if len(evs) != 1 || evs[0].Actor != "cli" || evs[0].Subject != "alex" {
		t.Errorf("user_added events = %+v", evs)
	}
}

func TestCLIAddDefaultsToViewerAndRefuses(t *testing.T) {
	r := newCLIRig(t, "auth:\n  basic:\n    users:\n      - name: ops\n        password_hash_env: PANOPTICON_HASH_OPS\n")
	if _, err := r.run(cliPassword+"\n", "add", "sam"); err != nil {
		t.Fatal(err)
	}
	if u, _, _ := r.db.UserByName("sam"); u.Role != "viewer" {
		t.Errorf("default role = %q, want viewer", u.Role)
	}
	for _, c := range []struct {
		name, pw string
		args     []string
	}{
		{"weak password", "short\n", []string{"add", "kim"}},
		{"common password", "password1234\n", []string{"add", "kim"}},
		{"taken", cliPassword + "\n", []string{"add", "SAM"}},
		{"env user name", cliPassword + "\n", []string{"add", "OPS"}},
		{"bad name", cliPassword + "\n", []string{"add", "a b"}},
		{"both roles", cliPassword + "\n", []string{"add", "kim", "--admin", "--viewer"}},
		{"no name", cliPassword + "\n", []string{"add"}},
		{"no password", "", []string{"add", "kim"}},
	} {
		if _, err := r.run(c.pw, c.args...); err == nil {
			t.Errorf("%s: want an error", c.name)
		}
	}
	if us, _ := r.db.Users(); len(us) != 1 {
		t.Errorf("%d users, want 1: %+v", len(us), us)
	}
}

func TestCLIPasswdEnableDisableList(t *testing.T) {
	r := newCLIRig(t, "")
	if _, err := r.run(cliPassword+"\n", "add", "alex", "--admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.run(cliPassword+"\n", "add", "sam"); err != nil {
		t.Fatal(err)
	}
	sam, _, _ := r.db.UserByName("sam")
	n, until := 6, time.Now().Add(time.Hour)
	r.db.UpdateUser(sam.ID, store.UserPatch{FailedCount: &n, LockedUntil: &until})
	_ = r.signIn("sam", cliPassword)
	if _, err := r.run("another long passphrase\n", "passwd", "sam"); err != nil {
		t.Fatal(err)
	}
	sam, _, _ = r.db.UserByName("sam")
	if ok, _, _ := auth.Verify(sam.PasswordHash, "another long passphrase"); !ok {
		t.Error("passwd did not store the new password")
	}
	if sam.FailedCount != 0 || !sam.LockedUntil.IsZero() {
		t.Errorf("passwd leaves the lock: %+v", sam)
	}
	if _, err := r.run("short\n", "passwd", "sam"); err == nil {
		t.Error("a weak password is accepted")
	}
	if _, err := r.run("another long passphrase\n", "passwd", "nobody"); err == nil {
		t.Error("passwd for an unknown user succeeds")
	}
	// Sessions of the user end on passwd, disable.
	now := time.Now()
	r.db.CreateSession(store.Session{IDHash: "h1", User: "sam", Method: "local", CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour)})
	if _, err := r.run("", "disable", "sam"); err != nil {
		t.Fatal(err)
	}
	if s, _, _ := r.db.SessionByHash("h1"); !s.Revoked() {
		t.Error("disable leaves the session working")
	}
	if u, _, _ := r.db.UserByName("sam"); !u.Disabled {
		t.Error("sam is not disabled")
	}
	if _, err := r.run("", "disable", "alex"); err == nil || !strings.Contains(err.Error(), "last enabled administrator") {
		t.Errorf("disabling the last admin: %v", err)
	}
	if _, err := r.run("", "enable", "sam"); err != nil {
		t.Fatal(err)
	}
	if u, _, _ := r.db.UserByName("sam"); u.Disabled {
		t.Error("sam is still disabled")
	}
	out, err := r.run("", "list")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"alex", "admin", "sam", "viewer", "local"} {
		if !strings.Contains(out, want) {
			t.Errorf("list lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "argon2") || strings.Contains(out, sam.PasswordHash) {
		t.Errorf("list shows a hash:\n%s", out)
	}
	for _, ev := range []string{auth.EventPasswordReset, auth.EventUserDisabled, auth.EventUserEnabled} {
		evs, _ := r.db.AuthEvents(store.AuthEventFilter{Event: ev})
		if len(evs) == 0 || evs[0].Actor != "cli" {
			t.Errorf("event %s = %+v", ev, evs)
		}
	}
}

func TestCLIAuthModeLocal(t *testing.T) {
	r := newCLIRig(t, "")
	if _, err := r.run(cliPassword+"\n", "add", "alex", "--admin"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := authCmd([]string{"mode", "local", "--config", r.cfg}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	v, ok, _ := r.db.Setting("auth.mode")
	if !ok || string(v) != `"local"` {
		t.Errorf("auth.mode = %s, %v", v, ok)
	}
	rows, _ := r.db.SettingsAudit(5, 0)
	if len(rows) == 0 || rows[0].Actor != "cli" || rows[0].Via != "cli" {
		t.Errorf("settings audit = %+v", rows)
	}
	evs, _ := r.db.AuthEvents(store.AuthEventFilter{Event: auth.EventModeChanged})
	if len(evs) != 1 || evs[0].Actor != "cli" || evs[0].Subject != "local" {
		t.Errorf("auth_mode_changed events = %+v", evs)
	}
	for _, args := range [][]string{{"mode", "oidc"}, {"mode"}, {"mode", "local", "extra"}, {"other"}} {
		if err := authCmd(append(args, "--config", r.cfg), strings.NewReader(""), &out); err == nil {
			t.Errorf("auth %v: want an error", args)
		}
	}
}

func TestCLINeedsAConfigFile(t *testing.T) {
	if err := userCmd([]string{"list", "--config", filepath.Join(t.TempDir(), "missing.yaml")}, strings.NewReader(""), &bytes.Buffer{}); err == nil {
		t.Error("a missing config file is accepted")
	}
	if err := userCmd([]string{"frobnicate"}, strings.NewReader(""), &bytes.Buffer{}); err == nil {
		t.Error("an unknown subcommand is accepted")
	}
}

func TestCLIDoesNotCreateADatabase(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "c.yaml")
	os.WriteFile(cfg, []byte("database: "+filepath.Join(dir, "none.db")+"\n"), 0o600)
	if err := userCmd([]string{"list", "--config", cfg}, strings.NewReader(""), &bytes.Buffer{}); err == nil {
		t.Error("list on a missing database succeeds")
	}
	if _, err := os.Stat(filepath.Join(dir, "none.db")); err == nil {
		t.Error("the CLI created a database that was not there")
	}
}

func TestCLIEnableUnlocks(t *testing.T) {
	r := newCLIRig(t, "")
	if _, err := r.run(cliPassword+"\n", "add", "sam"); err != nil {
		t.Fatal(err)
	}
	sam, _, _ := r.db.UserByName("sam")
	n, until := 6, time.Now().Add(time.Hour)
	r.db.UpdateUser(sam.ID, store.UserPatch{FailedCount: &n, LockedUntil: &until})
	if _, err := r.run("", "enable", "sam"); err != nil {
		t.Fatal(err)
	}
	if u, _, _ := r.db.UserByName("sam"); u.FailedCount != 0 || !u.LockedUntil.IsZero() {
		t.Errorf("enable leaves the lock: %+v", u)
	}
}

func TestCLIEnvUserWithoutHashDoesNotCountAsAdmin(t *testing.T) {
	r := newCLIRig(t, "auth:\n  basic:\n    users:\n      - name: ops\n        password_hash_env: T9_UNSET_HASH\n")
	if _, err := r.run(cliPassword+"\n", "add", "alex", "--admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.run("", "disable", "alex"); err == nil {
		t.Error("the last database admin was disabled because of an env user that cannot sign in here")
	}
}
