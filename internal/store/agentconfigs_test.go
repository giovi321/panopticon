package store

import "testing"

func TestAgentConfigReplace(t *testing.T) {
	s := openTemp(t)
	if _, ok, err := s.AgentConfig("host1"); err != nil || ok {
		t.Fatalf("empty: ok %v err %v", ok, err)
	}
	if err := s.PutAgentConfig("host1", "1.6.0", []byte(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.PutAgentConfig("host2", "1.6.0", []byte(`{"b":2}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.PutAgentConfig("host1", "1.7.0", []byte(`{"a":3}`)); err != nil {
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
