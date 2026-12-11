package store

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestPrefsPerUser(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, ok, err := s.Pref("ann", "k"); ok || err != nil {
		t.Fatalf("empty = %v %v", ok, err)
	}
	if err := s.PutPref("ann", "k", json.RawMessage(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.PutPref("ann", "k", json.RawMessage(`{"a":2}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.PutPref("bob", "k", json.RawMessage(`[1]`)); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := s.Pref("ann", "k"); !ok || string(v) != `{"a":2}` {
		t.Errorf("ann = %s %v", v, ok)
	}
	if v, _, _ := s.Pref("bob", "k"); string(v) != `[1]` {
		t.Errorf("bob = %s", v)
	}
	if err := s.PutPref("ann", "k", json.RawMessage(`{bad`)); err == nil {
		t.Error("invalid JSON accepted")
	}
	if err := s.DeletePref("ann", "k"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Pref("ann", "k"); ok {
		t.Error("not deleted")
	}
}
