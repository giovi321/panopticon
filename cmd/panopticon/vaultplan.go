package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/tracker"
)

// vaultPlan prints what the first start of this version does in the vault:
// the clashing notes it renumbers, the notes it backfills for active issues
// past the grace and the link rows it rewrites. It writes nothing to the
// vault folder and stores nothing in the outbox. It opens the database, which
// runs the migrations, so point -db at a copy of the live database.
//
//	panopticon vault-plan -config panopticon.yaml -db copy.db -issues-dir Issues
func vaultPlan(args []string, w io.Writer) error {
	fs := flag.NewFlagSet("vault-plan", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "config file")
	dbPath := fs.String("db", "", "database to read, meant for a copy; default the config's database")
	issuesDir := fs.String("issues-dir", "", "the Issues folder; default the config's vault.issues_dir")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *cfgPath == "" {
		return errors.New("vault-plan needs -config")
	}
	cfg, err := config.Load(*cfgPath, os.Getenv)
	if err != nil {
		return err
	}
	if *dbPath == "" {
		*dbPath = cfg.Database
	}
	if _, err := os.Stat(*dbPath); err != nil {
		return fmt.Errorf("database %s: %w (vault-plan reads a copy of the live database and does not create one)", *dbPath, err)
	}
	if *issuesDir == "" {
		*issuesDir = cfg.Vault.IssuesDir
	}
	if *issuesDir == "" {
		return errors.New("no issues folder: set vault.issues_dir or pass -issues-dir")
	}
	loc, err := time.LoadLocation(cfg.Vault.Timezone)
	if err != nil {
		return fmt.Errorf("vault.timezone: %w", err)
	}
	db, err := store.Open(*dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	now := func() time.Time { return time.Now().UTC() }
	st := state.New(now, cfg.StaleAfter.Duration)
	nodes, items, err := db.Load()
	if err != nil {
		return err
	}
	st.Load(nodes, items)
	eng := engine.New(db, st, now, cfg.StaleAfter.Duration, log)
	if err := eng.Load(); err != nil {
		return err
	}
	v := tracker.New(*issuesDir, loc, db, eng, now, log)
	v.Nodes = st.Nodes
	v.PublicURL = cfg.PublicURL
	b := channels.Backoff{Base: cfg.Outbox.BackoffBase.Duration, Max: cfg.Outbox.BackoffMax.Duration, MaxAttempts: cfg.Outbox.MaxAttempts}
	ob, err := channels.New(db, nil, cfg.PublicURL, b, now, log)
	if err != nil {
		return err
	}
	ob.Grace = cfg.Vault.Grace.Duration
	ts, err := ob.PlanTracks(now())
	if err != nil {
		return err
	}
	p, err := v.Plan(ts)
	if err != nil {
		return err
	}
	for _, c := range p.Clashes {
		fmt.Fprintf(w, "renumber #%d %q -> #%d (taken by %q)\n", c.Number, c.Own, c.NewNumber, c.Others[0])
	}
	for _, c := range p.Create {
		fmt.Fprintf(w, "create   #%d for %s %s\n", c.Number, c.Local, c.Title)
	}
	for _, f := range p.Links {
		fmt.Fprintf(w, "link     %q\n", f)
	}
	fmt.Fprintf(w, "total: %d renumbered, %d created, %d link rows\n", len(p.Clashes), len(p.Create), len(p.Links))
	return nil
}
