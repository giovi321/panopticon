package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/tracker"
)

func folder(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = string(b)
	}
	return out
}

// TestVaultPlanCommand builds a database with one noted issue, a foreign file
// that clashes with its note and a second issue past the grace, then runs the
// command on it.
func TestVaultPlanCommand(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "Issues")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(tmp, "p.db")
	cfgPath := filepath.Join(tmp, "panopticon.yaml")
	cfg := "auth: {mode: none}\npublic_url: https://panopticon.example\ndatabase: " + filepath.ToSlash(dbPath) +
		"\nchannels:\n  - {id: vault, type: vault}\nvault:\n  issues_dir: " + filepath.ToSlash(dir) + "\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	// The grace is real time in the command, so the issues are opened long ago.
	now := time.Now().UTC().Add(-3 * time.Hour)
	clock := func() time.Time { return now }
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	st := state.New(clock, time.Hour)
	eng := engine.New(db, st, clock, time.Hour, log)
	if err := eng.Load(); err != nil {
		t.Fatal(err)
	}
	rs, _ := eng.Rules()
	for _, x := range rs {
		eng.DeleteRule(x.ID)
	}
	loc, _ := time.LoadLocation("Europe/Zurich")
	v := tracker.New(dir, loc, db, eng, clock, log)
	v.PublicURL = "https://panopticon.example"
	ob, err := channels.New(db, []channels.Spec{{ID: "vault", Type: "vault", Enabled: true, Events: []string{"all"}, Channel: v}},
		"https://panopticon.example", channels.DefaultBackoff(), clock, log)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.CreateRule(engine.Rule{Name: "Disk usage", Type: engine.TypeThreshold, Selector: engine.Selector{Node: "*", Key: "fs_usage/root"},
		Raise: "[VALUE] > 90", RaiseFor: "0s", Clear: "[VALUE] < 80", ClearFor: "0s", Severity: engine.SevCritical, Track: engine.TrackLasting, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	feed := func(node string) {
		st.EnsureNode(node, "host", "t")
		st.SetNodeInfo(node, strings.ToUpper(node), "", "t")
		st.SetItemMeta(node, "fs_usage/root", "t", state.Meta{Name: "fs_usage/root", Unit: "%", Kind: state.KindNumber})
		st.Observe(state.Observation{Node: node, Key: "fs_usage/root", Source: "t", Raw: "93", At: now})
		eng.Evaluate()
	}
	step := func() {
		if err := ob.Dispatch(); err != nil {
			t.Fatal(err)
		}
		if _, err := ob.DeliverDue(context.Background(), "vault"); err != nil {
			t.Fatal(err)
		}
	}
	feed("orion")
	step()
	now = now.Add(channels.DefaultGrace)
	eng.Evaluate()
	step()
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 {
		t.Fatalf("files %v", ents)
	}
	own := ents[0].Name()
	num := own[:strings.Index(own, " ")]
	foreign := num + " Other fan.md"
	if err := os.WriteFile(filepath.Join(dir, foreign), []byte("---\nid: "+num+"\n---\n\nfan\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// An old link row.
	raw, _ := os.ReadFile(filepath.Join(dir, own))
	body := string(raw)
	i := strings.Index(body, "|Panopticon|")
	j := strings.Index(body[i:], "\n")
	body = body[:i] + "|Panopticon|[problem #4](https://panopticon.example/#/problems/4)|" + body[i+j:]
	if err := os.WriteFile(filepath.Join(dir, own), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	// A second issue, active past the grace, with no dispatch after it.
	feed("kestrel")
	now = now.Add(channels.DefaultGrace)
	eng.Evaluate()
	db.Close()

	before := folder(t, dir)
	_ = os.Chmod(dir, 0o555) // a read-only folder where the system enforces it
	defer os.Chmod(dir, 0o755)
	var out bytes.Buffer
	if err := vaultPlan([]string{"-config", cfgPath}, &out); err != nil {
		t.Fatal(err)
	}
	t.Logf("output:\n%s", out.String())
	_ = os.Chmod(dir, 0o755)
	if after := folder(t, dir); !reflect.DeepEqual(before, after) {
		t.Errorf("the folder changed:\n%v\n%v", before, after)
	}
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("lines %q", lines)
	}
	// The folder holds number 1 twice; the renumber takes 2, the create 3.
	if num != "1" {
		t.Fatalf("own number %s", num)
	}
	want := []string{
		"renumber #1 \"" + own + "\" -> #2 ",
		"create   #3 for L2 ",
		"link     \"" + own + "\"",
		"total: 1 renumbered, 1 created, 1 link rows",
	}
	for k, w := range want {
		if !strings.HasPrefix(lines[k], w) {
			t.Errorf("line %d %q lacks prefix %q", k, lines[k], w)
		}
	}
	if !strings.HasSuffix(lines[0], `(taken by "`+foreign+`")`) || !strings.Contains(lines[1], " for L2 ") || !strings.Contains(lines[1], "fs_usage/root") {
		t.Errorf("lines %q", lines)
	}
}

func TestVaultPlanNeedsDatabase(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "p.yaml")
	if err := os.WriteFile(cfgPath, []byte("auth: {mode: none}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(tmp, "none.db")
	err := vaultPlan([]string{"-config", cfgPath, "-db", missing, "-issues-dir", tmp}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "database") {
		t.Fatalf("err %v", err)
	}
	if _, serr := os.Stat(missing); serr == nil {
		t.Error("an empty database was created")
	}
}
