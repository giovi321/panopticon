package topo

import (
	"errors"
	"math"
	"strings"
	"testing"
)

func TestValidateLink(t *testing.T) {
	nodes := map[string]bool{"orion": true, "wren": true, "pike": true, "home-assistant": true, "ups": true}
	has := func(id string) bool { return nodes[id] }
	existing := []Link{
		{ID: 1, From: "pike", To: "orion", Type: RunsOn, FailurePasses: true},
		{ID: 2, From: "home-assistant", To: "wren", Type: RunsOn, FailurePasses: true},
		{ID: 3, From: "orion", To: "ups", Type: PoweredBy, FailurePasses: true},
	}
	cases := []struct {
		name    string
		l       Link
		wantErr error
		want    string // substring of the message
	}{
		{"ok runs_on", Link{From: "wren", To: "ups", Type: PoweredBy, FailurePasses: true}, nil, ""},
		{"ok feeds", Link{From: "home-assistant", To: "orion", Type: Feeds}, nil, ""},
		{"from missing", Link{To: "ups", Type: RunsOn}, ErrInvalid, "from is required"},
		{"to missing", Link{From: "ups", Type: RunsOn}, ErrInvalid, "to is required"},
		{"bad type", Link{From: "wren", To: "ups", Type: "hosts"}, ErrInvalid, `type "hosts"`},
		{"empty type", Link{From: "wren", To: "ups"}, ErrInvalid, "type"},
		{"self link", Link{From: "ups", To: "ups", Type: RunsOn}, ErrInvalid, "to itself"},
		{"unknown from", Link{From: "nosuch", To: "ups", Type: RunsOn}, ErrInvalid, `from: no node "nosuch"`},
		{"unknown to", Link{From: "ups", To: "nosuch", Type: RunsOn}, ErrInvalid, `to: no node "nosuch"`},
		{"duplicate", Link{From: "pike", To: "orion", Type: RunsOn, FailurePasses: true}, ErrConflict, "exists already (id 1)"},
		{"same pair other type", Link{From: "pike", To: "orion", Type: PoweredBy, FailurePasses: true}, nil, ""},
		{"direct cycle", Link{From: "orion", To: "pike", Type: NetworkVia, FailurePasses: true}, ErrInvalid, "pike -> orion"},
		{"long cycle", Link{From: "ups", To: "pike", Type: RunsOn, FailurePasses: true}, ErrInvalid, "pike -> orion -> ups"},
		{"cycle through non-passing link is allowed", Link{From: "ups", To: "pike", Type: Watches}, nil, ""},
		{"non-passing runs_on closing a loop is allowed", Link{From: "orion", To: "pike", Type: RunsOn, FailurePasses: false}, nil, ""},
		{"note too long", Link{From: "wren", To: "ups", Type: PoweredBy, Note: strings.Repeat("x", 1001)}, ErrInvalid, "note"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := ValidateLink(c.l, has, existing)
			if c.wantErr == nil {
				if err != nil {
					t.Fatalf("unexpected error %v", err)
				}
				return
			}
			if !errors.Is(err, c.wantErr) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %v containing %q", err, c.wantErr, c.want)
			}
		})
	}
}

func TestValidateLinkSkipsItselfOnPatch(t *testing.T) {
	has := func(string) bool { return true }
	links := []Link{{ID: 7, From: "a", To: "b", Type: RunsOn, FailurePasses: true}}
	if _, err := ValidateLink(Link{ID: 7, From: "a", To: "b", Type: RunsOn, FailurePasses: true, Note: "edited"}, has, links); err != nil {
		t.Fatalf("patching a link against itself: %v", err)
	}
	// Reversing the only link is not a loop either: the old direction is gone.
	if _, err := ValidateLink(Link{ID: 7, From: "b", To: "a", Type: RunsOn, FailurePasses: true}, has, links); err != nil {
		t.Fatalf("reversing a link: %v", err)
	}
}

func TestDefaultPasses(t *testing.T) {
	want := map[string]bool{RunsOn: true, PoweredBy: true, NetworkVia: true, Feeds: false, Watches: false}
	for typ, w := range want {
		if DefaultPasses(typ) != w {
			t.Errorf("%s: %v", typ, !w)
		}
	}
}

func TestAncestorsNearestFirst(t *testing.T) {
	links := []Link{
		{From: "svc", To: "vm", Type: RunsOn, FailurePasses: true},
		{From: "vm", To: "hyper", Type: RunsOn, FailurePasses: true},
		{From: "hyper", To: "ups", Type: PoweredBy, FailurePasses: true},
		{From: "svc", To: "watcher", Type: Watches},
	}
	got := Ancestors(links, "svc")
	want := []Ancestor{{"vm", 1}, {"hyper", 2}, {"ups", 3}}
	if len(got) != len(want) {
		t.Fatalf("%v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%v, want %v", got, want)
		}
	}
}

func TestNodeInputValidation(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	cases := []struct {
		name string
		in   NodeInput
		want string // "" means valid
	}{
		{"ok", NodeInput{ID: "ups", Kind: "device", Doc: "ops-notes/UPS monitoring.md", Tags: []string{"power"}, X: f(1), Y: f(2)}, ""},
		{"name defaults to id", NodeInput{ID: "lan", Kind: "network"}, ""},
		{"id missing", NodeInput{Kind: "host"}, "id is required"},
		{"id uppercase", NodeInput{ID: "ORION", Kind: "host"}, `id "ORION"`},
		{"id with space", NodeInput{ID: "a b", Kind: "host"}, "id"},
		{"kind missing", NodeInput{ID: "x"}, "kind is required"},
		{"kind unknown", NodeInput{ID: "x", Kind: "link"}, `kind "link"`},
		{"doc not md", NodeInput{ID: "x", Kind: "host", Doc: "ops-notes/x.txt"}, "doc"},
		{"doc absolute", NodeInput{ID: "x", Kind: "host", Doc: "/etc/x.md"}, "relative"},
		{"doc dotdot", NodeInput{ID: "x", Kind: "host", Doc: "../x.md"}, "'..'"},
		{"tag empty", NodeInput{ID: "x", Kind: "host", Tags: []string{"a", " "}}, "tags[1]"},
		{"tag twice", NodeInput{ID: "x", Kind: "host", Tags: []string{"a", "a"}}, "appears twice"},
		{"x without y", NodeInput{ID: "x", Kind: "host", X: f(1)}, "x and y"},
		{"x infinite", NodeInput{ID: "x", Kind: "host", X: f(math.Inf(1)), Y: f(1)}, "x:"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			n, err := nodeFromInput(c.in)
			if c.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				if n.Name == "" || n.Origin != "manual" {
					t.Fatalf("node %+v", n)
				}
				return
			}
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
		})
	}
}
