package mcpwrite_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/diskretire"
	"github.com/giovi321/panopticon/internal/mcpwrite"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/triage"
)

type fakeDisks struct{ calls []string }

func (f *fakeDisks) RetireDisk(component, host, replacedBy, note, by string) (diskretire.Result, error) {
	if component == "disk-nosuch" {
		return diskretire.Result{}, errors.New("disk disk-nosuch not found")
	}
	f.calls = append(f.calls, strings.Join([]string{component, host, replacedBy, note, by}, "|"))
	return diskretire.Result{Retirement: store.DiskRetirement{ID: 4, Component: component, Serial: "SER0001", ReplacedBy: replacedBy}, ResolvedIssues: []int64{9}}, nil
}

func TestRetireDiskTool(t *testing.T) {
	f := &fakeDisks{}
	var ts *mcpwrite.Toolset
	r := newRigWith(t, true, func(_ *rig, x *mcpwrite.Toolset) { x.Disks = f; ts = x })
	tl := toolMap(r)["retire_disk"]
	if tl == nil {
		t.Fatal("retire_disk not listed")
	}
	if a := tl["annotations"].(map[string]any); a["destructiveHint"] != true || !strings.HasPrefix(tl["description"].(string), "Destructive:") {
		t.Fatalf("annotations %v", a)
	}
	o := r.ok("retire_disk", `{"component":"disk-ser0001","replacedBy":"disk-ser0002","note":"bay 3"}`)
	if !strings.Contains(o, `"replacedBy": "disk-ser0002"`) || len(f.calls) != 1 || f.calls[0] != "disk-ser0001||disk-ser0002|bay 3|ops-laptop" {
		t.Fatalf("%s %v", o, f.calls)
	}
	r.refused("retire_disk", `{}`, "component is required")
	r.refused("retire_disk", `{"component":"disk-nosuch"}`, "not found")
	r.refused("retire_disk", `{"component":"disk-a","extra":1}`, "unknown field")

	tool, _ := ts.Find("retire_disk")
	_, err := tool.Run(actor.With(context.Background(), triage.ActorName), json.RawMessage(`{"component":"disk-ser0001"}`))
	if err == nil || !strings.Contains(err.Error(), "triage does not retire disks") || len(f.calls) != 1 {
		t.Fatalf("triage: %v %v", err, f.calls)
	}
	var found bool
	for _, row := range r.audit() {
		if row.Tool == "retire_disk" && row.Actor == triage.ActorName && row.Outcome == "error" {
			found = true
		}
	}
	if !found {
		t.Fatal("no audit row for the refused triage call")
	}
}

func TestRetireDiskLeftOutWithoutItsDependency(t *testing.T) {
	if toolMap(newRig(t, true))["retire_disk"] != nil {
		t.Fatal("retire_disk offered without its dependency")
	}
}
