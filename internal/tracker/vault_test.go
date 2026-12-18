package tracker_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/tracker"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

// rig: engine, store, outbox and the vault channel on a temporary Issues
// folder, with a fake clock. Rules raise and clear at once.
type rig struct {
	t   *testing.T
	now time.Time
	dir string
	st  *state.State
	db  *store.Store
	eng *engine.Engine
	v   *tracker.Vault
	o   *channels.Outbox
}

func testLoc(t *testing.T) *time.Location {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{t: t, now: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)}
	r.dir = filepath.Join(t.TempDir(), "ops-notes", "Issues")
	if err := os.MkdirAll(r.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	r.db = db
	r.st = state.New(r.clock, time.Hour)
	r.eng = engine.New(db, r.st, r.clock, time.Hour, quiet)
	if err := r.eng.Load(); err != nil {
		t.Fatal(err)
	}
	rs, _ := r.eng.Rules()
	for _, x := range rs {
		r.eng.DeleteRule(x.ID)
	}
	r.v = tracker.New(r.dir, testLoc(t), db, r.eng, r.clock, quiet)
	r.v.PublicURL = "https://panopticon.example"
	o, err := channels.New(db, []channels.Spec{{ID: "vault", Type: "vault", Enabled: true, Events: []string{"all"}, Channel: r.v}},
		"https://panopticon.example", channels.DefaultBackoff(), r.clock, quiet)
	if err != nil {
		t.Fatal(err)
	}
	r.o = o
	return r
}

func (r *rig) clock() time.Time { return r.now }

func (r *rig) rule(key, sev, track string) {
	r.t.Helper()
	if _, err := r.eng.CreateRule(engine.Rule{Name: "Disk usage", Type: engine.TypeThreshold, Selector: engine.Selector{Node: "*", Key: key},
		Raise: "[VALUE] > 90", RaiseFor: "0s", Clear: "[VALUE] < 80", ClearFor: "0s", Severity: sev, Track: track, Enabled: true}); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) feed(node, key, v string) {
	r.st.EnsureNode(node, "host", "t")
	r.st.SetNodeInfo(node, strings.ToUpper(node), "", "t")
	r.st.SetItemMeta(node, key, "t", state.Meta{Name: key, Unit: "%", Kind: state.KindNumber})
	r.st.Observe(state.Observation{Node: node, Key: key, Source: "t", Raw: v, At: r.now})
	r.eng.Evaluate()
}

func (r *rig) advance(d time.Duration) {
	r.now = r.now.Add(d)
	r.eng.Evaluate()
}

// step dispatches, delivers to the vault and reads the notes back.
func (r *rig) step() {
	r.t.Helper()
	if err := r.o.Dispatch(); err != nil {
		r.t.Fatal(err)
	}
	if _, err := r.o.DeliverDue(context.Background(), "vault"); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) poll() {
	r.t.Helper()
	if err := r.v.Poll(); err != nil {
		r.t.Fatal(err)
	}
	r.step() // decisions made by the read-back are answered in the thread
}

