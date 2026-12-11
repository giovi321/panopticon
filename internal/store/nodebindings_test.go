package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/bindings"
	"github.com/giovi321/panopticon/internal/integrations"
)

func TestNodeHasBindings(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	check := func(node, except string, want bool) {
		t.Helper()
		got, err := s.NodeHasBindings(node, except)
		if err != nil || got != want {
			t.Fatalf("NodeHasBindings(%q, %q) = %v, %v; want %v", node, except, got, err, want)
		}
	}
	check("a", "", false)
	s.PutNodeBinding(bindings.Row{Node: "a", Ref: "unit:h:x.service", State: bindings.RowDismissed, At: at})
	check("a", "", false)
	s.PutNodeBinding(bindings.Row{Node: "a", Ref: "unit:h:y.service", State: bindings.RowBound, At: at})
	check("a", "", true)
	if err := s.PutIntegration(integrations.Record{ID: "i1", Type: "push", Name: "i1", Config: integrations.Config{}, ManagedBy: "ui", CreatedAt: at, UpdatedAt: at}); err != nil {
		t.Fatal(err)
	}
	s.PutBinding(integrations.Binding{Instance: "i1", Ext: "e1", NodeID: "b", State: integrations.BindActive, FirstSeen: at, LastSeen: at})
	s.PutBinding(integrations.Binding{Instance: "i1", Ext: "e2", NodeID: "c", State: integrations.BindGone, FirstSeen: at, LastSeen: at, GoneSince: at})
	check("b", "", true)
	check("b", "i1", false)
	check("b", "i2", true)
	check("c", "", false)
}
