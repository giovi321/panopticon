package tracker_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/tracker"
)

// snapshot is the folder's file names and contents.
func (r *rig) snapshot() map[string]string {
	r.t.Helper()
	out := map[string]string{}
	ents, err := os.ReadDir(r.dir)
	if err != nil {
		r.t.Fatal(err)
	}
	for _, e := range ents {
		b, err := os.ReadFile(filepath.Join(r.dir, e.Name()))
		if err != nil {
			r.t.Fatal(err)
		}
		out[e.Name()] = string(b)
	}
	return out
}

func TestPlanLists(t *testing.T) {
	r := newRig(t)
	own := r.noteAt("246")
	foreign := "246 Other fan.md"
	r.write(foreign, "---\nid: 246\n---\n\nfan notes\n")
	r.oldRow(own)
	// An active issue past the grace that has no note yet: no step after the
	// advance, so the dispatch has not decided on it.
	r.feed("kestrel", "fs_usage/root", "95")
	r.advance(graceWait)
	ts, err := r.o.PlanTracks(r.now)
	if err != nil || len(ts) != 1 {
		t.Fatalf("tracks %+v %v", ts, err)
	}
	before := r.snapshot()
	cursor, _ := r.db.OutboxCursor()

	p, err := r.v.Plan(ts)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Clashes) != 1 || p.Clashes[0].Number != 246 || p.Clashes[0].Own != own ||
		p.Clashes[0].NewNumber != 247 || !reflect.DeepEqual(p.Clashes[0].Others, []string{foreign}) {
		t.Errorf("clashes %+v", p.Clashes)
	}
	if len(p.Create) != 1 || p.Create[0].Local != "L2" || p.Create[0].Number != 248 || !strings.Contains(p.Create[0].Title, "fs_usage/root") {
		t.Errorf("create %+v", p.Create)
	}
	if !reflect.DeepEqual(p.Links, []string{own}) {
		t.Errorf("links %v", p.Links)
	}
	if after := r.snapshot(); !reflect.DeepEqual(before, after) {
		t.Errorf("the folder changed:\n%v\n%v", before, after)
	}
	if c, _ := r.db.OutboxCursor(); c != cursor {
		t.Errorf("cursor moved")
	}
	if rs, _ := r.db.Reservations(r.now); len(rs) != 0 {
		t.Errorf("reservations stored: %+v", rs)
	}
	// Once the rewrite is recorded there are no link rows to list.
	if err := r.db.SetMeta(tracker.LinkRowsKey, "done"); err != nil {
		t.Fatal(err)
	}
	if p, err := r.v.Plan(ts); err != nil || len(p.Links) != 0 {
		t.Errorf("links after the rewrite %v %v", p.Links, err)
	}
}

func TestPlanReopen(t *testing.T) {
	r := newRig(t)
	own := r.noteAt("246")
	tr := []channels.Track{{IssueID: 2, ReopenOf: 1, Reason: channels.ReasonReopen}}
	p, err := r.v.Plan(tr)
	if err != nil || len(p.Create) != 0 {
		t.Fatalf("reopen of a present note: %+v %v", p, err)
	}
	if err := os.Remove(filepath.Join(r.dir, own)); err != nil {
		t.Fatal(err)
	}
	p, err = r.v.Plan(tr)
	if err != nil || len(p.Create) != 1 || p.Create[0].Local != "L2" || p.Create[0].Number != 246 {
		t.Fatalf("reopen of a gone note: %+v %v", p, err)
	}
}

func TestPlanSkipsIssueWithNote(t *testing.T) {
	r := newRig(t)
	r.noteAt("246")
	p, err := r.v.Plan([]channels.Track{{IssueID: 1, Reason: channels.ReasonLasting}})
	if err != nil || len(p.Create) != 0 {
		t.Fatalf("%+v %v", p, err)
	}
}
