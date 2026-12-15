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
	"github.com/giovi321/panopticon/internal/store"
)

// cliActor is the actor of every audit row the command line writes.
const cliActor = "cli"

// accounts is the database the command opens, and the names of the
// break-glass users the environment defines.
type accounts struct {
	db  *store.Store
	env []string // every break-glass user: their names are reserved
	// envUsable counts those with a usable hash, as the server counts the
	// ones it can check.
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

// openAccounts opens the database at dbPath (-database, else
// PANOPTICON_DATABASE, else the default path) and reads the break-glass users
// from PANOPTICON_BASIC_USER_<NAME>; a bad one is an error that names its
// variable.
func openAccounts(dbPath string) (*accounts, error) {
	path := databasePath(dbPath, os.Getenv)
	db, err := openExisting(path)
	if err != nil {
		return nil, err
	}
	users, err := auth.EnvUsers(os.Environ())
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("break-glass users: %w", err)
	}
	a := &accounts{db: db}
	for _, u := range users {
		a.env = append(a.env, u.Name)
		a.envUsable++
	}
	eff, err := storedSettings(db, path, os.Getenv)
	if err != nil {
		db.Close()
		return nil, err
	}
	a.mode = auth.EffectiveOf(eff.Config.Auth, "").Mode
	return a, nil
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
  panopticon user add <name> [--admin|--viewer] [--database path]   password on stdin or prompted
  panopticon user passwd <name> [--database path]                   new password on stdin or prompted
  panopticon user enable <name> [--database path]
  panopticon user disable <name> [--database path]
  panopticon user list [--database path]
  panopticon auth mode local [--database path]                      reopens the sign-in form
The database is --database, else PANOPTICON_DATABASE, else panopticon.db.`

// userCmd runs panopticon user add|passwd|enable|disable|list against the
// database (--database, else PANOPTICON_DATABASE). Every change is written to the sign-in
// audit log with the actor cli. A running Panopticon reads users and sessions
// from the database on each request, so it sees the change at once.
func userCmd(args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New(userUsage)
	}
	sub := args[0]
	fs := flag.NewFlagSet("user "+sub, flag.ContinueOnError)
	dbPath := fs.String("database", "", "database; default PANOPTICON_DATABASE, else panopticon.db")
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
	acc, err := openAccounts(*dbPath)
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
		return errors.New("usage: panopticon auth mode local [--database path]")
	}
	fs := flag.NewFlagSet("auth mode", flag.ContinueOnError)
	dbPath := fs.String("database", "", "database; default PANOPTICON_DATABASE, else panopticon.db")
	mode, err := parseNamed(fs, args[1:], true)
	if err != nil {
		return errors.New("usage: panopticon auth mode local [--database path]")
	}
	if mode != "local" {
		return fmt.Errorf("auth mode: only local is available here, got %q", mode)
	}
	acc, err := openAccounts(*dbPath)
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
	}
	fmt.Fprintln(stdout, "A running Panopticon applies it within a few seconds.")
	return nil
}
