package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
)

func TestBacklogCountsPendingNotices(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	n, oldest, err := s.Backlog()
	if err != nil || n != 0 || !oldest.IsZero() {
		t.Fatalf("empty backlog = %d, %v, %v", n, oldest, err)
	}
	t0 := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	for i, ref := range []string{"a", "b"} {
		err := s.InsertNotices([]channels.NewNotice{{Channel: "tg", Kind: "digest", Title: "t", Body: "b", Ref: ref}}, t0.Add(time.Duration(i)*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
	}
	n, oldest, err = s.Backlog()
	if err != nil || n != 2 || !oldest.Equal(t0) {
		t.Fatalf("backlog = %d, %v, %v", n, oldest, err)
	}
	// A sent notice leaves the backlog.
	if err := s.RecordNoticeAttempt(1, t0.Add(time.Hour), "", channels.StatusSent, time.Time{}); err != nil {
		t.Fatal(err)
	}
	n, oldest, _ = s.Backlog()
	if n != 1 || !oldest.Equal(t0.Add(time.Minute)) {
		t.Fatalf("after a send: %d, %v", n, oldest)
	}
}
