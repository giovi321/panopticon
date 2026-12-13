package store

import (
	"testing"
	"time"
)

func TestAgentConfigReplace(t *testing.T) {
	s := openTemp(t)
	if _, ok, err := s.AgentConfig("host1"); err != nil || ok {
		t.Fatalf("empty: ok %v err %v", ok, err)
	}
	if err := s.PutAgentConfig("host1", "1.6.0", []byte(`{"a":1}`), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.PutAgentConfig("host2", "1.6.0", []byte(`{"b":2}`), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.PutAgentConfig("host1", "1.7.0", []byte(`{"a":3}`), time.Now()); err != nil {
		t.Fatal(err)
	}
	row, ok, err := s.AgentConfig("host1")
	if err != nil || !ok {
		t.Fatalf("ok %v err %v", ok, err)
	}
	if row.Node != "host1" || row.Version != "1.7.0" || string(row.Payload) != `{"a":3}` || row.ReceivedAt.IsZero() {
		t.Errorf("row %+v", row)
	}
	all, err := s.AgentConfigs()
	if err != nil || len(all) != 2 || all[0].Node != "host1" || all[1].Node != "host2" {
		t.Errorf("all %+v err %v", all, err)
	}
}

func TestAgentConfigDeletedWithTheNode(t *testing.T) {
	s := openTemp(t)
	if err := s.PutAgentConfig("host1", "1.6.0", []byte(`{"a":1}`), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.PutAgentConfig("host2", "1.6.0", []byte(`{"b":2}`), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteNode("host1"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.AgentConfig("host1"); ok {
		t.Fatal("config of a deleted node kept")
	}
	if _, ok, _ := s.AgentConfig("host2"); !ok {
		t.Fatal("config of another node removed")
	}
}

func TestAgentConfigKeepsTheGivenTime(t *testing.T) {
	s := openTemp(t)
	at := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	if err := s.PutAgentConfig("host1", "1.6.0", []byte(`{}`), at); err != nil {
		t.Fatal(err)
	}
	r, _, _ := s.AgentConfig("host1")
	if !r.ReceivedAt.Equal(at) {
		t.Fatalf("received %v, want %v", r.ReceivedAt, at)
	}
}
