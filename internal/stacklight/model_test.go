package stacklight

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
)

func states(t Tower) string {
	var b strings.Builder
	for _, l := range t.Lamps {
		b.WriteString(l.Colour[:1] + ":" + l.State + " ")
	}
	return strings.TrimSpace(b.String())
}

func TestDefaultValidates(t *testing.T) {
	if err := Default().Validate(); err != nil {
		t.Fatal(err)
	}
	d := Default()
	if d.GreenOnHealthy || !d.AckOnOpen || !d.AckOnDecision || d.Mode != ModeAll || d.Blue != SignalDecision || d.White != SignalMaintenance {
		t.Fatalf("defaults differ from the owner's choice: %+v", d)
	}
}

func TestValidateNamesTheField(t *testing.T) {
	cases := map[string]func(*Settings){
		"lamps":        func(s *Settings) { s.Lamps = 6 },
		"blue":         func(s *Settings) { s.Blue = "party" },
		"white:":       func(s *Settings) { s.White = SignalDecision },
		"mode":         func(s *Settings) { s.Mode = "some" },
		"blink.yellow": func(s *Settings) { s.Blink.Yellow = "always" },
		"rateHz":       func(s *Settings) { s.RateHz = 4 },
	}
	for field, change := range cases {
		s := Default()
		change(&s)
		err := s.Validate()
		if err == nil || !strings.HasPrefix(err.Error(), field) {
			t.Errorf("%s: got %v", field, err)
		}
	}
	s := Default()
	s.Blue, s.White = SignalNone, SignalNone
	if err := s.Validate(); err != nil {
		t.Errorf("both none must be allowed: %v", err)
	}
}

func TestParseKeepsDefaultsAndRejectsUnknown(t *testing.T) {
	s, err := Parse([]byte(`{"lamps":3}`))
	if err != nil || s.Lamps != 3 || s.Blue != SignalDecision || s.RateHz != 1 {
		t.Fatalf("got %+v, %v", s, err)
	}
	if _, err := Parse([]byte(`{"lamp":3}`)); err == nil {
		t.Fatal("an unknown field must be refused")
	}
}

