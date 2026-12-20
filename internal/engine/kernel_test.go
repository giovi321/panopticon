package engine_test

import (
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
)

func TestKernelRulesShape(t *testing.T) {
	rs := engine.KernelRules()
	if len(rs) != 3 {
		t.Fatalf("%d rules", len(rs))
	}
	want := []struct {
		name, key, raise, raiseFor, clear, clearFor string
		sev                                         string
	}{
		{"Disk link errors", "*/ata_link_errors_recent", "[VALUE] > 0", "0s", "[VALUE] == 0", "5m", engine.SevWarning},
		{"Disk dropped by kernel", "*/ata_disabled_recent", "[VALUE] > 0", "0s", "[VALUE] == 0", "5m", engine.SevCritical},
		{"Kernel log unreadable", "kernel_log/readable", "[VALUE] == false", "15m", "[VALUE] == true", "0s", engine.SevWarning},
	}
	for i, w := range want {
		r := rs[i]
		if r.Name != w.name || r.Type != engine.TypeThreshold || r.Selector.Node != "*" || r.Selector.Key != w.key ||
			len(r.Selector.Kinds) != 0 || r.Raise != w.raise || r.RaiseFor != w.raiseFor || r.Clear != w.clear ||
			r.ClearFor != w.clearFor || r.Severity != w.sev || !r.Enabled || len(r.Routes) != 0 {
			t.Errorf("rule %d: %+v", i, r)
		}
		if _, err := r.Normalize(); err != nil {
			t.Errorf("rule %q: %v", w.name, err)
		}
	}
	if engine.KernelRulesKey != "rules_seeded_kernel" {
		t.Fatalf("key %q", engine.KernelRulesKey)
	}
}

func TestDiskLinkErrorsRaisesOnUnmappedPort(t *testing.T) {
	e := newEnv(t)
	e.feed("orion", "ata-ata99/ata_link_errors_recent", "1")
	e.eng.Evaluate()
	ps := e.issues(false)
	if len(ps) != 1 || ps[0].Severity != engine.SevWarning || ps[0].ItemKey != "ata-ata99/ata_link_errors_recent" {
		t.Fatalf("issues %+v", ps)
	}
}

func TestDiskLinkErrorsClearsAfter5m(t *testing.T) {
	e := newEnv(t)
	key := "disk-ser1/ata_link_errors_recent"
	e.feed("orion", key, "1")
	e.eng.Evaluate()
	if len(e.issues(false)) != 1 {
		t.Fatal("no issue")
	}
	zeros := func(d time.Duration) {
		for end := e.now.Add(d); e.now.Before(end); {
			e.now = e.now.Add(time.Minute)
			e.feed("orion", key, "0")
			e.eng.Evaluate()
		}
	}
	e.now = e.now.Add(time.Minute)
	e.feed("orion", key, "0")
	e.eng.Evaluate() // the zero starts here
	zeros(4 * time.Minute)
	if len(e.issues(false)) != 1 {
		t.Fatal("resolved before 5m of zero")
	}
	zeros(time.Minute)
	if got := e.issues(false); len(got) != 0 {
		t.Fatalf("still open after 5m: %+v", got)
	}
}

func TestKernelLogUnreadableAfter15m(t *testing.T) {
	e := newEnv(t)
	key := "kernel_log/readable"
	e.st.SetItemMeta("orion", key, "test", state.Meta{Name: "Kernel log readable", Kind: state.KindBool})
	e.feed("orion", key, "OFF")
	e.eng.Evaluate()
	for i := 0; i < 14; i++ {
		e.now = e.now.Add(time.Minute)
		e.feed("orion", key, "OFF")
		e.eng.Evaluate()
	}
	if got := e.issues(false); len(got) != 0 {
		t.Fatalf("raised at 14m: %+v", got)
	}
	e.now = e.now.Add(time.Minute)
	e.feed("orion", key, "OFF")
	e.eng.Evaluate()
	got := e.issues(false)
	if len(got) != 1 || got[0].Severity != engine.SevWarning {
		t.Fatalf("at 15m: %+v", got)
	}
}

const ataTitle = "Disk sde: +1 exception, +1 link reset in 1h (ata5, this boot: exc 1, rst 1, dead 0)"

func TestATAIssueTitle(t *testing.T) {
	for _, tc := range []struct {
		leaf string
		sev  string
	}{{"ata_link_errors_recent", engine.SevWarning}, {"ata_disabled_recent", engine.SevCritical}} {
		e := newEnv(t)
		e.st.EnsureNode("host1", "host", "test")
		e.st.SetNodeInfo("host1", "host1", "", "test")
		key := "disk-ser0007/" + tc.leaf
		e.st.Observe(state.Observation{Node: "host1", Key: key, Source: "server-status", Raw: "2", Kind: state.KindNumber, At: e.now})
		e.st.SetItemAttributes("host1", key, "server-status", []byte(`{"title":"`+ataTitle+`"}`))
		e.eng.Evaluate()
		ps := e.issues(false)
		if len(ps) != 1 || ps[0].Severity != tc.sev || ps[0].Title != "host1 "+ataTitle {
			t.Fatalf("%s: issues %+v", tc.leaf, ps)
		}
	}
}

func TestATAItemsWithoutTitleFallBack(t *testing.T) {
	e := newEnv(t)
	e.st.EnsureNode("host1", "host", "test")
	e.st.SetNodeInfo("host1", "host1", "", "test")
	e.st.Observe(state.Observation{Node: "host1", Key: "disk-x/ata_link_errors_recent", Source: "server-status", Raw: "2", Kind: state.KindNumber, At: e.now})
	e.eng.Evaluate()
	ps := e.issues(false)
	if len(ps) != 1 || ps[0].Title == "" || strings.Contains(ps[0].Title, "Disk sde") {
		t.Fatalf("issues %+v", ps)
	}
}
