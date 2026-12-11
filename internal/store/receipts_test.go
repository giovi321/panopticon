package store

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/integrations"
)

func receiptStore(t *testing.T, ids ...string) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	at := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	for _, id := range ids {
		if err := s.PutIntegration(integrations.Record{ID: id, Type: "push", Name: id, Enabled: true, Config: integrations.Config{},
			SecretHosts: map[string]string{}, CreatedAt: at, UpdatedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func TestReceiptsRingBound(t *testing.T) {
	s := receiptStore(t, "a", "b")
	at := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	for i := 0; i < integrations.ReceiptKeep+10; i++ {
		if err := s.PutReceipt(integrations.Receipt{Instance: "a", At: at.Add(time.Duration(i) * time.Second), Size: i, Accepted: i%2 == 0,
			Waiting: []string{fmt.Sprint("w", i)}, WaitingN: 1}, integrations.ReceiptKeep); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PutReceipt(integrations.Receipt{Instance: "b", At: at, Error: "no"}, integrations.ReceiptKeep); err != nil {
		t.Fatal(err)
	}
	list, err := s.Receipts("a", 100)
	if err != nil || len(list) != integrations.ReceiptKeep {
		t.Fatalf("%d %v", len(list), err)
	}
	if list[0].Size != integrations.ReceiptKeep+9 || list[len(list)-1].Size != 10 {
		t.Fatalf("not the newest 50, newest first: %d .. %d", list[0].Size, list[len(list)-1].Size)
	}
	if !list[0].At.Equal(at.Add(time.Duration(integrations.ReceiptKeep+9)*time.Second)) || list[0].Waiting[0] != fmt.Sprint("w", integrations.ReceiptKeep+9) {
		t.Fatalf("%+v", list[0])
	}
	// The bound is per instance.
	if b, _ := s.Receipts("b", 100); len(b) != 1 || b[0].Error != "no" {
		t.Fatalf("%+v", b)
	}
	// Receipts go with the instance.
	if err := s.DeleteIntegration("a"); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.Receipts("a", 100); len(list) != 0 {
		t.Fatalf("%d receipts left", len(list))
	}
}

func TestMigrationNumbersAreUnique(t *testing.T) {
	names, _ := migrations.ReadDir("migrations")
	seen := map[string]string{}
	for _, n := range names {
		v := strings.SplitN(n.Name(), "_", 2)[0]
		if o, dup := seen[v]; dup {
			t.Fatalf("%s and %s share a number", o, n.Name())
		}
		seen[v] = n.Name()
	}
}
