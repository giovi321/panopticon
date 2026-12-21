package mcpwrite_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/mcpwrite"
	"github.com/giovi321/panopticon/internal/ruleops"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/triage"
)

// triageRig is a write toolset the tests call directly under a chosen actor.
func triageRig(t *testing.T) (*rig, *mcpwrite.Toolset) {
	r := newRig(t, true)
	ts := &mcpwrite.Toolset{Rules: &ruleops.Ops{Engine: r.eng, Now: r.clock}, Engine: r.eng, Audit: r.db, Now: r.clock}
	return r, ts
}

func runAs(t *testing.T, ts *mcpwrite.Toolset, who, tool, args string) error {
	t.Helper()
	tl, ok := ts.Find(tool)
	if !ok {
		t.Fatalf("no tool %s", tool)
	}
	_, err := tl.Run(actor.With(context.Background(), who), json.RawMessage(args))
	return err
}

func firstRule(t *testing.T, r *rig) engine.Rule {
	rs, err := r.eng.Rules()
	if err != nil || len(rs) == 0 {
		t.Fatalf("rules %v %v", rs, err)
	}
	return rs[0]
}

// TestTriageCannotMuteDisableOrDeleteARule: update_rule with a mute or a
// disable, set_rule_enabled false and delete_rule refuse the triage actor and
// change nothing; another actor still succeeds.
func TestTriageCannotMuteDisableOrDeleteARule(t *testing.T) {
	r, ts := triageRig(t)
	rule := firstRule(t, r)
	id := itoa(rule.ID)
	until := r.now.Add(72 * time.Hour).Format(time.RFC3339)

	cases := []struct{ tool, args, want string }{
		{"update_rule", `{"id":` + id + `,"patch":{"mutedUntil":"` + until + `"}}`, "triage does not mute rules"},
		{"update_rule", `{"id":` + id + `,"patch":{"enabled":false}}`, "triage does not disable rules"},
		{"set_rule_enabled", `{"id":` + id + `,"enabled":false}`, "triage does not disable rules"},
		{"delete_rule", `{"id":` + id + `}`, "triage does not delete rules"},
	}
	cases = append(cases,
		struct{ tool, args, want string }{"update_rule", `{"id":` + id + `,"patch":{"routes":{"raised":[],"worse":[],"reminder":[]}}}`, "triage does not change rule routing"},
		struct{ tool, args, want string }{"update_rule", `{"id":` + id + `,"patch":{"digest":"daily 08:00"}}`, "triage does not change rule routing"},
		struct{ tool, args, want string }{"update_rule", `{"id":` + id + `,"patch":{"gate":"never"}}`, "triage does not change the rule's gate mode"},
	)
	if err := runAs(t, ts, triage.ActorName, "create_rule", `{"rule":{"name":"quiet","selector":{"key":"x/*"},"raise":"[VALUE] > 1","clear":"[VALUE] < 1","gate":"never"}}`); err == nil ||
		!strings.Contains(err.Error(), "triage does not set the rule's gate mode") {
		t.Errorf("create_rule gate never as triage: %v", err)
	}
	if err := runAs(t, ts, "ops-laptop", "create_rule", `{"rule":{"name":"quiet","selector":{"key":"x/*"},"raise":"[VALUE] > 1","clear":"[VALUE] < 1","gate":"never"}}`); err != nil {
		t.Errorf("create_rule gate never as a person: %v", err)
	}
	// The actor name is compared ignoring case.
	if err := runAs(t, ts, "Triage", "delete_rule", `{"id":`+id+`}`); err == nil || !strings.Contains(err.Error(), "triage does not delete rules") {
		t.Errorf("Triage delete_rule: %v", err)
	}
	for _, c := range cases {
		err := runAs(t, ts, triage.ActorName, c.tool, c.args)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s as triage: err %v, want %q", c.tool, err, c.want)
		}
	}
	after := firstRule(t, r)
	if after.MutedUntil != nil || !after.Enabled {
		t.Fatalf("rule changed: %+v", after)
	}

	// Triage keeps the rest of update_rule, and may re-enable and unmute.
	if err := runAs(t, ts, triage.ActorName, "update_rule", `{"id":`+id+`,"patch":{"raiseFor":"7m"}}`); err != nil {
		t.Errorf("triage plain update_rule: %v", err)
	}

	// Another actor still mutes, disables, re-enables and deletes.
	if err := runAs(t, ts, "ops-laptop", "update_rule", `{"id":`+id+`,"patch":{"mutedUntil":"`+until+`"}}`); err != nil {
		t.Fatal(err)
	}
	if firstRule(t, r).MutedUntil == nil {
		t.Fatal("non-triage mute did not apply")
	}
	if err := runAs(t, ts, "ops-laptop", "set_rule_enabled", `{"id":`+id+`,"enabled":false}`); err != nil {
		t.Fatal(err)
	}
	if err := runAs(t, ts, triage.ActorName, "set_rule_enabled", `{"id":`+id+`,"enabled":true}`); err != nil {
		t.Errorf("triage enabling a rule: %v", err)
	}
	if err := runAs(t, ts, triage.ActorName, "update_rule", `{"id":`+id+`,"patch":{"mutedUntil":null}}`); err != nil {
		t.Errorf("triage unmute via update_rule: %v", err)
	}
	if err := runAs(t, ts, "ops-laptop", "delete_rule", `{"id":`+id+`}`); err != nil {
		t.Fatal(err)
	}
}

// TestTriageSnoozeIsCapped: a snooze longer than the triage cap fails and
// leaves the issue open; a snooze within the cap, and any length for another
// actor, succeeds.
func TestTriageSnoozeIsCapped(t *testing.T) {
	r, ts := triageRig(t)
	r.st.SetItemMeta("orion", "fs_usage/root", "t", state.Meta{Name: "disk /", Unit: "%", Kind: state.KindNumber})
	for i := 0; i <= 20; i++ {
		r.st.Observe(state.Observation{Node: "orion", Key: "fs_usage/root", Source: "t", Raw: "92", At: r.now})
		r.eng.Evaluate()
		r.advance(time.Minute)
	}
	ps, _ := r.eng.Issues(false)
	if len(ps) == 0 {
		t.Fatal("no issue raised")
	}
	ref := `"issue":"` + engine.LocalRef(ps[0].ID) + `"`
	state0 := ps[0].State
	far := r.now.Add(5 * 365 * 24 * time.Hour).Format(time.RFC3339)

	for _, args := range []string{`{` + ref + `,"until":"` + far + `"}`, `{` + ref + `,"for":"31d"}`, `{` + ref + `,"for":"9999d"}`} {
		err := runAs(t, ts, triage.ActorName, "snooze_issue", args)
		if err == nil || !strings.Contains(err.Error(), "triage does not snooze") {
			t.Errorf("%s: err %v", args, err)
		}
	}
	if cur, _ := r.eng.Issues(false); cur[0].State != state0 {
		t.Fatalf("state changed to %s", cur[0].State)
	}
	if err := runAs(t, ts, triage.ActorName, "snooze_issue", `{`+ref+`,"for":"30d"}`); err != nil {
		t.Fatalf("snooze at the cap: %v", err)
	}
	if err := runAs(t, ts, triage.ActorName, "unsnooze_issue", `{`+ref+`}`); err != nil {
		t.Fatal(err)
	}
	if err := runAs(t, ts, "ops-laptop", "snooze_issue", `{`+ref+`,"until":"`+far+`"}`); err != nil {
		t.Fatalf("non-triage long snooze: %v", err)
	}
}
