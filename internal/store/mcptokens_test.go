package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestMCPTokenDeleteFreesName(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	at := time.Now()
	a, err := s.CreateMCPToken("Triage", "h1", "pnp_aaaa", "x", at)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateMCPToken("triage", "h2", "pnp_bbbb", "x", at); err != ErrMCPTokenName {
		t.Fatalf("case-insensitive duplicate: %v", err)
	}
	if err := s.DeleteMCPToken(a.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMCPToken(a.ID); err != ErrMCPTokenNotFound {
		t.Fatalf("second delete: %v", err)
	}
	if _, err := s.CreateMCPToken("triage", "h2", "pnp_bbbb", "x", at); err != nil {
		t.Fatal(err)
	}
}
