package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/settings"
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
	file, src, err := config.LoadFile(r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	getenv := func(k string) string {
		if k == "OIDC_SECRET" {
			return "secret-value"
		}
		return ""
	}
	resolve := func() (settings.Effective, error) {
		rows, err := r.db.SettingRows("")
		if err != nil {
			return settings.Effective{}, err
		}
		lists, err := settings.StoredLists(r.db)
		if err != nil {
			return settings.Effective{}, err
		}
		return settings.Resolve(file, src, getenv, rows, nil, settings.WithLists(lists))
	}
	eff, err := resolve()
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
	followSignIn(ctx, live, f, quietLog)
	followStore(ctx, r.db, live, resolve, 100*time.Millisecond, quietLog)

	if _, err := r.run(cliPassword+"\n", "add", "alex", "--admin"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := authCmd([]string{"mode", "local", "--config", r.cfg}, strings.NewReader(""), &out); err != nil {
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
