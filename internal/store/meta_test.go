package store

import (
	"path/filepath"
	"testing"
)

func TestMetaDoneAndSet(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if ok, err := s.MetaDone("k"); err != nil || ok {
		t.Fatalf("unknown key: %v %v", ok, err)
	}
	if err := s.SetMeta("k", "x"); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.MetaDone("k"); err != nil || !ok {
		t.Fatalf("after set: %v %v", ok, err)
	}
	if err := s.SetMeta("k", "y"); err != nil {
		t.Fatal(err)
	}
	var v string
	if err := s.db.QueryRow(`SELECT value FROM meta WHERE key = 'k'`).Scan(&v); err != nil || v != "y" {
		t.Fatalf("value %q %v", v, err)
	}
}
