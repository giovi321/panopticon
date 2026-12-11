package engine_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
)

func TestSelectorMatches(t *testing.T) {
	cases := []struct {
		name string
		sel  engine.Selector
		id   string
		kind string
		tags []string
		want bool
	}{
		{"empty selector takes any node", engine.Selector{}, "a", "vm", nil, true},
		{"kind in list", engine.Selector{Kinds: []string{"host", "vm"}}, "a", "vm", nil, true},
		{"kind not in list", engine.Selector{Kinds: []string{"host", "vm"}}, "a", "container", nil, false},
		{"single kind list", engine.Selector{Kinds: []string{"host"}}, "a", "host", nil, true},
		{"glob and kind", engine.Selector{Node: "alpha*", Kinds: []string{"vm"}}, "betax", "vm", nil, false},
		{"all tags present", engine.Selector{Tags: []string{"a", "b"}}, "n", "host", []string{"b", "a", "c"}, true},
		{"one tag missing", engine.Selector{Tags: []string{"a", "b"}}, "n", "host", []string{"a"}, false},
		{"tags with no node tags", engine.Selector{Tags: []string{"a"}}, "n", "host", nil, false},
		{"kinds and tags", engine.Selector{Kinds: []string{"vm"}, Tags: []string{"a"}}, "n", "vm", []string{"a"}, true},
		{"kind fails, tags pass", engine.Selector{Kinds: []string{"vm"}, Tags: []string{"a"}}, "n", "host", []string{"a"}, false},
	}
	for _, c := range cases {
		if got := c.sel.Matches(c.id, c.kind, c.tags); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

func TestSelectsUsesKindsAndTags(t *testing.T) {
	r := engine.Rule{Type: engine.TypeThreshold, Selector: engine.Selector{Node: "*", Key: "fs_usage/*", Kinds: []string{"host", "vm"}, Tags: []string{"prod"}}}
	if !r.Selects("a", "vm", []string{"prod"}, "fs_usage/root") {
		t.Fatal("vm with the tag should match")
	}
	if r.Selects("a", "lxc", []string{"prod"}, "fs_usage/root") || r.Selects("a", "vm", nil, "fs_usage/root") || r.Selects("a", "vm", []string{"prod"}, "memory_used") {
		t.Fatal("wrong kind, missing tag or wrong key matched")
	}
}

func TestSelectorJSONForms(t *testing.T) {
	norm := func(js string) engine.Selector {
		t.Helper()
		var r engine.Rule
		if err := json.Unmarshal([]byte(`{"name":"x","type":"availability","selector":`+js+`}`), &r); err != nil {
			t.Fatalf("%s: %v", js, err)
		}
		n, err := r.Normalize()
		if err != nil {
			t.Fatalf("%s: %v", js, err)
		}
		return n.Selector
	}
	if got := norm(`{"kind":"vm"}`).Kinds; !reflect.DeepEqual(got, []string{"vm"}) {
		t.Fatalf("single kind: %v", got)
	}
	if got := norm(`{"kinds":["host","vm","host"],"tags":[" a ","b","a"]}`); !reflect.DeepEqual(got.Kinds, []string{"host", "vm"}) || !reflect.DeepEqual(got.Tags, []string{"a", "b"}) {
		t.Fatalf("lists: %+v", got)
	}
	if got := norm(`{"node":"*"}`).Kinds; !reflect.DeepEqual(got, []string{"host"}) {
		t.Fatalf("availability default: %v", got)
	}
	var bad engine.Rule
	if err := json.Unmarshal([]byte(`{"selector":{"kind":"vm","kinds":["host"]}}`), &bad); err == nil {
		t.Fatal("kind and kinds together should fail")
	}
	if err := json.Unmarshal([]byte(`{"selector":{"bogus":1}}`), &bad); err == nil {
		t.Fatal("unknown selector field should fail")
	}
	r := engine.Rule{Name: "x", Selector: engine.Selector{Key: "k", Kinds: []string{""}}, Raise: "[VALUE] > 1", Clear: "[VALUE] < 1"}
	if _, err := r.Normalize(); err == nil || !strings.HasPrefix(err.Error(), "selector.kinds") {
		t.Fatalf("empty kind: %v", err)
	}
	// A PATCH replaces kinds when it sends kind, and keeps them when it does not.
	cur := engine.Rule{Selector: engine.Selector{Node: "a", Kinds: []string{"host", "vm"}, Tags: []string{"t"}}}
	if err := json.Unmarshal([]byte(`{"selector":{"key":"k"}}`), &cur); err != nil || len(cur.Selector.Kinds) != 2 || cur.Selector.Node != "a" || cur.Selector.Key != "k" {
		t.Fatalf("partial selector: %v %+v", err, cur.Selector)
	}
	if err := json.Unmarshal([]byte(`{"selector":{"kind":"lxc"}}`), &cur); err != nil || !reflect.DeepEqual(cur.Selector.Kinds, []string{"lxc"}) || len(cur.Selector.Tags) != 1 {
		t.Fatalf("kind replaces: %v %+v", err, cur.Selector)
	}
	if err := json.Unmarshal([]byte(`{"selector":{"kind":""}}`), &cur); err != nil || len(cur.Selector.Kinds) != 0 {
		t.Fatalf("empty kind clears: %v %+v", err, cur.Selector)
	}
}

func TestDefaultMachineRuleCoversHostAndVM(t *testing.T) {
	var found bool
	for _, r := range engine.DefaultRules() {
		if r.Name == "Machine unreachable" {
			found = true
			if !reflect.DeepEqual(r.Selector.Kinds, []string{"host", "vm"}) {
				t.Fatalf("kinds %v", r.Selector.Kinds)
			}
		}
	}
	if !found {
		t.Fatal("no Machine unreachable default")
	}
}

// One availability rule over host and vm raises for a vm and a host that go
// down and leaves a container and an untagged vm alone when tags are asked.
func TestAvailabilityRuleOverKindList(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	e.st.EnsureNode("vm1", "vm", "test")
	e.st.EnsureNode("ct1", "container", "test")
	e.st.EnsureNode("orion", "host", "test")
	e.rule(engine.Rule{Name: "Machine unreachable", Type: engine.TypeAvailability,
		Selector: engine.Selector{Node: "*", Kinds: []string{"host", "vm"}}, RaiseFor: "2m", ClearFor: "1m"})
	for _, id := range []string{"orion", "vm1", "ct1"} {
		e.st.SetAvailability(id, "test", true)
	}
	e.eng.Evaluate()
	for _, id := range []string{"orion", "vm1", "ct1"} {
		e.st.SetAvailability(id, "test", false)
	}
	for i := 0; i < 5; i++ {
		e.now = e.now.Add(time.Minute)
		e.eng.Evaluate()
	}
	got := map[string]bool{}
	for _, p := range e.issues(false) {
		got[p.Node] = true
	}
	if !got["orion"] || !got["vm1"] || got["ct1"] {
		t.Fatalf("issues on %v", got)
	}
}

func TestTagSelectorNeedsAllTags(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	e.st.EnsureNode("a", "vm", "test")
	e.st.EnsureNode("b", "vm", "test")
	for id, tags := range map[string][]string{"a": {"prod", "db"}, "b": {"prod"}} {
		n, _ := e.st.Node(id)
		n.Tags = tags
		e.st.PutNode(n)
	}
	e.rule(engine.Rule{Name: "tagged", Type: engine.TypeAvailability,
		Selector: engine.Selector{Node: "*", Kinds: []string{"vm"}, Tags: []string{"prod", "db"}}, RaiseFor: "1m", ClearFor: "1m"})
	for _, id := range []string{"a", "b"} {
		e.st.SetAvailability(id, "test", false)
	}
	for i := 0; i < 4; i++ {
		e.now = e.now.Add(time.Minute)
		e.eng.Evaluate()
	}
	ps := e.issues(false)
	if len(ps) != 1 || ps[0].Node != "a" {
		t.Fatalf("issues %+v", ps)
	}
}
