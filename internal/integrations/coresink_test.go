package integrations

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

var sinkT0 = time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)

// sinkRig is a manager with a state and a sink of instance "webhook1" that
// has one object, "bound", active on node gc01servicessrvr.
func sinkRig(t *testing.T) (*coreSink, *state.State) {
	t.Helper()
	st := state.New(func() time.Time { return sinkT0 }, time.Minute)
	m := New(Options{State: st, Clock: NewFakeClock(sinkT0)})
	st.EnsureNode("gc01servicessrvr", "host", "test")
	s := &coreSink{m: m, id: "webhook1", source: state.SourceIntegrationPrefix + "webhook1", prefix: "webhook/",
		bind: map[string]*Binding{"bound": {Ext: "bound", State: BindActive, NodeID: "gc01servicessrvr"}},
		meta: map[string]state.Meta{}}
	return s, st
}

func findItem(st *state.State, node, key string) (state.Item, bool) {
	for _, it := range st.Items(node) {
		if it.Key == key {
			return it, true
		}
	}
	return state.Item{}, false
}

func TestItemOfUnboundObjectIsDropped(t *testing.T) {
	s, st := sinkRig(t)
	s.Item(ExtValue{Node: "ghost", Key: "x/failing", Raw: "true"})
	if items := st.Items(""); len(items) != 0 {
		t.Fatalf("items: %+v", items)
	}
}

func TestFallbackSinkPutsUnboundItemOnInstanceNode(t *testing.T) {
	s, st := sinkRig(t)
	fb := s.WithFallback(InstanceNode("plaud"))
	fb.Item(ExtValue{Node: "ghost", Key: "x/failing", Raw: "true", Attributes: []byte(`{"message":"boom"}`)})
	it, ok := findItem(st, "integration.plaud", "webhook/x/failing")
	if !ok {
		t.Fatalf("no item on the fallback node: %+v", st.Items(""))
	}
	if it.Value != "true" || string(it.Attributes) != `{"message":"boom"}` {
		t.Fatalf("item: %+v", it)
	}
	if _, ok := st.Node("integration.plaud"); !ok {
		t.Fatal("fallback node not created")
	}
	// the original sink still drops it
	s.Item(ExtValue{Node: "ghost", Key: "y/failing", Raw: "true"})
	if _, ok := findItem(st, "", "webhook/y/failing"); ok {
		t.Fatal("original sink kept an unbound item")
	}
}

func TestFallbackNodeNamedLikeFailingFlag(t *testing.T) {
	s, st := sinkRig(t)
	s.name = "Plaud sync"
	s.WithFallback(InstanceNode("plaud")).Item(ExtValue{Node: "ghost", Key: "x/failing", Raw: "true"})
	if n, _ := st.Node("integration.plaud"); n.Name != "Integration Plaud sync" {
		t.Fatalf("name: %q", n.Name)
	}
	s.name = ""
	s.WithFallback(InstanceNode("plaud")).Item(ExtValue{Node: "ghost", Key: "x/failing", Raw: "true"})
	if n, _ := st.Node("integration.plaud"); n.Name != "Integration webhook1" {
		t.Fatalf("name without display name: %q", n.Name)
	}
}

func TestFallbackInvalidKeyCreatesNoNode(t *testing.T) {
	s, st := sinkRig(t)
	s.WithFallback(InstanceNode("plaud")).Item(ExtValue{Node: "ghost", Key: "", Raw: "true"})
	if _, ok := st.Node("integration.plaud"); ok {
		t.Fatal("node created for an invalid key")
	}
}

// A subscriber woken by the first value of an item must already find its
// attributes (the engine reads them for raise text).
func TestAttributesAreInPlaceWhenValueFirstAppears(t *testing.T) {
	s, st := sinkRig(t)
	ch, cancel := st.Subscribe()
	defer cancel()
	var mu sync.Mutex
	bad := ""
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		check := func() {
			for _, it := range st.Items("gc01servicessrvr") {
				if it.Value != "" && len(it.Attributes) == 0 {
					mu.Lock()
					bad = it.Key
					mu.Unlock()
				}
			}
		}
		for {
			select {
			case <-ch:
				check()
			case <-stop:
				check()
				return
			}
		}
	}()
	for i := 0; i < 300; i++ {
		s.Item(ExtValue{Node: "bound", Key: fmt.Sprintf("x%d/failing", i), Raw: "true", Attributes: []byte(`{"message":"boom"}`)})
	}
	close(stop)
	<-done
	mu.Lock()
	defer mu.Unlock()
	if bad != "" {
		t.Fatalf("item %s had a value before its attributes", bad)
	}
	if it, ok := findItem(st, "gc01servicessrvr", "webhook/x0/failing"); !ok || string(it.Attributes) != `{"message":"boom"}` {
		t.Fatalf("item: %+v", it)
	}
}

