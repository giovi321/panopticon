package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

func TestReopenSourceIsOlderThanTheIssue(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	var ids [2]int64
	for i := range ids {
		p, err := s.InsertIssue(engine.Issue{Fingerprint: "fp", Node: "a", Root: "a", Title: "x", State: engine.StateResolved,
			Severity: "warning", Opened: now.Add(-time.Hour), Resolved: now.Add(-time.Minute)},
			engine.Event{At: now, Kind: engine.EvRaised, Who: "core", Text: "r"})
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = p.ID
		if err := s.CommitDispatch(0, nil, []channels.Track{{IssueID: p.ID, Fingerprint: "fp", At: now, Reason: channels.ReasonAlways}}, nil, nil, now); err != nil {
			t.Fatal(err)
		}
	}
	since := now.Add(-24 * time.Hour)
	if id, ok, err := s.ReopenSource("fp", since, ids[1]); err != nil || !ok || id != ids[0] {
		t.Errorf("for the newer issue: %d %v %v, want %d", id, ok, err, ids[0])
	}
	if id, ok, err := s.ReopenSource("fp", since, ids[0]); err != nil || ok {
		t.Errorf("for the older issue: %d %v %v, want none (the source is older)", id, ok, err)
	}
}
