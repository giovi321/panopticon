package mcpwrite_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/integrations/demotype"
	"github.com/giovi321/panopticon/internal/maint"
	"github.com/giovi321/panopticon/internal/mcpwrite"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/topo"
	"github.com/giovi321/panopticon/internal/triage"
)

type fakeSmart struct {
	runs    []string
	reviews []string
}

func (f *fakeSmart) RunSmartTest(node string, disks []string, typ string) (string, error) {
	if node == "nosuch" {
		return "", errors.New("no node nosuch")
	}
	f.runs = append(f.runs, node+"/"+strings.Join(disks, ",")+"/"+typ)
	return "panopticon/" + node + "/cmd", nil
}

func (f *fakeSmart) QueueSmartReview(component, by string) (int64, error) {
	if !strings.HasPrefix(component, "disk-") {
		return 0, errors.New("component must be a disk component such as disk-abc123")
	}
	f.reviews = append(f.reviews, component+"/"+by)
	return 7, nil
}

type parity struct {
	*rig
	maint *maint.Manager
	mp    *topo.Map
	im    *integrations.Manager
	smart *fakeSmart
	ts    *mcpwrite.Toolset
}

func newParity(t *testing.T) *parity {
	t.Helper()
	demotype.Register()
	p := &parity{smart: &fakeSmart{}}
	p.rig = newRigWith(t, true, func(r *rig, ts *mcpwrite.Toolset) {
		now := r.clock
		p.maint = maint.New(r.db, r.st, now, nil, time.UTC, 2*time.Hour, nil)
		if err := p.maint.Load(); err != nil {
			t.Fatal(err)
		}
		mp, err := topo.New(r.db, r.st, now)
		if err != nil {
			t.Fatal(err)
		}
		p.mp = mp
		p.im = integrations.New(integrations.Options{Repo: r.db, State: r.st, Map: mp, Clock: integrations.NewFakeClock(r.now),
			File: []integrations.FileInstance{{ID: "lab", Type: demotype.ID, Name: "Lab", Enabled: true, Config: integrations.Config{"url": "http://lab.example.net"}}}})
		ctx, cancel := context.WithCancel(context.Background())
		if err := p.im.Start(ctx); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cancel(); p.im.Wait() })
		ts.Maint, ts.Map, ts.Integrations, ts.Smart = p.maint, mp, p.im, p.smart
		ts.Acknowledge = r.eng.Acknowledge
		p.ts = ts
	})
	return p
}

// auditRow is the newest audit row of a tool.
func (p *parity) auditRow(tool string) *store.MCPAuditRow {
	var row *store.MCPAuditRow
	for _, a := range p.audit() {
		if a.Tool == tool {
			a := a
			row = &a
			break
		}
	}
	return row
}

func (p *parity) raise() string {
	p.st.SetItemMeta("orion", "fs_usage/root", "t", state.Meta{Name: "disk /", Unit: "%", Kind: state.KindNumber})
	for i := 0; i <= 20; i++ {
		p.st.Observe(state.Observation{Node: "orion", Key: "fs_usage/root", Source: "t", Raw: "92", At: p.now})
		p.eng.Evaluate()
		p.advance(time.Minute)
	}
	ps, _ := p.eng.Issues(false)
	if len(ps) == 0 {
		p.t.Fatal("no issue raised")
	}
	return engine.LocalRef(ps[0].ID)
}

func TestIssueToolsAckIgnoreNote(t *testing.T) {
	p := newParity(t)
	ref := p.raise()
	arg := `{"issue":"` + ref + `"}`

	o := p.ok("ack_issue", arg)
	if !strings.Contains(o, `"ref": "`+ref+`"`) {
		t.Fatalf("ack: %s", o)
	}
	iss, _ := p.eng.Resolve(ref)
	got, _ := p.eng.Issue(iss)
	if got.AcknowledgedAt.IsZero() {
		t.Fatal("issue not acknowledged")
	}
	p.refused("ack_issue", `{"issue":"L99999"}`, "not found")
	p.refused("ack_issue", `{}`, "issue must be a string")

	o = p.ok("add_issue_note", `{"issue":"`+ref+`","text":" restarted the unit "}`)
	if !strings.Contains(o, `"ref": "`+ref+`"`) {
		t.Fatalf("note: %s", o)
	}
	got, _ = p.eng.Issue(iss)
	last := got.Events[len(got.Events)-1]
	if last.Kind != engine.EvAgentNote || last.Who != "ops-laptop" || last.Text != "restarted the unit" {
		t.Fatalf("event %+v", last)
	}
	p.refused("add_issue_note", `{"issue":"`+ref+`","text":"  "}`, "1 to 8000")
	p.refused("add_issue_note", `{"issue":"`+ref+`","text":"`+strings.Repeat("x", 8001)+`"}`, "1 to 8000")
	p.refused("add_issue_note", `{"issue":"L99999","text":"x"}`, "not found")

	o = p.ok("ignore_issue", arg)
	if !strings.Contains(o, `"state": "ignored"`) || len(p.acked) != 1 {
		t.Fatalf("ignore: %s acked %v", o, p.acked)
	}
	p.refused("ignore_issue", `{"issue":"L99999"}`, "not found")
	for _, tool := range []string{"ack_issue", "add_issue_note", "ignore_issue"} {
		if p.auditRow(tool) == nil {
			t.Errorf("no audit row for %s", tool)
		}
	}
	// A failed call is audited too.
	if row := p.auditRow("ignore_issue"); row == nil || row.Outcome != "error" {
		t.Errorf("newest ignore_issue row %+v", row)
	}
	// A note author that does not fit the agent name rule is refused.
	p.user = "Ops Laptop"
	p.refused("add_issue_note", `{"issue":"`+ref+`","text":"x"}`, "cannot author a note")
}

