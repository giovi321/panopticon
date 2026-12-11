package store

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/tracker"
)

func openVaultStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestReservations(t *testing.T) {
	s := openVaultStore(t)
	t0 := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	r := tracker.Reservation{Number: 257, Actor: "mcp", ReservedAt: t0, ExpiresAt: t0.Add(time.Hour)}
	if err := s.Reserve(r); err != nil {
		t.Fatal(err)
	}
	if err := s.Reserve(r); err == nil {
		t.Fatal("second reserve of the same number must fail")
	}
	got, err := s.Reservations(t0.Add(59 * time.Minute))
	if err != nil || len(got) != 1 || got[0].Number != 257 || got[0].Actor != "mcp" || !got[0].ExpiresAt.Equal(r.ExpiresAt) {
		t.Fatalf("at 59m: %+v %v", got, err)
	}
	got, err = s.Reservations(t0.Add(time.Hour))
	if err != nil || len(got) != 0 {
		t.Fatalf("at 1h: %+v %v", got, err)
	}
	if err := s.Reserve(tracker.Reservation{Number: 258, Actor: "a", ReservedAt: t0, ExpiresAt: t0.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	// ends 257 and the expired 258
	n, err := s.EndReservations([]int{257}, t0.Add(2*time.Minute))
	if err != nil || n != 2 {
		t.Fatalf("ended %d %v", n, err)
	}
	if got, _ := s.Reservations(t0); len(got) != 0 {
		t.Fatalf("left %+v", got)
	}
	if n, err := s.EndReservations(nil, t0); err != nil || n != 0 {
		t.Fatalf("empty end: %d %v", n, err)
	}
}

func TestOwnNotesOnePerFile(t *testing.T) {
	s := openVaultStore(t)
	for _, c := range []struct {
		id   int64
		n    int
		file string
	}{{4, 246, "246 a.md"}, {9, 246, "246 a.md"}, {7, 249, "249 b.md"}} {
		if err := s.SetNote(c.id, c.n, c.file); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.OwnNotes()
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	var a tracker.Note
	for _, n := range got {
		if n.File == "246 a.md" {
			a = n
		}
	}
	if a.First != 4 || a.Latest != 9 || a.Number != 246 {
		t.Fatalf("note %+v", a)
	}
}

func TestRenumberMovesLines(t *testing.T) {
	s := openVaultStore(t)
	s.SetNote(4, 246, "246 a.md")
	s.SetNote(9, 246, "246 a.md")
	s.SetNote(7, 249, "249 b.md")
	s.AddLines("246 a.md", []tracker.Line{{Key: "own:1", Own: true, Seq: 1, Text: "x"}})
	s.AddLines("249 b.md", []tracker.Line{{Key: "own:2", Own: true, Seq: 1, Text: "y"}})
	if err := s.Renumber("246 a.md", "257 a.md", 257); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{4, 9} {
		n, ok, err := s.NoteOf(id)
		if err != nil || !ok || n.Number != 257 || n.File != "257 a.md" {
			t.Fatalf("issue %d: %+v %v %v", id, n, ok, err)
		}
	}
	if n, _, _ := s.NoteOf(7); n.Number != 249 || n.File != "249 b.md" {
		t.Fatalf("other note moved: %+v", n)
	}
	if ls, _ := s.Lines("257 a.md"); len(ls) != 1 || ls[0].Key != "own:1" {
		t.Fatalf("lines %+v", ls)
	}
	if ls, _ := s.Lines("246 a.md"); len(ls) != 0 {
		t.Fatalf("old lines %+v", ls)
	}
	if ls, _ := s.Lines("249 b.md"); len(ls) != 1 {
		t.Fatalf("other lines %+v", ls)
	}
}

func TestStatusWritten(t *testing.T) {
	s := openVaultStore(t)
	s.SetNote(4, 246, "246 a.md")
	s.SetNote(9, 246, "246 a.md")
	s.SetNote(7, 249, "249 b.md")
	if v, err := s.StatusWritten("246 a.md"); err != nil || v != "" {
		t.Fatalf("default %q %v", v, err)
	}
	if v, err := s.StatusWritten("none.md"); err != nil || v != "" {
		t.Fatalf("unknown file %q %v", v, err)
	}
	if err := s.SetStatusWritten("246 a.md", "resolved"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{4, 9} {
		var v string
		if err := s.db.QueryRow(`SELECT status_written FROM vault_notes WHERE issue_id = ?`, id).Scan(&v); err != nil || v != "resolved" {
			t.Fatalf("row %d: %q %v", id, v, err)
		}
	}
	if v, _ := s.StatusWritten("246 a.md"); v != "resolved" {
		t.Fatalf("read back %q", v)
	}
	if v, _ := s.StatusWritten("249 b.md"); v != "" {
		t.Fatalf("other file %q", v)
	}
}

func TestIssueIDsByNumber(t *testing.T) {
	s := openVaultStore(t)
	s.SetNote(4, 246, "246 a.md")
	s.SetNote(9, 246, "246 a.md")
	s.SetNote(7, 249, "249 b.md")
	got, err := s.IssueIDsByNumber(246)
	if err != nil || !reflect.DeepEqual(got, []int64{9, 4}) {
		t.Fatalf("%v %v", got, err)
	}
	got, err = s.IssueIDsByNumber(1)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("none: %#v %v", got, err)
	}
}

func TestReserveReusesExpiredNumber(t *testing.T) {
	s := openVaultStore(t)
	t0 := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	if err := s.Reserve(tracker.Reservation{Number: 257, Actor: "a", ReservedAt: t0, ExpiresAt: t0.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	at := t0.Add(time.Hour)
	if err := s.Reserve(tracker.Reservation{Number: 257, Actor: "b", ReservedAt: at, ExpiresAt: at.Add(time.Hour)}); err != nil {
		t.Fatalf("expired number must be reusable: %v", err)
	}
	if err := s.Reserve(tracker.Reservation{Number: 257, Actor: "c", ReservedAt: at.Add(time.Minute), ExpiresAt: at.Add(2 * time.Hour)}); err == nil {
		t.Fatal("unexpired number must fail")
	}
}

func TestStatusWrittenSurvivesReopen(t *testing.T) {
	s := openVaultStore(t)
	s.SetNote(4, 246, "246 a.md")
	s.SetNote(9, 246, "246 a.md")
	if err := s.SetStatusWritten("246 a.md", "resolved"); err != nil {
		t.Fatal(err)
	}
	s.SetNote(12, 246, "246 a.md") // a reopen: new row, status_written empty
	if v, err := s.StatusWritten("246 a.md"); err != nil || v != "resolved" {
		t.Fatalf("%q %v", v, err)
	}
}
