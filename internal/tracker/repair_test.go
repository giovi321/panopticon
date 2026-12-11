package tracker_test

import (
	"errors"
	"github.com/giovi321/panopticon/internal/tracker"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/engine"
)

// noteAt opens Panopticon's note, which takes 246 after a padding file.
func (r *rig) noteAt(n string) string {
	r.t.Helper()
	r.write("245 pad.md", "x")
	r.openNote()
	fs := r.noteFiles()
	if len(fs) != 2 || !strings.HasPrefix(fs[1], "246 ") {
		r.t.Fatalf("files %v", fs)
	}
	return fs[1]
}

func (r *rig) renumberedEvents() []engine.Event {
	var out []engine.Event
	for _, ev := range r.issue().Events {
		if ev.Kind == engine.EvNoted && strings.HasPrefix(ev.Text, "Renumbered") {
			out = append(out, ev)
		}
	}
	return out
}

func TestRepairRenumbersOwnNote(t *testing.T) {
	r := newRig(t)
	own := r.noteAt("246")
	foreign := "246 Other fan.md"
	body := "---\nid: 246\n---\n\nfan notes\n"
	r.write(foreign, body)
	r.poll()
	fs := r.noteFiles()
	if len(fs) != 3 || fs[0] != "245 pad.md" || fs[1] != foreign || !strings.HasPrefix(fs[2], "247 ") {
		t.Fatalf("files %v", fs)
	}
	if want := "247" + strings.TrimPrefix(own, "246"); fs[2] != want {
		t.Fatalf("name %q want %q", fs[2], want)
	}
	if r.read(foreign) != body {
		t.Errorf("foreign file changed:\n%s", r.read(foreign))
	}
	got := r.read(fs[2])
	for _, w := range []string{"id: 247\n", "# #247 ", "|Panopticon|[issue #247](https://panopticon.example/#/issues/247)|\n",
		"panopticon: renumbered from #246: the number is taken by " + foreign} {
		if !strings.Contains(got, w) {
			t.Errorf("note lacks %q:\n%s", w, got)
		}
	}
	if strings.Contains(got, "#246") && !strings.Contains(got, "renumbered from #246") {
		t.Errorf("old number left:\n%s", got)
	}
	if strings.Contains(got, "id: 246") || strings.Contains(got, "# #246") {
		t.Errorf("old number left:\n%s", got)
	}
	id, err := r.eng.Resolve("247")
	if err != nil || id != 1 {
		t.Fatalf("247 resolves to %d, %v", id, err)
	}
	if id, err := r.eng.Resolve("L1"); err != nil || id != 1 {
		t.Fatalf("L1 resolves to %d, %v", id, err)
	}
	if _, err := r.eng.Resolve("246"); err == nil {
		t.Errorf("246 still resolves")
	}
	evs := r.renumberedEvents()
	if len(evs) != 1 || evs[0].Who != "vault" || evs[0].Text != "Renumbered from #246 to #247: the number is taken by "+foreign {
		t.Fatalf("events %+v", evs)
	}
	// A later poll changes nothing and the lines stay known.
	r.poll()
	if got2 := r.read(fs[2]); got2 != got {
		t.Errorf("second poll changed the note:\n%s", got2)
	}
	if len(r.renumberedEvents()) != 1 {
		t.Errorf("renumbered twice")
	}
}

func TestRepairForeignKeyIsForeign(t *testing.T) {
	r := newRig(t)
	own := r.noteAt("246")
	r.write("246 Other fan.md", "---\nid: 246\npanopticon: 99\n---\n")
	r.poll()
	fs := r.noteFiles()
	if len(fs) != 3 || !strings.HasPrefix(fs[2], "247 ") || fs[2] == own {
		t.Fatalf("files %v", fs)
	}
}

func TestRepairLeavesOwnOnly(t *testing.T) {
	r := newRig(t)
	own := r.noteAt("246")
	before := r.read(own)
	r.poll()
	if fs := r.noteFiles(); len(fs) != 2 || fs[1] != own || r.read(own) != before {
		t.Fatalf("files %v", fs)
	}
	if len(r.renumberedEvents()) != 0 {
		t.Errorf("events")
	}
}

func TestRepairSkipsReserved(t *testing.T) {
	r := newRig(t)
	r.noteAt("246")
	r.write("246 Other fan.md", "x")
	r.reserve(247)
	r.poll()
	fs := r.noteFiles()
	if len(fs) != 3 || !strings.HasPrefix(fs[2], "248 ") {
		t.Fatalf("files %v", fs)
	}
}