func TestMaintenanceTools(t *testing.T) {
	p := newParity(t)
	o := p.ok("create_maintenance_window", `{"scope":"node:orion","duration":"2h","reason":"UPS work"}`)
	var w maint.Window
	if err := json.Unmarshal([]byte(o), &w); err != nil || w.ID == 0 || w.Reason != "UPS work" {
		t.Fatalf("create: %s %v", o, err)
	}
	if w.CreatedBy != p.user {
		t.Fatalf("created by %q", w.CreatedBy)
	}
	id := `"id":` + itoa(w.ID)
	if !p.maint.Muted("orion", p.now.Add(time.Minute)) {
		t.Fatal("window does not mute the node")
	}
	o = p.ok("update_maintenance_window", `{`+id+`,"reason":"UPS and cabling"}`)
	if !strings.Contains(o, "UPS and cabling") {
		t.Fatalf("update: %s", o)
	}
	p.refused("update_maintenance_window", `{"id":9999,"reason":"x"}`, "not found")
	p.refused("update_maintenance_window", `{"reason":"x"}`, "id must be")
	p.refused("create_maintenance_window", `{"scope":"nonsense","duration":"1h"}`, "scope")
	p.refused("create_maintenance_window", `{"scope":"all","duration":"1h","until":"2026-12-10T00:00:00Z"}`, "")
	p.refused("create_maintenance_window", `{"bogus":1}`, "unknown field")

	o = p.ok("end_maintenance_window", `{`+id+`}`)
	if !strings.Contains(o, `"id": `+itoa(w.ID)) {
		t.Fatalf("end: %s", o)
	}
	if p.maint.Muted("orion", p.now.Add(time.Minute)) {
		t.Fatal("window still mutes after end")
	}
	p.refused("end_maintenance_window", `{"id":9999}`, "not found")
	for _, tool := range []string{"create_maintenance_window", "update_maintenance_window", "end_maintenance_window"} {
		if p.auditRow(tool) == nil {
			t.Errorf("no audit row for %s", tool)
		}
	}
}

func TestMapEditTools(t *testing.T) {
	p := newParity(t)
	o := p.ok("create_map_node", `{"id":"host9","name":"Host 9","kind":"host","tags":["lab"],"address":"192.0.2.9"}`)
	if !strings.Contains(o, `"id": "host9"`) {
		t.Fatalf("create node: %s", o)
	}
	p.ok("create_map_node", `{"id":"svc9","name":"Service 9","kind":"service"}`)
	p.refused("create_map_node", `{"id":"host9","name":"Again","kind":"host"}`, "")
	p.refused("create_map_node", `{"id":"x1","name":"X","kind":"toaster"}`, "kind")
	p.refused("create_map_node", `{"name":"X","kind":"host"}`, "id is required")
	p.refused("create_map_node", `{"bogus":true}`, "unknown field")

	o = p.ok("update_map_node", `{"id":"host9","name":"Host Nine","doc":"ops-notes/HOST9.md"}`)
	if !strings.Contains(o, "Host Nine") || !strings.Contains(o, "HOST9.md") {
		t.Fatalf("update node: %s", o)
	}
	p.refused("update_map_node", `{"id":"nosuch","name":"x"}`, "")
	p.refused("update_map_node", `{"name":"x"}`, "id is required")
	p.refused("update_map_node", `{"id":"host9","bogus":1}`, "")

	o = p.ok("create_map_link", `{"from":"svc9","to":"host9","type":"runs_on"}`)
	var l topo.Link
	if err := json.Unmarshal([]byte(o), &l); err != nil || l.ID == 0 || l.From != "svc9" {
		t.Fatalf("create link: %s %v", o, err)
	}
	p.refused("create_map_link", `{"from":"svc9","to":"nosuch","type":"runs_on"}`, "")
	p.refused("create_map_link", `{"from":"svc9","to":"host9","type":"magic"}`, "")
	lid := `"id":` + itoa(l.ID)
	o = p.ok("update_map_link", `{`+lid+`,"note":"rack 2"}`)
	if !strings.Contains(o, "rack 2") {
		t.Fatalf("update link: %s", o)
	}
	p.refused("update_map_link", `{"id":9999,"note":"x"}`, "")
	p.refused("update_map_link", `{"id":"x"}`, "positive number")

	p.ok("delete_map_link", `{`+lid+`}`)
	p.refused("delete_map_link", `{`+lid+`}`, "")
	p.refused("delete_map_link", `{"id":0}`, "positive number")
	p.ok("delete_map_node", `{"id":"svc9"}`)
	p.refused("delete_map_node", `{"id":"svc9"}`, "")
	p.refused("delete_map_node", `{}`, "id is required")
	if _, ok := p.st.Node("svc9"); ok {
		t.Fatal("node still in state")
	}
	for _, tool := range []string{"create_map_node", "update_map_node", "delete_map_node", "create_map_link", "update_map_link", "delete_map_link"} {
		if p.auditRow(tool) == nil {
			t.Errorf("no audit row for %s", tool)
		}
	}
	if row := p.auditRow("delete_map_node"); row.Outcome != "error" {
		t.Errorf("failed delete not audited as error: %+v", row)
	}
}

