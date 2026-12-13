package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"golang.org/x/term"

	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/store"
)

// cliActor is the actor of every audit row the command line writes.
const cliActor = "cli"

// defaultConfigPath is where the container image keeps the config file.
const defaultConfigPath = "/config/panopticon.yaml"

// accounts is the database named by the config file, and the names of the
// environment users that file declares.
type accounts struct {
	db  *store.Store
	env []string // every environment user the file declares: their names are reserved
	// envUsable counts those whose hash variable is set here, as the server
	// counts the ones it can check.
	envUsable int
	mode      string // the sign-in mode the server will run in
}

func (a *accounts) isEnv(name string) bool {
	for _, n := range a.env {
		if strings.EqualFold(n, name) {
			return true
		}
	}
	return false
}

// openAccounts finds the database through the config file: --config, else
// PANOPTICON_CONFIG, else the image's /config/panopticon.yaml.
func openAccounts(cfgPath string) (*accounts, config.Config, error) {
	if cfgPath == "" {
		cfgPath = os.Getenv("PANOPTICON_CONFIG")
	}
	if cfgPath == "" {
		if _, err := os.Stat(defaultConfigPath); err == nil {
			cfgPath = defaultConfigPath
		}
	}
	if cfgPath == "" {
		return nil, config.Config{}, errors.New("no config file: pass --config panopticon.yaml")
	}
	cfg, _, err := config.LoadFile(cfgPath)
	if err != nil {
		return nil, config.Config{}, err
	}
	boot, err := settings.ApplyBootstrapEnv(cfg, os.Getenv)
	if err != nil {
		return nil, config.Config{}, fmt.Errorf("settings: %w", err)
	}
	// A wrong path must not leave a new, empty database behind.
	if _, err := os.Stat(boot.Database); err != nil {
		return nil, config.Config{}, fmt.Errorf("database %s: %w (the config file names it; start Panopticon once to create it)", boot.Database, err)
	}
	db, err := store.Open(boot.Database)
	if err != nil {
		return nil, config.Config{}, err
	}
	a := &accounts{db: db}
	for _, u := range cfg.Auth.Basic.Users {
		a.env = append(a.env, u.Name)
		if strings.HasPrefix(os.Getenv(u.PasswordHashEnv), "$2") {
			a.envUsable++
		}
	}
	a.mode = a.signInMode(cfg)
	return a, cfg, nil
}

// signInMode resolves auth.mode as the server does: environment, file, stored
// value, then oidc when the file has a provider block, else local.
func (a *accounts) signInMode(cfg config.Config) string {
	mode := os.Getenv("PANOPTICON_AUTH_MODE")
	if mode == "" {
		mode = cfg.Auth.Mode
	}
	if mode == "" {
		if rows, err := a.db.SettingRows("auth.mode"); err == nil {
			for _, r := range rows {
				if r.Key == "auth.mode" {
					_ = json.Unmarshal(r.Value, &mode)
				}
			}
		}
	}
	return auth.EffectiveOf(config.Auth{Mode: mode, OIDC: cfg.Auth.OIDC}, "").Mode
}

func (a *accounts) audit(event, subject, detail string) {
	if err := a.db.AddAuthEvent(store.AuthEvent{Event: event, Actor: cliActor, Subject: subject, Method: cliActor, Outcome: "ok", Detail: detail}); err != nil {
		fmt.Fprintln(os.Stderr, "audit log:", err)
	}
}

