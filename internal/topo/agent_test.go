package topo_test

import (
	"testing"

	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/topo"
)

func webManifest() state.AgentManifest {
	return state.AgentManifest{Kind: "vm", Parent: "hyper", Address: "192.0.2.10", Doc: "hosts/web-vm.md", Tags: []string{"web", "edge"}}
}

func (e *mapEnv) apply(m state.AgentManifest) {
	e.t.Helper()
	if err := e.m.ApplyManifest("web-vm", m); err != nil {
		e.t.Fatal(err)
	}
}

func (e *mapEnv) runsOn(from string) []topo.Link {
	var out []topo.Link
	for _, l := range e.m.Links() {
		if l.From == from && l.Type == topo.RunsOn {
			out = append(out, l)
		}
	}
	return out
}

func TestManifestFillsTheNode(t *testing.T) {
	e := newMapEnv(t)
	e.st.EnsureNode("web-vm", "host", "server-status")
	e.apply(webManifest())

	n, _ := e.st.Node("web-vm")
	if n.Kind != "vm" || n.Address != "192.0.2.10" || n.Doc != "hosts/web-vm.md" || len(n.Tags) != 2 {
		t.Fatalf("node %+v", n)
	}
	ls := e.runsOn("web-vm")
	if len(ls) != 1 || ls[0].To != "hyper" || !ls[0].FailurePasses || ls[0].Origin != topo.OriginAgent {
		t.Fatalf("links %+v", ls)
	}
	p, ok := e.st.Node("hyper")
	if !ok || p.Kind != "host" || p.Origin != state.OriginManual {
		t.Fatalf("parent %+v %v", p, ok)
	}

	// Applying again changes nothing.
	e.apply(webManifest())
	if len(e.m.Links()) != 1 {
		t.Fatalf("links %+v", e.m.Links())
	}
}

// The map wins: an edit made on the map survives every later manifest, also
// across a restart, and a deleted link is not drawn again.
func TestMapEditsWin(t *testing.T) {
	e := newMapEnv(t)
	e.st.EnsureNode("web-vm", "host", "server-status")
	e.apply(webManifest())

	if _, err := e.m.PatchNode("web-vm", fields(t, `{"kind":"service","address":"web.internal","tags":["web"]}`)); err != nil {
		t.Fatal(err)
	}
	if err := e.m.DeleteLink(e.runsOn("web-vm")[0].ID); err != nil {
		t.Fatal(err)
	}
	e.reopen()
	e.apply(webManifest())

	n, _ := e.st.Node("web-vm")
	if n.Kind != "service" || n.Address != "web.internal" || len(n.Tags) != 1 {
		t.Fatalf("map edits overwritten: %+v", n)
	}
	if ls := e.runsOn("web-vm"); len(ls) != 0 {
		t.Fatalf("deleted link drawn again: %+v", ls)
	}

	// A new declaration is applied under the same rules: a new tag is
	// added; a new parent is not drawn while the node runs on something,
	// and is drawn once it does not.
	m := webManifest()
	m.Tags = append(m.Tags, "prod")
	m.Parent = "hyper2"
	e.apply(m)
	n, _ = e.st.Node("web-vm")
	if len(n.Tags) != 2 || n.Tags[1] != "prod" {
		t.Fatalf("tags %v", n.Tags)
	}
	if ls := e.runsOn("web-vm"); len(ls) != 1 || ls[0].To != "hyper2" {
		t.Fatalf("links %+v", ls)
	}
}

// A node drawn by hand or by the import keeps its runs_on link; values
// already set are not replaced, only empty ones filled.
func TestManifestFillsOnlyWhatIsEmpty(t *testing.T) {
	e := newMapEnv(t)
	if _, err := e.m.CreateNode(topo.NodeInput{ID: "hv-a", Kind: "host"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.CreateNode(topo.NodeInput{ID: "web-vm", Kind: "container", Address: "10.0.0.5"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.CreateLink(topo.LinkInput{From: "web-vm", To: "hv-a", Type: topo.RunsOn}); err != nil {
		t.Fatal(err)
	}
	e.st.EnsureNode("web-vm", "host", "server-status")
	e.apply(webManifest())
	n, _ := e.st.Node("web-vm")
	if n.Kind != "container" || n.Address != "10.0.0.5" || n.Doc != "hosts/web-vm.md" {
		t.Fatalf("node %+v", n)
	}
	if ls := e.runsOn("web-vm"); len(ls) != 1 || ls[0].To != "hv-a" {
		t.Fatalf("links %+v", ls)
	}
	if _, ok := e.st.Node("hyper"); ok {
		t.Fatal("parent created although no link was drawn")
	}
}

func TestManifestWithBadValuesSkipsThem(t *testing.T) {
	e := newMapEnv(t)
	e.st.EnsureNode("web-vm", "host", "server-status")
	e.apply(state.AgentManifest{Kind: "planet", Doc: "/etc/passwd", Tags: []string{"", "x"}})
	n, _ := e.st.Node("web-vm")
	if n.Kind != "host" || n.Doc != "" || len(n.Tags) != 0 {
		t.Fatalf("node %+v", n)
	}
	if err := e.m.ApplyManifest("web-vm", state.AgentManifest{Parent: "Not An ID"}); err == nil {
		t.Fatal("invalid parent accepted")
	}
}