func (r *rig) files() []string {
	ents, _ := os.ReadDir(r.dir)
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

func (r *rig) read(name string) string {
	r.t.Helper()
	b, err := os.ReadFile(filepath.Join(r.dir, name))
	if err != nil {
		r.t.Fatal(err)
	}
	return string(b)
}

func (r *rig) write(name, body string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.dir, name), []byte(body), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// graceWait is vault.grace, which the rig leaves at its default.
const graceWait = channels.DefaultGrace

// openCritical opens a critical issue and lets it outlast the grace, which
// gets it a note.
func (r *rig) openCritical() string {
	r.t.Helper()
	r.rule("fs_usage/root", engine.SevCritical, engine.TrackLasting)
	r.feed("orion", "fs_usage/root", "93")
	r.step()
	r.advance(graceWait)
	r.step()
	fs := r.files()
	if len(fs) != 1 {
		r.t.Fatalf("files %v", fs)
	}
	return fs[0]
}

func TestNoteShape(t *testing.T) {
	r := newRig(t)
	r.write("244 ORION receiver-freshness.md", "---\nid: 244\n---\n")
	r.write("Issues.base", "x")
	name := r.openCritical2()
	if name != "245 ORION fs_usage root at 93 %.md" {
		t.Fatalf("name %q", name)
	}
	want := `---
id: 245
title: "ORION fs_usage/root at 93 %"
hosts:
  - ORION
status: open
priority: high
flagged: 2026-12-07
closed:
next_action:
related: []
verify: live
source: panopticon
updated: 2026-12-07
panopticon: 1
---

[[ops-notes|← Back to index]]

# #245 ORION fs_usage/root at 93 %

## Current state

Opened by Panopticon. The thread below is appended to as the issue changes; add a line there to answer: ` + "`snooze 2h`, `snooze 18:30`, `ignore`, `unsnooze`, or a line with `@agent`" + `.

|Field|Value|
|---|---|
|Node|ORION (` + "`orion`" + `)|
|Rule|Disk usage|
|Value|[VALUE] > 90 held for 0s (now 93 %)|
|Opened|2026-12-07 11:00 CET|
|Panopticon|[issue #245](https://panopticon.example/#/issues/245)|

## Thread

- 2026-12-07 11:00 panopticon: Raised: [VALUE] > 90 held for 0s (now 93 %)
`
	if got := r.read(name); got != want {
		t.Fatalf("note:\n%s\nwant:\n%s", got, want)
	}
	for _, f := range r.files() {
		if strings.HasSuffix(f, "~") {
			t.Errorf("temporary file left: %s", f)
		}
	}
}

func (r *rig) openCritical2() string {
	r.t.Helper()
	r.rule("fs_usage/root", engine.SevCritical, engine.TrackLasting)
	r.feed("orion", "fs_usage/root", "93")
	r.step()
	r.advance(graceWait)
	r.step()
	for _, f := range r.files() {
		if strings.HasPrefix(f, "245 ") {
			return f
		}
	}
	r.t.Fatalf("no note: %v", r.files())
	return ""
}

func TestNumberingSkipsGapsAndOtherFiles(t *testing.T) {
	r := newRig(t)
	for _, n := range []string{"1 a.md", "2 b.md", "7 c.md", "notes.md", "Issues.base", "10x.md"} {
		r.write(n, "x")
	}
	if err := os.Mkdir(filepath.Join(r.dir, "99 folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.rule("disk", engine.SevCritical, engine.TrackLasting)
	r.feed("h1", "disk", "95")
	r.feed("h2", "disk", "95")
	r.step()
	r.advance(graceWait)
	r.step()
	var got []string
	for _, f := range r.files() {
		if strings.HasPrefix(f, "100 ") || strings.HasPrefix(f, "101 ") {
			got = append(got, f)
		}
	}
	// The folder "99 folder" counts: the highest number in the directory wins.
	if len(got) != 2 || got[0] != "100 H1 disk at 95 %.md" || got[1] != "101 H2 disk at 95 %.md" {
		t.Fatalf("files %v", r.files())
	}
}

func TestConcurrentCreatesGetDistinctNumbers(t *testing.T) {
	r := newRig(t)
	r.write("245 existing.md", "x")
	// Two writers on the same directory (two processes), each creating notes.
	v2 := tracker.New(r.dir, testLoc(t), r.db, r.eng, r.clock, quiet)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		v := r.v
		if i%2 == 1 {
			v = v2
		}
		id := int64(i + 1)
		wg.Add(1)
		go func() {
			defer wg.Done()
			p := engine.Issue{ID: id, Title: fmt.Sprintf("Node%d unreachable", id), Root: fmt.Sprintf("Node%d", id),
				Node: "n", Severity: engine.SevCritical, Opened: r.now}
			ev := channels.Event{ID: id, IssueID: id, Event: engine.Event{At: r.now, Kind: engine.EvRaised, Who: "core", Text: "Raised"}}
			errs <- v.Send(context.Background(), channels.Delivery{Kind: channels.KindTracked, Issue: p, Event: ev, Thread: []channels.Event{ev}})
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string]bool{}
	n := 0
	for _, f := range r.files() {
		num := strings.Fields(f)[0]
		if seen[num] {
			t.Fatalf("number %s used twice: %v", num, r.files())
		}
		seen[num] = true
		n++
	}
	if n != 9 || !seen["253"] || seen["254"] {
		t.Fatalf("files %v", r.files())
	}
}

func TestFileNameSanitising(t *testing.T) {
	for _, c := range []struct{ node, title, want string }{
		{"ORION", "ORION unreachable", "246 ORION unreachable.md"},
		{"ORION", "disk at 93 %", "246 ORION disk at 93 %.md"},
		{"orion", "ORION md0/raid_failed_devices", "246 ORION md0 raid_failed_devices.md"},
		{"x", `a\b:c*d?e"f<g>h|i#j^k[l]m` + "\tn\x00o", "246 x a b c d e f g h i j k l m n o.md"},
		{"x", "  trailing dots... ", "246 x trailing dots.md"},
		{"", "???", "246 issue.md"},
	} {
		if got := tracker.FileName(246, c.node, c.title); got != c.want {
			t.Errorf("FileName(%q, %q) = %q, want %q", c.node, c.title, got, c.want)
		}
	}
	long := tracker.FileName(1, "n", strings.Repeat("é", 200))
	if len(long) > 130 || !strings.HasSuffix(long, ".md") {
		t.Errorf("long name %d bytes", len(long))
	}
}

func TestHandEditSurvivesAndThreadIsAppendOnly(t *testing.T) {
	r := newRig(t)
	name := r.openCritical()
	// The operator edits between two writes: a line in Current state, the
	// next_action, a remark in the thread, and a section after it.
	note := r.read(name)
	note = strings.Replace(note, "next_action:\n", "next_action: \"check the md0 array\"\n", 1)
	note = strings.Replace(note, "|Panopticon|", "Hand-written: the array is degraded.\n\n|Panopticon|", 1)
	note = strings.TrimRight(note, "\n") + "\n- 2026-12-07: looking at it now\n\n## Log\n\n- 2026-12-07: my own log\n"
	r.write(name, note)

	r.advance(10 * time.Minute)
	r.feed("orion", "fs_usage/root", "50")
	r.step()
	got := r.read(name)
	for _, keep := range []string{"next_action: \"check the md0 array\"", "Hand-written: the array is degraded.",
		"- 2026-12-07: looking at it now", "## Log\n\n- 2026-12-07: my own log"} {
		if !strings.Contains(got, keep) {
			t.Errorf("hand edit lost: %q\n%s", keep, got)
		}
	}
	if !strings.HasPrefix(got, note[:strings.Index(note, "status:")]) {
		t.Error("frontmatter before status changed")
	}
	want := "- 2026-12-07: looking at it now\n- 2026-12-07 11:20 panopticon: Recovered: [VALUE] < 80 held for 0s (now 50 %)\n\n## Log"
	if !strings.Contains(got, want) {
		t.Fatalf("recovered line not at the end of the thread:\n%s", got)
	}
	if !strings.Contains(got, "status: resolved\n") || !strings.Contains(got, "closed: 2026-12-07\n") {
		t.Fatalf("status not resolved:\n%s", got)
	}
	// Everything that was there is still there, in order: only lines were added.
	if lines := strings.Split(note, "\n"); !subsequence(lines, strings.Split(got, "\n"), "status:", "closed:", "updated:") {
		t.Fatalf("text rewritten:\n%s", got)
	}
}

// subsequence reports whether a appears in b in order, skipping lines that
// start with any of the given frontmatter keys (which Panopticon may set).
func subsequence(a, b []string, skip ...string) bool {
	j := 0
outer:
	for _, l := range a {
		for _, s := range skip {
			if strings.HasPrefix(l, s) {
				continue outer
			}
		}
		for j < len(b) && b[j] != l {
			j++
		}
		if j == len(b) {
			return false
		}
		j++
	}
	return true
}

func TestLastingAtExactlyTheGrace(t *testing.T) {
	r := newRig(t)
	r.rule("disk", engine.SevWarning, engine.TrackLasting)
	r.feed("orion", "disk", "95")
	r.step()
	r.advance(graceWait - time.Second)
	r.step()
	if fs := r.files(); len(fs) != 0 {
		t.Fatalf("note before the grace: %v", fs)
	}
	r.advance(time.Second)
	r.step()
	fs := r.files()
	if len(fs) != 1 || !strings.Contains(r.read(fs[0]), "priority: normal") {
		t.Fatalf("no note at the grace: %v", fs)
	}
}

func TestShortBlipGetsNoNote(t *testing.T) {
	r := newRig(t)
	r.rule("disk", engine.SevWarning, engine.TrackLasting)
	r.feed("orion", "disk", "95")
	r.advance(graceWait - time.Second)
	r.feed("orion", "disk", "50")
	r.advance(2 * time.Hour)
	r.step()
	if fs := r.files(); len(fs) != 0 {
		t.Fatalf("blip tracked: %v", fs)
	}
}

func TestCriticalWaitsForTheGrace(t *testing.T) {
	r := newRig(t)
	r.rule("disk", engine.SevCritical, engine.TrackLasting)
	r.feed("orion", "disk", "95")
	r.advance(graceWait - time.Second)
	r.step()
	if fs := r.files(); len(fs) != 0 {
		t.Fatalf("critical tracked before the grace: %v", fs)
	}
	r.advance(time.Second)
	r.step()
	if fs := r.files(); len(fs) != 1 {
		t.Fatalf("critical not tracked at the grace: %v", fs)
	}
}

func TestRecurrenceThreeInSevenDays(t *testing.T) {
	r := newRig(t)
	r.rule("disk", engine.SevWarning, engine.TrackLasting)
	for i := 0; i < 3; i++ {
		r.feed("orion", "disk", "95")
		r.advance(5 * time.Minute)
		r.feed("orion", "disk", "50")
		r.step()
		if fs := r.files(); (i < 2 && len(fs) != 0) || (i == 2 && len(fs) != 1) {
			t.Fatalf("after %d blips: %v", i+1, fs)
		}
		r.advance(2 * 24 * time.Hour)
	}
	note := r.read(r.files()[0])
	if !strings.Contains(note, "status: resolved") || !strings.Contains(note, "Recovered:") {
		t.Fatalf("third blip note:\n%s", note)
	}
}

func TestRecoveryAndReopenWithin24Hours(t *testing.T) {
	r := newRig(t)
	name := r.openCritical()
	r.advance(time.Hour)
	r.feed("orion", "fs_usage/root", "50")
	r.step()
	if !strings.Contains(r.read(name), "status: resolved") {
		t.Fatal("not resolved")
	}
	r.advance(23 * time.Hour)
	r.feed("orion", "fs_usage/root", "95")
	r.step()
	if fs := r.files(); len(fs) != 1 {
		t.Fatalf("reopen made a new note: %v", fs)
	}
	got := r.read(name)
	for _, want := range []string{"status: open\n", "closed:\n", "panopticon: reopened as issue L2 within 24 h", "now 95 %"} {
		if !strings.Contains(got, want) {
			t.Fatalf("reopen: missing %q\n%s", want, got)
		}
	}
	reopened, err := r.eng.Issue(2)
	if err != nil {
		t.Fatal(err)
	}
	noted := ""
	for _, ev := range reopened.Events {
		if ev.Kind == engine.EvNoted {
			noted = ev.Text
		}
	}
	if want := "Vault note #" + strings.SplitN(name, " ", 2)[0] + " (reopen of L1)"; noted != want {
		t.Fatalf("reopen announcement %q, want %q", noted, want)
	}
	// Recovery of the reopened issue resolves the note again.
	r.feed("orion", "fs_usage/root", "50")
	r.step()
	if !strings.Contains(r.read(name), "status: resolved") {
		t.Fatal("reopened issue's recovery did not resolve the note")
	}
	// More than 24 h later: a new note.
	r.advance(25 * time.Hour)
	r.feed("orion", "fs_usage/root", "95")
	r.step()
	if fs := r.files(); len(fs) != 2 {
		t.Fatalf("after 25 h: %v", fs)
	}
}

func (r *rig) answer(name, line string) {
	r.t.Helper()
	note := r.read(name)
	r.write(name, strings.TrimRight(note, "\n")+"\n"+line+"\n")
}

func (r *rig) issue() engine.Issue {
	r.t.Helper()
	p, err := r.eng.Issue(1)
	if err != nil {
		r.t.Fatal(err)
	}
	return p
}

func TestReadBackDecisions(t *testing.T) {
	r := newRig(t)
	name := r.openCritical()

	r.answer(name, "- snooze 2h")
	r.poll()
	p := r.issue()
	if p.State != engine.StateSnoozed || !p.SnoozedUntil.Equal(r.now.Add(2*time.Hour)) {
		t.Fatalf("snooze: %+v", p)
	}
	if !strings.Contains(r.read(name), "- 2026-12-07 11:10 panopticon: applied: Snoozed until Mon 7 Dec 12:10 UTC") {
		t.Fatalf("no applied line:\n%s", r.read(name))
	}
	last := p.Events[len(p.Events)-1]
	if last.Kind != engine.EvDecision || last.Who != tracker.Who {
		t.Fatalf("event %+v", last)
	}

	r.advance(time.Minute)
	r.answer(name, "unsnooze")
	r.poll()
	if p := r.issue(); p.State != engine.StateOpen {
		t.Fatalf("unsnooze: %s", p.State)
	}

	r.advance(time.Minute)
	r.answer(name, "- 2026-12-07: ignore")
	r.poll()
	if p := r.issue(); p.State != engine.StateIgnored {
		t.Fatalf("ignore: %s", p.State)
	}
	r.advance(time.Minute)
	r.answer(name, "- unsnooze")
	r.poll()

	// Snooze to a clock time, in the vault's time zone: 18:30 local is
	// 17:30 UTC in December.
	r.advance(time.Minute)
	r.answer(name, "- snooze 18:30")
	r.poll()
	if p := r.issue(); !p.SnoozedUntil.Equal(time.Date(2026, 12, 7, 17, 30, 0, 0, time.UTC)) {
		t.Fatalf("snooze 18:30: %+v", p.SnoozedUntil)
	}

	// @agent: recorded for triage (M5), answered in the thread.
	r.advance(time.Minute)
	r.answer(name, "- why is md0 degraded? @agent")
	r.poll()
	p = r.issue()
	last = p.Events[len(p.Events)-1]
	if last.Kind != engine.EvTriageRequested || last.Who != tracker.Who || !strings.Contains(last.Text, "@agent") {
		t.Fatalf("triage event %+v", last)
	}
	if !strings.Contains(r.read(name), "panopticon: triage requested\n") {
		t.Fatalf("no triage reply:\n%s", r.read(name))
	}

	// A bad line is answered, not applied.
	r.advance(time.Minute)
	r.answer(name, "- snooze soon")
	r.poll()
	if !strings.Contains(r.read(name), `panopticon: not applied: "snooze soon": "soon" is neither a duration`) {
		t.Fatalf("no refusal:\n%s", r.read(name))
	}
}

func TestDecisionAppliedOnceAndOwnLinesIgnored(t *testing.T) {
	r := newRig(t)
	name := r.openCritical()
	r.answer(name, "- ignore")
	r.poll()
	count := func() int {
		n := 0
		for _, e := range r.issue().Events {
			if e.Kind == engine.EvDecision {
				n++
			}
		}
		return n
	}
	if count() != 1 {
		t.Fatalf("decisions %d", count())
	}
	// Polling again, and after a restart of the vault, applies nothing new.
	r.poll()
	r.v = tracker.New(r.dir, testLoc(t), r.db, r.eng, r.clock, quiet)
	r.poll()
	if count() != 1 {
		t.Fatalf("applied twice: %d", count())
	}
	// A second "ignore" written later is a new line and applies again.
	r.eng.Decide(1, "unsnooze", time.Time{}, "me")
	r.step()
	r.answer(name, "- ignore")
	r.poll()
	if count() != 3 {
		t.Fatalf("second ignore: %d decisions", count())
	}
	// Panopticon's own lines, even ones that read like a decision, are
	// never applied.
	r.eng.Decide(1, "unsnooze", time.Time{}, "me")
	r.step()
	r.answer(name, "- 2026-12-07 11:30 panopticon: ignore")
	r.poll()
	if p := r.issue(); p.State != engine.StateOpen || count() != 4 {
		t.Fatalf("own-format line applied: %s, %d", p.State, count())
	}
}

func TestLostLineIsWrittenAgain(t *testing.T) {
	r := newRig(t)
	name := r.openCritical()
	// An editor overwrote the file with an older copy: the raised line is gone.
	note := r.read(name)
	stripped := strings.Replace(note, "- 2026-12-07 11:00 panopticon: Raised: [VALUE] > 90 held for 0s (now 93 %)\n", "", 1)
	r.write(name, stripped)
	r.poll()
	if !strings.Contains(r.read(name), "panopticon: Raised:") {
		t.Fatalf("lost line not restored:\n%s", r.read(name))
	}
}

func TestRenamedNoteIsFollowed(t *testing.T) {
	r := newRig(t)
	name := r.openCritical()
	if err := os.Rename(filepath.Join(r.dir, name), filepath.Join(r.dir, "245 md0 degraded.md")); err != nil {
		t.Fatal(err)
	}
	r.feed("orion", "fs_usage/root", "50")
	r.step()
	if !strings.Contains(r.read("245 md0 degraded.md"), "Recovered:") {
		t.Fatal("renamed note not followed")
	}
}

func TestMissingDirectory(t *testing.T) {
	r := newRig(t)
	r.v.Dir = filepath.Join(r.dir, "nope")
	r.rule("disk", engine.SevCritical, engine.TrackLasting)
	r.feed("orion", "disk", "95")
	r.advance(graceWait)
	r.step()
	if r.v.Status() != "unavailable" {
		t.Fatalf("status %q", r.v.Status())
	}
	if err := r.v.Poll(); err == nil {
		t.Fatal("poll succeeded")
	}
	ds, _ := r.o.Deliveries(1)
	if len(ds) != 1 || ds[0].Status != channels.StatusPending || !strings.Contains(ds[0].LastError, "issues directory") {
		t.Fatalf("delivery %+v", ds)
	}
	// The engine is unaffected; once the directory exists the retry writes.
	if p, err := r.eng.Issue(1); err != nil || p.State != engine.StateOpen {
		t.Fatalf("engine: %v %+v", err, p)
	}
	if err := os.Mkdir(r.v.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	r.advance(30 * time.Second)
	r.step()
	if r.v.Status() != "ok" {
		t.Fatalf("status %q", r.v.Status())
	}
	if ents, _ := os.ReadDir(r.v.Dir); len(ents) != 1 {
		t.Fatalf("no note after retry: %v", ents)
	}
}

func TestTrackNeverAndThreadHeadingAdded(t *testing.T) {
	r := newRig(t)
	r.rule("disk", engine.SevCritical, engine.TrackNever)
	r.feed("orion", "disk", "95")
	r.advance(2 * time.Hour)
	r.step()
	if fs := r.files(); len(fs) != 0 {
		t.Fatalf("track never: %v", fs)
	}

	r2 := newRig(t)
	name := r2.openCritical()
	note := r2.read(name)
	r2.write(name, strings.Replace(note, "## Thread", "## Discussion", 1))
	r2.feed("orion", "fs_usage/root", "50")
	r2.step()
	got := r2.read(name)
	if !strings.Contains(got, "## Discussion") || !strings.HasSuffix(got, "## Thread\n\n- 2026-12-07 11:10 panopticon: Recovered: [VALUE] < 80 held for 0s (now 50 %)\n") {
		t.Fatalf("heading not added at the end:\n%s", got)
	}
}

func TestDisplayNameRule(t *testing.T) {
	docs := map[string]string{"egret": "egret", "orion": "ORION"}
	cases := []struct {
		name string
		n    state.Node
		want string
	}{
		{"doc set wins", state.Node{ID: "wren", Name: "ha", Doc: "ops-notes/WREN.md"}, "WREN"},
		{"doc wins over vault file", state.Node{ID: "orion", Name: "x", Doc: "ops-notes/Other.md"}, "Other"},
		{"vault file with other case", state.Node{ID: "ORION", Name: "orion"}, "ORION"},
		{"vault file lower case", state.Node{ID: "EGRET", Name: "Sec"}, "egret"},
		{"fallback to name", state.Node{ID: "nas1", Name: "NAS One"}, "NAS One"},
		{"fallback to id", state.Node{ID: "nas2"}, "nas2"},
	}
	for _, c := range cases {
		if got := tracker.DisplayName(c.n, docs); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestNoteUsesVaultHostCasing(t *testing.T) {
	r := newRig(t)
	if err := os.WriteFile(filepath.Join(filepath.Dir(r.dir), "ORION.md"), []byte("# ORION\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.v.Nodes = r.st.Nodes
	r.rule("fs_usage/root", engine.SevCritical, engine.TrackLasting)
	r.st.EnsureNode("orion", "host", "t")
	r.st.SetNodeInfo("orion", "orion", "", "t") // the node name is lower case
	r.st.SetItemMeta("orion", "fs_usage/root", "t", state.Meta{Name: "fs_usage/root", Unit: "%", Kind: state.KindNumber})
	r.st.Observe(state.Observation{Node: "orion", Key: "fs_usage/root", Source: "t", Raw: "93", At: r.now})
	r.eng.Evaluate()
	r.advance(graceWait)
	r.step()
	fs := r.files()
	if len(fs) != 1 || !strings.HasPrefix(fs[0], "1 ORION ") {
		t.Fatalf("files %v", fs)
	}
	note := r.read(fs[0])
	for _, want := range []string{"hosts:\n  - ORION\n", "title: \"ORION fs_usage/root", "# #1 ORION fs_usage/root", "|Node|ORION (`orion`)|"} {
		if !strings.Contains(note, want) {
			t.Errorf("note lacks %q:\n%s", want, note)
		}
	}
	if strings.Contains(note, "orion fs_usage") || strings.Contains(note, "- orion") {
		t.Errorf("lower-case host name leaked:\n%s", note)
	}
}

// Triage results reach the thread through the outbox like any event, and
// an agent's answer in the note is never read back as a request.
func TestTriageEventsMirroredToThread(t *testing.T) {
	r := newRig(t)
	name := r.openCritical()
	r.advance(time.Minute)
	r.eng.AddNote(1, engine.EvTriageStarted, "core", "Sent to triage: claudecode, then claudeapi")
	r.eng.AddNote(1, engine.EvAgentNote, "claudecode", "known #212: sdb again.\nNext: smartctl -a /dev/sdb on orion. Ask @agent again if it recurs")
	r.step()
	note := r.read(name)
	for _, s := range []string{
		"panopticon: Sent to triage: claudecode, then claudeapi",
		"panopticon: agent (claudecode): known #212: sdb again. Next: smartctl -a /dev/sdb on orion. Ask @agent again if it recurs",
	} {
		if !strings.Contains(note, s) {
			t.Errorf("thread lacks %q:\n%s", s, note)
		}
	}
	before := len(r.issue().Events)
	r.poll()
	if evs := r.issue().Events; len(evs) != before {
		t.Errorf("the agent's own line was read back: %+v", evs[before:])
	}
}

func TestNoteLinkRowNumber(t *testing.T) {
	r := newRig(t)
	r.write("250 ORION receiver-freshness.md", "---\nid: 250\n---\n")
	r.write("Issues.base", "x")
	r.reserve(251)
	r.openNote()
	got := r.read(r.noteFiles()[1])
	if !strings.Contains(got, "|Panopticon|[issue #252](https://panopticon.example/#/issues/252)|\n") || strings.Contains(got, "#/problems") {
		t.Fatalf("note:\n%s", got)
	}
}

// openNote opens a critical issue and lets it outlast the grace.
func (r *rig) openNote() {
	r.t.Helper()
	r.rule("fs_usage/root", engine.SevCritical, engine.TrackLasting)
	r.feed("orion", "fs_usage/root", "93")
	r.step()
	r.advance(graceWait)
	r.step()
}

// reserve holds a number from now for an hour.
func (r *rig) reserve(n int) {
	r.t.Helper()
	if err := r.db.Reserve(tracker.Reservation{Number: n, Actor: "test", ReservedAt: r.now, ExpiresAt: r.now.Add(tracker.ReserveFor)}); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) noteFiles() []string {
	var out []string
	for _, f := range r.files() {
		if strings.HasSuffix(f, ".md") {
			out = append(out, f)
		}
	}
	return out
}

func TestCreateSkipsReserved(t *testing.T) {
	r := newRig(t)
	r.write("250 old.md", "x")
	r.reserve(251)
	r.openNote()
	fs := r.noteFiles()
	if len(fs) != 2 || !strings.HasPrefix(fs[1], "252 ") {
		t.Fatalf("files %v", fs)
	}
}

func TestCreateAfterExpiredReservation(t *testing.T) {
	r := newRig(t)
	r.write("250 old.md", "x")
	r.reserve(251)
	r.rule("fs_usage/root", engine.SevCritical, engine.TrackLasting)
	r.feed("orion", "fs_usage/root", "93")
	r.step()
	r.advance(tracker.ReserveFor + time.Minute)
	r.step()
	fs := r.noteFiles()
	if len(fs) != 2 || !strings.HasPrefix(fs[1], "251 ") {
		t.Fatalf("files %v", fs)
	}
}

func TestNotedEvent(t *testing.T) {
	r := newRig(t)
	r.write("250 old.md", "x")
	r.openNote()
	fs := r.noteFiles()
	if len(fs) != 2 || !strings.HasPrefix(fs[1], "251 ") {
		t.Fatalf("files %v", fs)
	}
	note := fs[1]
	n := 0
	for _, ev := range r.issue().Events {
		if ev.Kind == engine.EvNoted {
			n++
			if ev.Who != "vault" || ev.Text != "Vault note #251: "+note {
				t.Errorf("event %+v", ev)
			}
		}
	}
	if n != 1 {
		t.Fatalf("noted events %d", n)
	}
	r.step()
	if strings.Contains(r.read(note), "Vault note #251") {
		t.Errorf("the noted event reached the thread:\n%s", r.read(note))
	}
	if st, _ := r.db.StatusWritten(note); st != "open" {
		t.Errorf("status written %q", st)
	}
}

// recover resolves the issue of the first note and lets the vault write it.
func (r *rig) recoverIssue() {
	r.t.Helper()
	r.feed("orion", "fs_usage/root", "50")
	r.step()
}

func setKey(body, key, val string) string {
	lines := strings.Split(body, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, key+":") {
			lines[i] = key + ": " + val
			break
		}
	}
	return strings.Join(lines, "\n")
}

func TestStatusLeftWhenOwnerChanged(t *testing.T) {
	r := newRig(t)
	name := r.openCritical()
	r.write(name, setKey(r.read(name), "status", "monitoring"))
	r.recoverIssue()
	got := r.read(name)
	if !strings.Contains(got, "status: monitoring\n") || !strings.Contains(got, "\nclosed:\n") {
		t.Fatalf("owner status not kept:\n%s", got)
	}
	if !strings.Contains(got, "Recovered:") {
		t.Fatalf("no recovery line:\n%s", got)
	}
}

func TestStatusWrittenWhenUnchanged(t *testing.T) {
	r := newRig(t)
	name := r.openCritical()
	r.recoverIssue()
	got := r.read(name)
	if !strings.Contains(got, "status: resolved\n") || !strings.Contains(got, "closed: 2026-12-07\n") {
		t.Fatalf("not resolved:\n%s", got)
	}
}

func TestObsidianOverwrite(t *testing.T) {
	r := newRig(t)
	name := r.openCritical()
	before := r.read(name)
	r.recoverIssue()
	r.write(name, before) // Obsidian saves the copy from before the recovery
	r.poll()
	got := r.read(name)
	if !strings.Contains(got, "Recovered:") {
		t.Errorf("lost thread line not written again:\n%s", got)
	}
	if !strings.Contains(got, "status: open\n") {
		t.Errorf("status forced back:\n%s", got)
	}
}

func TestObsidianOverwriteKeepsRenumber(t *testing.T) {
	r := newRig(t)
	own := r.noteAt("246")
	r.write("246 Other fan.md", "x")
	pre := r.read(own)
	r.poll()
	fs := r.noteFiles()
	moved := fs[len(fs)-1]
	if !strings.HasPrefix(moved, "247 ") {
		t.Fatalf("files %v", fs)
	}
	// Obsidian replaces the renumbered note by its pre-renumber copy.
	r.write(moved, pre)
	r.poll()
	r.poll()
	if got := r.noteFiles(); strings.Join(got, "|") != strings.Join(fs, "|") {
		t.Fatalf("files %v want %v", got, fs)
	}
	// The renumber's own line was lost with the overwrite and may come back,
	// but the note is not renamed again.
	if len(r.renumberedEvents()) != 1 {
		t.Errorf("renumbered again: %d", len(r.renumberedEvents()))
	}
}

func TestObsidianOverwriteKeepsNewNumber(t *testing.T) {
	r := newRig(t)
	own := r.noteAt("246")
	r.write("246 Other fan.md", "x")
	r.poll()
	fs := r.noteFiles()
	moved := fs[len(fs)-1]
	// An older copy of the renumbered note: right id and H1, thread line lost.
	cur := r.read(moved)
	lines := strings.Split(cur, "\n")
	var kept []string
	for _, l := range lines {
		if !strings.Contains(l, "renumbered from") {
			kept = append(kept, l)
		}
	}
	r.write(moved, strings.Join(kept, "\n"))
	r.poll()
	got := r.read(moved)
	if !strings.Contains(got, "id: 247\n") || !strings.Contains(got, "# #247 ") || !strings.Contains(got, "renumbered from #246") {
		t.Errorf("note:\n%s", got)
	}
	if after := r.noteFiles(); strings.Join(after, "|") != strings.Join(fs, "|") || moved == own {
		t.Errorf("files %v", after)
	}
}

// resolveAndReopen resolves the issue of name, lets set change the note, and
// reopens within 24 h.
func (r *rig) resolveAndReopen(name string, set func(string) string) {
	r.t.Helper()
	r.advance(time.Hour)
	r.recoverIssue()
	if set != nil {
		r.write(name, set(r.read(name)))
	}
	r.advance(2 * time.Hour)
	r.feed("orion", "fs_usage/root", "95")
	r.step()
}

func TestReopenLeavesOwnerStatus(t *testing.T) {
	r := newRig(t)
	name := r.openCritical()
	r.resolveAndReopen(name, func(b string) string { return setKey(b, "status", "monitoring") })
	got := r.read(name)
	if !strings.Contains(got, "status: monitoring\n") || !strings.Contains(got, "closed: 2026-12-07\n") {
		t.Fatalf("owner status or closed touched:\n%s", got)
	}
	if !strings.Contains(got, "reopened as issue") {
		t.Fatalf("no reopen line:\n%s", got)
	}
	if w, _ := r.db.StatusWritten(name); w != "resolved" {
		t.Errorf("recorded %q", w)
	}
}

func TestReopenWritesRecordedStatus(t *testing.T) {
	r := newRig(t)
	name := r.openCritical()
	r.resolveAndReopen(name, nil)
	got := r.read(name)
	if !strings.Contains(got, "status: open\n") || !strings.Contains(got, "\nclosed:\n") {
		t.Fatalf("not reopened:\n%s", got)
	}
	if w, _ := r.db.StatusWritten(name); w != "open" {
		t.Errorf("recorded %q", w)
	}
}

func TestStatusResyncsWhenAlreadyTarget(t *testing.T) {
	r := newRig(t)
	name := r.openCritical()
	// The note holds the target value, the record is older: the record is
	// brought up to date and the file is not written.
	r.write(name, setKey(r.read(name), "status", "resolved"))
	before := r.read(name)
	r.recoverIssue()
	if w, _ := r.db.StatusWritten(name); w != "resolved" {
		t.Errorf("recorded %q", w)
	}
	got := r.read(name)
	if !strings.Contains(got, "status: resolved\n") || !strings.Contains(got, "\nclosed:\n") {
		t.Errorf("closed written over the owner's note:\n%s", got)
	}
	if strings.Contains(before, "Recovered:") {
		t.Errorf("setup")
	}
}

func TestReportedEventReadsAsScriptReport(t *testing.T) {
	r := newRig(t)
	name := r.openCritical()
	r.advance(time.Minute)
	r.eng.AddNote(1, engine.EvReported, "source", "auth: HTTP 401")
	r.step()
	if note := r.read(name); !strings.Contains(note, "reported: auth: HTTP 401") {
		t.Errorf("thread lacks the script report:\n%s", note)
	}
}
