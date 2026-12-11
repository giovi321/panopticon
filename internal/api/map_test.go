package api_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/topo"
)

type mapNode struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Kind       string   `json:"kind"`
	Origin     string   `json:"origin"`
	Source     string   `json:"source"`
	Doc        string   `json:"doc"`
	Tags       []string `json:"tags"`
	Address    string   `json:"address"`
	X          *float64 `json:"x"`
	Y          *float64 `json:"y"`
	State      string   `json:"state"`
	Issues     int      `json:"issues"`
	FoldedInto *int64   `json:"foldedInto"`
}

type mapView struct {
	Nodes []mapNode   `json:"nodes"`
	Links []topo.Link `json:"links"`
}

func (v mapView) node(id string) (mapNode, bool) {
	for _, n := range v.Nodes {
		if n.ID == id {
			return n, true
		}
	}
	return mapNode{}, false
}

func depFile(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "topo", "testdata", "outage-dependencies.json"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestMapEmpty(t *testing.T) {
	r := newRig(t, nil)
	w := r.do("GET", "/api/map", "")
	r.want(w, 200)
	if strings.TrimSpace(w.Body.String()) != `{"nodes":[],"links":[]}` {
		t.Fatalf("empty map %s", w.Body.String())
	}
}

func TestMapImportOverAPI(t *testing.T) {
	r := newRig(t, nil)
	r.st.EnsureNode("orion", "host", "server-status")
	w := r.do("POST", "/api/map/import", depFile(t))
	r.want(w, 200)
	res := decode[topo.ImportResult](t, w)
	if len(res.NodesCreated) != 21 || len(res.NodesUpdated) != 1 || len(res.LinksCreated) != 15 {
		t.Fatalf("import %+v", res)
	}
	again := decode[topo.ImportResult](t, r.do("POST", "/api/map/import", depFile(t)))
	if len(again.NodesCreated)+len(again.LinksCreated) != 0 || again.AlreadyImported != 37 {
		t.Fatalf("re-import %+v", again)
	}
	v := decode[mapView](t, r.do("GET", "/api/map", ""))
	if len(v.Nodes) != 22 || len(v.Links) != 15 {
		t.Fatalf("%d nodes, %d links", len(v.Nodes), len(v.Links))
	}
	n, _ := v.node("pike")
	if n.Kind != "host" || n.Origin != "manual" || n.Address != "10.0.0.11" || n.State != "unknown" || n.Tags[0] != "path:libvirt" {
		t.Fatalf("imported node %+v", n)
	}
	r.want(r.do("POST", "/api/map/import", `{"version": 1, "hosts": {}}`), 400)
	r.want(r.do("POST", "/api/map/import", `not json`), 400)
}

func TestMapNodesOverAPI(t *testing.T) {
	r := newRig(t, nil)
	r.st.EnsureNode("orion", "host", "server-status")

	w := r.do("POST", "/api/map/nodes", `{"id":"ups","name":"UPS","kind":"device","doc":"ops-notes/UPS monitoring.md","tags":["power"],"address":"198.51.100.50","x":10,"y":20}`)
	r.want(w, 201)
	n := decode[mapNode](t, w)
	if n.ID != "ups" || n.Origin != "manual" || n.State != "unknown" || *n.X != 10 || n.Tags[0] != "power" {
		t.Fatalf("created %+v", n)
	}
	bad := []struct{ body, msg string }{
		{`{"id":"x","kind":"host","colour":"red"}`, "unknown field"},
		{`{"id":"x","kind":"router"}`, `kind \"router\"`},
		{`{"id":"X Y","kind":"host"}`, "id"},
		{`{"kind":"host"}`, "id is required"},
		{`{"id":"x","kind":"host","doc":"notes.txt"}`, "doc"},
	}
	for _, c := range bad {
		w := r.do("POST", "/api/map/nodes", c.body)
		if w.Code != 400 || !strings.Contains(w.Body.String(), c.msg) || !strings.Contains(w.Body.String(), `"error"`) {
			t.Errorf("%s: %d %s, want 400 containing %q", c.body, w.Code, w.Body.String(), c.msg)
		}
	}
	r.want(r.do("POST", "/api/map/nodes", `{"id":"ups","kind":"device"}`), 409)

	w = r.do("PATCH", "/api/map/nodes/orion", `{"doc":"ops-notes/ORION.md","x":1,"y":2}`)
	r.want(w, 200)
	if n := decode[mapNode](t, w); n.Doc != "ops-notes/ORION.md" || n.Origin != "reported" {
		t.Fatalf("patched %+v", n)
	}
	r.want(r.do("PATCH", "/api/map/nodes/orion", `{"state":"up"}`), 400)
	r.want(r.do("PATCH", "/api/map/nodes/orion", `{"name":"renamed"}`), 400)
	r.want(r.do("PATCH", "/api/map/nodes/nosuch", `{"doc":"a.md"}`), 404)
	r.want(r.do("PATCH", "/api/map/nodes/ups", `[]`), 400)

	r.want(r.do("DELETE", "/api/map/nodes/orion", ""), 409)
	r.want(r.do("DELETE", "/api/map/nodes/ups", ""), 204)
	r.want(r.do("DELETE", "/api/map/nodes/ups", ""), 404)
}

func TestMapLinksOverAPI(t *testing.T) {
	r := newRig(t, nil)
	for _, id := range []string{"orion", "pike"} {
		r.st.EnsureNode(id, "host", "server-status")
	}
	w := r.do("POST", "/api/map/links", `{"from":"pike","to":"orion","type":"runs_on"}`)
	r.want(w, 201)
	l := decode[topo.Link](t, w)
	if l.ID == 0 || !l.FailurePasses || l.Origin != "manual" {
		t.Fatalf("created %+v", l)
	}
	bad := []struct {
		body string
		code int
		msg  string
	}{
		{`{"from":"orion","to":"orion","type":"runs_on"}`, 400, "itself"},
		{`{"from":"orion","to":"pike","type":"network_via"}`, 400, "loop"},
		{`{"from":"pike","to":"orion","type":"runs_on"}`, 409, "exists already"},
		{`{"from":"pike","to":"nosuch","type":"runs_on"}`, 400, `to: no node`},
		{`{"from":"pike","to":"orion","type":"depends"}`, 400, "type"},
		{`{"from":"pike","to":"orion","type":"feeds","weight":2}`, 400, "unknown field"},
	}
	for _, c := range bad {
		w := r.do("POST", "/api/map/links", c.body)
		if w.Code != c.code || !strings.Contains(w.Body.String(), c.msg) {
			t.Errorf("%s: %d %s, want %d containing %q", c.body, w.Code, w.Body.String(), c.code, c.msg)
		}
	}
	// A failure loop through a link that passes no failure is fine.
	r.want(r.do("POST", "/api/map/links", `{"from":"orion","to":"pike","type":"watches"}`), 201)

	w = r.do("PATCH", "/api/map/links/"+itoa(l.ID), `{"note":"VM disk on the RAID","failurePasses":false}`)
	r.want(w, 200)
	if p := decode[topo.Link](t, w); p.Note != "VM disk on the RAID" || p.FailurePasses {
		t.Fatalf("patched %+v", p)
	}
	r.want(r.do("PATCH", "/api/map/links/"+itoa(l.ID), `{"origin":"import"}`), 400)
	r.want(r.do("PATCH", "/api/map/links/abc", `{}`), 400)
	r.want(r.do("PATCH", "/api/map/links/999", `{"note":"x"}`), 404)
	r.want(r.do("DELETE", "/api/map/links/"+itoa(l.ID), ""), 204)
	r.want(r.do("DELETE", "/api/map/links/"+itoa(l.ID), ""), 404)

	// Forgetting a reported node drops its links.
	r.want(r.do("DELETE", "/api/nodes/pike", ""), 204)
	if v := decode[mapView](t, r.do("GET", "/api/map", "")); len(v.Links) != 0 {
		t.Fatalf("links after forget %+v", v.Links)
	}
}

func TestMapShowsStateIssuesAndFolds(t *testing.T) {
	r := newRig(t, nil)
	for _, x := range decode[[]engine.Rule](t, r.do("GET", "/api/rules", "")) {
		if x.Name != "Machine unreachable" {
			r.want(r.do("DELETE", "/api/rules/"+itoa(x.ID), ""), 204)
		}
	}
	for _, id := range []string{"orion", "pike"} {
		r.st.EnsureNode(id, "host", "server-status")
	}
	r.want(r.do("POST", "/api/map/links", `{"from":"pike","to":"orion","type":"runs_on"}`), 201)
	for i := 0; i < 12; i++ { // 3 min, both offline
		r.st.SetAvailability("orion", "server-status", false)
		r.st.SetAvailability("pike", "server-status", false)
		r.eng.Evaluate()
		r.now = r.now.Add(15 * time.Second)
	}
	v := decode[mapView](t, r.do("GET", "/api/map", ""))
	host, _ := v.node("orion")
	vm, _ := v.node("pike")
	if host.State != "down" || host.Issues != 1 || host.FoldedInto != nil {
		t.Fatalf("host %+v", host)
	}
	if vm.State != "down" || vm.Issues != 0 || vm.FoldedInto == nil {
		t.Fatalf("vm %+v", vm)
	}
	p := decode[engine.Issue](t, r.do("GET", "/api/issues/L"+itoa(*vm.FoldedInto), ""))
	if p.Node != "orion" || len(p.Children) != 1 || p.Children[0] != "pike" {
		t.Fatalf("root issue %+v", p)
	}
}

func TestEventsStreamFiresOnMapChange(t *testing.T) {
	r := newRig(t, nil)
	r.st.EnsureNode("a", "host", "t")
	r.st.EnsureNode("b", "host", "t")
	srv := httptest.NewServer(r.h)
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/api/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	buf := make([]byte, 256)
	if n, _ := resp.Body.Read(buf); !strings.Contains(string(buf[:n]), "retry") {
		t.Fatalf("no preamble: %q", buf[:n])
	}
	got := make(chan string, 1)
	go func() {
		n, _ := resp.Body.Read(buf)
		got <- string(buf[:n])
	}()
	time.Sleep(100 * time.Millisecond)
	// A link changes nothing in the state or the engine: only the map signals.
	if _, err := r.m.CreateLink(topo.LinkInput{From: "a", To: "b", Type: topo.Feeds}); err != nil {
		t.Fatal(err)
	}
	select {
	case s := <-got:
		if !strings.Contains(s, "event: change") {
			t.Fatalf("stream = %q", s)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no change event on a map change")
	}
}
