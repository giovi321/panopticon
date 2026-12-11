package topo_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/topo"
)

// fixture is the sample dependency map of an invented home lab, in
// testdata.
func fixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "outage-dependencies.json"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func linkStr(l topo.Link) string {
	return l.From + " " + l.Type + " " + l.To
}

func TestBuildPlanFromFixture(t *testing.T) {
	f, err := topo.ParseDepFile(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	p, err := topo.BuildPlan(f)
	if err != nil {
		t.Fatal(err)
	}
	nodes := map[string]state.Node{}
	for _, n := range p.Nodes {
		nodes[n.Node.ID] = n.Node
	}
	wantNodes := []struct {
		id, kind, address string
		tags              []string
	}{
		{"orion", "host", "10.0.0.10", []string{"path:lan"}},
		{"nimbus", "host", "10.0.0.20", []string{"path:lan", "probe:local"}},
		{"pike", "host", "10.0.0.11", []string{"path:libvirt"}},
		{"gw", "host", "10.0.0.1", []string{"path:lan", "group:isp-fibre"}},
		{"sw-attic", "host", "10.0.0.3", []string{"path:hop"}},
		{"heron", "host", "10.0.0.50", []string{"path:lan", "probe:none"}},
		{"ups-rack", "host", "", []string{"path:lan", "probe:none"}},
		{"isp-fibre", "network", "", nil},
		{"photos", "service", "", nil},
		{"documents", "service", "", nil},
		{"dns", "service", "", nil},
		{"mqtt", "service", "", nil},
		{"printing", "service", "", nil},
		{"ci", "service", "", nil},
		{"restic", "service", "", nil},
	}
	for _, w := range wantNodes {
		n, ok := nodes[w.id]
		if !ok {
			t.Errorf("node %s missing", w.id)
			continue
		}
		if n.Kind != w.kind || n.Address != w.address || !reflect.DeepEqual(n.Tags, w.tags) || n.Origin != state.OriginManual {
			t.Errorf("node %s = kind %q address %q tags %v origin %q", w.id, n.Kind, n.Address, n.Tags, n.Origin)
		}
	}
	// 14 hosts, 1 group, 7 services.
	if len(p.Nodes) != 22 {
		t.Errorf("%d nodes, want 22", len(p.Nodes))
	}
	if nodes["isp-fibre"].Name != "Fibre uplink" {
		t.Errorf("group name %q", nodes["isp-fibre"].Name)
	}

	var got []string
	for _, l := range p.Links {
		if l.Link.Origin != topo.OriginImport || l.Link.FailurePasses != topo.DefaultPasses(l.Link.Type) || !strings.HasPrefix(l.Link.Note, "import: ") {
			t.Errorf("link %+v", l.Link)
		}
		got = append(got, linkStr(l.Link))
	}
	sort.Strings(got)
	want := []string{
		"ap-garden network_via sw-core",
		"ap-loft network_via sw-attic",
		"ci runs_on pike",
		"dns runs_on wren",
		"documents runs_on nimbus",
		"finch network_via sw-attic",
		"gw network_via isp-fibre",
		"marlin runs_on orion",
		"mqtt runs_on wren",
		"photos runs_on nimbus",
		"pike runs_on orion",
		"printing runs_on finch",
		"restic runs_on kestrel",
		"sw-attic network_via sw-core",
		"sw-core network_via gw",
	}
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("links:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, l := range p.Links {
		if l.Link.From == "photos" && !strings.Contains(l.Link.Note, "Photo upload check") {
			t.Errorf("service link note should name the workflows: %q", l.Link.Note)
		}
	}
}

func TestParseDepFileRejects(t *testing.T) {
	cases := []struct{ name, body, want string }{
		{"not json", `hosts:`, "not an outage-dependencies.json"},
		{"wrong version", `{"version": 2, "hosts": {"a": {}}}`, "version"},
		{"no hosts", `{"version": 1, "hosts": {}}`, "no hosts"},
	}
	for _, c := range cases {
		if _, err := topo.ParseDepFile([]byte(c.body)); !errors.Is(err, topo.ErrInvalid) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
	plan := []struct{ name, body, want string }{
		{"uppercase host", `{"version": 1, "hosts": {"ORION": {}}}`, "ORION"},
		{"unknown parent", `{"version": 1, "hosts": {"a": {"parent": "b"}}}`, `"b"`},
		{"unknown group", `{"version": 1, "hosts": {"a": {"group": "g"}}}`, `no group "g"`},
	}
	for _, c := range plan {
		f, err := topo.ParseDepFile([]byte(c.body))
		if err != nil {
			t.Fatalf("%s: parse: %v", c.name, err)
		}
		if _, err := topo.BuildPlan(f); !errors.Is(err, topo.ErrInvalid) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
}

type mapEnv struct {
	t    *testing.T
	path string
	st   *state.State
	db   *store.Store
	m    *topo.Map
}

var t0 = time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

func newMapEnv(t *testing.T) *mapEnv {
	t.Helper()
	e := &mapEnv{t: t, path: filepath.Join(t.TempDir(), "p.db")}
	e.st = state.New(func() time.Time { return t0 }, 5*time.Minute)
	e.open()
	return e
}

func (e *mapEnv) open() {
	e.t.Helper()
	db, err := store.Open(e.path)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { db.Close() })
	e.db = db
	m, err := topo.New(db, e.st, func() time.Time { return t0 })
	if err != nil {
		e.t.Fatal(err)
	}
	e.m = m
}

// reopen restarts on the stored data only: new state loaded from the store.
func (e *mapEnv) reopen() {
	e.t.Helper()
	n, i := e.st.TakeDirty()
	if err := e.db.Save(n, i); err != nil {
		e.t.Fatal(err)
	}
	e.db.Close()
	db, err := store.Open(e.path)
	if err != nil {
		e.t.Fatal(err)
	}
	nodes, items, err := db.Load()
	if err != nil {
		e.t.Fatal(err)
	}
	db.Close()
	e.st = state.New(func() time.Time { return t0 }, 5*time.Minute)
	e.st.Load(nodes, items)
	e.open()
}

func (e *mapEnv) imp() topo.ImportResult {
	e.t.Helper()
	res, err := e.m.Import(fixture(e.t))
	if err != nil {
		e.t.Fatal(err)
	}
	return res
}

func fields(t *testing.T, js string) map[string]json.RawMessage {
	t.Helper()
	var f map[string]json.RawMessage
	if err := json.Unmarshal([]byte(js), &f); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestImportIntoReportedNodesKeepsWhatSourcesSet(t *testing.T) {
	e := newMapEnv(t)
	// orion is already reported by server-status-go.
	e.st.EnsureNode("orion", "host", "server-status")
	e.st.SetNodeInfo("orion", "ORION", "", "server-status")
	res := e.imp()
	if len(res.NodesCreated) != 21 || !reflect.DeepEqual(res.NodesUpdated, []string{"orion"}) || len(res.LinksCreated) != 15 || len(res.Skipped) != 0 {
		t.Fatalf("result %+v", res)
	}
	n, _ := e.st.Node("orion")
	if n.Name != "ORION" || n.Kind != "host" || n.Origin != state.OriginReported || n.Source != "server-status" ||
		n.Address != "10.0.0.10" || !reflect.DeepEqual(n.Tags, []string{"path:lan"}) {
		t.Fatalf("reported node after import: %+v", n)
	}
	a, _ := e.st.Node("pike")
	if a.Origin != state.OriginManual || a.Kind != "host" {
		t.Fatalf("imported node: %+v", a)
	}
	// A source reporting an imported node makes it a reported node.
	e.st.Observe(state.Observation{Node: "pike", Key: "cpu_usage", Source: "server-status", Raw: "3", At: t0})
	if a, _ := e.st.Node("pike"); a.Origin != state.OriginReported || a.Source != "server-status" || a.Address != "10.0.0.11" {
		t.Fatalf("imported node once reported: %+v", a)
	}
}

func TestReImportIsIdempotentAndKeepsManualEdits(t *testing.T) {
	e := newMapEnv(t)
	first := e.imp()
	total := len(first.NodesCreated) + len(first.LinksCreated)
	links := e.m.Links()

	// Edits since the import: a note changed, a link deleted, a manual node
	// deleted, a tag changed, a manual link drawn.
	var noteID, delID int64
	for _, l := range links {
		switch linkStr(l) {
		case "pike runs_on orion":
			noteID = l.ID
		case "mqtt runs_on wren":
			delID = l.ID
		}
	}
	if _, err := e.m.PatchLink(noteID, fields(t, `{"note": "checked by hand"}`)); err != nil {
		t.Fatal(err)
	}
	if err := e.m.DeleteLink(delID); err != nil {
		t.Fatal(err)
	}
	if err := e.m.DeleteNode("ups-rack"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.PatchNode("heron", fields(t, `{"tags": ["phone"], "kind": "device"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.CreateNode(topo.NodeInput{ID: "ups", Kind: "device"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.CreateLink(topo.LinkInput{From: "orion", To: "ups", Type: topo.PoweredBy}); err != nil {
		t.Fatal(err)
	}

	// Re-run after a restart, so nothing in memory helps.
	e.reopen()
	again := e.imp()
	if len(again.NodesCreated) != 0 || len(again.NodesUpdated) != 0 || len(again.LinksCreated) != 0 || len(again.Skipped) != 0 ||
		again.AlreadyImported != total {
		t.Fatalf("re-import %+v, want everything already imported (%d)", again, total)
	}
	if _, ok := e.st.Node("ups-rack"); ok {
		t.Error("deleted node came back")
	}
	if n, _ := e.st.Node("heron"); n.Kind != "device" || !reflect.DeepEqual(n.Tags, []string{"phone"}) {
		t.Errorf("edited node overwritten: %+v", n)
	}
	byStr := map[string]topo.Link{}
	for _, l := range e.m.Links() {
		if _, dup := byStr[linkStr(l)]; dup {
			t.Errorf("duplicate link %s", linkStr(l))
		}
		byStr[linkStr(l)] = l
	}
	if _, ok := byStr["mqtt runs_on wren"]; ok {
		t.Error("deleted link came back")
	}
	if l := byStr["pike runs_on orion"]; l.Note != "checked by hand" || l.Origin != topo.OriginImport {
		t.Errorf("edited link: %+v", l)
	}
	if l := byStr["orion powered_by ups"]; l.Origin != topo.OriginManual {
		t.Errorf("manual link: %+v", l)
	}
	if len(byStr) != len(first.LinksCreated) {
		t.Errorf("%d links, want %d (15 imported, one deleted, one drawn)", len(byStr), len(first.LinksCreated))
	}
}

func TestImportClaimsALinkDrawnBeforeIt(t *testing.T) {
	e := newMapEnv(t)
	for _, id := range []string{"orion", "pike"} {
		e.st.EnsureNode(id, "host", "server-status")
	}
	drawn, err := e.m.CreateLink(topo.LinkInput{From: "pike", To: "orion", Type: topo.RunsOn, Note: "mine"})
	if err != nil {
		t.Fatal(err)
	}
	res := e.imp()
	for _, l := range res.LinksCreated {
		if linkStr(l) == linkStr(drawn) {
			t.Fatal("import duplicated a drawn link")
		}
	}
	if res.AlreadyImported != 1 {
		t.Errorf("alreadyImported %d, want 1", res.AlreadyImported)
	}
	// Deleting the drawn link later does not let the import bring it back.
	if err := e.m.DeleteLink(drawn.ID); err != nil {
		t.Fatal(err)
	}
	if res := e.imp(); len(res.LinksCreated) != 0 {
		t.Errorf("re-import created %v", res.LinksCreated)
	}
}

func TestMapNodeRules(t *testing.T) {
	e := newMapEnv(t)
	e.st.EnsureNode("orion", "host", "server-status")
	if _, err := e.m.CreateNode(topo.NodeInput{ID: "orion", Kind: "host"}); !errors.Is(err, topo.ErrConflict) {
		t.Errorf("duplicate id: %v", err)
	}
	if err := e.m.DeleteNode("orion"); !errors.Is(err, topo.ErrConflict) || !strings.Contains(err.Error(), "DELETE /api/nodes/orion") {
		t.Errorf("deleting a reported node on the map: %v", err)
	}
	if _, err := e.m.PatchNode("orion", fields(t, `{"name": "x"}`)); !errors.Is(err, topo.ErrInvalid) {
		t.Errorf("renaming a reported node: %v", err)
	}
	if _, err := e.m.PatchNode("orion", fields(t, `{"origin": "manual"}`)); !errors.Is(err, topo.ErrInvalid) || !strings.Contains(err.Error(), `"origin"`) {
		t.Errorf("unknown field: %v", err)
	}
	n, err := e.m.PatchNode("orion", fields(t, `{"doc": "ops-notes/ORION.md", "x": 10, "y": 20}`))
	if err != nil || n.Doc != "ops-notes/ORION.md" || *n.X != 10 {
		t.Fatalf("patch: %v %+v", err, n)
	}
	if n, err = e.m.PatchNode("orion", fields(t, `{"x": null, "y": null}`)); err != nil || n.X != nil || n.Y != nil {
		t.Fatalf("clearing the position: %v %+v", err, n)
	}
	if _, err := e.m.PatchNode("orion", fields(t, `{"x": 5}`)); !errors.Is(err, topo.ErrInvalid) {
		t.Errorf("x without y: %v", err)
	}

	// Deleting a manual node removes its links.
	if _, err := e.m.CreateNode(topo.NodeInput{ID: "ups", Kind: "device"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.CreateLink(topo.LinkInput{From: "orion", To: "ups", Type: topo.PoweredBy}); err != nil {
		t.Fatal(err)
	}
	if err := e.m.DeleteNode("ups"); err != nil {
		t.Fatal(err)
	}
	if len(e.m.Links()) != 0 {
		t.Errorf("links after delete: %+v", e.m.Links())
	}
	e.reopen()
	if len(e.m.Links()) != 0 {
		t.Errorf("stored links after delete: %+v", e.m.Links())
	}
	if n, _ := e.st.Node("orion"); n.Doc != "ops-notes/ORION.md" {
		t.Errorf("map fields not stored: %+v", n)
	}
}

func TestPatchLinkTypeTakesItsDefault(t *testing.T) {
	e := newMapEnv(t)
	e.st.EnsureNode("a", "host", "t")
	e.st.EnsureNode("b", "host", "t")
	l, err := e.m.CreateLink(topo.LinkInput{From: "a", To: "b", Type: topo.Feeds})
	if err != nil || l.FailurePasses {
		t.Fatalf("%v %+v", err, l)
	}
	if l, err = e.m.PatchLink(l.ID, fields(t, `{"type": "runs_on"}`)); err != nil || !l.FailurePasses {
		t.Fatalf("type change: %v %+v", err, l)
	}
	if l, err = e.m.PatchLink(l.ID, fields(t, `{"type": "network_via", "failurePasses": false}`)); err != nil || l.FailurePasses {
		t.Fatalf("type and failurePasses: %v %+v", err, l)
	}
	if _, err = e.m.PatchLink(l.ID, fields(t, `{"from": "b", "to": "b"}`)); !errors.Is(err, topo.ErrInvalid) {
		t.Fatalf("self link by patch: %v", err)
	}
	if _, err = e.m.PatchLink(99, fields(t, `{"note": "x"}`)); !errors.Is(err, topo.ErrNotFound) {
		t.Fatalf("unknown link: %v", err)
	}
}
