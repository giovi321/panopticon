package main

import (
	"fmt"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/sealing"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/store"
)

// databaseVar names the database the server and the subcommands open.
const databaseVar = "PANOPTICON_DATABASE"

// databasePath is the database a subcommand opens: the flag's value, else
// PANOPTICON_DATABASE, else the default path.
func databasePath(flagValue string, getenv func(string) string) string {
	if flagValue != "" {
		return flagValue
	}
	if v := getenv(databaseVar); v != "" {
		return v
	}
	return config.Default().Database
}

// explicitDatabase is the database of a command that must never default to
// the live one: the flag's value only, never PANOPTICON_DATABASE (which the
// image sets to the live file) and never the default path.
func explicitDatabase(cmd, flagValue string) (string, error) {
	if flagValue == "" {
		return "", fmt.Errorf("%s needs -database <path> (it ignores %s so that it never opens the live database by default)", cmd, databaseVar)
	}
	return flagValue, nil
}

// openExisting opens the database at path, refusing a path where none
// exists: a wrong path must not leave a new, empty database behind.
func openExisting(path string) (*store.Store, error) {
	if !fileExists(path) {
		return nil, fmt.Errorf("database %s does not exist (set %s or pass -database; start Panopticon once to create it)", path, databaseVar)
	}
	return store.Open(path)
}

// storedSettings resolves the settings of db as the server does: the
// environment, then the stored values, then the defaults. Its Database is
// path.
func storedSettings(db *store.Store, path string, getenv func(string) string) (settings.Effective, error) {
	rows, err := db.SettingRows("")
	if err != nil {
		return settings.Effective{}, fmt.Errorf("read stored settings: %w", err)
	}
	lists, err := settings.StoredLists(db)
	if err != nil {
		return settings.Effective{}, fmt.Errorf("read stored settings: %w", err)
	}
	sealer, _ := sealing.FromEnv(getenv)
	// As the server: with no mode set, sign-in uses local accounts.
	base := config.Default()
	base.Auth.Mode = ""
	eff, err := settings.Resolve(base, getenv, rows, settings.StoreOpener(sealer, db), settings.WithLists(lists))
	if err != nil {
		return settings.Effective{}, fmt.Errorf("settings: %w", err)
	}
	eff.Config.Database = path
	return eff, nil
}

// storedConfig opens the database at path, resolves its settings and closes
// it.
func storedConfig(path string, getenv func(string) string) (config.Config, error) {
	db, err := openExisting(path)
	if err != nil {
		return config.Config{}, err
	}
	defer db.Close()
	eff, err := storedSettings(db, path, getenv)
	if err != nil {
		return config.Config{}, err
	}
	return eff.Config, nil
}
