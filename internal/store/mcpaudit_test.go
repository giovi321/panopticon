package store

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestMCPAuditKeepsTheNewestAndCutsArguments(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	for i := 1; i <= 7; i++ {
		args := fmt.Sprintf(`{"n":%d}`, i)
		if i == 7 {
			args = `{"big":"` + strings.Repeat("é", 20000) + `"}`
		}
		r := MCPAuditRow{At: at.Add(time.Duration(i) * time.Minute), Actor: "ops-laptop", Tool: "create_rule", Arguments: args, Outcome: "ok"}
		if i == 3 {
			r.Outcome, r.Error = "error", "invalid: name is required"
		}
		if err := s.putMCPAudit(r, 5); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.MCPAudit(100)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 5 || rows[0].ID != 7 || rows[4].ID != 3 {
		t.Fatalf("kept %d rows, first id %d", len(rows), rows[0].ID)
	}
	if len(rows[0].Arguments) > MCPAuditMaxArgs || !strings.HasSuffix(rows[0].Arguments, "(cut)") || !utf8.ValidString(rows[0].Arguments) {
		t.Fatalf("arguments: %d bytes, valid utf8 cut expected", len(rows[0].Arguments))
	}
	if rows[4].Outcome != "error" || rows[4].Error == "" || !rows[4].At.Equal(at.Add(3*time.Minute)) {
		t.Fatalf("error row %+v", rows[4])
	}
	if got, _ := s.MCPAudit(2); len(got) != 2 || got[0].ID != 7 {
		t.Fatalf("limit: %+v", got)
	}
}

func TestDashboardVersionsNumberKeepAndReset(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	for i := 1; i <= DashboardVersionKeep+5; i++ {
		layout := json.RawMessage(fmt.Sprintf(`{"version":1,"cards":[],"css":"/* %d */"}`, i))
		src := SourceWeb
		if i%2 == 0 {
			src = SourceMCP
		}
		n, err := s.PutDashboardVersioned("home", "Home", layout, VersionMeta{At: at.Add(time.Duration(i) * time.Second), Actor: "alex", Source: src, Note: "n"})
		if err != nil || n != i {
			t.Fatalf("version %d: got %d err %v", i, n, err)
		}
	}
	vs, err := s.DashboardVersions("home", 1000)
	if err != nil || len(vs) != DashboardVersionKeep || vs[0].N != DashboardVersionKeep+5 || vs[len(vs)-1].N != 6 {
		t.Fatalf("history: %d versions, newest %d, oldest %d, err %v", len(vs), vs[0].N, vs[len(vs)-1].N, err)
	}
	if vs[0].Source != SourceMCP && vs[0].Source != SourceWeb || vs[0].Layout != nil {
		t.Fatalf("list entry %+v", vs[0])
	}
	if _, ok, _ := s.DashboardVersionOf("home", 5); ok {
		t.Fatal("version 5 should have left the history")
	}
	v, ok, err := s.DashboardVersionOf("home", 50)
	if err != nil || !ok || !strings.Contains(string(v.Layout), "/* 50 */") || v.Actor != "alex" {
		t.Fatalf("version 50: %+v ok %v err %v", v, ok, err)
	}
	n, err := s.ResetDashboardVersioned("home", "Home", json.RawMessage(`{"version":1,"cards":[]}`), VersionMeta{At: at, Actor: "alex", Source: SourceWeb, Note: "reset"})
	if err != nil || n != DashboardVersionKeep+6 {
		t.Fatalf("reset version %d err %v", n, err)
	}
	if r, ok, _ := s.Dashboard("home"); !ok || len(r.Layout) != 0 {
		t.Fatalf("reset should keep the row with an empty layout: %+v %v", r, ok)
	}
	if _, err := s.PutDashboardVersioned("home", "Home", json.RawMessage(`{`), VersionMeta{At: at, Source: SourceWeb}); err == nil {
		t.Fatal("invalid JSON stored")
	}
	// A second dashboard counts on its own.
	if n, _ := s.PutDashboardVersioned("desk", "Desk", json.RawMessage(`{}`), VersionMeta{At: at, Actor: "a", Source: SourceMCP}); n != 1 {
		t.Fatalf("other dashboard starts at %d", n)
	}
}
