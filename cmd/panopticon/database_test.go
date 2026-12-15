package main

import (
	"path/filepath"
	"testing"

	"github.com/giovi321/panopticon/internal/store"
)

// With no mode in the environment or the database, sign-in uses local
// accounts; PANOPTICON_AUTH_MODE still decides when it is set.
func TestStoredSettingsDefaultModeLocal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	eff, err := storedSettings(db, path, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if m := eff.Config.Auth.Mode; m != "local" {
		t.Fatalf("mode %q, want local", m)
	}
	env := map[string]string{"PANOPTICON_AUTH_MODE": "none"}
	eff, err = storedSettings(db, path, func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if m := eff.Config.Auth.Mode; m != "none" {
		t.Fatalf("mode %q, want none", m)
	}
}
