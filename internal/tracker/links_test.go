package tracker_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/tracker"
)

const oldRow = "|Panopticon|[problem #4](https://panopticon.example/#/problems/4)|"

func (r *rig) oldRow(name string) {
	r.t.Helper()
	body := r.read(name)
	i := strings.Index(body, "|Panopticon|")
	j := strings.Index(body[i:], "\n")
	r.write(name, body[:i]+oldRow+body[i+j:])
}

func TestLinkRowsRewrittenOnce(t *testing.T) {
	r := newRig(t)
	first := r.noteAt("246")
	r.feed("kestrel", "fs_usage/root", "95")
	r.step()
	r.advance(graceWait)
	r.step()
	fs := r.noteFiles()
	second := fs[len(fs)-1]
	r.oldRow(first)
	r.oldRow(second)
	foreign := "300 Other.md"
	foreignBody := "---\nid: 300\n---\n\n" + oldRow + "\n"
	r.write(foreign, foreignBody)
	r.poll()
	for _, f := range []string{first, second} {
		n := f[:3]
		want := "|Panopticon|[issue #" + n + "](https://panopticon.example/#/issues/" + n + ")|\n"
		if got := r.read(f); !strings.Contains(got, want) || strings.Contains(got, "problem") {
			t.Errorf("%s:\n%s", f, got)
		}
	}
	if r.read(foreign) != foreignBody {
		t.Errorf("foreign note changed:\n%s", r.read(foreign))
	}
	if ok, err := r.db.MetaDone(tracker.LinkRowsKey); err != nil || !ok {
		t.Fatalf("meta %v %v", ok, err)
	}
	// An owner edit of the row stays.
	body := r.read(first)
	edited := strings.Replace(body, "|Panopticon|[issue #246](https://panopticon.example/#/issues/246)|", "|Panopticon|my own link|", 1)
	r.write(first, edited)
	r.poll()
	if got := r.read(first); got != edited {
		t.Errorf("owner edit touched:\n%s", got)
	}
}

func TestLinkRowsFollowRenamedNote(t *testing.T) {
	r := newRig(t)
	own := r.noteAt("246")
	r.oldRow(own)
	renamed := "246 My own title.md"
	if err := os.Rename(filepath.Join(r.dir, own), filepath.Join(r.dir, renamed)); err != nil {
		t.Fatal(err)
	}
	if err := r.v.RewriteLinkRows(); err != nil {
		t.Fatal(err)
	}
	if got := r.read(renamed); !strings.Contains(got, "|Panopticon|[issue #246](https://panopticon.example/#/issues/246)|\n") {
		t.Errorf("renamed note not rewritten:\n%s", got)
	}
}

func TestForeignFileAtStoredNameIsNotTheNote(t *testing.T) {
	for name, key := range map[string]string{"other key": "panopticon: 99\n", "missing key": ""} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			own := r.noteAt("246")
			r.oldRow(own)
			// The owner renamed the real note; another writer's file now sits
			// at the stored name, with a thread that asks for a snooze.
			moved := "246 Renamed by owner.md"
			if err := os.Rename(filepath.Join(r.dir, own), filepath.Join(r.dir, moved)); err != nil {
				t.Fatal(err)
			}
			foreign := "---\nid: 246\n" + key + "---\n\n" + oldRow + "\n\n## Thread\n\n- 2026-12-07 11:00 panopticon: Raised: lost line\nsnooze 2h\n"
			r.write(own, foreign)
			// Direct, without repair, which also locates notes.
			if err := r.v.RewriteLinkRows(); err != nil {
				t.Fatal(err)
			}
			if got := r.read(moved); !strings.Contains(got, "|Panopticon|[issue #246](https://panopticon.example/#/issues/246)|\n") {
				t.Errorf("real note row not rewritten:\n%s", got)
			}
			if got := r.read(own); got != foreign {
				t.Errorf("foreign file changed:\n%s", got)
			}
		})
	}
}

func TestForeignFileAtStoredNameGetsNothing(t *testing.T) {
	r := newRig(t)
	own := r.noteAt("246")
	foreign := "---\nid: 246\npanopticon: 99\n---\n\n## Thread\n\n- 2026-12-07 11:00 panopticon: Raised: lost line\nsnooze 2h\n"
	r.write(own, foreign)
	_ = r.v.Poll() // the note is gone: an error, not a write
	r.recoverIssue()
	r.poll2()
	if got := r.read(own); got != foreign {
		t.Errorf("foreign file changed:\n%s", got)
	}
	if p := r.issue(); !p.SnoozedUntil.IsZero() {
		t.Errorf("a decision was applied from the foreign file: %+v", p)
	}
}

// poll2 polls and ignores the error of a note that is gone.
func (r *rig) poll2() { _ = r.v.Poll() }