// readPassword reads the password from stdin. A terminal gets a prompt
// without echo and a second entry to confirm; anything else is read as one
// line, so a script can pipe it.
func readPassword(stdin io.Reader) (string, error) {
	if f, ok := stdin.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		fmt.Fprint(os.Stderr, "Password: ")
		b, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		fmt.Fprint(os.Stderr, "Repeat: ")
		b2, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		if string(b) != string(b2) {
			return "", errors.New("the two passwords differ")
		}
		return string(b), nil
	}
	line, err := bufio.NewReader(stdin).ReadString('\n')
	if err != nil && line == "" {
		return "", errors.New("no password on stdin")
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// parseNamed parses the flags of a subcommand that takes a user name, in any
// order: panopticon user add alex --admin and ... --admin alex both work.
func parseNamed(fs *flag.FlagSet, args []string, wantName bool) (string, error) {
	fs.SetOutput(io.Discard)
	if err := fs.Parse(args); err != nil {
		return "", err
	}
	var name string
	if fs.NArg() > 0 {
		name = fs.Arg(0)
		if err := fs.Parse(fs.Args()[1:]); err != nil {
			return "", err
		}
	}
	switch {
	case wantName && name == "":
		return "", fmt.Errorf("%s needs a user name", fs.Name())
	case !wantName && name != "":
		return "", fmt.Errorf("%s takes no user name", fs.Name())
	case fs.NArg() > 0:
		return "", fmt.Errorf("%s: unexpected argument %q", fs.Name(), fs.Arg(0))
	}
	return name, nil
}

const userUsage = `usage:
  panopticon user add <name> [--admin|--viewer] [--config file]   password on stdin or prompted
  panopticon user passwd <name> [--config file]                   new password on stdin or prompted
  panopticon user enable <name> [--config file]
  panopticon user disable <name> [--config file]
  panopticon user list [--config file]
  panopticon auth mode local [--config file]                      reopens the sign-in form`

// userCmd runs panopticon user add|passwd|enable|disable|list against the
// database named by the config file. Every change is written to the sign-in
// audit log with the actor cli. A running Panopticon reads users and sessions
// from the database on each request, so it sees the change at once.
func userCmd(args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New(userUsage)
	}
	sub := args[0]
	fs := flag.NewFlagSet("user "+sub, flag.ContinueOnError)
	cfgPath := fs.String("config", "", "config file")
	admin := fs.Bool("admin", false, "make the user an administrator")
	viewer := fs.Bool("viewer", false, "make the user a viewer (the default)")
	switch sub {
	case "add", "passwd", "enable", "disable", "list":
	default:
		return fmt.Errorf("unknown user command %q\n%s", sub, userUsage)
	}
	name, err := parseNamed(fs, args[1:], sub != "list")
	if err != nil {
		return err
	}
	if (*admin || *viewer) && sub != "add" {
		return fmt.Errorf("user %s: --admin and --viewer belong to add", sub)
	}
	if *admin && *viewer {
		return errors.New("user add: choose --admin or --viewer, not both")
	}
	acc, _, err := openAccounts(*cfgPath)
	if err != nil {
		return err
	}
	defer acc.db.Close()
	switch sub {
	case "add":
		role := "viewer"
		if *admin {
			role = "admin"
		}
		return acc.add(name, role, stdin, stdout)
	case "passwd":
		return acc.passwd(name, stdin, stdout)
	case "enable", "disable":
		return acc.setDisabled(name, sub == "disable", stdout)
	}
	return acc.list(stdout)
}

func (a *accounts) localUser(name string) (store.User, error) {
	u, ok, err := a.db.UserByName(name)
	switch {
	case err != nil:
		return store.User{}, err
	case !ok:
		return store.User{}, fmt.Errorf("no user %q", name)
	}
	return u, nil
}

func (a *accounts) add(name, role string, stdin io.Reader, out io.Writer) error {
	if err := auth.CheckUsername(name); err != nil {
		return err
	}
	if a.isEnv(name) {
		return fmt.Errorf("%q is the name of an environment user", name)
	}
	pw, err := readPassword(stdin)
	if err != nil {
		return err
	}
	if err := auth.CheckRules(name, pw); err != nil {
		return fmt.Errorf("password: %w", err)
	}
	hash, err := auth.Hash(pw)
	if err != nil {
		return err
	}
	now := time.Now()
	if _, err := a.db.CreateUser(store.User{Username: name, Source: "local", PasswordHash: hash, Role: role,
		CreatedAt: now, CreatedBy: cliActor, PasswordChangedAt: now}); err != nil {
		if errors.Is(err, store.ErrUserExists) {
			return fmt.Errorf("user %q exists", name)
		}
		return err
	}
	a.audit(auth.EventUserAdded, name, "role "+role)
	fmt.Fprintf(out, "added %s (%s)\n", name, role)
	return nil
}

func (a *accounts) passwd(name string, stdin io.Reader, out io.Writer) error {
	u, err := a.localUser(name)
	if err != nil {
		return err
	}
	if u.Source != "local" {
		return fmt.Errorf("%q signs in at the identity provider and has no password here", u.Username)
	}
	pw, err := readPassword(stdin)
	if err != nil {
		return err
	}
	if err := auth.CheckRules(u.Username, pw); err != nil {
		return fmt.Errorf("password: %w", err)
	}
	hash, err := auth.Hash(pw)
	if err != nil {
		return err
	}
	now, no, zero, none := time.Now(), false, 0, time.Time{}
	if err := a.db.UpdateUser(u.ID, store.UserPatch{PasswordHash: &hash, PasswordChangedAt: &now, MustChangePassword: &no,
		FailedCount: &zero, LockedUntil: &none}); err != nil {
		return err
	}
	n, err := a.db.RevokeSessions(u.Username, u.Source, "")
	if err != nil {
		return err
	}
	a.audit(auth.EventPasswordReset, u.Username, fmt.Sprintf("%d sessions ended", n))
	fmt.Fprintf(out, "password of %s changed; %d sessions ended\n", u.Username, n)
	return nil
}

