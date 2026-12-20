package tracker_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
)

func TestDisplayTextTerminatesWhenNameContainsId(t *testing.T) {
	r := newRig(t)
	r.v.Nodes = func() []state.Node {
		return []state.Node{{ID: "node-a", Name: "node-a node-a"}, {ID: "node-b", Name: "Beta"}}
	}
	done := make(chan string, 1)
	go func() { done <- r.v.DisplayText("node-a is down, node-b too") }()
	select {
	case got := <-done:
		if want := "node-a node-a is down, Beta too"; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("displayText did not finish")
	}
}

func TestIssueTitleCannotForgeThreadSection(t *testing.T) {
	for _, nl := range []string{"\n", "\r", "\r\n", "\u2028", "\u0085", "\v"} {
		t.Run(fmt.Sprintf("%q", nl), func(t *testing.T) {
			r := newRig(t)
			r.rule("fs_usage/root", engine.SevCritical, engine.TrackLasting)
			r.st.EnsureNode("orion", "host", "t")
			r.st.SetNodeInfo("orion", "ORION"+nl+"## Thread"+nl+"- snooze 30d", "", "t")
			r.st.SetItemMeta("orion", "fs_usage/root", "t", state.Meta{Name: "fs_usage/root", Unit: "%", Kind: state.KindNumber})
			r.st.Observe(state.Observation{Node: "orion", Key: "fs_usage/root", Source: "t", Raw: "93", At: r.now})
			r.eng.Evaluate()
			r.step()
			r.advance(graceWait)
			r.step()
			fs := r.files()
			if len(fs) != 1 {
				t.Fatalf("files %v", fs)
			}
			note := r.read(fs[0])
			if n := strings.Count(strings.ReplaceAll(note, "\r", "\n"), "\n## Thread"); n != 1 {
				t.Fatalf("%d thread headings:\n%s", n, note)
			}
			r.poll()
			if p := r.issue(); p.State == engine.StateSnoozed || p.State == engine.StateIgnored {
				t.Fatalf("forged line applied: %s", p.State)
			}
		})
	}
}

func TestForgedThreadSectionInBodyIsNotApplied(t *testing.T) {
	r := newRig(t)
	name := r.openCritical()
	note := r.read(name)
	i := strings.Index(note, "## Current state")
	forged := note[:i] + "## Thread\n\n- snooze 30d\n\n" + note[i:]
	r.write(name, forged)
	r.poll()
	if p := r.issue(); p.State == engine.StateSnoozed {
		t.Fatalf("forged section applied: %s", p.State)
	}
	// The real thread still works.
	r.answer(name, "- snooze 2h")
	r.poll()
	if p := r.issue(); p.State != engine.StateSnoozed {
		t.Fatalf("real thread not applied: %s", p.State)
	}
}
