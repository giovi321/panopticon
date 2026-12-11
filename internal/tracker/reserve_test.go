package tracker_test

import (
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/tracker"
)

func TestReserveTakesNextFree(t *testing.T) {
	r := newRig(t)
	r.write("250 old.md", "x")
	a, err := r.v.Reserve("alex", 0)
	if err != nil {
		t.Fatal(err)
	}
	b, err := r.v.Reserve("claude", 0)
	if err != nil {
		t.Fatal(err)
	}
	if a.Number != 251 || b.Number != 252 {
		t.Fatalf("numbers %d, %d", a.Number, b.Number)
	}
	if a.Actor != "alex" || !a.ReservedAt.Equal(r.now) || !a.ExpiresAt.Equal(r.now.Add(tracker.ReserveFor)) {
		t.Fatalf("reservation %+v", a)
	}
	rs, _ := r.db.Reservations(r.now)
	if len(rs) != 2 {
		t.Fatalf("stored %+v", rs)
	}
}

func TestReserveSeen(t *testing.T) {
	r := newRig(t)
	r.write("250 old.md", "x")
	a, err := r.v.Reserve("alex", 255)
	if err != nil {
		t.Fatal(err)
	}
	if a.Number != 256 {
		t.Fatalf("number %d", a.Number)
	}
	// A note Panopticon writes next does not take 256 either.
	r.openNote()
	fs := r.noteFiles()
	if len(fs) != 2 || !strings.HasPrefix(fs[1], "257 ") {
		t.Fatalf("files %v", fs)
	}
}

func TestReservationEndsWhenFileAppears(t *testing.T) {
	r := newRig(t)
	r.write("250 old.md", "x")
	a, err := r.v.Reserve("alex", 0)
	if err != nil || a.Number != 251 {
		t.Fatalf("%+v %v", a, err)
	}
	r.write("251 owner.md", "x")
	r.poll()
	if rs, _ := r.db.Reservations(r.now); len(rs) != 0 {
		t.Fatalf("reservations %+v", rs)
	}
	r.openNote()
	fs := r.noteFiles()
	if len(fs) != 3 || !strings.HasPrefix(fs[2], "252 ") {
		t.Fatalf("files %v", fs)
	}
}

func TestReservationExpires(t *testing.T) {
	r := newRig(t)
	r.write("250 old.md", "x")
	if a, err := r.v.Reserve("alex", 0); err != nil || a.Number != 251 {
		t.Fatalf("%+v %v", a, err)
	}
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

// An expired row not yet cleared by a poll is replaced, not skipped.
func TestReserveAfterExpiryReusesNumber(t *testing.T) {
	r := newRig(t)
	r.write("250 old.md", "x")
	if _, err := r.v.Reserve("alex", 0); err != nil {
		t.Fatal(err)
	}
	r.advance(tracker.ReserveFor + time.Minute)
	b, err := r.v.Reserve("claude", 0)
	if err != nil || b.Number != 251 || b.Actor != "claude" {
		t.Fatalf("%+v %v", b, err)
	}
}

func TestReserveRejectsSeenOutOfRange(t *testing.T) {
	r := newRig(t)
	for _, seen := range []int{-1, tracker.MaxSeen + 1} {
		if _, err := r.v.Reserve("alex", seen); err == nil {
			t.Errorf("seen %d accepted", seen)
		}
	}
}
