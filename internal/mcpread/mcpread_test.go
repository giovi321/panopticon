package mcpread_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/checks"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/mcpread"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/triage"
)

// fake is Views that records the query it was given.
type fake struct {
	q      api.SeriesQuery
	maintN int64
	maintA bool
	node   string
	err    error
	gate   api.GateQuery
	state  string
	ref    string
	rows   []checks.Row
	detail checks.Detail
	screen string
}

func (f *fake) GateDecisions(q api.GateQuery) ([]api.GateDecisionView, error) {
	f.gate = q
	return []api.GateDecisionView{}, f.err
}

func (f *fake) Series(_ context.Context, q api.SeriesQuery) (api.SeriesAnswer, error) {
	f.q = q
	return api.SeriesAnswer{Requested: "auto", Series: nil}, f.err
}
func (f *fake) IssueDeliveries(ref string) ([]channels.Record, error) {
	if ref == "L99" {
		return nil, errors.New("issue not found")
	}
	return []channels.Record{}, nil
}
func (f *fake) Channels() []channels.Info { return []channels.Info{} }
func (f *fake) MaintenanceWindows(id int64, active bool) (any, error) {
	f.maintN, f.maintA = id, active
	return []string{}, f.err
}
func (f *fake) Discovered(id string) (any, error) { return []string{id}, f.err }
func (f *fake) StackLight() (any, error)          { return map[string]string{"estate": "ok"}, f.err }
func (f *fake) ContainerList(node string) map[string]any {
	f.node = node
	return map[string]any{"hosts": []string{}}
}
func (f *fake) Disks(host string) any { f.node = host; return []string{} }
func (f *fake) CheckList(node, state string) any {
	f.node, f.state = node, state
	return f.rows
}
func (f *fake) CheckDetail(ref string) (any, error) {
	f.ref = ref
	return f.detail, f.err
}
func (f *fake) FolderList(screen string) (any, error) {
	f.screen = screen
	return api.FolderList{Folders: []store.Folder{{ID: 3, Screen: screen, Name: "Lab"}}, Items: map[string]int64{"7": 3}}, f.err
}
func (f *fake) About() any                 { return map[string]string{"version": "test"} }
func (f *fake) Health(context.Context) any { return map[string]string{"status": "ok"} }

func run(t *testing.T, ts *mcpread.Toolset, name, args string) (string, error) {
	t.Helper()
	tool, ok := ts.Find(name)
	if !ok {
		t.Fatalf("no tool %s", name)
	}
	return tool.Run(context.Background(), json.RawMessage(args))
}

func TestToolsAreReadOnlyAndNamed(t *testing.T) {
	ts := &mcpread.Toolset{Views: &fake{}}
	want := []string{"get_history", "list_issue_deliveries", "list_channels", "list_maintenance_windows", "get_integration_inbox",
		"get_stack_light", "list_containers", "list_disks", "list_gate_decisions", "get_about", "list_checks", "get_check",
		"list_folders"}
	got := ts.Tools()
	if len(got) != len(want) {
		t.Fatalf("%d tools", len(got))
	}
	for i, tl := range got {
		if tl.Name != want[i] || tl.Write || tl.Destructive || tl.Run == nil {
			t.Errorf("tool %d: %+v", i, tl)
		}
		if _, ok := tl.Schema()["properties"]; !ok {
			t.Errorf("%s has no schema", tl.Name)
		}
	}
	if (&mcpread.Toolset{}).Tools() != nil || (*mcpread.Toolset)(nil).Tools() != nil {
		t.Error("a toolset without views offers tools")
	}
}

func TestClaudeAPITargetOffersReadTools(t *testing.T) {
	box := &triage.Toolbox{Reads: &mcpread.Toolset{Views: &fake{}}}
	defs := triage.APITools{Box: box}.Tools()
	found := map[string]bool{}
	for _, d := range defs {
		found[d.Name] = !d.Write
	}
	for _, n := range []string{"get_history", "list_channels", "get_about", "list_disks"} {
		if !found[n] {
			t.Errorf("%s not offered as a read tool", n)
		}
	}
	if _, err := (triage.APITools{Box: box}).Call(context.Background(), "get_about", nil); err != nil {
		t.Errorf("call: %v", err)
	}
	if _, ok := box.Find("get_stack_light"); !ok {
		t.Error("toolbox does not find a read tool")
	}
}