// countAdmins counts the administrators who can sign in under the mode the
// server will run in: the environment, the file, the stored value, then the
// default, as the server resolves it.
func (a *accounts) countAdmins() (auth.AdminCounts, error) {
	users, err := a.db.Users()
	if err != nil {
		return auth.AdminCounts{Env: a.envUsable}, err
	}
	return auth.CountAdmins(a.mode, a.envUsable, users), nil
}

func (a *accounts) setDisabled(name string, disable bool, out io.Writer) error {
	u, err := a.localUser(name)
	if err != nil {
		return err
	}
	if u.Disabled == disable && (disable || u.LockedUntil.IsZero() && u.FailedCount == 0) {
		fmt.Fprintf(out, "%s is already %s\n", u.Username, map[bool]string{true: "disabled", false: "enabled"}[disable])
		return nil
	}
	if disable {
		c, err := a.countAdmins()
		if err != nil {
			return err
		}
		if err := auth.CheckLastAdmin(c, u, auth.ChangeDisable); err != nil {
			return err
		}
	}
	patch := store.UserPatch{Disabled: &disable}
	if !disable {
		// Enabling is also how the command line unlocks an account.
		zero, none := 0, time.Time{}
		patch.FailedCount, patch.LockedUntil = &zero, &none
	}
	if err := a.db.UpdateUser(u.ID, patch); err != nil {
		return err
	}
	if disable {
		if _, err := a.db.RevokeSessions(u.Username, u.Source, ""); err != nil {
			return err
		}
		a.audit(auth.EventUserDisabled, u.Username, "")
		fmt.Fprintf(out, "disabled %s\n", u.Username)
		return nil
	}
	a.audit(auth.EventUserEnabled, u.Username, "")
	fmt.Fprintf(out, "enabled %s\n", u.Username)
	return nil
}

func (a *accounts) list(out io.Writer) error {
	users, err := a.db.Users()
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "USERNAME\tROLE\tSOURCE\tSTATE\tLAST SIGN-IN")
	now := time.Now()
	for _, u := range users {
		state, last := "", "never"
		switch {
		case u.Disabled:
			state = "disabled"
		case u.LockedUntil.After(now):
			state = "locked until " + u.LockedUntil.Local().Format("15:04")
		}
		if !u.LastSignInAt.IsZero() {
			last = u.LastSignInAt.UTC().Format("2006-01-02 15:04Z")
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", u.Username, u.Role, u.Source, state, last)
	}
	for _, n := range a.env {
		fmt.Fprintf(tw, "%s\tadmin\tenvironment\t\t\n", n)
	}
	return tw.Flush()
}

// authCmd runs panopticon auth mode local: it stores auth.mode local in the
// database, ends the sessions the form does not accept, and reopens the form.
func authCmd(args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 0 || args[0] != "mode" {
		return errors.New("usage: panopticon auth mode local [--config file]")
	}
	fs := flag.NewFlagSet("auth mode", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "config file")
	mode, err := parseNamed(fs, args[1:], true)
	if err != nil {
		return errors.New("usage: panopticon auth mode local [--config file]")
	}
	if mode != "local" {
		return fmt.Errorf("auth mode: only local is available here, got %q", mode)
	}
	acc, cfg, err := openAccounts(*cfgPath)
	if err != nil {
		return err
	}
	defer acc.db.Close()
	c, err := acc.countAdmins()
	if err != nil {
		return err
	}
	if c.Env == 0 && c.WithPassword == 0 {
		return errors.New("no administrator could sign in at the form: add one first with panopticon user add <name> --admin")
	}
	if err := acc.db.PutSettings([]store.SettingRow{{Key: "auth.mode", Value: json.RawMessage(`"local"`)}}, cliActor, "cli"); err != nil {
		return err
	}
	n, err := acc.db.RevokeSessionsByMethod(auth.RefusedMethods("local"))
	if err != nil {
		return err
	}
	acc.audit(auth.EventModeChanged, "local", fmt.Sprintf("to local, %d sessions ended", n))
	fmt.Fprintf(stdout, "auth.mode stored as local; %d provider sessions ended\n", n)
	if v := os.Getenv("PANOPTICON_AUTH_MODE"); v != "" {
		fmt.Fprintf(stdout, "note: PANOPTICON_AUTH_MODE=%s in the environment wins over the stored value\n", v)
	} else if cfg.Auth.Mode != "" {
		fmt.Fprintf(stdout, "note: auth.mode is set to %q in the config file and wins over the stored value\n", cfg.Auth.Mode)
	}
	fmt.Fprintln(stdout, "A running Panopticon applies it within a few seconds.")
	return nil
}
