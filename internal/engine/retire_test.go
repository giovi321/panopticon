package engine_test

import (
	"errors"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
)

func TestRetireItemsResolvesTheComponentsIssuesWithANote(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	e.rule(engine.Rule{Name: "temp", Selector: engine.Selector{Key: "disk-*/disk_temperature"},
		Raise: "[VALUE] > 50", RaiseFor: "0s", Clear: "[VALUE] < 45", ClearFor: "0s", Severity: engine.SevWarning})
	e.feed("orion", "disk-ser0001/disk_temperature", "60")
	e.feed("orion", "disk-ser0002/disk_temperature", "61")
	e.eng.Evaluate()
	if n := len(e.issues(false)); n != 2 {
		t.Fatalf("open issues %d", n)
	}
	var gone, kept int64
	for _, p := range e.issues(false) {
		if p.ItemKey == "disk-ser0001/disk_temperature" {
			gone = p.ID
		} else {
			kept = p.ID
		}
	}
	forgot := false
	ids, err := e.eng.RetireItems("orion", "disk-ser0001/", "alex", "Disk removed by alex; replaced by SER0003", func() {
		forgot = true
		e.st.ForgetItem("orion", "disk-ser0001/disk_temperature")
	})
	if err != nil || len(ids) != 1 || ids[0] != gone || !forgot {
		t.Fatalf("retire: %v %v forgot %v", ids, err, forgot)
	}
	p, _ := e.eng.Issue(gone)
	if p.State != engine.StateResolved || kinds(p) != "raised,comment,recovered" {
		t.Fatalf("issue %s %s", p.State, kinds(p))
	}
	if p.Events[1].Text != "Disk removed by alex; replaced by SER0003" || p.Events[1].Who != "alex" || p.Events[2].Text != "Recovered: disk removed" {
		t.Fatalf("events %+v", p.Events)
	}
	if q, _ := e.eng.Issue(kept); q.State != engine.StateOpen {
		t.Fatalf("other disk's issue %s", q.State)
	}
	e.now = e.now.Add(time.Minute)
	e.eng.Evaluate()
	if n := len(e.issues(false)); n != 1 {
		t.Fatalf("open issues after evaluate %d", n)
	}
}

func TestRetireItemsResolvesSnoozedIssues(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	e.rule(engine.Rule{Name: "verdict", Selector: engine.Selector{Key: "disk-*/smart_verdict"},
		Raise: "[VALUE] >= 2", RaiseFor: "0s", Clear: "[VALUE] < 2", ClearFor: "0s", Severity: engine.SevWarning})
	e.st.Observe(state.Observation{Node: "orion", Key: "disk-ser0001/smart_verdict", Source: "smartreview", Raw: "3", At: e.now})
	e.eng.Evaluate()
	id := e.issues(false)[0].ID
	if _, err := e.eng.Decide(id, "snooze", e.now.Add(time.Hour), "alex"); err != nil {
		t.Fatal(err)
	}
	ids, err := e.eng.RetireItems("orion", "disk-ser0001/", "alex", "Disk removed by alex", nil)
	if err != nil || len(ids) != 1 {
		t.Fatalf("%v %v", ids, err)
	}
	if p, _ := e.eng.Issue(id); p.State != engine.StateResolved {
		t.Fatalf("state %s", p.State)
	}
}

func TestRetireItemsNeedsANodeAndPrefix(t *testing.T) {
	e := newEnv(t)
	if _, err := e.eng.RetireItems("", "disk-a/", "x", "n", nil); !errors.Is(err, engine.ErrInvalid) {
		t.Fatalf("%v", err)
	}
	if _, err := e.eng.RetireItems("orion", "", "x", "n", nil); !errors.Is(err, engine.ErrInvalid) {
		t.Fatalf("%v", err)
	}
	ids, err := e.eng.RetireItems("orion", "disk-none/", "x", "n", nil)
	if err != nil || len(ids) != 0 {
		t.Fatalf("%v %v", ids, err)
	}
}

func TestDiskIssueTitleNamesTheSerialFirst(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	e.rule(engine.Rule{Name: "temp", Selector: engine.Selector{Key: "disk-*/disk_temperature"},
		Raise: "[VALUE] > 50", RaiseFor: "0s", Clear: "[VALUE] < 45", ClearFor: "0s", Severity: engine.SevWarning})
	e.st.SetItemMeta("orion", "disk-ser0001/disk_temperature", "test", state.Meta{Name: "orion Disk sda Temperature", Kind: state.KindNumber})
	e.feed("orion", "disk-ser0001/disk_serial", "SER0001")
	e.feed("orion", "disk-ser0001/disk_temperature", "60")
	// A disk without a serial keeps its old title.
	e.st.SetItemMeta("orion", "disk-nbdx/disk_temperature", "test", state.Meta{Name: "orion Disk sdb Temperature", Kind: state.KindNumber})
	e.feed("orion", "disk-nbdx/disk_temperature", "61")
	e.eng.Evaluate()
	got := map[string]string{}
	for _, p := range e.issues(false) {
		got[p.ItemKey] = p.Title
	}
	if got["disk-ser0001/disk_temperature"] != "orion Disk SER0001 (sda) Temperature at 60" {
		t.Errorf("title %q", got["disk-ser0001/disk_temperature"])
	}
	if got["disk-nbdx/disk_temperature"] != "orion Disk sdb Temperature at 61" {
		t.Errorf("title %q", got["disk-nbdx/disk_temperature"])
	}
}

func TestResolveItemsReason(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	e.rule(engine.Rule{Name: "down", Selector: engine.Selector{Key: "probe/*/up"},
		Raise: "[VALUE] < 1", RaiseFor: "0s", Clear: "[VALUE] >= 1", ClearFor: "0s", Severity: engine.SevWarning})
	e.feed("orion", "probe/web/up", "0")
	e.eng.Evaluate()
	id := e.issues(false)[0].ID
	ids, err := e.eng.ResolveItems("orion", "probe/web/", "alex", "Check paused by alex", "check paused", func() {
		e.st.ForgetItem("orion", "probe/web/up")
	})
	if err != nil || len(ids) != 1 || ids[0] != id {
		t.Fatalf("resolve: %v %v", ids, err)
	}
	p, _ := e.eng.Issue(id)
	if p.State != engine.StateResolved || kinds(p) != "raised,comment,recovered" || p.Events[2].Text != "Recovered: check paused" {
		t.Fatalf("issue %s %+v", p.State, p.Events)
	}
}
