package triage

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/disklayout"
	"github.com/giovi321/panopticon/internal/engine"
)

type fakeStorage struct {
	sums  []disklayout.Summary
	hosts map[string]disklayout.Host
}

func (f fakeStorage) Summaries() []disklayout.Summary { return f.sums }

func (f fakeStorage) Host(node string) (disklayout.Host, bool) {
	h, ok := f.hosts[node]
	return h, ok
}

func storageToolbox(s StorageSource) *Toolbox {
	return &Toolbox{Src: Sources{Storage: s}}
}

func runStorage(t *testing.T, tb *Toolbox, in string) (string, error) {
	t.Helper()
	tool, ok := tb.Find("get_storage_layout")
	if !ok {
		t.Fatal("get_storage_layout is not a tool")
	}
	return tool.Run(context.Background(), json.RawMessage(in))
}

func TestGetStorageLayoutSummaries(t *testing.T) {
	tb := storageToolbox(fakeStorage{sums: []disklayout.Summary{
		{Node: "host1", Name: "Host 1", Disks: 4, Stacks: 2},
		{Node: "host2", Name: "Host 2", Disks: 1, Stacks: 1},
	}})
	out, err := runStorage(t, tb, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{`"host1"`, `"host2"`} {
		if !strings.Contains(out, n) {
			t.Errorf("output lacks %s: %s", n, out)
		}
	}
}

func TestGetStorageLayoutHost(t *testing.T) {
	tb := storageToolbox(fakeStorage{hosts: map[string]disklayout.Host{
		"host1": {Summary: disklayout.Summary{Node: "host1"}, Stacks: []disklayout.Stack{{ID: "md0"}}},
	}})
	out, err := runStorage(t, tb, `{"node":"host1"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"stacks"`) || !strings.Contains(out, "md0") {
		t.Errorf("output lacks the stacks: %s", out)
	}
}

func TestGetStorageLayoutUnknown(t *testing.T) {
	tb := storageToolbox(fakeStorage{})
	_, err := runStorage(t, tb, `{"node":"nope"}`)
	if err == nil || err.Error() != `unknown node "nope"` {
		t.Errorf("error = %v", err)
	}
}

func TestGetStorageLayoutOff(t *testing.T) {
	_, err := runStorage(t, &Toolbox{}, `{}`)
	if err == nil || !strings.Contains(err.Error(), "storage layouts are not available") {
		t.Errorf("error = %v", err)
	}
}

func TestGetStorageLayoutReadOnly(t *testing.T) {
	tb := storageToolbox(fakeStorage{})
	n := 0
	for _, tool := range tb.Tools() {
		if tool.Name == "get_storage_layout" {
			n++
			if tool.Write {
				t.Error("get_storage_layout is marked Write")
			}
		}
	}
	if n != 1 {
		t.Errorf("get_storage_layout appears %d times", n)
	}
}

func TestGetIssueTool(t *testing.T) {
	tb := &Toolbox{Src: Sources{Issues: &fakeIssues{ps: map[int64]engine.Issue{
		7: {ID: 7, Ref: "L7", Title: "disk at 92 %", State: "open"},
	}}}}
	tool, ok := tb.Find("get_issue")
	if !ok {
		t.Fatal("get_issue is not a tool")
	}
	out, err := tool.Run(context.Background(), json.RawMessage(`{"issue":"L7"}`))
	if err != nil || !strings.Contains(out, `"ref": "L7"`) {
		t.Fatalf("get_issue L7: %v %s", err, out)
	}
	if _, err := tool.Run(context.Background(), json.RawMessage(`{"issue":7}`)); err == nil || !strings.Contains(err.Error(), "issue must be a string such as L27") {
		t.Fatalf("integer issue: %v", err)
	}
	var names []string
	for _, tl := range tb.Tools() {
		names = append(names, tl.Name)
		if strings.Contains(tl.Name, "problem") {
			t.Errorf("tool %q names a problem", tl.Name)
		}
	}
	list := strings.Join(names, ",")
	if !strings.Contains(list, "list_issues") || !strings.Contains(list, "get_issue") {
		t.Errorf("tools = %s", list)
	}
}

func TestListIssuesRefNumber(t *testing.T) {
	tb := &Toolbox{Src: Sources{Issues: &fakeIssues{ps: map[int64]engine.Issue{
		7: {ID: 7, Ref: "#246", Number: 246, Title: "a", State: "open"},
		8: {ID: 8, Ref: "L8", Title: "b", State: "open"},
	}}}}
	tool, _ := tb.Find("list_issues")
	out, err := tool.Run(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatal(err)
	}
	got := map[float64][2]any{}
	for _, r := range rows {
		n, ok := r["number"]
		if !ok {
			t.Fatalf("row without number: %v", r)
		}
		got[r["id"].(float64)] = [2]any{r["ref"], n}
	}
	if got[7] != [2]any{"#246", float64(246)} || got[8] != [2]any{"L8", float64(0)} {
		t.Errorf("rows %v", got)
	}
}

func TestGetIssueCarriesGate(t *testing.T) {
	issues := &fakeIssues{ps: map[int64]engine.Issue{
		7: {ID: 7, Ref: "L7", Title: "disk at 92 %", State: "open"},
		8: {ID: 8, Ref: "L8", Title: "other", State: "open"},
	}}
	src := Sources{Issues: issues, Gate: func(id int64) any {
		if id == 7 {
			return map[string]any{"decision": "hold", "reason": "tooling failure", "source": "ai"}
		}
		return nil
	}}
	tool, _ := (&Toolbox{Src: src}).Find("get_issue")
	out, err := tool.Run(context.Background(), json.RawMessage(`{"issue":"L7"}`))
	if err != nil || !strings.Contains(out, `"gate"`) || !strings.Contains(out, `"reason": "tooling failure"`) {
		t.Fatalf("gate missing: %v %s", err, out)
	}
	if out, err := tool.Run(context.Background(), json.RawMessage(`{"issue":"L8"}`)); err != nil || strings.Contains(out, `"gate"`) {
		t.Fatalf("gate on an untouched issue: %v %s", err, out)
	}
	plain, _ := (&Toolbox{Src: Sources{Issues: issues}}).Find("get_issue")
	if out, err := plain.Run(context.Background(), json.RawMessage(`{"issue":"L7"}`)); err != nil || strings.Contains(out, `"gate"`) {
		t.Fatalf("gate without a source: %v %s", err, out)
	}
}
