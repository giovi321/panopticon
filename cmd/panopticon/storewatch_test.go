package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/store"
)

const oidcFileYAML = `auth:
  oidc:
    issuer: https://idp.example.net
    client_id: panopticon
    client_secret_env: OIDC_SECRET
    redirect_url: https://p.example.net/auth/callback
`

// A mode stored by the command line reaches a running server within 5 seconds,
// and a later save from the page does not bring the old mode back.
func TestCLIModeReachesRunningServer(t *testing.T) {
	r := newCLIRig(t, oidcFileYAML)
	file, _, err := config.LoadFile(r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	getenv := func(k string) string {
		if k == "OIDC_SECRET" {
			return "secret-value"
		}
		return ""
	}
	read := func() ([]store.StoredSetting, map[string][]store.ListRow, error) {
		rows, err := r.db.SettingRows("")
		if err != nil {
			return nil, nil, err
		}
		lists, err := settings.StoredLists(r.db)
		return rows, lists, err
	}
	eff, err := func() (settings.Effective, error) {
		rows, lists, err := read()
		if err != nil {
			return settings.Effective{}, err
		}
		return settings.Resolve(file, getenv, rows, nil, settings.WithLists(lists))
	}()
	if err != nil {
		t.Fatal(err)
	}
	live := settings.NewLive(&eff)
	if m := live.Get().Config.Auth.Mode; m == "local" {
		t.Fatalf("setup: mode is already %q", m)
	}
	f := &fakeSignIn{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	followSignIn(ctx, live, f, nil, quietLog)
	followStore(ctx, r.db, live, read, 100*time.Millisecond, quietLog)

	if _, err := r.run(cliPassword+"\n", "add", "alex", "--admin"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := authCmd([]string{"mode", "local", "--database", r.dbPath}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "Restart") {
		t.Errorf("the CLI still asks for a restart: %s", out.String())
	}
	waitUntil(t, "the effective mode to become local", func() bool { return live.Get().Config.Auth.Mode == "local" })
	waitUntil(t, "the authenticator to reload", func() bool { a, n := f.get(); return n > 0 && a.Mode == "local" })

	save(t, live, "sign-in", map[string]string{"auth.session_ttl": `"2h"`})
	if m := live.Get().Config.Auth.Mode; m != "local" {
		t.Errorf("a save from the page brought the mode back to %q", m)
	}
}

// A restart-class change saved from the page and still pending survives a
// refresh triggered by the command line: it stays pending and the live config
// keeps the value the process runs on.
func TestRefreshKeepsPendingRestartValue(t *testing.T) {
	r := newCLIRig(t, oidcFileYAML)
	file, _, err := config.LoadFile(r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	getenv := func(k string) string {
		if k == "OIDC_SECRET" {
			return "secret-value"
		}
		return ""
	}
	read := func() ([]store.StoredSetting, map[string][]store.ListRow, error) {
		rows, err := r.db.SettingRows("")
		if err != nil {
			return nil, nil, err
		}
		lists, err := settings.StoredLists(r.db)
		return rows, lists, err
	}
	rows, lists, _ := read()
	eff, err := settings.Resolve(file, getenv, rows, nil, settings.WithLists(lists))
	if err != nil {
		t.Fatal(err)
	}
	live := settings.NewLive(&eff)
	running := live.Get().Config.StaleAfter
	// The page saves a restart-class key: written to the database, pending in memory.
	if err := r.db.PutSettings([]store.SettingRow{{Key: "stale_after", Value: []byte(`"47m"`)}}, "alex", "ui"); err != nil {
		t.Fatal(err)
	}
	save(t, live, "general", map[string]string{"stale_after": `"47m"`})
	if !live.Get().Values["stale_after"].RestartPending {
		t.Fatal("setup: the saved key is not pending")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	followStore(ctx, r.db, live, read, 100*time.Millisecond, quietLog)
	if _, err := r.run(cliPassword+"\n", "add", "alex", "--admin"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := authCmd([]string{"mode", "local", "--database", r.dbPath}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the refresh", func() bool { return live.Get().Config.Auth.Mode == "local" })
	got := live.Get()
	if !got.Values["stale_after"].RestartPending {
		t.Error("the refresh dropped the restart-pending flag")
	}
	if got.Config.StaleAfter != running {
		t.Errorf("the live config runs on %v after the refresh, want the running %v", got.Config.StaleAfter, running)
	}
}