func TestIntegrationTools(t *testing.T) {
	p := newParity(t)
	p.refused("decide_integration_objects", `{"id":"lab","decisions":[{"ext":"nosuch","action":"ignore"}]}`, "")
	p.refused("decide_integration_objects", `{"id":"lab","decisions":[]}`, "decisions: 1 to")
	p.refused("decide_integration_objects", `{"id":"nolab","decisions":[{"ext":"a","action":"ignore"}]}`, "")
	p.refused("decide_integration_objects", `{"id":"lab","decisions":[{"ext":"a","action":"ignore","bogus":1}]}`, "unknown field")
	p.refused("decide_integration_objects", `{"decisions":[{"ext":"a","action":"ignore"}]}`, "id is required")

	o := p.ok("reload_integration", `{"id":"lab"}`)
	if !strings.Contains(o, `"id": "lab"`) || strings.Contains(o, "example.net") {
		t.Fatalf("reload: %s", o)
	}
	p.refused("reload_integration", `{"id":"nolab"}`, "")
	p.refused("reload_integration", `{}`, "id is required")

	o, isErr := p.call("test_integration", `{"id":"lab"}`)
	if isErr && !strings.Contains(o, "rate limited") && !strings.Contains(o, "unreachable") {
		t.Fatalf("test: %s", o)
	}
	if !isErr {
		// A second test inside the rate limit is refused.
		p.refused("test_integration", `{"id":"lab"}`, "rate limited")
	}
	p.refused("test_integration", `{"id":"nolab"}`, "")
	for _, tool := range []string{"decide_integration_objects", "reload_integration", "test_integration"} {
		if p.auditRow(tool) == nil {
			t.Errorf("no audit row for %s", tool)
		}
	}
}

func TestSmartWriteTools(t *testing.T) {
	p := newParity(t)
	o := p.ok("run_smart_test", `{"node":"orion","disks":["disk-abc123"],"type":"short"}`)
	if !strings.Contains(o, "smart-test-run") || len(p.smart.runs) != 1 || p.smart.runs[0] != "orion/disk-abc123/short" {
		t.Fatalf("run: %s %v", o, p.smart.runs)
	}
	p.refused("run_smart_test", `{"node":"nosuch"}`, "no node")
	p.refused("run_smart_test", `{}`, "node is required")
	p.refused("run_smart_test", `{"node":"orion","type":"long","extra":1}`, "unknown field")

	o = p.ok("queue_smart_review", `{"component":"disk-abc123"}`)
	if !strings.Contains(o, `"id": 7`) || p.smart.reviews[0] != "disk-abc123/ops-laptop" {
		t.Fatalf("review: %s %v", o, p.smart.reviews)
	}
	p.refused("queue_smart_review", `{"component":"sda"}`, "disk component")
	for _, tool := range []string{"run_smart_test", "queue_smart_review"} {
		if p.auditRow(tool) == nil {
			t.Errorf("no audit row for %s", tool)
		}
	}
}

