package topo_test

import (
	"testing"

	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/topo"
)

func TestDockerParent(t *testing.T) {
	e := newMapEnv(t)
	for _, id := range []string{"h", "h.web", "h.stack.a", "h.stack.b"} {
		e.st.EnsureNode(id, "container", "docker")
	}
	docker := func(from string) []topo.Link {
		var out []topo.Link
		for _, l := range e.m.Links() {
			if l.From == from && l.Origin == topo.OriginDocker {
				out = append(out, l)
			}
		}
		return out
	}
	if ch, err := e.m.DockerParent("h.web", topo.MemberOf, "h.stack.a"); err != nil || !ch {
		t.Fatalf("draw: %v %v", ch, err)
	}
	if ch, _ := e.m.DockerParent("h.web", topo.MemberOf, "h.stack.a"); ch {
		t.Fatalf("drawn twice")
	}
	ls := docker("h.web")
	if len(ls) != 1 || !ls[0].FailurePasses || ls[0].To != "h.stack.a" {
		t.Fatalf("links %+v", ls)
	}
	// Moved to another project: the old link goes.
	if _, err := e.m.DockerParent("h.web", topo.MemberOf, "h.stack.b"); err != nil {
		t.Fatal(err)
	}
	if ls := docker("h.web"); len(ls) != 1 || ls[0].To != "h.stack.b" {
		t.Fatalf("after move %+v", ls)
	}
	// Deleted on the map: not drawn again.
	if err := e.m.DeleteLink(docker("h.web")[0].ID); err != nil {
		t.Fatal(err)
	}
	if ch, _ := e.m.DockerParent("h.web", topo.MemberOf, "h.stack.b"); ch || len(docker("h.web")) != 0 {
		t.Fatalf("deleted link drawn again")
	}
	// A hand-made link counts as a manual edit.
	if e.m.HasManualLink("h.web") {
		t.Fatalf("no manual link yet")
	}
	if _, err := e.m.CreateLink(topo.LinkInput{From: "h.web", To: "h", Type: topo.Feeds}); err != nil {
		t.Fatal(err)
	}
	if !e.m.HasManualLink("h.web") {
		t.Fatalf("manual link not seen")
	}
	_ = state.OriginManual
}
