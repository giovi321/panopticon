package main

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/replay"
	"github.com/giovi321/panopticon/internal/store"
)

func TestRecordEnd(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	if end, over, err := recordEnd("", now); err != nil || over || !end.IsZero() {
		t.Errorf("no -until: %v %v %v", end, over, err)
	}
	end, over, err := recordEnd("2026-12-14T17:30:00Z", now)
	if err != nil || over || !end.Equal(time.Date(2026, 12, 14, 17, 30, 0, 0, time.UTC)) {
		t.Errorf("before the end: %v %v %v", end, over, err)
	}
	if _, over, _ := recordEnd("2026-12-14T17:30:00Z", now.Add(5*24*time.Hour)); !over {
		t.Error("after the end: want over, so a restarted recorder records nothing")
	}
	if _, over, _ := recordEnd("2026-12-14T17:30:00Z", time.Date(2026, 12, 14, 17, 30, 0, 0, time.UTC)); !over {
		t.Error("at the end: want over")
	}
	if _, _, err := recordEnd("14.12.2026", now); err == nil {
		t.Error("bad time: want an error")
	}
}

// record and replay never fall back to PANOPTICON_DATABASE (the image points
// it at the live database): only -database names one.
func TestExplicitDatabaseIgnoresEnvironment(t *testing.T) {
	t.Setenv("PANOPTICON_DATABASE", "/data/panopticon.db")
	if _, err := explicitDatabase("record", ""); err == nil || !strings.Contains(err.Error(), "-database") {
		t.Fatalf("no flag: want an error naming -database, got %v", err)
	}
	if p, err := explicitDatabase("record", "copy.db"); err != nil || p != "copy.db" {
		t.Fatalf("flag: %q %v", p, err)
	}
}

func TestRecordRefusesWithoutDatabase(t *testing.T) {
	live := filepath.Join(t.TempDir(), "live.db")
	db, err := store.Open(live)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	t.Setenv("PANOPTICON_DATABASE", live)
	out := filepath.Join(t.TempDir(), "rec.jsonl")
	err = record([]string{"-out", out}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), "-database") {
		t.Fatalf("want a refusal naming -database, got %v", err)
	}
	if _, statErr := os.Stat(out); statErr == nil {
		t.Error("the recording file was created")
	}
}

func TestReplayIgnoresEnvironmentDatabase(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PANOPTICON_DATABASE", filepath.Join(dir, "missing.db"))
	in := filepath.Join(dir, "in.jsonl")
	var rec strings.Builder
	if err := replay.NewWriter(&rec).Write(replay.NewMessage(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), "srv/status", []byte("online"), false)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(in, []byte(rec.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	// With the variable pointing at a missing file, a replay without
	// -database still runs on the defaults and never touches it.
	if err := runReplay([]string{"-in", in}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "missing.db")); err == nil {
		t.Error("the database named by the environment was created")
	}
	if err := runReplay([]string{"-in", in, "-database", filepath.Join(dir, "none.db")}, io.Discard); err == nil {
		t.Error("an explicit missing database: want an error")
	}
}