func TestParityToolAnnotations(t *testing.T) {
	p := newParity(t)
	tools := toolMap(p.rig)
	type want struct{ destructive, idempotent bool }
	for name, w := range map[string]want{
		"ack_issue": {false, true}, "ignore_issue": {true, true}, "add_issue_note": {false, false},
		"create_maintenance_window": {false, false}, "update_maintenance_window": {false, true}, "end_maintenance_window": {false, true},
		"create_map_node": {false, false}, "update_map_node": {false, true}, "delete_map_node": {true, true},
		"create_map_link": {false, false}, "update_map_link": {false, true}, "delete_map_link": {true, true},
		"decide_integration_objects": {false, true}, "reload_integration": {false, true}, "test_integration": {false, true},
		"run_smart_test": {false, false}, "queue_smart_review": {false, false},
	} {
		tl := tools[name]
		if tl == nil {
			t.Errorf("%s is not listed", name)
			continue
		}
		a := tl["annotations"].(map[string]any)
		if a["readOnlyHint"] != false || a["destructiveHint"] != w.destructive || a["idempotentHint"] != w.idempotent {
			t.Errorf("%s annotations %v", name, a)
		}
		if w.destructive != strings.HasPrefix(tl["description"].(string), "Destructive:") {
			t.Errorf("%s description %q", name, tl["description"])
		}
	}
}

// The tools whose dependency is nil are left out.
func TestParityToolsLeftOutWithoutTheirDependency(t *testing.T) {
	tools := toolMap(newRig(t, true))
	for _, n := range []string{"ack_issue", "create_maintenance_window", "update_maintenance_window", "end_maintenance_window",
		"create_map_node", "delete_map_link", "decide_integration_objects", "reload_integration", "test_integration", "run_smart_test", "queue_smart_review"} {
		if tools[n] != nil {
			t.Errorf("%s offered without its dependency", n)
		}
	}
	if tools["ignore_issue"] == nil || tools["add_issue_note"] == nil {
		t.Error("issue tools expected with an engine")
	}
}

func TestTriageRefusedForIgnoreAndMapDeletes(t *testing.T) {
	p := newParity(t)
	ref := p.raise()
	p.ok("create_map_node", `{"id":"host9","name":"Host 9","kind":"host"}`)
	p.ok("create_map_node", `{"id":"svc9","name":"Service 9","kind":"service"}`)
	var l topo.Link
	if err := json.Unmarshal([]byte(p.ok("create_map_link", `{"from":"svc9","to":"host9","type":"runs_on"}`)), &l); err != nil {
		t.Fatal(err)
	}
	ctx := actor.With(context.Background(), triage.ActorName)
	calls := map[string]string{
		"ignore_issue":    `{"issue":"` + ref + `"}`,
		"delete_map_node": `{"id":"svc9"}`,
		"delete_map_link": `{"id":` + itoa(l.ID) + `}`,
	}
	for name, args := range calls {
		tool, ok := p.ts.Find(name)
		if !ok {
			t.Fatalf("%s missing", name)
		}
		_, err := tool.Run(ctx, json.RawMessage(args))
		if err == nil || !strings.Contains(err.Error(), "triage does not") {
			t.Errorf("%s: err %v", name, err)
		}
		var row *store.MCPAuditRow
		for _, a := range p.audit() {
			if a.Tool == name && a.Actor == "triage" {
				a := a
				row = &a
			}
		}
		if row == nil || row.Outcome != "error" {
			t.Errorf("%s: audit row %+v", name, row)
		}
	}
	// Nothing changed.
	if ps, _ := p.eng.Issues(false); len(ps) == 0 {
		t.Error("issue ignored")
	}
	if _, ok := p.st.Node("svc9"); !ok {
		t.Error("node deleted")
	}
	if len(p.mp.Links()) != 1 {
		t.Error("link deleted")
	}
	// Triage may add map entries and open, change and end maintenance windows.
	run := func(name, args string) string {
		tool, _ := p.ts.Find(name)
		out, err := tool.Run(ctx, json.RawMessage(args))
		if err != nil {
			t.Fatalf("triage %s: %v", name, err)
		}
		return out
	}
	// The descriptions say what the tools do, so none claims a refusal.
	for _, name := range []string{"create_maintenance_window", "update_maintenance_window", "end_maintenance_window"} {
		if tool, _ := p.ts.Find(name); strings.Contains(tool.Description, "Refused") {
			t.Errorf("%s description claims a refusal: %s", name, tool.Description)
		}
	}
	run("create_map_node", `{"id":"host8","name":"Host 8","kind":"host"}`)
	var w maint.Window
	if err := json.Unmarshal([]byte(run("create_maintenance_window", `{"scope":"node:host8","duration":"1h","reason":"reboot"}`)), &w); err != nil || w.ID == 0 {
		t.Fatalf("window %+v %v", w, err)
	}
	run("update_maintenance_window", `{"id":`+itoa(w.ID)+`,"reason":"kernel update"}`)
	run("end_maintenance_window", `{"id":`+itoa(w.ID)+`}`)
	if got, _ := p.maint.Get(w.ID); got.EndedAt.IsZero() || got.Reason != "kernel update" {
		t.Errorf("window %+v", got)
	}
}