// Checked at every change, in the goroutine that makes it: no item may
// carry a value without its attributes at any notify, the one Observe
// sends for the first value included.
func TestAttributesPrecedeFirstValueAtEveryNotify(t *testing.T) {
	s, st := sinkRig(t)
	var bad []string
	notifies := 0
	st.SetNotifyHookForTest(func() {
		notifies++
		for _, it := range st.Items("gc01servicessrvr") {
			if it.Value != "" && len(it.Attributes) == 0 {
				bad = append(bad, it.Key)
			}
		}
	})
	defer st.SetNotifyHookForTest(nil)
	s.Item(ExtValue{Node: "bound", Key: "x/failing", Raw: "true", Attributes: []byte(`{"message":"boom"}`)})
	s.Item(ExtValue{Node: "bound", Key: "m/failing", Name: "Failing", Kind: "bool", Raw: "true", Attributes: []byte(`{"message":"boom"}`)})
	if notifies == 0 {
		t.Fatal("hook never called")
	}
	if len(bad) != 0 {
		t.Fatalf("value without attributes at a notify: %v", bad)
	}
}

// Deterministic guards for the order of item, attributes and value.
func TestAttributesLandWithoutMetaAndWithUnknownValue(t *testing.T) {
	s, st := sinkRig(t)
	attrs := `{"message":"boom"}`
	s.Item(ExtValue{Node: "bound", Key: "u/failing", Unknown: true, Attributes: []byte(attrs)})
	it, ok := findItem(st, "gc01servicessrvr", "webhook/u/failing")
	if !ok || string(it.Attributes) != attrs || it.Value != "" {
		t.Fatalf("unknown value: ok=%v item=%+v", ok, it)
	}
	s.Item(ExtValue{Node: "bound", Key: "n/failing", Raw: "true", Attributes: []byte(attrs)})
	if it, ok := findItem(st, "gc01servicessrvr", "webhook/n/failing"); !ok || string(it.Attributes) != attrs {
		t.Fatalf("no meta: ok=%v item=%+v", ok, it)
	}
}

func TestAttributesLandAfterItemIsForgotten(t *testing.T) {
	s, st := sinkRig(t)
	attrs := `{"message":"boom"}`
	s.Item(ExtValue{Node: "bound", Key: "x/failing", Raw: "true", Attributes: []byte(attrs)})
	st.ForgetItem("gc01servicessrvr", "webhook/x/failing")
	s.Item(ExtValue{Node: "bound", Key: "x/failing", Unknown: true, Attributes: []byte(attrs)})
	if it, ok := findItem(st, "gc01servicessrvr", "webhook/x/failing"); !ok || string(it.Attributes) != attrs {
		t.Fatalf("after forget: ok=%v item=%+v", ok, it)
	}
}

func TestAttributesDoNotClearStoredUnit(t *testing.T) {
	s, st := sinkRig(t)
	st.SetItemMeta("gc01servicessrvr", "webhook/x/failing", s.source, state.Meta{Unit: "s", Kind: state.KindNumber})
	s.Item(ExtValue{Node: "bound", Key: "x/failing", Raw: "1", Attributes: []byte(`{"message":"m"}`)})
	if it, _ := findItem(st, "gc01servicessrvr", "webhook/x/failing"); it.Unit != "s" || it.Kind != state.KindNumber {
		t.Fatalf("meta lost: %+v", it)
	}
}

func TestFallbackSinkUsesBoundNodeWhenBound(t *testing.T) {
	s, st := sinkRig(t)
	s.WithFallback(InstanceNode("plaud")).Item(ExtValue{Node: "bound", Key: "x/failing", Raw: "true"})
	if _, ok := findItem(st, "gc01servicessrvr", "webhook/x/failing"); !ok {
		t.Fatalf("item not on the bound node: %+v", st.Items(""))
	}
	if _, ok := findItem(st, "integration.plaud", "webhook/x/failing"); ok {
		t.Fatal("item also on the fallback node")
	}
}