func TestIssueTowers(t *testing.T) {
	s := Default()
	cases := []struct {
		name string
		p    IssueFacts
		want string
	}{
		{"new critical blinks red", IssueFacts{Severity: "critical", State: "open", Unseen: true}, "r:blink y:off g:off b:off w:off"},
		{"seen critical is steady", IssueFacts{Severity: "critical", State: "open"}, "r:on y:off g:off b:off w:off"},
		{"answered warning: yellow steady, blue blinks", IssueFacts{Severity: "warning", State: "open", DecisionWaiting: true, AnswerUnseen: true}, "r:off y:on g:off b:blink w:off"},
		{"answer seen, decision still waits", IssueFacts{Severity: "warning", State: "open", DecisionWaiting: true}, "r:off y:on g:off b:on w:off"},
		{"maintenance: steady and white", IssueFacts{Severity: "warning", State: "open", Unseen: true, Maintenance: true}, "r:off y:on g:off b:off w:on"},
		{"snoozed does not blink", IssueFacts{Severity: "critical", State: "snoozed", Unseen: true}, "r:on y:off g:off b:off w:off"},
		{"ignored is dark", IssueFacts{Severity: "critical", State: "ignored", Unseen: true}, "r:off y:off g:off b:off w:off"},
		{"resolved is green", IssueFacts{Severity: "critical", State: "resolved"}, "r:off y:off g:on b:off w:off"},
	}
	for _, c := range cases {
		if got := states(ForIssue(s, c.p)); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

func TestLampCountAndAssignment(t *testing.T) {
	p := IssueFacts{Severity: "warning", State: "open", DecisionWaiting: true, AnswerUnseen: true, Maintenance: true}
	s := Default()
	s.Lamps = 3
	if got := states(ForIssue(s, p)); got != "r:off y:on g:off" {
		t.Errorf("3 lamps: %s", got)
	}
	if u := s.Unlit(); len(u) != 2 || u[0] != SignalDecision || u[1] != SignalMaintenance {
		t.Errorf("3 lamps leave blue's and white's signals without a lamp: %v", u)
	}
	s.Lamps = 4
	if got := states(ForIssue(s, p)); got != "r:off y:on g:off b:blink" {
		t.Errorf("4 lamps: %s", got)
	}
	if u := s.Unlit(); len(u) != 1 || u[0] != SignalMaintenance {
		t.Errorf("4 lamps: %v", u)
	}
	s = Default()
	s.Blue, s.White = SignalMaintenance, SignalDecision
	if got := states(ForIssue(s, p)); got != "r:off y:on g:off b:on w:on" {
		t.Errorf("swapped: %s (white never blinks)", got)
	}
	s = Default()
	s.Blink.Red = BlinkNever
	if got := ForIssue(s, IssueFacts{Severity: "critical", State: "open", Unseen: true}).State(Red); got != On {
		t.Errorf("blink.red never: %s", got)
	}
}

func TestMostSevere(t *testing.T) {
	s := Default()
	s.Mode = ModeMostSevere
	nodes := []NodeFacts{{ID: "a", State: "down"}}
	ps := []IssueFacts{{Severity: "warning", State: "open", DecisionWaiting: true}}
	if got := states(ForEstate(s, nodes, ps, true)); got != "r:on y:off g:off b:off w:off" {
		t.Errorf("got %s", got)
	}
}

func TestNodeTower(t *testing.T) {
	s := Default()
	if got := states(ForNode(s, NodeFacts{ID: "a", State: "up"}, nil)); got != "r:off y:off g:off b:off w:off" {
		t.Errorf("healthy host stays unlit by default: %s", got)
	}
	s.GreenOnHealthy = true
	if got := states(ForNode(s, NodeFacts{ID: "a", State: "up"}, nil)); got != "r:off y:off g:on b:off w:off" {
		t.Errorf("green on healthy: %s", got)
	}
	if got := states(ForNode(s, NodeFacts{ID: "a", State: "unknown"}, nil)); got != "r:off y:off g:off b:off w:off" {
		t.Errorf("no data: %s", got)
	}
	s.GreenOnHealthy = true
	if got := states(ForNode(s, NodeFacts{ID: "a", State: "off"}, nil)); got != "r:off y:off g:off b:off w:off" {
		t.Errorf("a guest switched off on purpose has no lamp, not even green: %s", got)
	}
	s.GreenOnHealthy = false
	down := ForNode(s, NodeFacts{ID: "a", Name: "A", State: "down"}, []IssueFacts{{Title: "A unreachable", Severity: "critical", State: "open", Unseen: true}})
	if got := states(down); got != "r:blink y:off g:off b:off w:off" {
		t.Errorf("down with new issue: %s", got)
	}
	if down.Lamps[0].Why != "1 critical, 1 down" || down.Lamps[0].Detail != "A unreachable, A" {
		t.Errorf("why: %q detail: %q", down.Lamps[0].Why, down.Lamps[0].Detail)
	}
	if got := states(ForNode(s, NodeFacts{ID: "a", State: "stale", Maintenance: true}, nil)); got != "r:off y:on g:off b:off w:on" {
		t.Errorf("stale in maintenance: %s", got)
	}
}

func TestEstateTower(t *testing.T) {
	s := Default()
	if got := states(ForEstate(s, nil, nil, false)); got != "r:off y:off g:off b:off w:off" {
		t.Errorf("no data: %s", got)
	}
	up := []NodeFacts{{ID: "a", State: "up"}, {ID: "b", State: "up"}}
	if got := states(ForEstate(s, up, nil, false)); got != "r:off y:off g:on b:off w:off" {
		t.Errorf("all clear: %s", got)
	}
	if got := states(ForEstate(s, up, nil, true)); got != "r:off y:off g:on b:off w:on" {
		t.Errorf("window on: %s", got)
	}
	ps := []IssueFacts{
		{Title: "x", Severity: "critical", State: "open"},
		{Title: "y", Severity: "warning", State: "open"},
		{Title: "z", Severity: "warning", State: "snoozed"},
		{Title: "w", Severity: "warning", State: "open", DecisionWaiting: true, AnswerUnseen: true},
	}
	est := ForEstate(s, up, ps, false)
	if got := states(est); got != "r:on y:on g:off b:blink w:off" {
		t.Errorf("mixed: %s", got)
	}
	if est.Lamps[1].Why != "3 warnings" || est.Lamps[3].Why != "1 to decide" {
		t.Errorf("why: %+v", est.Lamps)
	}
}

func TestNodeIssuesMatchesIdOrName(t *testing.T) {
	by := NodeIssues([]IssueFacts{{ID: 2, Node: "WREN"}, {ID: 1, Node: "wren"}, {ID: 3, Node: "other"}})
	got := IssuesOf(by, NodeFacts{ID: "wren", Name: "WREN"})
	if len(got) != 2 || got[0].ID != 1 {
		t.Fatalf("got %+v", got)
	}
}

func TestFromIssue(t *testing.T) {
	t0 := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	p := engine.Issue{ID: 1, Title: "t", Node: "n", Severity: "warning", State: "open", Opened: t0,
		Events: []engine.Event{{At: t0, Kind: engine.EvRaised, Who: "core"}}}
	if f := FromIssue(p, false); !f.Unseen || f.DecisionWaiting {
		t.Fatalf("new issue: %+v", f)
	}
	p.AcknowledgedAt = t0.Add(time.Minute)
	if f := FromIssue(p, false); f.Unseen {
		t.Fatal("acknowledged after the raise must be seen")
	}
	// It gets worse after the acknowledgement: unseen again.
	p.Events = append(p.Events, engine.Event{At: t0.Add(2 * time.Minute), Kind: engine.EvWorse, Who: "core"})
	if f := FromIssue(p, false); !f.Unseen {
		t.Fatal("a worsening after the acknowledgement must blink again")
	}
	p.AcknowledgedAt = t0.Add(3 * time.Minute)
	p.Events = append(p.Events,
		engine.Event{At: t0.Add(4 * time.Minute), Kind: engine.EvTriageStarted, Who: "core"},
		engine.Event{At: t0.Add(5 * time.Minute), Kind: engine.EvAgentNote, Who: "claudeapi"})
	f := FromIssue(p, true)
	if f.Unseen || !f.DecisionWaiting || !f.AnswerUnseen || !f.Maintenance {
		t.Fatalf("answered: %+v", f)
	}
	p.AcknowledgedAt = t0.Add(6 * time.Minute)
	if f := FromIssue(p, false); !f.DecisionWaiting || f.AnswerUnseen {
		t.Fatalf("answer seen: %+v", f)
	}
	p.Events = append(p.Events, engine.Event{At: t0.Add(7 * time.Minute), Kind: engine.EvDecision, Who: "me"})
	if f := FromIssue(p, false); f.DecisionWaiting {
		t.Fatalf("decided: %+v", f)
	}
	p.Events = append(p.Events, engine.Event{At: t0.Add(8 * time.Minute), Kind: engine.EvTriageStarted, Who: "core"})
	if f := FromIssue(p, false); !f.Thinking || f.DecisionWaiting {
		t.Fatalf("thinking: %+v", f)
	}
}

type ruleMutes map[int64]bool

func (m ruleMutes) RuleMuted(id int64, _ time.Time) bool { return m[id] }

func TestMutedRuleLightsButDoesNotBlink(t *testing.T) {
	sv := &Service{Rules: ruleMutes{7: true}, Now: func() time.Time { return time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC) }}
	opened := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	mk := func(rule int64) engine.Issue {
		return engine.Issue{ID: rule, RuleID: rule, Title: "disk", Severity: "warning", State: "open", Node: "a", Opened: opened}
	}
	set := Default()
	loud := ForIssue(set, sv.Facts([]engine.Issue{mk(1)})[0])
	if loud.State(Yellow) != Blink {
		t.Fatalf("an unmuted new warning blinks: %s", states(loud))
	}
	quiet := ForIssue(set, sv.Facts([]engine.Issue{mk(7)})[0])
	if quiet.State(Yellow) != On {
		t.Fatalf("a muted rule's issue lights the lamp without blinking: %s", states(quiet))
	}
	delete(sv.Rules.(ruleMutes), 7)
	back := ForIssue(set, sv.Facts([]engine.Issue{mk(7)})[0])
	if back.State(Yellow) != Blink {
		t.Fatalf("when the mute ends the issue blinks again: %s", states(back))
	}
}

func TestInformationalIssuesLightNoLampInNodeAndEstate(t *testing.T) {
	s := Default()
	up := []NodeFacts{{ID: "a", State: "up"}}
	info := IssueFacts{ID: 1, Title: "img", Node: "a", Severity: "warning", State: "open", Informational: true}
	if got := states(ForEstate(s, up, []IssueFacts{info}, false)); got != "r:off y:off g:on b:off w:off" {
		t.Errorf("estate with only an informational issue: %s", got)
	}
	real := IssueFacts{ID: 2, Title: "disk", Node: "a", Severity: "warning", State: "open"}
	est := ForEstate(s, up, []IssueFacts{info, real}, false)
	if got := states(est); got != "r:off y:on g:off b:off w:off" || est.Lamps[1].Why != "1 warning" {
		t.Errorf("estate mixed: %s %+v", got, est.Lamps[1])
	}
	gs := s
	gs.GreenOnHealthy = true
	if got := states(ForNode(gs, up[0], []IssueFacts{info})); got != "r:off y:off g:on b:off w:off" {
		t.Errorf("node with only an informational issue: %s", got)
	}
	// The issue's own tower still shows it.
	if got := states(ForIssue(s, info)); got != "r:off y:on g:off b:off w:off" {
		t.Errorf("own tower: %s", got)
	}
}

func TestFromIssueCarriesInformational(t *testing.T) {
	f := FromIssue(engine.Issue{State: "open", Severity: "warning", Informational: true}, false)
	if !f.Informational {
		t.Error("Informational not carried")
	}
}

func TestLampItemsCarryIssueIDs(t *testing.T) {
	var ps []IssueFacts
	for i := int64(1); i <= 7; i++ {
		ps = append(ps, IssueFacts{ID: i, Ref: fmt.Sprintf("#%d", 100+i), Title: fmt.Sprintf("issue %d", i), Severity: "warning", State: "open"})
	}
	var yellow Lamp
	for _, l := range ForEstate(Default(), []NodeFacts{{ID: "n", Name: "node n", State: "stale"}}, ps, false).Lamps {
		if l.Colour == Yellow {
			yellow = l
		}
	}
	if len(yellow.Items) != MaxItems {
		t.Fatalf("items: %+v, want %d", yellow.Items, MaxItems)
	}
	if yellow.Items[0].Ref != "#101" {
		t.Errorf("first item ref: %+v", yellow.Items[0])
	}
	if yellow.Items[0].Issue != 1 || yellow.Items[0].Title != "issue 1" {
		t.Errorf("first item: %+v", yellow.Items[0])
	}
	if !strings.HasSuffix(yellow.Detail, "and 5 more") {
		t.Errorf("detail keeps the count of the rest: %q", yellow.Detail)
	}
}

func TestHeldIssueDoesNotBlinkAndSaysHeld(t *testing.T) {
	s := Default()
	s.Blue = SignalSnoozed
	mk := func(held bool) IssueFacts {
		return IssueFacts{ID: 1, Title: "disk", Node: "a", Severity: "critical", State: "open", Unseen: true, Held: held}
	}
	loud := ForIssue(s, mk(false))
	if loud.State(Red) != Blink {
		t.Fatalf("an unseen critical issue blinks: %s", states(loud))
	}
	held := ForIssue(s, mk(true))
	if held.State(Red) != On {
		t.Fatalf("a held issue lights red without blinking: %s", states(held))
	}
	var why string
	for _, l := range held.Lamps {
		if l.Colour == Blue {
			why = l.Why
		}
	}
	if !strings.Contains(why, "1 held") {
		t.Fatalf("the snoozed signal caption says held: %q", why)
	}
}

func TestFromIssueReadsHeld(t *testing.T) {
	p := engine.Issue{ID: 1, State: "open", HeldUntil: time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)}
	if !FromIssue(p, false).Held {
		t.Fatal("an issue with HeldUntil set is held")
	}
	p.HeldUntil = time.Time{}
	if FromIssue(p, false).Held {
		t.Fatal("an issue without HeldUntil is not held")
	}
}