func TestGetHistoryArguments(t *testing.T) {
	f := &fake{}
	ts := &mcpread.Toolset{Views: f}
	if _, err := run(t, ts, "get_history", `{"node":"host1","key":"cpu_usage","for":"6h","points":120}`); err != nil {
		t.Fatal(err)
	}
	q := f.q
	if len(q.Nodes) != 1 || q.Nodes[0] != "host1" || q.Keys[0] != "cpu_usage" || q.Range != "6h" || q.Points != "120" || q.From != "" {
		t.Fatalf("query %+v", q)
	}
	if _, err := run(t, ts, "get_history", `{"item":"host1/fs_usage/root","from":"2026-12-01T00:00:00Z","to":"2026-12-02T00:00:00Z","source":"own"}`); err != nil {
		t.Fatal(err)
	}
	q = f.q
	if q.Nodes[0] != "host1" || q.Keys[0] != "fs_usage/root" || q.From == "" || q.To == "" || q.Source != "own" || q.Points != "" {
		t.Fatalf("query %+v", q)
	}
	for _, bad := range []string{`{}`, `{"node":"host1"}`, `{"item":"nokey"}`, `{"item":"a/b","node":"a"}`,
		`{"node":"a","key":"b","from":"2026-12-01T00:00:00Z","for":"1h"}`, `{"node":"a","key":"b","bogus":1}`} {
		if _, err := run(t, ts, "get_history", bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	f.err = errors.New("points: 2 to 500")
	if _, err := run(t, ts, "get_history", `{"node":"a","key":"b","points":900}`); err == nil || !strings.Contains(err.Error(), "points") {
		t.Errorf("err %v", err)
	}
}

func TestOtherToolArguments(t *testing.T) {
	f := &fake{}
	ts := &mcpread.Toolset{Views: f}
	if _, err := run(t, ts, "list_issue_deliveries", `{"issue":"L1"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, ts, "list_issue_deliveries", `{"issue":"L99"}`); err == nil {
		t.Error("unknown issue accepted")
	}
	if _, err := run(t, ts, "list_issue_deliveries", `{}`); err == nil {
		t.Error("missing issue accepted")
	}
	if _, err := run(t, ts, "list_maintenance_windows", `{"id":4,"active":true}`); err != nil || f.maintN != 4 || !f.maintA {
		t.Errorf("maintenance: %v %d %v", err, f.maintN, f.maintA)
	}
	if _, err := run(t, ts, "list_maintenance_windows", `{"id":-1}`); err == nil {
		t.Error("negative id accepted")
	}
	if out, err := run(t, ts, "get_integration_inbox", `{"id":"lab"}`); err != nil || !strings.Contains(out, "lab") {
		t.Errorf("inbox: %q %v", out, err)
	}
	if _, err := run(t, ts, "get_integration_inbox", `{}`); err == nil {
		t.Error("missing id accepted")
	}
	run(t, ts, "list_containers", `{"node":"host1"}`)
	if f.node != "host1" {
		t.Errorf("containers node %q", f.node)
	}
	run(t, ts, "list_disks", `{"node":"host2"}`)
	if f.node != "host2" {
		t.Errorf("disks node %q", f.node)
	}
	out, err := run(t, ts, "get_about", `{}`)
	if err != nil || !strings.Contains(out, `"about"`) || !strings.Contains(out, `"health"`) {
		t.Errorf("about: %q %v", out, err)
	}
	f.err = errors.New("stack light is off")
	if _, err := run(t, ts, "get_stack_light", `{}`); err == nil {
		t.Error("stack light error lost")
	}
	if _, err := run(t, ts, "list_channels", `{"x":1}`); err == nil {
		t.Error("unknown argument accepted")
	}
}

func TestListFoldersTool(t *testing.T) {
	f := &fake{}
	ts := &mcpread.Toolset{Views: f}
	out, err := run(t, ts, "list_folders", `{"screen":"rules"}`)
	if err != nil || !strings.Contains(out, `"folders"`) || !strings.Contains(out, `"items"`) || f.screen != "rules" {
		t.Fatalf("list_folders: %q %v, screen %q", out, err, f.screen)
	}
	f.screen = ""
	for _, bad := range []string{`{}`, `{"screen":"maps"}`, `{"bogus":1}`} {
		if _, err := run(t, ts, "list_folders", bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	if f.screen != "" {
		t.Errorf("a refused screen reached the views: %q", f.screen)
	}
}

// TestAgainstTheAPIServer runs the tools over a real api.Server, so they
// answer what the HTTP handlers answer.
func TestAgainstTheAPIServer(t *testing.T) {
	now := func() time.Time { return time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC) }
	st := state.New(now, 5*time.Minute)
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	eng := engine.New(db, st, now, 5*time.Minute, nil)
	if err := eng.Load(); err != nil {
		t.Fatal(err)
	}
	st.PutNode(state.Node{ID: "host1", Name: "Host 1", Kind: "host", Origin: state.OriginManual})
	srv := &api.Server{State: st, Now: now, Engine: eng, Version: "1.2.3"}
	ts := &mcpread.Toolset{Views: srv}

	out, err := run(t, ts, "get_about", `{}`)
	if err != nil || !strings.Contains(out, `"version": "1.2.3"`) || !strings.Contains(out, `"database": "ok"`) {
		t.Fatalf("about: %q %v", out, err)
	}
	for name, want := range map[string]string{
		"list_channels":            "[]",
		"list_disks":               "[]",
		"list_issue_deliveries":    "",
		"get_stack_light":          "stack light is off",
		"list_maintenance_windows": "maintenance windows are off",
		"get_integration_inbox":    "integrations are off",
		"get_history":              "no history source is configured",
	} {
		args := `{}`
		switch name {
		case "list_issue_deliveries":
			args = `{"issue":"L99999"}`
			want = "not found"
		case "get_integration_inbox":
			args = `{"id":"lab"}`
		case "get_history":
			args = `{"node":"host1","key":"cpu"}`
		}
		out, err := run(t, ts, name, args)
		switch {
		case name == "list_channels" || name == "list_disks":
			if err != nil || strings.TrimSpace(out) != want {
				t.Errorf("%s: %q %v", name, out, err)
			}
		case err == nil || !strings.Contains(err.Error(), want):
			t.Errorf("%s: %q %v, want error %q", name, out, err, want)
		}
	}
	out, err = run(t, ts, "list_containers", `{"node":"host1"}`)
	if err != nil || !strings.Contains(out, `"hosts": []`) {
		t.Errorf("containers: %q %v", out, err)
	}
}

func TestListGateDecisionsTool(t *testing.T) {
	f := &fake{}
	ts := &mcpread.Toolset{Views: f}
	if _, err := run(t, ts, "list_gate_decisions", `{}`); err != nil || f.gate != (api.GateQuery{Limit: 25}) {
		t.Fatalf("empty: %v %+v", err, f.gate)
	}
	if out, err := run(t, ts, "list_gate_decisions", `{"decision":"hold","source":"ai","since":"24h","rule":4,"issue":"L7","open":true,"before":90,"limit":20}`); err != nil || out != "[]" {
		t.Fatalf("filtered: %q %v", out, err)
	}
	want := api.GateQuery{Decision: "hold", Source: "ai", Since: "24h", Rule: 4, Issue: "L7", Open: true, Before: 90, Limit: 20}
	if f.gate != want {
		t.Fatalf("query %+v, want %+v", f.gate, want)
	}
	if _, err := run(t, ts, "list_gate_decisions", `{"color":1}`); err == nil {
		t.Error("unknown argument accepted")
	}
	f.err = errors.New("decision must be notify, hold or attach")
	if _, err := run(t, ts, "list_gate_decisions", `{"decision":"x"}`); err == nil || !strings.Contains(err.Error(), "decision must") {
		t.Errorf("error lost: %v", err)
	}
}

// TestListGateDecisionsAgainstTheAPIServer reads a stored decision through
// the real server.
func TestListGateDecisionsAgainstTheAPIServer(t *testing.T) {
	now := func() time.Time { return time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC) }
	st := state.New(now, 5*time.Minute)
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	eng := engine.New(db, st, now, 5*time.Minute, nil)
	if err := eng.Load(); err != nil {
		t.Fatal(err)
	}
	p, err := db.InsertIssue(engine.Issue{Fingerprint: "fp", Node: "node-a", Root: "node-a", Title: "disk", State: engine.StateOpen, Severity: "warning", Opened: now()},
		engine.Event{At: now(), Kind: engine.EvRaised, Who: "core", Text: "r"})
	if err != nil {
		t.Fatal(err)
	}
	evs, _ := db.EventsOf(p.ID, 1<<62)
	d := channels.NewDelivery{IssueID: p.ID, EventID: evs[0].ID, Channel: "page", Kind: engine.EvRaised, Status: channels.StatusGated, GateUntil: now().Add(time.Minute)}
	if err := db.CommitDispatch(evs[0].ID, []channels.NewDelivery{d}, nil, nil, nil, now()); err != nil {
		t.Fatal(err)
	}
	rs, _ := db.Deliveries(p.ID)
	if _, err := db.DecideGated([]int64{rs[0].ID}, channels.NewGateDecision{EventID: evs[0].ID, IssueID: p.ID, Channels: []string{"page"},
		Decision: channels.GateHold, Reason: "tooling failure", Source: channels.GateSourceAI}, channels.StatusHeld, now()); err != nil {
		t.Fatal(err)
	}
	ts := &mcpread.Toolset{Views: &api.Server{State: st, Now: now, Engine: eng, Gate: db}}
	out, err := run(t, ts, "list_gate_decisions", `{"decision":"hold","open":true}`)
	if err != nil || !strings.Contains(out, `"reason": "tooling failure"`) || !strings.Contains(out, `"issueRef"`) {
		t.Fatalf("out %q err %v", out, err)
	}
	if _, err := run(t, ts, "list_gate_decisions", `{"decision":"maybe"}`); err == nil {
		t.Error("bad decision accepted")
	}
	off := &mcpread.Toolset{Views: &api.Server{State: st, Now: now, Engine: eng}}
	if _, err := run(t, off, "list_gate_decisions", `{}`); err == nil || !strings.Contains(err.Error(), "gate is off") {
		t.Errorf("without the gate store: %v", err)
	}
}

func TestListChecksTool(t *testing.T) {
	f := &fake{rows: []checks.Row{{Ref: "host1/web", State: "down", Beats: []checks.Beat{{S: "down"}}}}}
	ts := &mcpread.Toolset{Views: f}
	out, err := run(t, ts, "list_checks", `{"node":"host1","state":"down"}`)
	if err != nil || f.node != "host1" || f.state != "down" {
		t.Fatalf("%v, node %q state %q", err, f.node, f.state)
	}
	if !strings.Contains(out, `"ref": "host1/web"`) || strings.Contains(out, "beats") {
		t.Fatalf("out %s", out)
	}
	if len(f.rows[0].Beats) != 1 {
		t.Error("the view's rows were changed")
	}
	f.rows = []checks.Row{}
	if out, err := run(t, ts, "list_checks", ``); err != nil || out != "[]" {
		t.Errorf("empty: %q %v", out, err)
	}
	if _, err := run(t, ts, "list_checks", `{"bogus":1}`); err == nil {
		t.Error("unknown argument accepted")
	}
}

func TestGetCheckTrimsBeats(t *testing.T) {
	f := &fake{}
	at := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	f.detail.Ref = "host1/web"
	f.detail.Uptime = map[string]checks.Uptime{"24h": {}}
	f.detail.Buckets = []checks.Bucket{{At: at}}
	for i := range 60 {
		f.detail.Beats = append(f.detail.Beats, checks.Beat{T: at.Add(time.Duration(i) * time.Minute), S: "up"})
	}
	for i := range 25 { // newest first
		f.detail.Changes = append(f.detail.Changes, store.CheckChange{Node: "host1", Check: "web", At: at.Add(-time.Duration(i) * time.Hour), State: "up"})
	}
	out, err := run(t, &mcpread.Toolset{Views: f}, "get_check", `{"ref":"host1/web"}`)
	if err != nil || f.ref != "host1/web" {
		t.Fatalf("%v, ref %q", err, f.ref)
	}
	var got checks.Detail
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Beats) != 20 || !got.Beats[0].T.Equal(at.Add(40*time.Minute)) || !got.Beats[19].T.Equal(at.Add(59*time.Minute)) {
		t.Errorf("beats %d %+v", len(got.Beats), got.Beats)
	}
	if len(got.Changes) != 20 || !got.Changes[0].At.Equal(at) {
		t.Errorf("changes %d", len(got.Changes))
	}
	if len(got.Uptime) != 1 || strings.Contains(out, "buckets") {
		t.Errorf("out %s", out)
	}
	ts := &mcpread.Toolset{Views: f}
	if _, err := run(t, ts, "get_check", `{}`); err == nil {
		t.Error("missing ref accepted")
	}
	f.err = checks.ErrNotFound
	if _, err := run(t, ts, "get_check", `{"ref":"host1/nosuch"}`); !errors.Is(err, checks.ErrNotFound) {
		t.Errorf("err %v", err)
	}
}

type stubChecks struct{ api.ChecksService }

func (stubChecks) List(string, time.Time) []checks.Row {
	return []checks.Row{{Ref: "host1/web", Target: "http://user:secret@files.example.org"}}
}
func (stubChecks) Detail(ref, _ string, _ time.Time) (checks.Detail, error) {
	return checks.Detail{Row: checks.Row{Ref: ref}}, nil
}

// The tools read the types *api.Server answers with, masked by it.
func TestCheckToolsOverTheAPIServer(t *testing.T) {
	ts := &mcpread.Toolset{Views: &api.Server{Checks: stubChecks{}, Now: time.Now}}
	for name, args := range map[string]string{"list_checks": `{}`, "get_check": `{"ref":"host1/web"}`} {
		out, err := run(t, ts, name, args)
		if err != nil || !strings.Contains(out, "host1/web") || strings.Contains(out, "secret") {
			t.Errorf("%s: %q %v", name, out, err)
		}
	}
}