func TestRepairTwoClashes(t *testing.T) {
	r := newRig(t)
	first := r.noteAt("246")
	r.write("248 pad two.md", "x")
	// A second tracked issue gets the next note, 249.
	r.feed("kestrel", "fs_usage/root", "95")
	r.step()
	r.advance(graceWait)
	r.step()
	fs := r.noteFiles()
	if len(fs) != 4 || !strings.HasPrefix(fs[3], "249 ") {
		t.Fatalf("files %v", fs)
	}
	second := fs[3]
	// The deploy case: the other writer's files sit at 246 and 249 and the
	// highest file is 250.
	r.write("246 Other a.md", "a")
	r.write("249 Other b.md", "b")
	r.write("250 Other c.md", "c")
	r.poll()
	got := r.noteFiles()
	want := []string{"245 pad.md", "246 Other a.md", "248 pad two.md", "249 Other b.md", "250 Other c.md",
		"251" + strings.TrimPrefix(first, "246"), "252" + strings.TrimPrefix(second, "249")}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("files %v want %v", got, want)
	}
}

func TestRepairCopyIsNotAClash(t *testing.T) {
	r := newRig(t)
	own := r.noteAt("246")
	// An Obsidian copy of the note: same panopticon key, same number.
	r.write("246 copy 1.md", r.read(own))
	before := r.files()
	r.poll()
	if got := r.files(); strings.Join(got, "|") != strings.Join(before, "|") {
		t.Fatalf("files %v want %v", got, before)
	}
	if len(r.renumberedEvents()) != 0 {
		t.Errorf("renumbered")
	}
}

func TestRepairInterruptedIsAdopted(t *testing.T) {
	r := newRig(t)
	own := r.noteAt("246")
	r.write("246 Other fan.md", "x")
	// An earlier renumbering wrote 247 but did not reach the store.
	r.write("247"+strings.TrimPrefix(own, "246"), strings.Replace(r.read(own), "id: 246", "id: 247", 1)+
		"- 2026-12-07 11:00 panopticon: renumbered from #246: the number is taken by 246 Other fan.md\n")
	r.poll()
	fs := r.noteFiles()
	if len(fs) != 3 || fs[1] != "246 Other fan.md" || fs[2] != "247"+strings.TrimPrefix(own, "246") {
		t.Fatalf("files %v", fs)
	}
	if id, err := r.eng.Resolve("247"); err != nil || id != 1 {
		t.Fatalf("247 resolves to %d, %v", id, err)
	}
}

func TestRepairLeadingZeros(t *testing.T) {
	r := newRig(t)
	own := r.noteAt("246")
	zero := "0246" + strings.TrimPrefix(own, "246")
	if err := os.Rename(filepath.Join(r.dir, own), filepath.Join(r.dir, zero)); err != nil {
		t.Fatal(err)
	}
	r.write("246 Other fan.md", "x")
	r.poll()
	fs := r.noteFiles()
	if len(fs) != 3 || fs[2] != "247"+strings.TrimPrefix(own, "246") {
		t.Fatalf("files %v", fs)
	}
}

type failRenumber struct{ tracker.Store }

func (failRenumber) Renumber(string, string, int) error { return errors.New("store down") }

func TestRepairStoreFailureKeepsOldNote(t *testing.T) {
	r := newRig(t)
	own := r.noteAt("246")
	r.write("246 Other fan.md", "x")
	before := r.read(own)
	good := r.v.Store
	r.v.Store = failRenumber{good}
	r.poll()
	fs := r.noteFiles()
	if len(fs) != 3 || fs[1] != own || r.read(own) != before {
		t.Fatalf("files %v", fs)
	}
	if left, _ := filepath.Glob(filepath.Join(r.dir, "247 *")); len(left) != 0 {
		t.Fatalf("new file left: %v", left)
	}
	r.v.Store = good
	r.poll()
	if fs := r.noteFiles(); len(fs) != 3 || !strings.HasPrefix(fs[2], "247 ") {
		t.Fatalf("files %v", fs)
	}
}

func TestRepairDuplicateIsNotAdopted(t *testing.T) {
	r := newRig(t)
	own := r.noteAt("246")
	r.write("246 Other fan.md", "x")
	dup := "247" + strings.TrimPrefix(own, "246")
	r.write(dup, strings.Replace(r.read(own), "id: 246", "id: 247", 1)+"- my own edit\n")
	ownBody := r.read(own)
	r.poll()
	fs := r.noteFiles()
	if len(fs) != 4 {
		t.Fatalf("files %v", fs)
	}
	if !strings.Contains(r.read(dup), "- my own edit") {
		t.Errorf("duplicate lost its edit")
	}
	// The live note moved to 248 with its content, the duplicate stayed.
	moved := "248" + strings.TrimPrefix(own, "246")
	if !strings.Contains(strings.Join(fs, "|"), moved) || !strings.Contains(r.read(moved), "renumbered from #246") {
		t.Fatalf("files %v", fs)
	}
	_ = ownBody
}
